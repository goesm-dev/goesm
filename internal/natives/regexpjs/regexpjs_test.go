package regexpjs

import (
	"regexp/syntax"
	"testing"
)

// TestLinear checks which patterns take a RegExp linear time, which package
// regexp searches strings of any length with when they are made at run
// time. internal/lower tests the translations.
func TestLinear(t *testing.T) {
	for expr, want := range map[string]bool{
		`foo|\bbar\b`:          true,
		`[a-z]\w*`:             true,
		`-?\d+\.?\d*`:          true,
		`\d{1,3}x`:             true,
		`(?:ab?)+`:             true,
		`^\d+x`:                true, // one start
		`\A(\w+)@(\w+)\z`:      true,
		`\d+x`:                 false, // reads a run of digits from each of its starts
		`(\w+)@(\w+)`:          false,
		`\d+\b`:                false, // the assertion can fail
		`\s+$`:                 false,
		`\d(?:\d*x)?`:          false, // gives the run back
		`(?s)<b>.*?</b>`:       false,
		`(?m)^\s*x`:            false, // starts at each of a run of newlines
		`^(\S+)\s+(.*)$`:       false, // tries each split of a run of spaces
		`(?:ab)+`:              false, // gives the last a back, at most
		`a*(?:b|c{2}d)*(?:x+)`: false,
	} {
		re, err := syntax.Parse(expr, syntax.Perl)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, linear, ok := rxTranslate(re, 1000, 1<<15); !ok || linear != want {
			t.Errorf("%s: linear %v, translated %v, want linear %v", expr, linear, ok, want)
		}
	}
}
