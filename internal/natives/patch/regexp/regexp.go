//go:build goesm

// Copyright 2009 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// goesm's patch of regexp's regexp.go: a pattern known at compile time and
// translated there matches with the engine's RegExp
// (internal/lower/regexpjs.go). compile finds the pattern's translation
// with jsPattern, whose body the lowering writes, and find runs the RegExp
// (exec.go). translate does the same with a pattern made at run time, with
// the translation itself in the place of onepass.go. The methods that find
// all matches in a string, or replace them, are one call of the runtime
// each. The other patterns, a RuneReader and leftmost-longest matching use
// Go's engine, which a program whose every match runs a RegExp leaves out.
// The methods that read a RuneReader call findReader (exec.go). replaceAll
// and matches convert a []byte to a string once for all the searches they
// make.
package regexp

import (
	"io"
	"iter"
	"regexp/syntax"
	"strings"
	"unicode/utf8"
)

// Regexp is the representation of a compiled regular expression.
// A Regexp is safe for concurrent use by multiple goroutines,
// except for configuration methods, such as [Regexp.Longest].
type Regexp struct {
	expr           string       // as passed to Compile
	prog           *syntax.Prog // compiled program
	onepass        *onePassProg // onepass program or nil
	numSubexp      int
	maxBitStateLen int
	subexpNames    []string
	prefix         string         // required prefix in unanchored matches
	prefixBytes    []byte         // prefix, as a []byte
	prefixRune     rune           // first rune in prefix
	prefixEnd      uint32         // pc for last rune in prefix
	mpool          int            // pool for machines
	matchcap       int            // size of recorded match lengths
	prefixComplete bool           // prefix is the entire regexp
	cond           syntax.EmptyOp // empty-width conditions required at start of match
	minInputLen    int            // minimum length of the input in bytes

	// This field can be modified by the Longest method,
	// but it is otherwise read-only.
	longest bool // whether regexp prefers leftmost-longest match

	js     *jsRegexp // the RegExp it matches with, or nil
	jsMax  int       // the longest string it matches with js, 0 for any
	late   bool      // whether it was translated at run time, without prefix
	goRe   *Regexp   // expr compiled for Go's engine, once goEngine needs it
	goLong *Regexp   // the same, leftmost-longest
}

// jsRegexp is a RegExp and what the runtime keeps with it (Rx in
// runtime/src/natives.ts).
type jsRegexp struct{}

// compile uses the RegExp translated from expr if there is one, at compile
// time or, for a pattern not known then, now.
func compile(expr string, mode syntax.Flags, longest bool) (*Regexp, error) {
	if mode == syntax.Perl && !longest {
		if e := jsPattern(expr); e != "" {
			return compileJS(expr, e), nil
		}
		if latePatterns() {
			if re, err := translate(expr); re != nil || err != nil {
				return re, err
			}
		}
	}
	return compileGo(expr, mode, longest)
}

// latePatterns reports whether the program may compile a pattern not known
// at compile time. The lowering writes its body.
func latePatterns() bool { return true }

// maxQuadratic is the length in bytes of the longest string that a pattern
// made at run time matches with a RegExp if that can take quadratic time.
// Such a pattern may come from a user, whom a program relies on Go's linear
// time for. \d+x takes a RegExp about 10 ms on that many digits.
const maxQuadratic = 4 << 10

// translate returns the Regexp of expr matched with a RegExp, nil if Go's
// engine must match it, or the error of expr. A program whose patterns are
// all known at compile time leaves it out.
func translate(expr string) (*Regexp, error) {
	tree, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return nil, err
	}
	src, kind, linear, ok := rxTranslate(tree, 1000, 1<<15)
	if !ok {
		return nil, nil
	}
	names := tree.CapNames()
	re := newRegexpJS(expr, newJS(src, kind, len(names)-1, strings.Join(names[1:], ",")), names)
	re.late = true
	if !linear {
		re.jsMax = maxQuadratic
	}
	return re, nil
}

// LiteralPrefix returns a literal string that must begin any match
// of the regular expression re. It returns the boolean true if the
// literal string comprises the entire regular expression.
func (re *Regexp) LiteralPrefix() (prefix string, complete bool) {
	if re.js != nil && !re.late {
		return re.prefix, re.prefixComplete
	}
	if re.late {
		re = re.goEngine()
	}
	// Go takes the prefix of a pattern with the onepass engine from that.
	if compileOnePass(re.prog) != nil {
		prefix, complete, _ = onePassPrefix(re.prog)
		return prefix, complete
	}
	return re.prog.Prefix()
}

// jsPattern returns the translation of the pattern expr (regexpEntry in
// internal/lower/regexpjs.go), or "" if it has none. The lowering writes its
// body for the patterns of the program.
func jsPattern(expr string) string {
	return ""
}

// compileGo compiles expr for Go's engines, as Go's compile does but without
// the onepass engine. That one matches anchored patterns where the next
// character always decides what to do. Nearly all of those match with a
// RegExp, and the other engines match the rest, so it is not worth its size,
// about that of the translation of patterns.
func compileGo(expr string, mode syntax.Flags, longest bool) (*Regexp, error) {
	tree, err := syntax.Parse(expr, mode)
	if err != nil {
		return nil, err
	}
	numSubexp, subexpNames := tree.MaxCap(), tree.CapNames()
	tree = tree.Simplify()
	prog, err := syntax.Compile(tree)
	if err != nil {
		return nil, err
	}
	re := &Regexp{
		expr:           expr,
		prog:           prog,
		numSubexp:      numSubexp,
		subexpNames:    subexpNames,
		cond:           prog.StartCond(),
		longest:        longest,
		matchcap:       max(prog.NumCap, 2),
		minInputLen:    minInputLen(tree),
		maxBitStateLen: maxBitStateLen(prog),
	}
	re.prefix, re.prefixComplete = prog.Prefix()
	if re.prefix != "" {
		re.prefixBytes = []byte(re.prefix)
		re.prefixRune, _ = utf8.DecodeRuneInString(re.prefix)
	}
	for matchSize[re.mpool] != 0 && matchSize[re.mpool] < len(prog.Inst) {
		re.mpool++
	}
	return re, nil
}

// goEngine returns re compiled for Go's engine, for what a RegExp cannot
// do: read a RuneReader only as far as the match needs, match
// leftmost-longest, and search a long string in linear time (jsMax). The
// engines it returns are never changed afterwards, so copies of re that
// share them, Longest or not, stay independent, also while a search on one
// of them is waiting for its RuneReader.
func (re *Regexp) goEngine() *Regexp {
	p := &re.goRe
	if re.longest {
		p = &re.goLong
	}
	if *p == nil {
		g, err := compileGo(re.expr, syntax.Perl, re.longest)
		if err != nil {
			// The pattern was translated, so it parses.
			panic(compileError(re.expr, err))
		}
		*p = g
	}
	return *p
}

// compileJS returns the Regexp of expr matched with a RegExp, from the
// entry jsPattern returns for it.
func compileJS(expr, e string) *Regexp {
	src, e, _ := strings.Cut(e, "\x00")
	kind, e, _ := strings.Cut(e, "\x00")
	n, e, _ := strings.Cut(e, "\x00")
	complete, e, _ := strings.Cut(e, "\x00")
	names, prefix, _ := strings.Cut(e, "\x00")
	nsub := 0
	for i := 0; i < len(n); i++ {
		nsub = nsub*10 + int(n[i]-'0')
	}
	js := newJS(src, int(kind[0]-'0'), nsub, names)
	subexpNames := make([]string, nsub+1)
	for i := 1; i <= nsub; i++ {
		subexpNames[i], names, _ = strings.Cut(names, ",")
	}
	re := newRegexpJS(expr, js, subexpNames)
	re.prefix, re.prefixComplete = prefix, complete == "1"
	return re
}

// newRegexpJS returns the Regexp of expr with the groups of the names, that
// matches with js.
func newRegexpJS(expr string, js *jsRegexp, names []string) *Regexp {
	return &Regexp{
		expr:        expr,
		prog:        &syntax.Prog{NumCap: 2 * len(names)},
		numSubexp:   len(names) - 1,
		subexpNames: names,
		matchcap:    2 * len(names),
		js:          js,
	}
}

func (re *Regexp) replaceAll(bsrc []byte, src string, nmatch int, repl func(dst []byte, m []int) []byte) []byte {
	lastMatchEnd := 0 // end position of the most recent match
	searchPos := 0    // position where we next look for a match
	var buf []byte
	var endPos int
	if bsrc != nil {
		endPos = len(bsrc)
	} else {
		endPos = len(src)
	}
	if nmatch > re.prog.NumCap {
		nmatch = re.prog.NumCap
	}

	// The RegExp matches a string, converted once.
	fb, fs := bsrc, src
	if bsrc != nil && re.usesJS(endPos) {
		fb, fs = nil, string(bsrc)
	}

	var dstCap [2]int
	for searchPos <= endPos {
		a := re.find(nil, fb, fs, searchPos, nmatch, dstCap[:0])
		if len(a) == 0 {
			break // no more matches
		}

		// Copy the unmatched characters before this match.
		if bsrc != nil {
			buf = append(buf, bsrc[lastMatchEnd:a[0]]...)
		} else {
			buf = append(buf, src[lastMatchEnd:a[0]]...)
		}

		// Now insert a copy of the replacement string, but not for a
		// match of the empty string immediately after another match.
		// (Otherwise, we get double replacement for patterns that
		// match both empty and nonempty strings.)
		if a[1] > lastMatchEnd || a[0] == 0 {
			buf = repl(buf, a)
		}
		lastMatchEnd = a[1]

		// Advance past this match; always advance at least one character.
		var width int
		if bsrc != nil {
			_, width = utf8.DecodeRune(bsrc[searchPos:])
		} else {
			_, width = utf8.DecodeRuneInString(src[searchPos:])
		}
		if searchPos+width > a[1] {
			searchPos += width
		} else if searchPos+1 > a[1] {
			// This clause is only needed at the end of the input
			// string. In that case, DecodeRuneInString returns width=0.
			searchPos++
		} else {
			searchPos = a[1]
		}
	}

	// Copy the unmatched characters after the last match.
	if bsrc != nil {
		buf = append(buf, bsrc[lastMatchEnd:]...)
	} else {
		buf = append(buf, src[lastMatchEnd:]...)
	}

	return buf
}

// matches yields the location of successive matches in the input text.
// The input text is b if non-nil, otherwise s.
func (re *Regexp) matches(s string, b []byte, max, ncap int) iter.Seq[[]int] {
	return func(yield func([]int) bool) {
		if max == 0 {
			return
		}
		var end int
		if b == nil {
			end = len(s)
		} else {
			end = len(b)
		}
		// The RegExp matches a string, converted once.
		fb, fs := b, s
		if b != nil && re.usesJS(end) {
			fb, fs = nil, string(b)
		}
		var matches []int
		for pos, prevMatchEnd := 0, -1; pos <= end; {
			matches = re.find(nil, fb, fs, pos, ncap, matches[:0])
			if len(matches) == 0 {
				break
			}

			accept := true
			if matches[1] == pos {
				// We've found an empty match.
				if matches[0] == prevMatchEnd {
					// We don't allow an empty match right
					// after a previous match, so ignore it.
					accept = false
				}
				var width int
				if b == nil {
					is := inputString{str: s}
					_, width = is.step(pos)
				} else {
					ib := inputBytes{str: b}
					_, width = ib.step(pos)
				}
				if width > 0 {
					pos += width
				} else {
					pos = end + 1
				}
			} else {
				pos = matches[1]
			}
			prevMatchEnd = matches[1]

			if accept {
				if !yield(re.pad(matches)) {
					return
				}
				if max > 0 {
					if max--; max == 0 {
						return
					}
				}
			}
		}
	}
}

// usesJS reports whether re matches a string of n bytes with its RegExp.
func (re *Regexp) usesJS(n int) bool {
	return re.js != nil && !re.longest && (re.jsMax == 0 || n <= re.jsMax)
}

// MatchString reports whether the string s
// contains any match of the regular expression re.
func (re *Regexp) MatchString(s string) bool {
	if re.usesJS(len(s)) {
		return matchJS(re.js, s)
	}
	return re.doMatch(nil, nil, s)
}

// Match reports whether the byte slice b
// contains any match of the regular expression re.
func (re *Regexp) Match(b []byte) bool {
	if re.usesJS(len(b)) {
		return matchJS(re.js, string(b))
	}
	return re.doMatch(nil, b, "")
}

// FindStringSubmatch returns a slice of strings holding the text of the
// leftmost match of the regular expression in s and the matches, if any, of
// its subexpressions, as defined by the 'Submatch' description in the
// package comment.
// A return value of nil indicates no match.
//
//goesm:original findStringSubmatchGo
func (re *Regexp) FindStringSubmatch(s string) []string {
	if re.usesJS(len(s)) {
		return findJS(re.js, s)
	}
	return re.findStringSubmatchGo(s)
}

// FindAllString returns the text of all matches for re in s.
// If n >= 0, FindAllString returns no more than n matches.
// See [Regexp.AllString] for the equivalent iterator form.
//
//goesm:original findAllStringGo
func (re *Regexp) FindAllString(s string, n int) []string {
	if re.usesJS(len(s)) {
		return findAllJS(re.js, s, n)
	}
	return re.findAllStringGo(s, n)
}

// FindAllStringIndex returns the locations of all matches for re in s.
// If n >= 0, FindAllStringIndex returns no more than n matches.
// See [Regexp.AllStringIndex] for the equivalent iterator form.
//
//goesm:original findAllStringIndexGo
func (re *Regexp) FindAllStringIndex(s string, n int) [][]int {
	if re.usesJS(len(s)) {
		return findAllIndexJS(re.js, s, n, 2)
	}
	return re.findAllStringIndexGo(s, n)
}

// FindAllStringSubmatch returns the locations of all matches for re in s,
// including submatch locations.
// In each returned match m, m[0] is the overall match,
// m[1] is the first submatch, and so on.
// If n >= 0, FindAllStringSubmatch returns no more than n matches.
// See [Regexp.AllStringSubmatch] for the equivalent iterator form.
//
//goesm:original findAllStringSubmatchGo
func (re *Regexp) FindAllStringSubmatch(s string, n int) [][]string {
	if re.usesJS(len(s)) {
		return findAllSubJS(re.js, s, n)
	}
	return re.findAllStringSubmatchGo(s, n)
}

// FindAllStringSubmatchIndex returns the locations of all matches for re in s,
// including submatch locations.
// In each returned match m, the overall match is s[m[0]:m[1]],
// the first submatch is s[m[2]:m[3]], and so on.
// If n >= 0, FindAllStringSubmatchIndex returns no more than n matches.
// See [Regexp.AllStringSubmatchIndex] for the equivalent iterator form.
//
//goesm:original findAllStringSubmatchIndexGo
func (re *Regexp) FindAllStringSubmatchIndex(s string, n int) [][]int {
	if re.usesJS(len(s)) {
		return findAllIndexJS(re.js, s, n, re.prog.NumCap)
	}
	return re.findAllStringSubmatchIndexGo(s, n)
}

// Split slices s into substrings separated by the expression and returns a
// slice of the substrings between those expression matches.
//
//goesm:original splitGo
func (re *Regexp) Split(s string, n int) []string {
	if n < 0 && s != "" && re.usesJS(len(s)) {
		if r := splitJS(re.js, s); r != nil {
			return r
		}
	}
	return re.splitGo(s, n)
}

// ReplaceAllString returns a copy of src, replacing matches of the [Regexp]
// with the replacement string repl.
// Inside repl, $ signs are interpreted as in [Regexp.Expand].
//
//goesm:original replaceAllStringGo
func (re *Regexp) ReplaceAllString(src, repl string) string {
	if re.usesJS(len(src)) {
		return replaceJS(re.js, src, repl, false)
	}
	return re.replaceAllStringGo(src, repl)
}

// ReplaceAllLiteralString returns a copy of src, replacing matches of the [Regexp]
// with the replacement string repl. The replacement repl is substituted directly,
// without using [Regexp.Expand].
//
//goesm:original replaceAllLiteralStringGo
func (re *Regexp) ReplaceAllLiteralString(src, repl string) string {
	if re.usesJS(len(src)) {
		return replaceJS(re.js, src, repl, true)
	}
	return re.replaceAllLiteralStringGo(src, repl)
}

// ReplaceAllStringFunc returns a copy of src in which all matches of the
// [Regexp] have been replaced by the return value of function repl applied
// to the matched substring. The replacement returned by repl is substituted
// directly, without using [Regexp.Expand].
//
//goesm:original replaceAllStringFuncGo
func (re *Regexp) ReplaceAllStringFunc(src string, repl func(string) string) string {
	if !re.usesJS(len(src)) {
		return re.replaceAllStringFuncGo(src, repl)
	}
	out, end := "", 0
	bounds := boundsJS(re.js, src)
	for i := 0; i < len(bounds); i += 2 {
		m := src[bounds[i]:bounds[i+1]]
		out += src[end:bounds[i]] + repl(m)
		end = bounds[i+1]
	}
	return out + src[end:]
}

// ReplaceAll returns a copy of src, replacing matches of the [Regexp]
// with the replacement text repl.
// Inside repl, $ signs are interpreted as in [Regexp.Expand].
//
//goesm:original replaceAllGo
func (re *Regexp) ReplaceAll(src, repl []byte) []byte {
	if re.usesJS(len(src)) {
		return bytesOf(replaceJS(re.js, string(src), string(repl), false))
	}
	return re.replaceAllGo(src, repl)
}

// ReplaceAllLiteral returns a copy of src, replacing matches of the [Regexp]
// with the replacement bytes repl. The replacement repl is substituted directly,
// without using [Regexp.Expand].
//
//goesm:original replaceAllLiteralGo
func (re *Regexp) ReplaceAllLiteral(src, repl []byte) []byte {
	if re.usesJS(len(src)) {
		return bytesOf(replaceJS(re.js, string(src), string(repl), true))
	}
	return re.replaceAllLiteralGo(src, repl)
}

// bytesOf returns the bytes of s, nil if there are none, as what replaceAll
// appended to a nil slice.
func bytesOf(s string) []byte {
	if s == "" {
		return nil
	}
	return []byte(s)
}

// MustCompile is like [Compile] but panics if the expression cannot be parsed.
// It simplifies safe initialization of global variables holding compiled regular
// expressions.
func MustCompile(str string) *Regexp {
	regexp, err := Compile(str)
	if err != nil {
		panic(compileError(str, err))
	}
	return regexp
}

// compileError is MustCompile's panic, apart, so that a program matching
// with RegExps, whose patterns all compile, leaves it out with the call of
// err's Error method.
func compileError(str string, err error) string {
	return `regexp: Compile(` + quote(str) + `): ` + err.Error()
}

// MatchReader reports whether the text returned by the [io.RuneReader]
// contains any match of the regular expression re.
func (re *Regexp) MatchReader(r io.RuneReader) bool {
	return re.findReader(r, 0, 0, nil) != nil
}

// FindReaderIndex returns the location of the leftmost match for re in r.
// The match starts at byte index m[0] and ends just before byte index m[1].
// The return value is nil for no match.
//
// FindReaderIndex may read arbitrarily far from r,
// including reading beyond the returned match.
func (re *Regexp) FindReaderIndex(r io.RuneReader) (m []int) {
	m = re.findReader(r, 0, 2, nil)
	if m == nil {
		return nil
	}
	return m[0:2]
}

// FindReaderSubmatchIndex returns the first match for re in r, including submatches.
// The overall match is at byte index m[0] up to m[1],
// the first submatch is at byte index m[2] up to m[3], and so on.
// The return value is nil for no match.
//
// FindReaderSubmatchIndex may read arbitrarily far from r,
// including reading beyond the returned match.
func (re *Regexp) FindReaderSubmatchIndex(r io.RuneReader) []int {
	return re.pad(re.findReader(r, 0, re.prog.NumCap, nil))
}
