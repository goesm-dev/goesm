//go:build goesm

// Copyright 2009 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// goesm's patch of strings' strings.go: ToUpper and ToLower of an ASCII
// string are the engine's toUpperCase and toLowerCase (isASCII,
// upperASCII and lowerASCII in runtime/src/natives.ts), which map exactly
// a-z and A-Z on ASCII, instead of a loop through a Builder. Split with a
// separator and Join are the engine's split and join: a Go string's code
// units are its bytes, so they cut and concatenate the same bytes.
// TrimSpace removes ASCII white space with the engine's trim, and other
// Unicode white space with trimUnicodeSpace, instead of TrimFunc's loops
// over runes. Split with an empty separator cuts runes with explodeAll.
// LastIndex, Count, IndexRune and Replace search with the engine's indexOf
// and lastIndexOf, as Index does (see the patch of internal/stringslite),
// instead of hashing or a loop over the bytes, and Replace without a limit
// is the engine's replaceAll.
package strings

import (
	"unicode"
	"unicode/utf8"
)

// ToUpper returns s with all Unicode letters mapped to their upper case.
func ToUpper(s string) string {
	if isASCII(s) {
		return upperASCII(s)
	}
	return Map(unicode.ToUpper, s)
}

// ToLower returns s with all Unicode letters mapped to their lower case.
func ToLower(s string) string {
	if isASCII(s) {
		return lowerASCII(s)
	}
	return Map(unicode.ToLower, s)
}

// Split slices s into all substrings separated by sep and returns a slice of
// the substrings between those separators.
func Split(s, sep string) []string {
	if sep == "" {
		return explodeAll(s)
	}
	return splitAll(s, sep)
}

// Join concatenates the elements of its first argument to create a single string. The separator
// string sep is placed between elements in the resulting string.
func Join(elems []string, sep string) string { return joinAll(elems, sep) }

// TrimSpace returns a slice of the string s, with all leading
// and trailing white space removed, as defined by Unicode.
func TrimSpace(s string) string {
	s = trimASCIISpace(s)
	if len(s) > 0 && (s[0] >= utf8.RuneSelf || s[len(s)-1] >= utf8.RuneSelf) {
		// Unicode white space may be left at either end.
		return trimUnicodeSpace(s)
	}
	return s
}

// Count counts the number of non-overlapping instances of substr in s.
// If substr is an empty string, Count returns 1 + the number of Unicode code points in s.
func Count(s, substr string) int {
	if substr == "" {
		return utf8.RuneCountInString(s) + 1
	}
	return countString(s, substr)
}

// LastIndex returns the index of the last instance of substr in s, or -1 if substr is not present in s.
func LastIndex(s, substr string) int {
	return lastIndexString(s, substr)
}

// IndexRune returns the index of the first instance of the Unicode code point
// r, or -1 if rune is not present in s.
// If r is [utf8.RuneError], it returns the first instance of any
// invalid UTF-8 byte sequence.
func IndexRune(s string, r rune) int {
	switch {
	case r == utf8.RuneError:
		for i, r := range s {
			if r == utf8.RuneError {
				return i
			}
		}
		return -1
	case !utf8.ValidRune(r):
		return -1
	}
	return Index(s, string(r))
}

// Replace returns a copy of the string s with the first n
// non-overlapping instances of old replaced by new.
// If old is empty, it matches at the beginning of the string
// and after each UTF-8 sequence, yielding up to k+1 replacements
// for a k-rune string.
// If n < 0, there is no limit on the number of replacements.
func Replace(s, old, new string, n int) string {
	switch {
	case old == new || n == 0:
		return s
	case old != "" && n < 0:
		return replaceString(s, old, new)
	case old != "":
		return replaceFirst(s, old, new, n)
	}
	if m := utf8.RuneCountInString(s) + 1; n < 0 || m < n {
		n = m
	}
	var b Builder
	b.WriteString(new)
	start := 0
	for range n - 1 {
		_, wid := utf8.DecodeRuneInString(s[start:])
		j := start + wid
		b.WriteString(s[start:j])
		b.WriteString(new)
		start = j
	}
	b.WriteString(s[start:])
	return b.String()
}

func countString(s, substr string) int
func lastIndexString(s, substr string) int
func replaceString(s, old, new string) string
func replaceFirst(s, old, new string, n int) string
func splitAll(s, sep string) []string
func joinAll(elems []string, sep string) string
func isASCII(s string) bool
func trimASCIISpace(s string) string
func trimUnicodeSpace(s string) string
func explodeAll(s string) []string
func upperASCII(s string) string
func lowerASCII(s string) string
