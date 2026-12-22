// Package words uses the predicates and case mappings of package unicode, but
// none of its tables (see TestBundleSize).
package words

import (
	"strings"
	"unicode"
)

// Count returns how many words of s are word, ignoring case. Words are
// letters, marks and numbers.
func Count(s, word string) int {
	n := 0
	for _, w := range strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.IsNumber(r)
	}) {
		if strings.EqualFold(w, word) {
			n++
		}
	}
	return n
}

// Capitalize returns s with its first letter in title case, without the
// characters that do not print.
func Capitalize(s string) string {
	first := true
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		if first && unicode.IsLetter(r) {
			first = false
			return unicode.ToTitle(r)
		}
		return r
	}, s)
}
