// Command unicodecase prints unicode.ToUpper, ToLower, ToTitle and SimpleFold,
// which goesm's patch implements with the engine's case mapping, over the
// scripts with case, and strings.ToUpper, ToLower and EqualFold of strings
// beyond ASCII.
package main

import (
	"fmt"
	"hash/fnv"
	"strings"
	"unicode"
)

func main() {
	// Unicode 16 and earlier: case pairs added later depend on the
	// engine's Unicode version. Unicode 18 (Bun 1.5) gives U+0277, U+027C,
	// U+AB4B and U+AB4C an upper case, and adds the pairs from U+1DF40.
	ranges := [][2]rune{
		{0, 0x276}, {0x278, 0x27b}, {0x27d, 0xa7cd}, {0xa7d6, 0xa7dc}, {0xa7e3, 0xab4a}, {0xab4d, 0xab6b}, {0xab6e, 0xffff},
		{0x10400, 0x16e9f}, {0x16ed4, 0x1df3f}, {0x1df80, 0x1e943}, {0x10fff0, 0x110010}, {-2, -1},
	}
	h := fnv.New64a()
	upper, lower := 0, 0
	for _, rg := range ranges {
		for r := rg[0]; r <= rg[1]; r++ {
			u, l := unicode.ToUpper(r), unicode.ToLower(r)
			if u != r {
				upper++
			}
			if l != r {
				lower++
			}
			fmt.Fprintf(h, "%d %d %d %d %d\n", r, u, l, unicode.ToTitle(r), unicode.SimpleFold(r))
		}
	}
	fmt.Printf("%d %d %x\n", upper, lower, h.Sum64())
	for _, r := range []rune{'K', 'k', 'ſ', 'ა', 'İ', 'ß', 'ŉ', 'ᾳ', 'ᾀ', 'ᾏ', 'ῼ', 'Σ', 'ς', 'ǅ', 'ﬀ', 'Ω', '𐐀', '𞤢', 0xd800} {
		fmt.Printf("%U %U %U %U %U\n", r, unicode.ToUpper(r), unicode.ToLower(r), unicode.ToTitle(r), unicode.SimpleFold(r))
	}
	for _, s := range []string{"İstanbul", "Straße", "ΟΔΥΣΣΕΥΣ", "ᾳ ᾼ", "Ǆemal", "ｂｅｅ ＢＥＥ"} {
		fmt.Println(strings.ToUpper(s), strings.ToLower(s), strings.ToTitle(s), strings.EqualFold(s, strings.ToLower(s)))
	}
}
