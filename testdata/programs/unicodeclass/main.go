// Command unicodeclass prints which runes the predicates of package unicode
// and strconv hold for, which goesm's patches ask the engine's Unicode tables,
// next to the same categories in Go's own tables.
package main

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

func main() {
	preds := []struct {
		name string
		f    func(rune) bool
	}{
		{"IsGraphic", unicode.IsGraphic}, {"IsPrint", unicode.IsPrint}, {"IsControl", unicode.IsControl},
		{"IsLetter", unicode.IsLetter}, {"IsUpper", unicode.IsUpper}, {"IsLower", unicode.IsLower},
		{"IsTitle", unicode.IsTitle}, {"IsMark", unicode.IsMark}, {"IsNumber", unicode.IsNumber},
		{"IsDigit", unicode.IsDigit}, {"IsPunct", unicode.IsPunct}, {"IsSymbol", unicode.IsSymbol},
		{"IsSpace", unicode.IsSpace}, {"strconv.IsPrint", strconv.IsPrint}, {"strconv.IsGraphic", strconv.IsGraphic},
	}
	tables := map[string]*unicode.RangeTable{
		"IsLetter": unicode.L, "IsUpper": unicode.Lu, "IsLower": unicode.Ll, "IsTitle": unicode.Lt, "IsMark": unicode.M,
		"IsNumber": unicode.N, "IsPunct": unicode.P, "IsSymbol": unicode.S, "IsSpace": unicode.White_Space,
	}
	// Ranges to which Unicode 17 added nothing: whether the engine has its
	// characters depends on the engine's version.
	ranges := [][2]rune{
		{-300, 0x87f}, {0x900, 0xc5b}, {0xd00, 0x1ab0}, {0x1b00, 0x20c0}, {0x2100, 0x2b95}, {0x2c00, 0xa7cd}, {0xa800, 0xfbc2},
		{0xfe00, 0x1093f}, {0x10a00, 0x10ebf}, {0x10f00, 0x11b5f}, {0x12000, 0x16e9f}, {0x1d000, 0x1e5ff}, {0x1e800, 0x1f6d7},
		{0x20000, 0x2a6df}, {0x2f800, 0x323af}, {0xd0000, 0x110010}, {1<<31 - 10, 1<<31 - 1},
	}
	for _, p := range preds {
		n, sum, h := 0, 0, uint32(2166136261)
		for _, rg := range ranges {
			for i := int64(rg[0]); i <= int64(rg[1]); i++ {
				r := rune(i)
				ok := p.f(r)
				if t := tables[p.name]; t != nil && ok != unicode.Is(t, r) {
					fmt.Printf("%s(%U) = %v\n", p.name, r, ok)
				}
				if ok {
					n++
					sum += int(r)
					h = (h ^ uint32(r)) * 16777619
				}
			}
		}
		fmt.Println(p.name, n, sum, h)
	}
	fmt.Println(strings.FieldsFunc("東京都、大阪府。 Zürich—Genève 42", func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }))
	fmt.Printf("%q %+q\n", strings.Fields("a\u2003b\u3000c\u200bd\u00a0e"), strings.TrimFunc("«été»", unicode.IsPunct))
}
