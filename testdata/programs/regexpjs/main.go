// Command regexpjs matches constant patterns, all of which goesm
// translates to RegExps (internal/lower/regexpjs.go), against inputs with
// ASCII, other Unicode and invalid UTF-8, through every method of
// *regexp.Regexp that a RegExp serves.
package main

import (
	"fmt"
	"hash/fnv"
	"regexp"
	"strings"
)

var patterns = []*regexp.Regexp{
	regexp.MustCompile(`^(\d{4})-(\d{1,2})-(\d{1,2})$`),
	regexp.MustCompile(`(\d{4})/(\d\d)/(\d\d)`),
	regexp.MustCompile(`^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?$`),
	regexp.MustCompile(`\d+`),
	regexp.MustCompile(`[a-z]+`),
	regexp.MustCompile(`\w+`),
	regexp.MustCompile(`\s+`),
	regexp.MustCompile(`\S+`),
	regexp.MustCompile(`\D`),
	regexp.MustCompile(`\W`),
	regexp.MustCompile(`.`),
	regexp.MustCompile(`(?s).`),
	regexp.MustCompile(`[^a]`),
	regexp.MustCompile(`[^\n]`),
	regexp.MustCompile(`(?i)k`),
	regexp.MustCompile(`(?i)straße`),
	regexp.MustCompile(`(?i)ǅ`),
	regexp.MustCompile(`(?i)[k-m]+`),
	regexp.MustCompile(`\bfoo\b`),
	regexp.MustCompile(`\Bo\B`),
	regexp.MustCompile(`^`),
	regexp.MustCompile(`$`),
	regexp.MustCompile(`^$`),
	regexp.MustCompile(`(?m)^\w`),
	regexp.MustCompile(`(?m)\w$`),
	regexp.MustCompile(`(?m)^$`),
	regexp.MustCompile(`a|ab`),
	regexp.MustCompile(`ab|a`),
	regexp.MustCompile(`(a)?b`),
	regexp.MustCompile(`(a)|(b)`),
	regexp.MustCompile(`x*`),
	regexp.MustCompile(`x+?`),
	regexp.MustCompile(`x*?`),
	regexp.MustCompile(`a{2,}`),
	regexp.MustCompile(`a{2,3}?`),
	regexp.MustCompile(`(?U)a+`),
	regexp.MustCompile(`日本`),
	regexp.MustCompile(`[日本語]+`),
	regexp.MustCompile(`\x{1F600}`),
	regexp.MustCompile(`[\x{1F600}-\x{1F64F}]`),
	regexp.MustCompile(`\x{FFFD}`),
	regexp.MustCompile(`[^\x00-\x7F]`),
	regexp.MustCompile(`\pL+`),
	regexp.MustCompile(`\p{Greek}+`),
	regexp.MustCompile(`\PN`),
	regexp.MustCompile(`[[:alpha:]]+`),
	regexp.MustCompile(`[[:^space:]]`),
	regexp.MustCompile(`(?P<year>\d{4})-(?P<month>\d\d)`),
	regexp.MustCompile(`^(?P<key>[a-z]+)=(?P<val>[0-9]*)$`),
	regexp.MustCompile(`\$\{([a-z]+)\}`),
	regexp.MustCompile(`\Qa.b\E`),
	regexp.MustCompile(`^[\t ]*#`),
	regexp.MustCompile(`\.`),
	regexp.MustCompile(`[.]`),
	regexp.MustCompile(`\x00`),
	regexp.MustCompile(`\n`),
	regexp.MustCompile(`\r\n`),
	regexp.MustCompile(`^\pL\pM*$`),
	regexp.MustCompile(`é`),
	regexp.MustCompile(`(?i)é`),
	regexp.MustCompile(`ab(cd)?ef`),
	regexp.MustCompile(`(?:foo|bar|baz)`),
	regexp.MustCompile(`fo(?:o|x)`),
	regexp.MustCompile(`\A\d`),
	regexp.MustCompile(`\d\z`),
	// Searching for these can take quadratic time.
	regexp.MustCompile(`\d+x`),
	regexp.MustCompile(`(\w+)@(\w+)`),
	regexp.MustCompile(`^(\S+)\s+(.*)$`),
	regexp.MustCompile(`u:\s*([^;]+);`),
	regexp.MustCompile(`url\(["']?([^"')]+)["']?\)`),
	regexp.MustCompile(`url\(([^)]+?\.woff2)\)`),
	regexp.MustCompile(`@font-face\s*\{[^}]*\}`),
	// Repetitions of a subexpression that matches the empty string only
	// as its last choice (denull).
	regexp.MustCompile(`^</([A-Za-z][A-Za-z0-9-]*)(?:[ \t]|(?:\r\n|\n){0,1})*>`),
	regexp.MustCompile(`(?:a|b?)*c`),
	regexp.MustCompile(`x(?:y|z*)+`),
	regexp.MustCompile(`(?:a|b{0,2})*b`),
	regexp.MustCompile(`(?:[ \t]|\n?)+#`),
	// Repetitions of a repetition that is not needed (denest).
	regexp.MustCompile(`"(?:[^"\\]+|\\.)*"`),
	regexp.MustCompile(`(?:a+|b|(?:xy)+)+c`),
	regexp.MustCompile(`(?:o+|[a-z]|\d+)*\b`),
	// Groups that share a name: a template's $year is the first that matched.
	regexp.MustCompile(`(?:(?P<year>\d{4})|y(?P<year>\d))-?(?P<year>\w)`),
	regexp.MustCompile(`(?P<year>x*)(?P<key>a)?|(?P<key>é)`),
}

var inputs = []string{
	"",
	"a",
	"ab",
	"abc",
	"b",
	"aab",
	"xxxy",
	"xy",
	"aaaa",
	"foo bar",
	"foobar",
	"2026-10-05",
	"1999-1-2",
	"on 2026/10/05 and 2027/01/02",
	"1h30m",
	"45s",
	"2h",
	"k K K",
	"STRASSE straße STRAßE",
	"ǆ Ǆ ǅ",
	"日本語のテキスト 日本",
	"smile 😀 😃!",
	"café CAFÉ",
	"a\xffb",
	"\xe2\x82",
	"\xed\xa0\x80x",
	"\xf4\x90\x80\x80",
	"�",
	"line1\x0aline2\x0a\x0aline4",
	"a\x0d\x0ab",
	" \x09#comment",
	"x y",
	"１２3",
	"${name} and ${other}",
	"key=123",
	"a.b axb",
	"Ω ωmega Ελλάδα",
	"\x00\x01",
	"é",
	"foo foo",
	"zoo boo",
	"12x 3x x9x 45",
	"me@host you@there @x",
	"lead  two words\nnext",
	"u: a b; u:x; u:  ;",
	`url("a.woff2") url(b.woff2) url('c.ttf')`,
	"@font-face { src: x } @font-face{} @font-face {",
	"</em> </div \x0d\x0a> </p\x0a\x0a> </a\t >",
	"aabbc bc c xyzzy xzzyz",
	"abbbab bb",
	`"a" "a\"b" "" "\\" "`,
	"xyxyaabxyc abab xyc",
	" \x0a #  \x0a\x0a#",
}

// templates are the templates of ReplaceAllString: numbers and names of
// groups, some that no pattern has, "$" as itself, and Unicode.
var templates = []string{
	"", "$", "$$", "$0", "$1", "$2", "$3", "$1x", "${1}x", "$1-$2", "${2}$1$0", "$10", "${10}", "$01", "$00", "$$1", "$$$1", "$ 1",
	"${1", "${}", "$1}", "$year", "${year}/${month}", "$yearx", "${year}x", "$key$val", "$_", "$é", "$1é", "${1}é", "$日本", "日本$0",
	"$\xff", "$1\xff", "\xff${1}\xff", "$&", "$`$'", "$<year>", "$1000000", "$99999999999999999999", "\\1", "$0$0",
}

// letters are what the random texts are made of.
var letters = []string{"a", "b", "c", "x", "o", "k", "K", "é", "日", "😀", "1", "2", "-", " ", "\n", "\r\n", "\t", "@", "\xff", "\u212a"}

// random calls every method that a RegExp serves on random texts, and prints
// a hash of the results of each pattern.
func random() {
	seed := uint32(1)
	next := func(n int) int {
		seed = seed*1664525 + 1013904223
		return int(seed>>16) % n
	}
	for _, re := range patterns {
		h := fnv.New32a()
		for i := range 60 {
			s := ""
			for range next(12) {
				l := letters[next(len(letters))]
				if i%2 == 0 {
					l = letters[next(5)]
				}
				s += l
			}
			b, t, n := []byte(s), templates[next(len(templates))], next(4)
			fmt.Fprintf(h, "%q %q %d: %v %v ", s, t, n, re.MatchString(s), re.Match(b))
			fmt.Fprintf(h, "%q %q %q ", re.FindString(s), re.FindStringSubmatch(s), re.FindSubmatch(b))
			fmt.Fprintf(h, "%q %q %v %v ", re.FindAllString(s, -1), re.FindAllStringSubmatch(s, -1), re.FindAllStringIndex(s, -1), re.FindAllStringSubmatchIndex(s, -1))
			fmt.Fprintf(h, "%q %q %v %v ", re.FindAllString(s, n), re.FindAllStringSubmatch(s, n), re.FindAllStringIndex(s, n), re.FindAllStringSubmatchIndex(s, n))
			fmt.Fprintf(h, "%q %q %q ", re.Split(s, -1), re.Split(s, n), re.ReplaceAllString(s, t))
			fmt.Fprintf(h, "%q %q ", re.ReplaceAllLiteralString(s, t), re.ReplaceAllStringFunc(s, func(m string) string { return "<" + m + ">" }))
			fmt.Fprintf(h, "%q %q\n", re.ReplaceAll(b, []byte(t)), re.ReplaceAllLiteral(b, []byte(t)))
			fmt.Fprintf(h, "%v %v %v\n", re.FindAllString(s, -1) == nil, re.ReplaceAll(b, nil) == nil, re.FindAllStringSubmatch(s, 0) == nil)
		}
		fmt.Printf("%q %08x\n", re.String(), h.Sum32())
	}
}

func main() {
	random()
	all := strings.Join(inputs, " ")
	for _, re := range patterns {
		for _, t := range templates {
			fmt.Printf("%q %q: %q\n", re.String(), t, re.ReplaceAllString(all, t))
		}
		fmt.Printf("%q: %q %q\n", re.String(), re.FindAllStringSubmatch(all, -1), re.Split(all, -1))
	}
	for _, re := range patterns {
		prefix, complete := re.LiteralPrefix()
		fmt.Printf("== %q subexp=%d names=%q prefix=%q %v\n", re.String(), re.NumSubexp(), re.SubexpNames(), prefix, complete)
		for _, s := range inputs {
			b := []byte(s)
			fmt.Printf("%q: %v %v %q %v\n", s, re.MatchString(s), re.Match(b), re.FindString(s), re.FindStringIndex(s))
			fmt.Printf("  sub %q %v\n", re.FindStringSubmatch(s), re.FindSubmatchIndex(b))
			fmt.Printf("  all %q %v\n", re.FindAllString(s, -1), re.FindAllIndex(b, 3))
			fmt.Printf("  allsub %v\n", re.FindAllStringSubmatchIndex(s, -1))
			fmt.Printf("  repl %q %q\n", re.ReplaceAllString(s, "<$0|${1}>"), re.ReplaceAll(b, []byte("[$1]")))
			fmt.Printf("  func %q lit %q\n", re.ReplaceAllStringFunc(s, strings.ToUpper), re.ReplaceAllLiteralString(s, "$"))
			fmt.Printf("  split %q %q\n", re.Split(s, -1), re.Split(s, 2))
		}
		if i := re.SubexpIndex("year"); i >= 0 {
			fmt.Println("year at", i)
		}
	}
	fmt.Println(regexp.MustCompile(`^\d+$`).MatchString("12345"), regexp.MustCompile(`^(\w+)@(\w+)\.com$`).ReplaceAllString("bob@example.com", "$2:$1"))
	ok, err := regexp.MatchString(`^[a-z]+\[[0-9]+\]$`, "adam[23]")
	fmt.Println(ok, err)
	ok, err = regexp.Match(`^\pL+$`, []byte("Ελλάδα"))
	fmt.Println(ok, err)
	re, err := regexp.Compile(`(?i)go+gle`)
	fmt.Println(re.FindAllString("Google GOOOGLE gogle ggle", -1), err)
	src := []byte("a1b22c333")
	re = regexp.MustCompile(`[0-9]+`)
	fmt.Printf("%s\n", re.ReplaceAllFunc(src, func(m []byte) []byte { return []byte(fmt.Sprint(len(m))) }))
	tmpl := regexp.MustCompile(`^(?P<key>\w+):\s*(?P<value>\w+)$`)
	var out []byte
	for _, m := range tmpl.FindAllStringSubmatchIndex("option: value", -1) {
		out = tmpl.ExpandString(out, "$key=$value", "option: value", m)
	}
	fmt.Println(string(out))
	for i, m := range re.FindAllString("1 22 333 4444", 2) {
		fmt.Println(i, m)
	}
	fmt.Println(re.Copy().String(), regexp.QuoteMeta("a.b*c"))
}
