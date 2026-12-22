// Command stringsets checks the functions of package strings that look for
// the runes of a set, or for runes a function accepts, on strings and sets
// of valid and invalid UTF-8: goesm's patch implements them with the engine's
// string operations, which see the bytes of a rune one by one.
package main

import (
	"fmt"
	"hash/fnv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var parts = []string{"a", "K", " ", "-", "]", "é", "\xc3", "\xa9", "\u3000", "\xe3", "\x80", "\ufffd", "😀", "\xf0\x9f"}

var sets = []string{
	"", "a", " ", "-", "a-z", "]^-\\", "^a", " \t\r\n", "é", "é ", "\u3000 ", "a\u3000é", "😀", "\xa9", "\xc3", "\x80a", "\ufffd", "x\ufffd-", "\xe3\x80", "/",
}

func main() {
	inputs := []string{""}
	for n := 0; n < len(inputs) && len(inputs) < 1+14+14*14+14*14*14; n++ {
		for _, p := range parts {
			inputs = append(inputs, inputs[n]+p)
		}
	}
	for _, set := range sets {
		h := fnv.New32a()
		for i, s := range inputs {
			line := fmt.Sprintf("%q %d %d %v %q %q %q", s, strings.IndexAny(s, set), strings.LastIndexAny(s, set), strings.ContainsAny(s, set),
				strings.Trim(s, set), strings.TrimLeft(s, set), strings.TrimRight(s, set))
			h.Write([]byte(line))
			if i <= len(parts) {
				fmt.Println(line)
			}
		}
		fmt.Printf("set %q: %08x\n", set, h.Sum32())
	}

	funcs := []func(rune) bool{unicode.IsSpace, unicode.IsLetter, func(r rune) bool { return r == utf8.RuneError }, func(r rune) bool { return r > 'a' }}
	for _, f := range funcs {
		h := fnv.New32a()
		for i, s := range inputs {
			fields := strings.FieldsFunc(s, f)
			line := fmt.Sprintf("%q %q %q %q %d %d %q %d", s, strings.TrimFunc(s, f), strings.TrimLeftFunc(s, f), strings.TrimRightFunc(s, f),
				strings.IndexFunc(s, f), strings.LastIndexFunc(s, f), fields, cap(fields)-len(fields))
			h.Write([]byte(line))
			if i <= len(parts) {
				fmt.Println(line)
			}
		}
		fmt.Printf("func: %08x\n", h.Sum32())
	}

	for _, s := range []string{"", " ", "a", " a b\t\n\v\f\r c ", "a\x1cb\x1f c", "a\u00a0b\u0085c \u3000d", "\xa0 \x85", "a\xa0b"} {
		f := strings.Fields(s)
		fmt.Printf("%q %q %v %d\n", s, f, f == nil, cap(f)-len(f))
	}
	f := strings.Fields("x y")
	f = append(f, "z")
	fmt.Println(f, len(f))

	folds := []string{"", "a", "A", "b", "z", "Z", "[", "{", "@", "`", "k", "K", "\u212a", "s", "ſ", "é", "É", "aé", "AÉ", "aK", "a\u212a", "\xe9", "\xc9", "ab", "AB", "aBc", "ß", "ẞ", "ss", "日", "a日", "A日", "\ufffd", "\xff"}
	for _, s := range folds {
		for _, t := range folds {
			if strings.EqualFold(s, t) {
				fmt.Printf("%q=%q ", s, t)
			}
		}
		fmt.Println()
	}

	for _, s := range []string{"", "a", "ab", "日", "\xff", " ", "="} {
		for _, n := range []int{0, 1, 2, 7} {
			fmt.Printf("%q ", strings.Repeat(s, n))
		}
		fmt.Println(len(strings.Repeat(s, 5000)))
	}
	fmt.Println(strings.Repeat("", 1<<62) == "")
	for _, f := range []func(){func() { strings.Repeat("a", -1) }, func() { strings.Repeat("", -1) }, func() { strings.Repeat("abc", 1<<62) }} {
		func() {
			defer func() { fmt.Println(recover()) }()
			f()
		}()
	}
}
