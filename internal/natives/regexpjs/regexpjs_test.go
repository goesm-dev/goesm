package regexpjs

import (
	"regexp/syntax"
	"testing"
)

// TestLate checks the length of the strings that a program matches a pattern
// made at run time with its RegExp in. internal/lower tests the
// translations.
func TestLate(t *testing.T) {
	const (
		quadratic = -1
		deep      = -2
		none      = -3 // not translated
	)
	for expr, want := range map[string]int{
		`foo|\bbar\b`:          0,
		`[a-z]\w*`:             0,
		`-?\d+\.?\d*`:          0,
		`\d{1,3}x`:             0,
		`^\d+x`:                0, // one start
		`\A(\w+)@(\w+)\z`:      0,
		`[^a]+`:                rxMaxPairs,
		`(?:ab?)+`:             deep,
		`^(a)+$`:               deep,
		`^(\w+,)+$`:            deep,
		`^(\w+,)*(\w+)$`:       quadratic, // two ways to read a word
		`^(?:(?:(a)b)+c)+`:     deep,
		`\d+x`:                 quadratic, // reads a run of digits from each of its starts
		`(\w+)@(\w+)`:          quadratic,
		`\d+\b`:                quadratic, // the assertion can fail
		`\s+$`:                 quadratic,
		`\d(?:\d*x)?`:          quadratic, // gives the run back
		`(?s)<b>.*?</b>`:       quadratic,
		`(?m)^\s*x`:            quadratic, // starts at each of a run of newlines
		`^(\S+)\s+(.*)$`:       quadratic, // tries each split of a run of spaces
		`a*(?:b|c{2}d)*(?:x+)`: quadratic,
		`(?:(a)|b)+`:           none, // an iteration may leave the capture alone
		`(?:(a)?b)+`:           none,
		`(a+)+b`:               none,
	} {
		re, err := syntax.Parse(expr, syntax.Perl)
		if err != nil {
			t.Fatal(err)
		}
		src, _, max, ok := rxTranslate(re, true)
		switch want {
		case quadratic:
			want = rxMaxQuadratic
		case deep:
			want = rxMaxDeep / len(src)
		}
		if ok != (want != none) || ok && max != want {
			t.Errorf("%s: got %d (%v), want %d", expr, max, ok, want)
		}
	}
}
