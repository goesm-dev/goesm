package lower

import (
	"regexp"
	"strings"
	"testing"
)

// TestTranslateRegexp checks which patterns translateRegexp translates to a
// RegExp and what the RegExp is; testdata/programs/regexpjs compares the
// matches with native Go's.
func TestTranslateRegexp(t *testing.T) {
	for _, c := range []struct {
		expr, js string // js "" when the pattern keeps Go's engine
	}{
		{`^(\d{4})-(\d{1,2})-(\d{1,2})$`, `^([0-9]{4})\x2d([0-9]{1,2})\x2d([0-9]{1,2})$`},
		{`\d+`, `[0-9]+`},
		{`(?i)k`, `[Kk\u212a]`},
		{`\s`, `[\x09-\x0a\x0c-\x0d ]`}, // not JavaScript's \s
		{`.`, `(?:[\x00-\x09\x0b-\ud7ff\ue000-\uffff]|[\ud800-\udbff][\udc00-\udfff])`},
		{`\x{1F600}+`, `(?:\ud83d\ude00)+`},
		{`(?m)^a$`, `(?<![^\n])a(?![^\n])`},
		{`(a)?b`, `(a)?b`},
		{`a|ab`, `a(?:(?:)|b)`}, // as Go's parser factors it
		{`(?U)a+`, `a+?`},
		// Not deterministic, but a wrong guess fails at the h.
		{`^(?:(\d+)h)?(?:(\d+)m)?$`, `^(?:([0-9]+)h)?(?:([0-9]+)m)?$`},
		// Unanchored, but no start of a match is inside [a-z]+.
		{`\$\{([a-z]+)\}`, `\x24\x7b([a-z]+)\x7d`},

		{`(?:(a)|b)+`, ""}, // JavaScript resets the capture in each iteration
		{`(?:(a)?b)+`, ""}, // likewise
		{`(?:(?:(a)b)*c)+`, ""},
		{`^(\w+,)*(\w+)$`, `^([0-9A-Z_a-z]+,)*([0-9A-Z_a-z]+)$`}, // each iteration sets it
		{`(?:(?:(a)b)+c)+`, `(?:(?:(a)b)+c)+`},
		{`(?:|a)?`, ""},    // an iteration that matches nothing
		{`(a+)+b`, ""},     // exponential backtracking
		{`(?:a+b?)+c`, ""}, // likewise, in one repetition or the one around it
		{`(?:\w+\s?)*$`, ""},
		{`(?:x|a+b*)+c`, ""},
		// The inner repetition is not needed (denest).
		{`"(?:[a-z]+|\\.)*"`, `"(?:[a-z]|\x5c(?:[\x00-\x09\x0b-\ud7ff\ue000-\uffff]|[\ud800-\udbff][\udc00-\udfff]))*"`},
		{`(?:a+|b*)*c`, `(?:a|b)*c`},
		{`(?:a+?|b)+c`, ""},
		{`(?:a|[b-d]+)+`, `(?:a|[b-d])+`},
		// It is needed when an alternative before it can match in the
		// place of its next iteration.
		{`(?:ab?|[ac]+)+`, ""},
		{`(?:c|ab?|[ac]+)*d`, ""},
		// Quadratic: each split of a run of spaces, each start in a run.
		{`^(\S+)\s+(.*)$`, `^((?:[\x00-\x08\x0b\x0e-\x1f!-\ud7ff\ue000-\uffff]|[\ud800-\udbff][\udc00-\udfff])+)[\x09-\x0a\x0c-\x0d ]+((?:[\x00-\x09\x0b-\ud7ff\ue000-\uffff]|[\ud800-\udbff][\udc00-\udfff])*)$`},
		{`\d+x`, `[0-9]+x`},
		{`(\w+)@(\w+)`, `([0-9A-Z_a-z]+)@([0-9A-Z_a-z]+)`},
		// Quadratic too: no start is in the run of spaces.
		{`u:\s*([^;]+);`, `u:[\x09-\x0a\x0c-\x0d ]*((?:[\x00-:<-\ud7ff\ue000-\uffff]|[\ud800-\udbff][\udc00-\udfff])+);`},
		// Ambiguous, and starts in the run, but the first way tried
		// from the run always ends the match.
		{`-?\d+\.?\d*`, `\x2d?[0-9]+\x2e?[0-9]*`},
		{`\d+\d*(?:\bx)?`, `[0-9]+[0-9]*(?:\bx)?`},
		{`\d+\.?\d*\b`, ""}, // the assertion can fail after the split
		{`\d+\.?\d*x`, ""},
		{`\d+\d+$`, ""},     // quadratic from each start, and starts in the run
		{`^\d+\d+\d+$`, ""}, // cubic
		{`a\s*\s*\s*b`, ""}, // likewise
		{`a(`, ""},          // Go reports the error
		// A repeated subexpression that matches the empty string only as
		// its last choice loses it (denull).
		{`(?:[ \t]|(?:\r\n|\n){0,1})*>`, `(?:[\x09 ]|\x0d\x0a|\x0a)*>`},
		{`(?:a|b?)*c`, `(?:a|b)*c`},
		{`x(?:y|z*)+`, `x(?:y|z)*`},
		{`(?:|a)*b`, ""},     // the empty string first
		{`(?:a?|b)*c`, ""},   // likewise, before b
		{`(?:a|b??)*c`, ""},  // likewise, non-greedy
		{`(?:a|(b)?)*c`, ""}, // a capture
		{`(?:a|\b)*c`, ""},   // an assertion
	} {
		e, ok := translateRegexp(c.expr)
		if js, _, _ := strings.Cut(e, "\x00"); js != c.js || ok != (c.js != "") {
			t.Errorf("%s: got %q (%v), want %q", c.expr, js, ok, c.js)
		}
	}
}

// TestRegexpEntry checks the fields jsPattern passes to the regexp patch's
// compileJS.
func TestRegexpEntry(t *testing.T) {
	expr := `ab(?P<x>c)(d)(?P<y>e)`
	e, ok := translateRegexp(expr)
	if !ok {
		t.Fatal("not translated")
	}
	re := regexp.MustCompile(expr)
	prefix, complete := re.LiteralPrefix()
	want := regexpEntry("ab(c)(d)(e)", 2, 3, complete, re.SubexpNames(), prefix)
	if e != want || prefix != "abcde" || !strings.HasSuffix(e, "\x002\x003\x001\x00x,,y\x00abcde") {
		t.Errorf("got %q, want %q", e, want)
	}
}
