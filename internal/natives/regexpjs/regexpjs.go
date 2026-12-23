// Package regexpjs translates regular expressions of Go to RegExps of
// JavaScript. The compiler does so with the patterns it knows, and programs
// with the others: this file is also a part of package regexp as goesm
// compiles it (natives.Patch), so its names start with rx and it imports
// only what regexp does.
package regexpjs

import (
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Regular expressions as the engine's RegExp. Package regexp, compiled from
// Go, is the largest part of a bundle that matches a pattern (60 KB gzipped
// with regexp/syntax's parser and fold tables and the three matching
// engines), while JavaScript has regular expressions built in. When a
// pattern a program compiles is known at compile time and its matches are
// the same as a RegExp's (rxTranslate), goesm parses it at compile time,
// with Go's own regexp/syntax, and the program matches with a RegExp
// translated from it: the patched regexp.compile looks the pattern up
// (jsPattern, which the lowering writes) and its methods run the RegExp (Rx
// in runtime/src/natives.ts). When every pattern is, Go's parser and
// engines are left out (regexpLeftOut). A program that compiles any
// other pattern, or matches from a RuneReader or leftmost-longest, keeps
// them for those, and matches the translated patterns with their RegExps.
// It translates the patterns made at run time itself, with this file, in
// the place of Go's onepass engine.
//
// A RegExp matches what Go's regexp matches, with the same submatches,
// when the translation spells out every character class as code point
// ranges (Go's \s, \w and case folding are not JavaScript's), and the
// pattern stays within the part of the syntax where JavaScript's
// backtracking and Go's leftmost-first semantics agree: no capture group
// under a repetition that some iteration matches without, as JavaScript
// resets captures in each iteration, and no subexpression under one that can
// match the empty string, as JavaScript stops an iteration that matches
// nothing. A Go string holds bytes, so the RegExp
// matches an ASCII string directly and otherwise the string decoded as Go
// decodes it (an invalid byte is U+FFFD, which is what a Go pattern sees
// too), and positions are mapped back to bytes.
//
// Go also guarantees that matching takes time linear in the input, which
// a backtracking engine does not: (a+)+b on a long run of a's backtracks
// exponentially. So only patterns whose backtracking takes at most time
// quadratic in the input are translated (degree), as that bounded cost is
// worth leaving out Go's engines. A match from one start takes linear time
// when the pattern is deterministic (at each step of a match, the next
// character decides which part of the pattern it belongs to, so a failing
// alternative fails at once), or at least only finitely ambiguous, and
// quadratic time when it is polynomially ambiguous of degree 1, as
// ^(\S+)\s+(.*)$ on a run of spaces, where each way of splitting the run
// is tried once (ambiguity). A pattern that can start anywhere (not
// anchored by ^ or \A) is tried from each start in turn: \d+x from each
// digit of a run, which is quadratic in the run's length. With degree 1,
// that stays quadratic only when the run whose splits are tried holds no
// character a match can start with, so that the runs of different starts
// do not overlap: unicode-range:\s*([^;]+); is translated, \d+\d+x is not.
// Who writes a pattern in a program decides that its quadratic time will
// do, but a pattern made at run time may be anyone's: a program matches one
// that is not linear with Go's engine in all but short strings
// (rxMaxQuadratic).

// The kinds of a translated pattern, as in runtime/src/natives.ts, 0 for the
// others.
const (
	// It can match the empty string, right after another match too with a
	// RegExp, but not with Go's regexp.
	rxEmpty = 1
	// It matches ASCII characters only, and not the empty string, so it
	// matches the same bytes in a Go string as it is.
	rxBytes = 2
)

// rxMaxGroups is the number of the last group that a replacement template
// of String.replace can refer to.
const rxMaxGroups = 99

// The length in bytes of the longest string to match with the RegExp of a
// pattern made at run time.
const (
	// One that can take quadratic time. \d+x takes about 10 ms on that
	// many digits.
	rxMaxQuadratic = 4 << 10
	// One with a repetition of more than a character, divided by the length
	// of the RegExp: each iteration takes the engine's stack, of 64 MB, for
	// every group and choice in it. V8 throws a RangeError when that is
	// full, and JavaScriptCore finds no match.
	rxMaxDeep = 4 << 20
	// One with a repetition of a character that can be above U+FFFF, which
	// is two alternatives in the RegExp.
	rxMaxPairs = 1 << 20
)

// rxTranslate returns the source and the kind of the RegExp that matches as
// the pattern parsed as re does, or ok == false if Go's engine must match it.
//
// If late is set, the pattern is one made at run time, by a program that has
// Go's engine too: max is then the length of the longest string to match with
// the RegExp, 0 for any, finding out whether it is safe takes less time, and
// a repetition can have a capture group that each iteration sets. For a
// pattern known at compile time a program may have the RegExp only, which
// that would make run out of its stack in strings of a few megabytes.
func rxTranslate(re *syntax.Regexp, late bool) (src string, kind, max int, ok bool) {
	a := rxAnalysis{max: 2000, steps: 1 << 22, late: late}
	if late {
		a.max, a.steps = 1000, 1<<15
	}
	re = a.denest(rxDenull(re))
	if re.MaxCap() > rxMaxGroups || !a.check(re, rxOnce) {
		return "", 0, 0, false
	}
	degree := a.degree(re)
	if degree > 2 {
		return "", 0, 0, false
	}
	kind = rxBytes
	if rxNullable(re, true) {
		kind = rxEmpty
	} else {
		for _, set := range a.sets {
			if set[len(set)-1] > unicode.MaxASCII {
				kind = 0
			}
		}
	}
	var b strings.Builder
	rxWrite(&b, re)
	if late {
		switch {
		case a.deep:
			max = rxMaxDeep / b.Len()
		case a.pairs:
			max = rxMaxPairs
		}
		if degree == 2 && (max == 0 || max > rxMaxQuadratic) {
			max = rxMaxQuadratic
		}
	}
	return b.String(), kind, max, true
}

// rxDenull rewrites each greedy x* and x+ whose x matches the empty string
// only as its last choice, and has no capture group or empty-width
// assertion, as y*, y being x without the empty string (rxNonEmpty). Go
// compiles x* of such an x as (x+)? (golang.org/issue/46123), and an
// iteration that matches nothing returns to the start of the loop at the
// position it was entered, a thread that both engines drop: what is left
// is to leave the loop, which the iteration only reaches once x's other
// choices failed, as in y*. The rewritten pattern has no repeated
// subexpression that matches the empty string, which JavaScript stops,
// and so passes check: goldmark's (?:[ \t]|(?:\r\n|\n){0,1})*, one
// space or one newline, any number of times, is (?:[ \t]|\r\n|\n)*.
func rxDenull(re *syntax.Regexp) *syntax.Regexp {
	var subs []*syntax.Regexp
	for i, sub := range re.Sub {
		if d := rxDenull(sub); d != sub {
			if subs == nil {
				subs = append([]*syntax.Regexp(nil), re.Sub...)
			}
			subs[i] = d
		}
	}
	if subs != nil {
		c := *re
		c.Sub = subs
		re = &c
	}
	if (re.Op == syntax.OpStar || re.Op == syntax.OpPlus) && re.Flags&syntax.NonGreedy == 0 && rxNullable(re.Sub[0], true) && !rxHasCapture(re.Sub[0]) {
		if y, ok := rxNonEmpty(re.Sub[0]); ok && y != nil {
			c := *re
			c.Op = syntax.OpStar
			c.Sub = []*syntax.Regexp{y}
			return &c
		}
	}
	return re
}

// rxNonEmpty returns x without the empty string, nil if that leaves nothing,
// or ok == false unless x matches the empty string only as its last choice
// and only without empty-width assertions: x is the empty string, a greedy
// y?, y{0,n} or y* of a y that does not match the empty string, or an
// alternation whose last alternative is such an x and whose others do not
// match the empty string.
func rxNonEmpty(x *syntax.Regexp) (y *syntax.Regexp, ok bool) {
	greedy := x.Flags&syntax.NonGreedy == 0
	switch x.Op {
	case syntax.OpEmptyMatch:
		return nil, true
	case syntax.OpQuest:
		if greedy && !rxNullable(x.Sub[0], true) {
			return x.Sub[0], true
		}
	case syntax.OpStar:
		if greedy && !rxNullable(x.Sub[0], true) {
			c := *x
			c.Op = syntax.OpPlus
			return &c, true
		}
	case syntax.OpRepeat:
		if greedy && x.Min == 0 && x.Max != 0 && !rxNullable(x.Sub[0], true) {
			if x.Max == 1 {
				return x.Sub[0], true
			}
			c := *x
			c.Min = 1
			return &c, true
		}
	case syntax.OpAlternate:
		n := len(x.Sub)
		for _, sub := range x.Sub[:n-1] {
			if rxNullable(sub, true) {
				return nil, false
			}
		}
		last, ok := rxNonEmpty(x.Sub[n-1])
		if !ok {
			return nil, false
		}
		subs := append([]*syntax.Regexp(nil), x.Sub[:n-1]...)
		if last != nil {
			subs = append(subs, last)
		}
		if len(subs) == 1 {
			return subs[0], true
		}
		c := *x
		c.Sub = subs
		return &c, true
	}
	return nil, false
}

// denest rewrites each greedy x* and x+ whose x is an alternation with a
// greedy y+, y having no capture group, to one with y in its place, if no
// alternative before y+ can start with a character that y can: after a y,
// both match another y, then the other alternatives, then what follows the
// repetition, but y+ in the repetition has two ways to match another y,
// which take a backtracking matcher exponential time. "(?:[^"\\]+|\\.)*" is
// "(?:[^"\\]|\\.)*". An alternative that comes first and can start as y does
// would match in the place of another y: (?:ab?|[ac]+)+ matches the caa of
// caab, but (?:ab?|[ac])+ all of it. It takes its time from a.steps.
func (a *rxAnalysis) denest(re *syntax.Regexp) *syntax.Regexp {
	if len(re.Sub) == 0 {
		return re
	}
	c := *re
	c.Sub = make([]*syntax.Regexp, len(re.Sub))
	for i, sub := range re.Sub {
		c.Sub[i] = a.denest(sub)
	}
	greedy := func(re *syntax.Regexp, op syntax.Op) bool {
		return re.Op == op && re.Flags&syntax.NonGreedy == 0
	}
	if x := c.Sub[0]; (greedy(re, syntax.OpStar) || greedy(re, syntax.OpPlus)) && x.Op == syntax.OpAlternate {
		nested := func(alt *syntax.Regexp) bool {
			return greedy(alt, syntax.OpPlus) && !rxNullable(alt.Sub[0], true) && !rxHasCapture(alt.Sub[0])
		}
		if !slices.ContainsFunc(x.Sub, nested) {
			return &c
		}
		b := rxAnalysis{max: a.max, steps: a.steps}
		var before []int // the first positions of the alternatives before alt
		for i, alt := range x.Sub {
			first := b.build(alt).first
			if nested(alt) && !slices.ContainsFunc(first, func(p int) bool {
				return slices.ContainsFunc(before, func(q int) bool { return b.steps < 0 || b.overlap(p, q) })
			}) {
				x.Sub[i] = alt.Sub[0]
			}
			before = append(before, first...)
		}
		a.steps = b.steps - len(b.sets)
	}
	return &c
}

// rxHasCapture reports whether re has a capture group.
func rxHasCapture(re *syntax.Regexp) bool {
	if re.Op == syntax.OpCapture {
		return true
	}
	for _, sub := range re.Sub {
		if rxHasCapture(sub) {
			return true
		}
	}
	return false
}

// What check knows of where a subexpression is.
const (
	rxOnce      = iota // in no repetition that can match more than once
	rxEach             // in one, and matched in each iteration
	rxSometimes        // in one, but an iteration may do without it
)

// check reports whether re has no capture group that an iteration of a
// repetition may do without, as JavaScript forgets there what it matched in
// the iteration before, no repeated subexpression that can match the empty
// string, and no alternation with two alternatives that can (whose epsilon
// paths would multiply).
func (a *rxAnalysis) check(re *syntax.Regexp, in int) bool {
	switch re.Op {
	case syntax.OpCapture:
		if in == rxSometimes {
			return false
		}
	case syntax.OpStar, syntax.OpPlus, syntax.OpQuest, syntax.OpRepeat:
		if re.Op == syntax.OpRepeat && re.Min == 1 && re.Max == 1 {
			break
		}
		if rxNullable(re.Sub[0], true) {
			return false
		}
		if in != rxOnce {
			if re.Op == syntax.OpStar || re.Op == syntax.OpQuest || re.Op == syntax.OpRepeat && re.Min == 0 {
				in = rxSometimes
			}
		} else if re.Op != syntax.OpQuest && (re.Op != syntax.OpRepeat || re.Max != 1) {
			in = rxSometimes
			if a.late {
				in = rxEach
			}
		}
	case syntax.OpAlternate:
		if in != rxOnce {
			in = rxSometimes
		}
		n := 0
		for _, sub := range re.Sub {
			if rxNullable(sub, true) {
				n++
			}
		}
		if n > 1 {
			return false
		}
	}
	for _, sub := range re.Sub {
		if !a.check(sub, in) {
			return false
		}
	}
	return true
}

// rxNullable reports whether re can match the empty string; with
// assertions, also through empty-width assertions.
func rxNullable(re *syntax.Regexp, assertions bool) bool {
	switch re.Op {
	case syntax.OpEmptyMatch:
		return true
	case syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText, syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return assertions
	case syntax.OpLiteral:
		return len(re.Rune) == 0
	case syntax.OpStar, syntax.OpQuest:
		return true
	case syntax.OpRepeat:
		return re.Min == 0 || rxNullable(re.Sub[0], assertions)
	case syntax.OpCapture, syntax.OpPlus:
		return rxNullable(re.Sub[0], assertions)
	case syntax.OpConcat:
		for _, sub := range re.Sub {
			if !rxNullable(sub, assertions) {
				return false
			}
		}
		return true
	case syntax.OpAlternate:
		for _, sub := range re.Sub {
			if rxNullable(sub, assertions) {
				return true
			}
		}
		return false
	}
	return false // characters, OpNoMatch
}

// rxAnalysis computes the Glushkov automaton of a pattern: its positions
// are the characters it matches, each with the set of runes it accepts,
// and follow[p] are the positions that can come right after p. The
// pattern is deterministic if the first positions, and the positions
// following any one position, accept disjoint sets of runes.
type rxAnalysis struct {
	sets   [][]rune // position -> rune ranges in order (pairs, as syntax's classes), never empty
	follow [][]int
	loops  []int // the positions in a repetition without a limit
	deep   bool  // whether there is one of more than a character
	pairs  bool  // whether there is one of a character that can be above U+FFFF
	late   bool  // see rxTranslate
	max    int   // the most positions
	steps  int   // left before giving up on the pattern
}

// rxInfo is what the automaton needs of a subexpression: whether it can
// match the empty string, its first positions and its last positions, and
// whether it can match the empty string without an empty-width assertion
// (free) and the last positions after which the rest of it can (ends).
type rxInfo struct {
	nullable, free    bool
	first, last, ends []int
}

func (a *rxAnalysis) pos(set []rune) rxInfo {
	if len(a.sets) >= a.max {
		a.steps = -1
	}
	if len(set) == 0 { // [^\x00-\x{10FFFF}]
		return rxInfo{}
	}
	p := []int{len(a.sets)}
	a.sets = append(a.sets, set)
	a.follow = append(a.follow, nil)
	return rxInfo{first: p, last: p, ends: p}
}

// link makes the positions to ones that can come right after those of from.
// Two ways to go from a position to another are the end of an iteration of
// a repetition and of one it is in, as from a to a in (?:a+b?)*, which
// matches a run of a's in exponentially many ways.
func (a *rxAnalysis) link(from, to []int) {
	for _, p := range from {
		f := a.union(a.follow[p], to)
		if len(f) < len(a.follow[p])+len(to) {
			a.steps = -1
		}
		a.follow[p] = f
	}
}

// union returns the positions of x and y, x itself or y itself if those are
// all.
func (a *rxAnalysis) union(x, y []int) []int {
	if len(x) == 0 {
		return y
	}
	r := x[:len(x):len(x)]
	for _, q := range y {
		if a.steps -= len(x); !slices.Contains(x, q) {
			r = append(r, q)
		}
	}
	return r
}

func (a *rxAnalysis) concat(x, y rxInfo) rxInfo {
	a.link(x.last, y.first)
	r := rxInfo{nullable: x.nullable && y.nullable, free: x.free && y.free, first: x.first, last: y.last, ends: y.ends}
	if x.nullable {
		r.first = a.union(x.first, y.first)
	}
	if y.nullable {
		r.last = a.union(y.last, x.last)
	}
	if y.free {
		r.ends = a.union(y.ends, x.ends)
	}
	return r
}

func (a *rxAnalysis) alt(x, y rxInfo) rxInfo {
	return rxInfo{
		nullable: x.nullable || y.nullable,
		free:     x.free || y.free,
		first:    a.union(x.first, y.first),
		last:     a.union(x.last, y.last),
		ends:     a.union(x.ends, y.ends),
	}
}

// build adds the positions of re, with each counted repetition expanded,
// and returns its rxInfo.
func (a *rxAnalysis) build(re *syntax.Regexp) rxInfo {
	if a.steps < 0 {
		return rxInfo{nullable: true, free: true}
	}
	switch re.Op {
	case syntax.OpNoMatch:
		return rxInfo{}
	case syntax.OpEmptyMatch:
		return rxInfo{nullable: true, free: true}
	case syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText, syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return rxInfo{nullable: true}
	case syntax.OpLiteral:
		r := rxInfo{nullable: true, free: true}
		for _, c := range re.Rune {
			r = a.concat(r, a.pos(rxLiteralSet(c, re.Flags&syntax.FoldCase != 0)))
		}
		return r
	case syntax.OpCharClass:
		return a.pos(re.Rune)
	case syntax.OpAnyCharNotNL:
		return a.pos([]rune{0, '\n' - 1, '\n' + 1, unicode.MaxRune})
	case syntax.OpAnyChar:
		return a.pos([]rune{0, unicode.MaxRune})
	case syntax.OpCapture:
		return a.build(re.Sub[0])
	case syntax.OpConcat:
		r := rxInfo{nullable: true, free: true}
		for _, sub := range re.Sub {
			r = a.concat(r, a.build(sub))
		}
		return r
	case syntax.OpAlternate:
		r := rxInfo{}
		for _, sub := range re.Sub {
			r = a.alt(r, a.build(sub))
		}
		return r
	case syntax.OpQuest:
		return a.alt(rxInfo{nullable: true, free: true}, a.build(re.Sub[0]))
	case syntax.OpStar, syntax.OpPlus:
		n := len(a.sets)
		x := a.build(re.Sub[0])
		a.steps -= len(a.sets) - n
		switch re.Sub[0].Op {
		case syntax.OpLiteral, syntax.OpCharClass, syntax.OpAnyChar, syntax.OpAnyCharNotNL:
			if len(a.sets) != n+1 {
				a.deep = true
			} else if set := a.sets[n]; set[len(set)-1] > 0xFFFF {
				a.pairs = true
			}
		default:
			a.deep = true
		}
		for p := n; p < len(a.sets); p++ {
			a.loops = append(a.loops, p)
		}
		a.link(x.last, x.first)
		if re.Op == syntax.OpStar {
			return a.alt(rxInfo{nullable: true, free: true}, x)
		}
		return x
	case syntax.OpRepeat:
		// x{n,m} is n copies of x followed by m-n nested optional ones,
		// x{n,} n-1 copies followed by x+ (x* for n = 0).
		r := rxInfo{nullable: true, free: true}
		n := re.Min
		if re.Max == -1 && n > 0 {
			n--
		}
		for i := 0; i < n && a.steps >= 0; i++ {
			r = a.concat(r, a.build(re.Sub[0]))
		}
		if re.Max == -1 {
			star := &syntax.Regexp{Op: syntax.OpPlus, Sub: re.Sub[:1]}
			if re.Min == 0 {
				star.Op = syntax.OpStar
			}
			return a.concat(r, a.build(star))
		}
		var opt func(k int) rxInfo
		opt = func(k int) rxInfo {
			if k == 0 || a.steps < 0 {
				return rxInfo{nullable: true, free: true}
			}
			x := a.build(re.Sub[0])
			return a.alt(rxInfo{nullable: true, free: true}, a.concat(x, opt(k-1)))
		}
		return a.concat(r, opt(re.Max-re.Min))
	}
	a.steps = -1
	return rxInfo{nullable: true, free: true}
}

// degree returns 1 if searching for re by backtracking takes linear time, 2
// for at most quadratic time and 3 for more (see the comment at the top of
// the file).
func (a *rxAnalysis) degree(re *syntax.Regexp) int {
	root, anchored := a.build(re), rxAnchored(re)
	deterministic := a.disjoint(root.first)
	for _, f := range a.follow {
		deterministic = deterministic && a.disjoint(f)
	}
	d := 1
	if !deterministic {
		d += a.ambiguity(root, anchored)
	}
	if a.steps < 0 {
		return 3
	}
	if d == 1 && !anchored && a.rescans(root) {
		return 2
	}
	return d
}

// rescans reports whether a search can read the same runes from each of many
// starts: whether an attempt can fail, or give runes back, after a
// repetition. It cannot if every position in one, and every position that
// can come after one, is an end of the match without an empty-width
// assertion, as in [a-z]\w*.
func (a *rxAnalysis) rescans(root rxInfo) bool {
	seen, end := make([]bool, len(a.sets)), make([]bool, len(a.sets))
	for _, p := range root.ends {
		end[p] = true
	}
	todo := slices.Clone(a.loops)
	for len(todo) > 0 {
		p := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[p] {
			continue
		}
		seen[p] = true
		if !end[p] {
			return true
		}
		todo = append(todo, a.follow[p]...)
	}
	return false
}

// ambiguity reports how much time a backtracking matcher can take on the
// automaton from one start: 0 for linear time, 1 for quadratic and 2 for
// more. It is 2 if the automaton is exponentially ambiguous, a position p
// having two different cycles on the same string. A pair of different
// positions p and q on cycles with a string leading from p both back to p
// and to q makes it (approximately) infinitely ambiguous, of degree 1 if no
// such pair starts at q, and 2 if one does. Unless the pattern is anchored
// to the beginning of the text, degree 1 is 2 if a position on a cycle
// through p accepts a rune that a match can start with: the runs where the
// matches from two starts try every split could then overlap. A position p
// from which every position reachable, p too, is one that a match can end
// at without an empty-width assertion, adds nothing: the first way a
// backtracking matcher tries from p succeeds, as each position it reaches
// either reads the next rune or ends the match. -?\d+\.?\d* can split a run
// of digits between \d+ and \d*, and starts with a digit, but the matcher
// reads the run with \d+ and ends the match. Neither is the case for
// ^(?:(\d+)h)?(?:(\d+)m)?$, which is not deterministic (both groups start
// with a digit) but whose wrong guess fails at the h. Weideman et al.,
// "Analyzing Matching Time Behavior of Backtracking Regular Expression
// Matchers by Using Ambiguity of NFA" (2016).
func (a *rxAnalysis) ambiguity(root rxInfo, anchored bool) int {
	n := len(a.sets)
	if n*n > a.steps {
		return 2
	}
	before := make([][]int, n) // the positions that can come right before one
	for p, f := range a.follow {
		for _, q := range f {
			before[q] = append(before[q], p)
		}
	}
	// single are the positions one or more steps from p.
	single := func(p int, next [][]int) []bool {
		return a.reach(p, n, func(v int, visit func(int)) {
			for _, q := range next[v] {
				visit(q)
			}
		})
	}
	// pairs are the pairs of positions x*n+y, the runs of two matchers that
	// read the same runes, one or more steps from p*n+p, forward or back.
	pairs := func(p int, next [][]int, back bool) []bool {
		return a.reach(p*n+p, n*n, func(v int, visit func(int)) {
			x, y := v/n, v%n
			if back && !a.overlap(x, y) {
				return
			}
			for _, x2 := range next[x] {
				for _, y2 := range next[y] {
					if back || a.overlap(x2, y2) {
						visit(x2*n + y2)
					}
				}
			}
		})
	}
	after, cycle := make([][]bool, n), make([][]bool, n)
	for p := range n {
		after[p], cycle[p] = single(p, a.follow), single(p, before)
	}
	// splits[p] are the positions q of the pairs that p starts.
	splits := make([][]int, n)
	for p := range n {
		if a.steps < 0 {
			return 2
		}
		if !after[p][p] {
			continue
		}
		ending, starts := slices.Contains(root.ends, p), false
		for q := range n {
			if after[p][q] {
				ending = ending && slices.Contains(root.ends, q)
				if cycle[p][q] && !starts {
					starts = slices.ContainsFunc(root.first, func(f int) bool { return a.overlap(f, q) })
				}
			}
		}
		if ending {
			continue
		}
		to := pairs(p, before, true)
		for v, ok := range pairs(p, a.follow, false) {
			x, y := v/n, v%n
			if !ok || x == y {
				continue
			}
			if to[v] {
				return 2 // two runs from p part on the same string, and meet again at p
			}
			if x == p && after[y][y] {
				if starts && !anchored {
					return 2
				}
				splits[p] = append(splits[p], y)
			}
		}
	}
	degree := 0
	for _, qs := range splits {
		for _, q := range qs {
			degree = 1
			if len(splits[q]) > 0 {
				return 2
			}
		}
	}
	return degree
}

// reach returns which of size nodes are one or more edges from the node
// from, next calling visit with the ends of the edges of one.
func (a *rxAnalysis) reach(from, size int, next func(v int, visit func(int))) []bool {
	seen := make([]bool, size)
	a.steps -= size / 8
	todo := []int{from}
	visit := func(v int) {
		if a.steps--; !seen[v] {
			seen[v] = true
			todo = append(todo, v)
		}
	}
	for len(todo) > 0 && a.steps >= 0 {
		v := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		next(v, visit)
	}
	return seen
}

func (a *rxAnalysis) disjoint(ps []int) bool {
	for i, p := range ps {
		for _, q := range ps[i+1:] {
			if a.steps < 0 || a.overlap(p, q) {
				return false
			}
		}
	}
	return true
}

// overlap reports whether the positions p and q accept a common rune.
func (a *rxAnalysis) overlap(p, q int) bool {
	x, y := a.sets[p], a.sets[q]
	for i, j := 0, 0; i < len(x) && j < len(y); a.steps-- {
		switch {
		case x[i+1] < y[j]:
			i += 2
		case y[j+1] < x[i]:
			j += 2
		default:
			return true
		}
	}
	a.steps--
	return false
}

// rxAnchored reports whether every match of re starts at the beginning of
// the text.
func rxAnchored(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpBeginText:
		return true
	case syntax.OpCapture:
		return rxAnchored(re.Sub[0])
	case syntax.OpConcat:
		return len(re.Sub) > 0 && rxAnchored(re.Sub[0])
	case syntax.OpAlternate:
		for _, sub := range re.Sub {
			if !rxAnchored(sub) {
				return false
			}
		}
		return true
	}
	return false
}

// rxLiteralSet is the rune ranges a literal rune matches: the rune, or with
// case folding its orbit, as Go's compiler matches it.
func rxLiteralSet(r rune, fold bool) []rune {
	set := []rune{r, r}
	if fold {
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			set = append(set, f, f)
		}
		slices.Sort(set)
	}
	return set
}

// rxWrite writes re as the source of a JavaScript RegExp over UTF-16
// code units (see rxSet).
func rxWrite(b *strings.Builder, re *syntax.Regexp) {
	switch re.Op {
	case syntax.OpNoMatch:
		b.WriteString("[]")
	case syntax.OpEmptyMatch:
		b.WriteString("(?:)")
	case syntax.OpLiteral:
		for _, c := range re.Rune {
			b.WriteString(rxSet(rxLiteralSet(c, re.Flags&syntax.FoldCase != 0)))
		}
	case syntax.OpCharClass:
		b.WriteString(rxSet(re.Rune))
	case syntax.OpAnyCharNotNL:
		b.WriteString(rxSet([]rune{0, '\n' - 1, '\n' + 1, unicode.MaxRune}))
	case syntax.OpAnyChar:
		b.WriteString(rxSet([]rune{0, unicode.MaxRune}))
	case syntax.OpBeginLine:
		b.WriteString(`(?<![^\n])`)
	case syntax.OpEndLine:
		b.WriteString(`(?![^\n])`)
	case syntax.OpBeginText:
		b.WriteString(`^`)
	case syntax.OpEndText:
		b.WriteString(`$`)
	case syntax.OpWordBoundary:
		b.WriteString(`\b`)
	case syntax.OpNoWordBoundary:
		b.WriteString(`\B`)
	case syntax.OpCapture:
		rxWriteGroup(b, "(", re.Sub[0])
	case syntax.OpStar, syntax.OpPlus, syntax.OpQuest, syntax.OpRepeat:
		// The quantifier applies to all of an atom, as rxSet returns, or of
		// a group.
		if x := re.Sub[0]; x.Op == syntax.OpCharClass || x.Op == syntax.OpAnyChar || x.Op == syntax.OpAnyCharNotNL || x.Op == syntax.OpCapture ||
			x.Op == syntax.OpLiteral && len(x.Rune) == 1 {
			rxWrite(b, x)
		} else {
			rxWriteGroup(b, "(?:", x)
		}
		switch {
		case re.Op == syntax.OpStar:
			b.WriteString("*")
		case re.Op == syntax.OpPlus:
			b.WriteString("+")
		case re.Op == syntax.OpQuest:
			b.WriteString("?")
		default:
			b.WriteString("{" + strconv.Itoa(re.Min))
			if re.Max != re.Min {
				b.WriteString(",")
				if re.Max >= 0 {
					b.WriteString(strconv.Itoa(re.Max))
				}
			}
			b.WriteString("}")
		}
		if re.Flags&syntax.NonGreedy != 0 {
			b.WriteString("?")
		}
	case syntax.OpConcat:
		for _, sub := range re.Sub {
			if sub.Op == syntax.OpAlternate {
				rxWriteGroup(b, "(?:", sub)
			} else {
				rxWrite(b, sub)
			}
		}
	case syntax.OpAlternate:
		for i, sub := range re.Sub {
			if i > 0 {
				b.WriteString("|")
			}
			rxWrite(b, sub)
		}
	}
}

func rxWriteGroup(b *strings.Builder, open string, re *syntax.Regexp) {
	b.WriteString(open)
	rxWrite(b, re)
	b.WriteString(")")
}

// rxSet returns an atom that matches one rune of the set of rune ranges
// set, in a string of UTF-16 code units: the runes of the Basic
// Multilingual Plane as a class, the others as their surrogate pairs. The
// RegExp has no u flag, with which V8 misses matches such as that of
// [^\n]{2}$ in "ak\U0001F600" (it seems to measure the pattern in code units
// without counting pairs), so the pairs are spelled out. The surrogates
// themselves are left out: a decoded Go string has none alone. The runtime
// takes the pairs out of the RegExp for ASCII strings (rxPairs in
// runtime/src/natives.ts), which JavaScriptCore matches up to four times as
// fast without them.
func rxSet(set []rune) string {
	if len(set) == 2 && set[0] == set[1] && set[0] < 0xd800 {
		return rxUnit(set[0])
	}
	bmp, pairs := "", ""
	for i := 0; i < len(set); i += 2 {
		lo, hi := set[i], set[i+1]
		bmp += rxRange(lo, min(hi, 0xd7ff)) + rxRange(max(lo, 0xe000), min(hi, 0xffff))
		if hi < 0x10000 {
			continue
		}
		lo, hi = max(lo, 0x10000)-0x10000, hi-0x10000
		// The first and the last block of 1,024 runes, which share their
		// high surrogate, may be there in part.
		h1, l1, h2, l2 := 0xd800+lo>>10, 0xdc00+lo&0x3ff, 0xd800+hi>>10, 0xdc00+hi&0x3ff
		if h1 < h2 && l1 > 0xdc00 {
			pairs += "|" + rxUnit(h1) + "[" + rxRange(l1, 0xdfff) + "]"
			h1, l1 = h1+1, 0xdc00
		}
		if h1 < h2 {
			last := h2
			if l2 < 0xdfff {
				last--
			}
			if h1 <= last {
				pairs += "|[" + rxRange(h1, last) + "][" + rxRange(0xdc00, 0xdfff) + "]"
			}
			if last == h2 {
				continue
			}
		}
		low := rxRange(l1, l2)
		if l1 < l2 {
			low = "[" + low + "]"
		}
		pairs += "|" + rxUnit(h2) + low
	}
	switch {
	case pairs == "":
		return "[" + bmp + "]"
	case bmp == "":
		return "(?:" + pairs[1:] + ")"
	}
	return "(?:[" + bmp + "]" + pairs + ")"
}

// rxRange returns the code units from lo to hi, if any, in a class.
func rxRange(lo, hi rune) string {
	switch {
	case lo > hi:
		return ""
	case lo == hi:
		return rxUnit(lo)
	}
	return rxUnit(lo) + "-" + rxUnit(hi)
}

// rxUnit spells the UTF-16 code unit c in a RegExp, in a class or outside:
// letters, digits and the ASCII characters without a meaning in either as
// they are, everything else escaped, so that the source is ASCII.
func rxUnit(c rune) string {
	switch {
	case 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c < 0x80 && strings.IndexByte(" !\"#%&',:;<=>@_`~", byte(c)) >= 0:
		return string(c)
	case c < 0x100:
		return `\x` + rxHex(c>>4) + rxHex(c)
	}
	return `\u` + rxHex(c>>12) + rxHex(c>>8) + rxHex(c>>4) + rxHex(c)
}

func rxHex(c rune) string {
	return "0123456789abcdef"[c&15 : c&15+1]
}
