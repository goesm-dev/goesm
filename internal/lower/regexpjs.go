package lower

import (
	"regexp"
	"regexp/syntax"
	"strconv"
	"strings"

	"github.com/goesm-dev/goesm/internal/natives/regexpjs"
)

// regexpEntry is the compile-time translation of a pattern, as jsPattern
// returns it to the regexp patch: the RegExp source, its kind (see
// regexpjs.Translate), the number of capture groups, whether the literal
// prefix is the whole pattern, the groups' names separated by commas, and
// the literal prefix, separated by NUL characters (the prefix last, since
// it can hold any byte).
func regexpEntry(src string, kind, nsub int, complete bool, names []string, prefix string) string {
	c := "0"
	if complete {
		c = "1"
	}
	return src + "\x00" + strconv.Itoa(kind) + "\x00" + strconv.Itoa(nsub) + "\x00" + c + "\x00" + strings.Join(names[1:], ",") + "\x00" + prefix
}

// translateRegexp returns the jsPattern entry of the pattern expr as
// regexp.Compile parses it, or ok == false if the program must keep Go's
// engine for it.
func translateRegexp(expr string) (entry string, ok bool) {
	re, err := regexp.Compile(expr)
	if err != nil {
		return "", false // the error is Go's to report
	}
	tree, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return "", false
	}
	src, kind, ok := regexpjs.Translate(tree)
	if !ok {
		return "", false
	}
	prefix, complete := re.LiteralPrefix()
	return regexpEntry(src, kind, re.NumSubexp(), complete, re.SubexpNames(), prefix), true
}
