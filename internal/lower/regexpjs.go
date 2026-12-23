package lower

import (
	"fmt"
	"regexp"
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
// the same as a RegExp's (translateRegexp), goesm parses it here, at
// compile time, with Go's own regexp/syntax, and the program matches with a
// RegExp translated from it: the patched regexp.compile looks the pattern
// up (jsPattern, which the lowering writes) and its methods run the RegExp
// (Rx in runtime/src/natives.ts). When every pattern is, Go's parser
// and engines are left out (regexpLeftOut). A program that compiles any
// other pattern, or matches from a RuneReader or leftmost-longest, keeps
// them for those, and matches the translated patterns with their RegExps.
//
// A RegExp matches what Go's regexp matches, with the same submatches,
// when the translation spells out every character class as code point
// ranges (Go's \s, \w and case folding are not JavaScript's), and the
// pattern stays within the part of the syntax where JavaScript's
// backtracking and Go's leftmost-first semantics agree: no capture group
// and no subexpression that can match the empty string under a repetition,
// where JavaScript resets captures in each iteration and stops an
// iteration that matches nothing. A Go string holds bytes, so the RegExp
// matches an ASCII string directly and otherwise the string decoded as Go
// decodes it (an invalid byte is U+FFFD, which is what a Go pattern sees
// too), and positions are mapped back to bytes.
//
// Go also guarantees that matching takes time linear in the input, which
// a backtracking engine does not: (a+)+b on a long run of a's backtracks
// exponentially. So only patterns whose backtracking takes at most time
// quadratic in the input are translated (safe), as that bounded cost is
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

// regexpEntry is the compile-time translation of a pattern, as jsPattern
// returns it to the regexp patch: the RegExp source, its kind, the number of
// capture groups, whether the literal prefix is the whole pattern, the
// groups' names separated by commas, and the literal prefix, separated by
// NUL characters (the prefix last, since it can hold any byte).
func regexpEntry(src string, kind, nsub int, complete bool, names []string, prefix string) string {
	c := "0"
	if complete {
		c = "1"
	}
	return src + "\x00" + strconv.Itoa(kind) + "\x00" + strconv.Itoa(nsub) + "\x00" + c + "\x00" + strings.Join(names[1:], ",") + "\x00" + prefix
}

// The kinds of a translated pattern (rxEmpty and rxBytes in
// runtime/src/natives.ts), 0 for the others.
const (
	// It can match the empty string, right after another match too with a
	// RegExp, but not with Go's regexp.
	rxEmpty = 1
	// It matches ASCII characters only, and not the empty string, so it
	// matches the same bytes in a Go string as it is.
	rxBytes = 2
)

// maxRegexpGroups is the number of the last group that a replacement
// template of String.replace can refer to.
const maxRegexpGroups = 99

// maxRegexpPositions bounds the characters of a translated pattern, its
// counted repetitions expanded.
const maxRegexpPositions = 2000

// translateRegexp returns the jsPattern entry of the pattern expr as
// regexp.Compile parses it, or ok == false if the program must keep Go's
// engine for it.
func translateRegexp(expr string) (entry string, ok bool) {
	re, err := regexp.Compile(expr)
	if err != nil {
		return "", false // the error is Go's to report
	}
	if re.NumSubexp() > maxRegexpGroups {
		return "", false
	}
	tree, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return "", false
	}
	tree = denest(denull(tree))
	if !check(tree, false) {
		return "", false
	}
	var a rxAnalysis
	if !a.safe(tree) {
		return "", false
	}
	kind := rxBytes
	if nullable(tree, true) {
		kind = rxEmpty
	} else {
		for _, set := range a.sets {
			if len(set) > 0 && slices.Max(set) > unicode.MaxASCII {
				kind = 0
			}
		}
	}
	var b strings.Builder
	jsRegexp(&b, tree)
	prefix, complete := re.LiteralPrefix()
	return regexpEntry(b.String(), kind, re.NumSubexp(), complete, re.SubexpNames(), prefix), true
}

// denull rewrites each greedy x* and x+ whose x matches the empty string
// only as its last choice, and has no capture group or empty-width
// assertion, as y*, y being x without the empty string (nonEmpty). Go
// compiles x* of such an x as (x+)? (golang.org/issue/46123), and an
// iteration that matches nothing returns to the start of the loop at the
// position it was entered, a thread that both engines drop: what is left
// is to leave the loop, which the iteration only reaches once x's other
// choices failed, as in y*. The rewritten pattern has no repeated
// subexpression that matches the empty string, which JavaScript stops,
// and so passes check: goldmark's (?:[ \t]|(?:\r\n|\n){0,1})*, one
// space or one newline, any number of times, is (?:[ \t]|\r\n|\n)*.
func denull(re *syntax.Regexp) *syntax.Regexp {
	var subs []*syntax.Regexp
	for i, sub := range re.Sub {
		if d := denull(sub); d != sub {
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
	if (re.Op == syntax.OpStar || re.Op == syntax.OpPlus) && re.Flags&syntax.NonGreedy == 0 && nullable(re.Sub[0], true) && !hasCapture(re.Sub[0]) {
		if y, ok := nonEmpty(re.Sub[0]); ok && y != nil {
			c := *re
			c.Op = syntax.OpStar
			c.Sub = []*syntax.Regexp{y}
			return &c
		}
	}
	return re
}

// nonEmpty returns x without the empty string, nil if that leaves nothing,
// or ok == false unless x matches the empty string only as its last choice
// and only without empty-width assertions: x is the empty string, a greedy
// y?, y{0,n} or y* of a y that does not match the empty string, or an
// alternation whose last alternative is such an x and whose others do not
// match the empty string.
func nonEmpty(x *syntax.Regexp) (y *syntax.Regexp, ok bool) {
	greedy := x.Flags&syntax.NonGreedy == 0
	switch x.Op {
	case syntax.OpEmptyMatch:
		return nil, true
	case syntax.OpQuest:
		if greedy && !nullable(x.Sub[0], true) {
			return x.Sub[0], true
		}
	case syntax.OpStar:
		if greedy && !nullable(x.Sub[0], true) {
			c := *x
			c.Op = syntax.OpPlus
			return &c, true
		}
	case syntax.OpRepeat:
		if greedy && x.Min == 0 && x.Max != 0 && !nullable(x.Sub[0], true) {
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
			if nullable(sub, true) {
				return nil, false
			}
		}
		last, ok := nonEmpty(x.Sub[n-1])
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
// greedy y+, y having no capture group, to one with y in its place: after a
// y, both match another y, then the other alternatives, then what follows
// the repetition, but y+ in the repetition has two ways to match another y,
// which take a backtracking matcher exponential time. "(?:[^"\\]+|\\.)*" is
// "(?:[^"\\]|\\.)*".
func denest(re *syntax.Regexp) *syntax.Regexp {
	if len(re.Sub) == 0 {
		return re
	}
	c := *re
	c.Sub = make([]*syntax.Regexp, len(re.Sub))
	for i, sub := range re.Sub {
		c.Sub[i] = denest(sub)
	}
	greedy := func(re *syntax.Regexp, op syntax.Op) bool {
		return re.Op == op && re.Flags&syntax.NonGreedy == 0
	}
	if x := c.Sub[0]; (greedy(re, syntax.OpStar) || greedy(re, syntax.OpPlus)) && x.Op == syntax.OpAlternate {
		for i, alt := range x.Sub {
			if greedy(alt, syntax.OpPlus) && !nullable(alt.Sub[0], true) && !hasCapture(alt.Sub[0]) {
				x.Sub[i] = alt.Sub[0]
			}
		}
	}
	return &c
}

// hasCapture reports whether re has a capture group.
func hasCapture(re *syntax.Regexp) bool {
	if re.Op == syntax.OpCapture {
		return true
	}
	for _, sub := range re.Sub {
		if hasCapture(sub) {
			return true
		}
	}
	return false
}

// check reports whether re has no capture group under a repetition that
// can match more than once (inLoop), no repeated subexpression that can
// match the empty string, and no alternation with two alternatives that
// can (whose epsilon paths would multiply).
func check(re *syntax.Regexp, inLoop bool) bool {
	switch re.Op {
	case syntax.OpCapture:
		if inLoop {
			return false
		}
	case syntax.OpStar, syntax.OpPlus, syntax.OpQuest, syntax.OpRepeat:
		if re.Op == syntax.OpRepeat && re.Min == 1 && re.Max == 1 {
			break
		}
		if nullable(re.Sub[0], true) {
			return false
		}
		if re.Op != syntax.OpQuest && (re.Op != syntax.OpRepeat || re.Max != 1) {
			inLoop = true
		}
	case syntax.OpAlternate:
		n := 0
		for _, sub := range re.Sub {
			if nullable(sub, true) {
				n++
			}
		}
		if n > 1 {
			return false
		}
	}
	for _, sub := range re.Sub {
		if !check(sub, inLoop) {
			return false
		}
	}
	return true
}

// nullable reports whether re can match the empty string; with
// assertions, also through empty-width assertions.
func nullable(re *syntax.Regexp, assertions bool) bool {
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
		return re.Min == 0 || nullable(re.Sub[0], assertions)
	case syntax.OpCapture, syntax.OpPlus:
		return nullable(re.Sub[0], assertions)
	case syntax.OpConcat:
		for _, sub := range re.Sub {
			if !nullable(sub, assertions) {
				return false
			}
		}
		return true
	case syntax.OpAlternate:
		for _, sub := range re.Sub {
			if nullable(sub, assertions) {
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
	sets   [][]rune // position -> rune ranges (pairs, as syntax's classes)
	follow []map[int]bool
	tooBig bool
	twice  bool // a position can come right after another in two ways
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
	if len(a.sets) >= maxRegexpPositions {
		a.tooBig = true
	}
	p := len(a.sets)
	a.sets = append(a.sets, set)
	a.follow = append(a.follow, map[int]bool{})
	return rxInfo{first: []int{p}, last: []int{p}, ends: []int{p}}
}

// link makes the positions to ones that can come right after those of from.
func (a *rxAnalysis) link(from, to []int) {
	for _, p := range from {
		for _, q := range to {
			if a.follow[p][q] {
				a.twice = true
			}
			a.follow[p][q] = true
		}
	}
}

func (a *rxAnalysis) concat(x, y rxInfo) rxInfo {
	a.link(x.last, y.first)
	r := rxInfo{nullable: x.nullable && y.nullable, free: x.free && y.free}
	r.first = x.first
	if x.nullable {
		r.first = union(x.first, y.first)
	}
	r.last = y.last
	if y.nullable {
		r.last = union(y.last, x.last)
	}
	r.ends = y.ends
	if y.free {
		r.ends = union(y.ends, x.ends)
	}
	return r
}

func (a *rxAnalysis) alt(x, y rxInfo) rxInfo {
	return rxInfo{
		nullable: x.nullable || y.nullable,
		free:     x.free || y.free,
		first:    union(x.first, y.first),
		last:     union(x.last, y.last),
		ends:     union(x.ends, y.ends),
	}
}

func union(x, y []int) []int {
	r := append([]int(nil), x...)
	for _, q := range y {
		found := false
		for _, p := range x {
			found = found || p == q
		}
		if !found {
			r = append(r, q)
		}
	}
	return r
}

var empty = rxInfo{nullable: true, free: true}

// build adds the positions of re, with each counted repetition expanded,
// and returns its rxInfo.
func (a *rxAnalysis) build(re *syntax.Regexp) rxInfo {
	if a.tooBig {
		return empty
	}
	switch re.Op {
	case syntax.OpNoMatch:
		return rxInfo{}
	case syntax.OpEmptyMatch:
		return empty
	case syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText, syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return rxInfo{nullable: true}
	case syntax.OpLiteral:
		r := empty
		for _, c := range re.Rune {
			r = a.concat(r, a.pos(literalSet(c, re.Flags&syntax.FoldCase != 0)))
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
		r := empty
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
		return a.alt(empty, a.build(re.Sub[0]))
	case syntax.OpStar, syntax.OpPlus:
		x := a.build(re.Sub[0])
		a.link(x.last, x.first)
		if re.Op == syntax.OpStar {
			return a.alt(empty, x)
		}
		return x
	case syntax.OpRepeat:
		// x{n,m} is n copies of x followed by m-n nested optional ones,
		// x{n,} n-1 copies followed by x+ (x* for n = 0).
		r := empty
		n := re.Min
		if re.Max == -1 && n > 0 {
			n--
		}
		for i := 0; i < n && !a.tooBig; i++ {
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
			if k == 0 || a.tooBig {
				return empty
			}
			x := a.build(re.Sub[0])
			return a.alt(empty, a.concat(x, opt(k-1)))
		}
		return a.concat(r, opt(re.Max-re.Min))
	}
	a.tooBig = true
	return empty
}

// safe reports whether searching for re by backtracking takes at most
// quadratic time (see the comment at the top of the file).
func (a *rxAnalysis) safe(re *syntax.Regexp) bool {
	root := a.build(re)
	if a.tooBig || a.twice {
		// Two ways to go from a position to another are the end of an
		// iteration of a repetition and of one it is in, as from a to a
		// in (?:a+b?)*, which matches a run of a's in exponentially many
		// ways.
		return false
	}
	// The automaton's states: 0 the start, p+1 position p.
	n := len(a.sets) + 1
	succ := make([][]int, n)
	succ[0] = plus1(root.first)
	deterministic := a.disjoint(root.first)
	for p := range a.sets {
		var f []int
		for q := range a.follow[p] {
			f = append(f, q)
		}
		deterministic = deterministic && a.disjoint(f)
		succ[p+1] = plus1(f)
	}
	if deterministic {
		return true
	}
	if n > maxAmbiguityStates {
		return false
	}
	var starts []rune // the runes a match can start with, if it can start anywhere
	if !anchored(re) {
		for _, p := range root.first {
			starts = append(starts, a.sets[p]...)
		}
	}
	ends := make([]bool, n)
	for _, p := range root.ends {
		ends[p+1] = true
	}
	return a.ambiguity(succ, starts, ends) < 2
}

func plus1(ps []int) []int {
	r := make([]int, len(ps))
	for i, p := range ps {
		r[i] = p + 1
	}
	return r
}

// maxAmbiguityStates bounds the automata whose ambiguity is computed.
const maxAmbiguityStates = 100

// ambiguity reports how much time a backtracking matcher can take on the
// automaton (succ, with the runes of state q in a.sets[q-1]) from one
// start: 0 for linear time, 1 for quadratic and 2 for more. It is 2 if the
// automaton is exponentially ambiguous, a state p having two different
// cycles on the same string. A pair of different states p and q on cycles
// with a string leading from p both back to p and to q makes it
// (approximately) infinitely ambiguous, of degree 1 if no such pair starts
// at q, and 2 if one does. With starts, the runes a match of a pattern that
// can start anywhere starts with, degree 1 is 2 if a state on a cycle
// through p accepts one of them: the runs where the matches from two starts
// try every split could then overlap. A state p from which every state
// reachable, p too, is in ends, which a match can end at without an
// empty-width assertion, adds nothing: the first way a backtracking
// matcher tries from p succeeds, as each state it reaches either reads the
// next rune or ends the match. -?\d+\.?\d* can split a run of digits
// between \d+ and \d*, and starts with a digit, but the matcher reads the
// run with \d+ and ends the match. Neither is the case for
// ^(?:(\d+)h)?(?:(\d+)m)?$, which is not deterministic (both groups start
// with a digit) but whose wrong guess fails at the h. Weideman et al.,
// "Analyzing Matching Time Behavior of Backtracking Regular Expression
// Matchers by Using Ambiguity of NFA" (2016).
func (a *rxAnalysis) ambiguity(succ [][]int, starts []rune, ends []bool) int {
	n := len(succ)
	same := func(x, y int) bool { return overlaps(a.sets[x-1], a.sets[y-1]) }
	// The pair automaton: (x, y) -> (x', y') where both runs read a rune
	// both x' and y' accept.
	pairSucc := func(v int) []int {
		x, y := v/n, v%n
		var r []int
		for _, x2 := range succ[x] {
			for _, y2 := range succ[y] {
				if same(x2, y2) {
					r = append(r, x2*n+y2)
				}
			}
		}
		return r
	}
	reach := func(from int, edges func(int) []int, size int) []bool {
		seen := make([]bool, size)
		stack := append([]int(nil), edges(from)...)
		for len(stack) > 0 {
			v := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if !seen[v] {
				seen[v] = true
				stack = append(stack, edges(v)...)
			}
		}
		return seen
	}
	onCycle := make([]bool, n)
	for p := 1; p < n; p++ {
		onCycle[p] = reach(p, func(v int) []int { return succ[v] }, n)[p]
	}
	// overlapsCycle reports whether a state on a cycle through p accepts a
	// rune of starts.
	overlapsCycle := func(p int) bool {
		if starts == nil {
			return false
		}
		from := reach(p, func(v int) []int { return succ[v] }, n)
		for q := 1; q < n; q++ {
			if from[q] && reach(q, func(v int) []int { return succ[v] }, n)[p] && overlaps(a.sets[q-1], starts) {
				return true
			}
		}
		return false
	}
	// ending reports whether p and every state reachable from it are in
	// ends.
	ending := func(p int) bool {
		if !ends[p] {
			return false
		}
		for q, ok := range reach(p, func(v int) []int { return succ[v] }, n) {
			if ok && !ends[q] {
				return false
			}
		}
		return true
	}
	ida := make([][]int, n) // p -> the states q of such pairs
	for p := 1; p < n; p++ {
		if !onCycle[p] || ending(p) {
			continue
		}
		from := reach(p*n+p, pairSucc, n*n)
		for v, ok := range from {
			x, y := v/n, v%n
			if !ok || x == y {
				continue
			}
			// Two runs from p part on the same string.
			if reach(v, pairSucc, n*n)[p*n+p] {
				return 2 // and meet again at p
			}
			if x == p && onCycle[y] {
				ida[p] = append(ida[p], y)
				if overlapsCycle(p) {
					return 2
				}
			}
		}
	}
	degree := 0
	for p := range ida {
		for _, q := range ida[p] {
			degree = 1
			if len(ida[q]) > 0 {
				return 2
			}
		}
	}
	return degree
}

func (a *rxAnalysis) disjoint(ps []int) bool {
	for i, p := range ps {
		for _, q := range ps[i+1:] {
			if overlaps(a.sets[p], a.sets[q]) {
				return false
			}
		}
	}
	return true
}

func overlaps(x, y []rune) bool {
	for i := 0; i+1 < len(x); i += 2 {
		for j := 0; j+1 < len(y); j += 2 {
			if x[i] <= y[j+1] && y[j] <= x[i+1] {
				return true
			}
		}
	}
	return false
}

// anchored reports whether every match of re starts at the beginning of
// the text.
func anchored(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpBeginText:
		return true
	case syntax.OpCapture:
		return anchored(re.Sub[0])
	case syntax.OpConcat:
		return len(re.Sub) > 0 && anchored(re.Sub[0])
	case syntax.OpAlternate:
		for _, sub := range re.Sub {
			if !anchored(sub) {
				return false
			}
		}
		return true
	}
	return false
}

// literalSet is the rune ranges a literal rune matches: the rune, or with
// case folding its orbit, as Go's compiler matches it.
func literalSet(r rune, fold bool) []rune {
	if !fold {
		return []rune{r, r}
	}
	var rs []rune
	for f := r; ; {
		rs = append(rs, f)
		if f = unicode.SimpleFold(f); f == r {
			break
		}
	}
	var set []rune
	for _, c := range rs {
		set = append(set, c, c)
	}
	return set
}

// jsRegexp writes re as the source of a JavaScript RegExp over UTF-16
// code units (see jsSet).
func jsRegexp(b *strings.Builder, re *syntax.Regexp) {
	switch re.Op {
	case syntax.OpNoMatch:
		b.WriteString("[]")
	case syntax.OpEmptyMatch:
		b.WriteString("(?:)")
	case syntax.OpLiteral:
		for _, c := range re.Rune {
			jsSet(b, literalSet(c, re.Flags&syntax.FoldCase != 0))
		}
	case syntax.OpCharClass:
		jsSet(b, re.Rune)
	case syntax.OpAnyCharNotNL:
		jsSet(b, []rune{0, '\n' - 1, '\n' + 1, unicode.MaxRune})
	case syntax.OpAnyChar:
		jsSet(b, []rune{0, unicode.MaxRune})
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
		b.WriteString("(")
		jsRegexp(b, re.Sub[0])
		b.WriteString(")")
	case syntax.OpStar, syntax.OpPlus, syntax.OpQuest, syntax.OpRepeat:
		jsAtom(b, re.Sub[0])
		switch re.Op {
		case syntax.OpStar:
			b.WriteString("*")
		case syntax.OpPlus:
			b.WriteString("+")
		case syntax.OpQuest:
			b.WriteString("?")
		default:
			switch {
			case re.Max == -1:
				fmt.Fprintf(b, "{%d,}", re.Min)
			case re.Max == re.Min:
				fmt.Fprintf(b, "{%d}", re.Min)
			default:
				fmt.Fprintf(b, "{%d,%d}", re.Min, re.Max)
			}
		}
		if re.Flags&syntax.NonGreedy != 0 {
			b.WriteString("?")
		}
	case syntax.OpConcat:
		for _, sub := range re.Sub {
			if sub.Op == syntax.OpAlternate {
				b.WriteString("(?:")
				jsRegexp(b, sub)
				b.WriteString(")")
			} else {
				jsRegexp(b, sub)
			}
		}
	case syntax.OpAlternate:
		for i, sub := range re.Sub {
			if i > 0 {
				b.WriteString("|")
			}
			jsRegexp(b, sub)
		}
	}
}

// jsAtom writes re so that a quantifier applies to all of it.
func jsAtom(b *strings.Builder, re *syntax.Regexp) {
	switch {
	case re.Op == syntax.OpCharClass, re.Op == syntax.OpAnyChar, re.Op == syntax.OpAnyCharNotNL, re.Op == syntax.OpCapture,
		re.Op == syntax.OpLiteral && len(re.Rune) == 1:
		jsRegexp(b, re) // jsSet writes an atom
	default:
		b.WriteString("(?:")
		jsRegexp(b, re)
		b.WriteString(")")
	}
}

// jsSet writes an atom that matches one rune of the set of rune ranges
// set, in a string of UTF-16 code units: the runes of the Basic
// Multilingual Plane as a class, the others as their surrogate pairs. The
// RegExp has no u flag, with which V8 misses matches such as that of
// [^\n]{2}$ in "ak\U0001F600" (it seems to measure the pattern in code units
// without counting pairs), so the pairs are spelled out. The surrogates
// themselves are left out: a decoded Go string has none alone.
func jsSet(b *strings.Builder, set []rune) {
	var bmp []string
	var pairs []string
	for i := 0; i+1 < len(set); i += 2 {
		lo, hi := set[i], set[i+1]
		for _, r := range [][2]rune{{lo, min(hi, 0xd7ff)}, {max(lo, 0xe000), min(hi, 0xffff)}} {
			if r[0] <= r[1] {
				s := jsUnit(r[0])
				if r[1] != r[0] {
					s += "-" + jsUnit(r[1])
				}
				bmp = append(bmp, s)
			}
		}
		if hi < 0x10000 {
			continue
		}
		lo = max(lo, 0x10000)
		hi1, lo1 := utf16Pair(lo)
		hi2, lo2 := utf16Pair(hi)
		if hi1 == hi2 {
			pairs = append(pairs, jsUnit(hi1)+jsUnitRange(lo1, lo2))
			continue
		}
		pairs = append(pairs, jsUnit(hi1)+jsUnitRange(lo1, 0xdfff))
		if hi1+1 <= hi2-1 {
			pairs = append(pairs, "["+jsUnit(hi1+1)+"-"+jsUnit(hi2-1)+"]"+jsUnitRange(0xdc00, 0xdfff))
		}
		pairs = append(pairs, jsUnit(hi2)+jsUnitRange(0xdc00, lo2))
	}
	class := "[" + strings.Join(bmp, "") + "]"
	if len(bmp) == 1 && !strings.Contains(bmp[0], "-") {
		class = bmp[0]
	}
	if len(pairs) == 0 {
		b.WriteString(class)
		return
	}
	if len(bmp) > 0 {
		pairs = append([]string{class}, pairs...)
	}
	b.WriteString("(?:" + strings.Join(pairs, "|") + ")")
}

// utf16Pair returns the surrogate pair of the rune r above U+FFFF.
func utf16Pair(r rune) (rune, rune) {
	r -= 0x10000
	return 0xd800 + r>>10, 0xdc00 + r&0x3ff
}

func jsUnitRange(lo, hi rune) string {
	if lo == hi {
		return jsUnit(lo)
	}
	return "[" + jsUnit(lo) + "-" + jsUnit(hi) + "]"
}

// jsUnit spells the UTF-16 code unit c in a RegExp: ASCII letters and
// digits as they are, everything else escaped, so that the source is
// ASCII.
func jsUnit(c rune) string {
	if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' {
		return string(c)
	}
	return fmt.Sprintf(`\u%04x`, c)
}
