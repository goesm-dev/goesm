// Command regexplate matches patterns made at run time, which the program
// translates to RegExps itself (internal/natives/regexpjs) or matches with
// Go's engine: random ones, and some whose translation takes care.
package main

import (
	"fmt"
	"hash/fnv"
	"regexp"
	"strings"
)

var seed = uint32(1)

func rnd(n int) int {
	seed = seed*1664525 + 1013904223
	return int(seed>>16) % n
}

func pick(l []string) string { return l[rnd(len(l))] }

var atoms = []string{
	"a", "b", "ab", ".", `\d`, `\w`, `\s`, "[ab]", "[^a]", "[a-c]", "x", `\b`, "^", "$", `\B`, "é", "😀", "[😀-😃é]", `(?i:k)`,
	"1", "-", `\pL`, `[^\n]`, `(?m:^)`, `(?m:$)`, `(?s:.)`, "日", `\x{10000}`, `[\x{FFFF}-\x{10400}]`, `[^\x{1F600}]`, "[^ab]",
}

var quantifiers = []string{"*", "+", "?", "*", "+", "?", "*?", "+?", "??", "{2}", "{1,3}", "{0,2}", "{2,}", "{0,2}?"}

func pattern(depth int) string {
	if depth == 0 {
		return pick(atoms)
	}
	switch rnd(11) {
	case 0, 1, 2:
		return pattern(depth-1) + pattern(depth-1)
	case 3, 4:
		return "(?:" + pattern(depth-1) + "|" + pattern(depth-1) + ")"
	case 5, 6:
		return "(" + pattern(depth-1) + ")" + pick([]string{"", "", "*", "+", "{1,2}"})
	case 7, 8:
		return "(?:" + pattern(depth-1) + ")" + pick(quantifiers)
	case 9:
		return "(?P<" + pick([]string{"x", "y"}) + ">" + pattern(depth-1) + ")"
	}
	return pick(atoms)
}

var letters = []string{"a", "b", "c", "x", "k", "K", "é", "日", "😀", "1", "-", " ", "\n", "\xff", "\u212a", "\U00010000", "\U00010400"}

func text(n int) string {
	var b strings.Builder
	for range n {
		if rnd(2) == 0 {
			b.WriteString(letters[rnd(4)])
		} else {
			b.WriteString(pick(letters))
		}
	}
	return b.String()
}

// nested returns a repetition of alternatives that can start alike, some of
// them repetitions too.
func nested(depth int) string {
	one := []string{"a", "b", "c", "[ab]", "[ac]", "[bc]", "[^a]", ".", `\b[ab]`, "(?:ab)", "(?:ca?)", "(?:a|b+)"}
	var alts []string
	for range 1 + rnd(4) {
		switch rnd(6) {
		case 0, 1, 2:
			alts = append(alts, pick(one)+"+")
		case 3, 4:
			alts = append(alts, pick(one)+pick(one)+pick([]string{"?", "*", "??"}))
		case 5:
			if depth > 0 {
				alts = append(alts, nested(depth-1))
			} else {
				alts = append(alts, "("+pick(one)+")")
			}
		}
	}
	return pick([]string{"(?:", "("}) + strings.Join(alts, "|") + ")" + pick([]string{"+", "*", "+", "*", "+?", "{2,}"})
}

func random() {
	h := fnv.New32a()
	for i := range 6000 {
		p := pattern(1 + i%5)
		if i >= 3000 {
			p = nested(i % 2)
		}
		re, err := regexp.Compile(p)
		if err != nil {
			fmt.Printf("%q %v\n", p, err)
			continue
		}
		h.Reset()
		prefix, complete := re.LiteralPrefix()
		fmt.Fprintf(h, "%d %q %q %v ", re.NumSubexp(), re.SubexpNames(), prefix, complete)
		for range 6 {
			s := text(rnd(14))
			fmt.Fprintf(h, "%q %v %v ", s, re.MatchString(s), re.FindStringSubmatchIndex(s))
			fmt.Fprintf(h, "%q %v ", re.FindAllString(s, -1), re.FindAllStringSubmatchIndex(s, -1))
			fmt.Fprintf(h, "%q %q\n", re.ReplaceAllString(s, "<$0,$1,$x>"), re.Split(s, -1))
		}
		fmt.Printf("%q %08x\n", p, h.Sum32())
	}
}

// show prints the matches of the pattern p in each text.
func show(p string, texts ...string) {
	re, err := regexp.Compile(p)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, s := range texts {
		fmt.Printf("%.60q %.40q: %.200s %.200q\n", p, s, fmt.Sprint(re.FindAllStringSubmatchIndex(s, -1)), re.ReplaceAllString(s, "[$1]"))
	}
}

// methods calls the methods that search s with the pattern p.
func methods(p, s string) {
	re := regexp.MustCompile(p)
	h := fnv.New32a()
	b := []byte(s)
	fmt.Fprintln(h, re.MatchString(s), re.Match(b), re.FindStringSubmatch(s), re.FindSubmatchIndex(b))
	fmt.Fprintln(h, re.FindAllString(s, -1), re.FindAllStringSubmatch(s, 5), re.FindAllIndex(b, -1), re.Split(s, -1), re.Split(s, 3))
	fmt.Fprintln(h, re.ReplaceAllString(s, "$1."), re.ReplaceAllLiteralString(s, "$1"), re.ReplaceAllStringFunc(s, strings.ToUpper))
	fmt.Fprintln(h, string(re.ReplaceAll(b, []byte("$1"))), string(re.ReplaceAllLiteral(b, []byte("$1"))))
	fmt.Printf("%s %d %08x\n", p, len(s), h.Sum32())
}

func main() {
	random()

	// The capture of the last iteration.
	show(`(\w+,)*(\w+)`, "a,bc,def", "", ",a")
	show(`(?:(\w)(\d),?)+`, "a1,b2,c3 d4e5", "x")
	show(`(?:(?:(a)b)+c)+`, "ababcabc", "abcc")
	show(`(?:(a)|(b))+`, "abab", "ba", "c") // Go's engine
	show(`(?:(a)?b)+`, "abb", "bab")        // likewise

	// A repetition in a repetition that decides which alternative matches.
	show(`(?:ab?|[ac]+)+`, "caab", "aacab")   // Go's engine
	show(`(?:c|ab?|[ac]+)*`, "caab", "aacab") // likewise
	show(`(?:ab?|[c-e]+)+`, "cdaab", "abdc")

	// Time linear or quadratic in the text's length.
	long := strings.Repeat("a", 5000)
	show(`(?:a+b?)+c`, long, long+"c")
	show(`"(?:[^"\\]+|\\.)*"`, `"`+long, `"`+long+`"`, `"a\"b" "\\"`)
	show(`(\w+\s?)*!`, long, "ab c d!")
	show(`(a|aa)+$`, long[:200]+"b", long[:200])

	for _, n := range []int{4095, 4096, 4097} { // where a RegExp gives way to Go's engine
		methods(`(\w+)[@é](\w*)`, text(n)+"ab@c")
		methods(`(\w+)@`, (strings.Repeat("ab@c ", 1000) + "é")[:n])
		methods(`\s*$`, strings.Repeat(" ", n))
	}
	show(`\d+x`, strings.Repeat("1", 200000), strings.Repeat("1", 200000)+"x")

	// Strings that would fill the stack of a RegExp.
	million := strings.Repeat("a", 1000000)
	for _, p := range []string{`^(((((((((a)))))))))+$`, `^(?:(a)b?c?d?e?f?g?h?i?j?)+$`} {
		re := regexp.MustCompile(p)
		fmt.Println(p, re.MatchString(million), re.MatchString(million+"!"), re.MatchString(million[:150000]))
	}

	// Many characters, groups and alternatives.
	show(`(?:ab){500}`, strings.Repeat("ab", 1001), "ab")
	show(`(?:a{10}b?){20}c`, strings.Repeat("aaaaaaaaaab", 20)+"c", "a")
	show(strings.Repeat("(a)", 120)+"b", long[:120]+"b", long[:119]+"b")
	var words []string
	for i := range 400 {
		words = append(words, fmt.Sprintf("w%dx", i*7919%1000))
	}
	show(`\b(`+strings.Join(words, "|")+`)\b`, "w0x w7919x w919x w838xx w757x", "none")
	show(`(?i)\b(straße|ςtext|[k-m]+)\b`, "STRASSE Straße K\u212almn ΣTEXT σtext", "")

	// The rest of the methods.
	re := regexp.MustCompile(strings.Join([]string{`(?P<key>[a-z]+)`, `(?P<value>[^;]*)`}, "="))
	re2 := *re
	re2.Longest()
	fmt.Println(re, re.SubexpIndex("key"), re.NumSubexp(), re2.FindString("a=b;c"), re.FindReaderSubmatchIndex(strings.NewReader("x a=b;")))
	fmt.Println(re.MatchReader(strings.NewReader("a")), string(re.ReplaceAll([]byte("a=é;b=\xff"), []byte("$value=$key"))))
	b, err := re.MarshalText()
	var re3 regexp.Regexp
	fmt.Println(err, re3.UnmarshalText(b), re3.FindStringSubmatch("k=v"), re3.String() == re.String())
	for _, p := range []string{"a(", "a**", `\8`, "[b-a]", "a{1001}", "(?P<a>x)(?P<a>y)", "\xff"} {
		_, err := regexp.Compile(p)
		fmt.Println(err)
	}
	ok, err := regexp.MatchString(strings.Repeat("a", 3), "baaab")
	fmt.Println(ok, err)
	_, err = regexp.MatchString(strings.Repeat("(", 3), "")
	fmt.Println(err)
	defer func() { fmt.Println(recover()) }()
	regexp.MustCompile(strings.Repeat("*", 1))
}
