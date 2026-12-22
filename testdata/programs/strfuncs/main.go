// Command strfuncs prints the results of the strings and strconv functions
// goesm's patches implement with the engine's string operations, at the
// inputs where those differ from Go's byte-wise definitions.
package main

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

func main() {
	inputs := []string{
		"", " ", "\t\n\v\f\r ", "x", "  x  ", "\tsku = A-1 \n", "a b",
		"\xa0x\xa0", " \xa0 ", "\u00a0x\u00a0", "\u0085x\u0085", " \u2003x\u3000 ", "\ufeffx",
		"\xffx\xff", " \xc2 ", "日本 ", " 日本", "\x1cx\x1f",
	}
	for _, s := range inputs {
		t := strings.TrimSpace(s)
		c := strings.Clone(s)
		fmt.Printf("%q -> %q %v %s %s\n", s, t, c == s, strconv.Quote(s), strconv.Quote(t))
	}
	for _, s := range []string{"12", "x1", "99999999999999999999", "", " 1"} {
		_, err := strconv.Atoi(s)
		fmt.Println(s, err)
	}
	for _, s := range []string{"plain", `q"uote`, `back\slash`, "~ !", "\x7f", "é"} {
		fmt.Println(strconv.Quote(s), strconv.QuoteToASCII(s))
	}
	search()
	replace()
}

// search prints the results of the functions that look for a substring.
func search() {
	for _, s := range []string{"", "a", "aaaa", "abcabc", "$&$1", "日本語 日本", "\xe6\x97", "\xffa\xff\ufffd", "a\x00b\x00"} {
		for _, sub := range []string{"", "a", "aa", "bc", "abcabc", "abcabcd", "$", "日本", "\x97", "\xff", "\x00b", "本"} {
			before, after, found := strings.Cut(s, sub)
			fmt.Printf("%q %q: %d %d %d %v %v %v %q %q %v %q %q\n", s, sub,
				strings.Index(s, sub), strings.LastIndex(s, sub), strings.Count(s, sub), strings.Contains(s, sub),
				strings.HasPrefix(s, sub), strings.HasSuffix(s, sub), before, after, found,
				strings.TrimPrefix(s, sub), strings.TrimSuffix(s, sub))
		}
		for _, r := range []rune{'a', 'c', '本', 0, utf8.RuneError, 0xd800, -1, utf8.MaxRune + 1, 0xff, 0x97} {
			fmt.Print(strings.IndexRune(s, r), strings.ContainsRune(s, r), " ")
		}
		fmt.Println()
	}
}

// replace prints the results of Replace, also of replacements holding a "$",
// which JavaScript's replace functions read as a pattern.
func replace() {
	for _, s := range []string{"", "aaaa", "a-b-c", "日本 日本", "\xffa\xff", "a.b$c"} {
		for _, old := range []string{"", "a", "aa", "-", "日", "\xff", "$", ".", "aaaa", "aaaaa"} {
			for _, repl := range []string{"", "x", "$&", "$$", "[$1$`$']", "aa", "語"} {
				for _, n := range []int{-1, 0, 1, 2, 10} {
					fmt.Printf("%q ", strings.Replace(s, old, repl, n))
				}
				fmt.Printf("%q\n", strings.ReplaceAll(s, old, repl))
			}
		}
	}
}
