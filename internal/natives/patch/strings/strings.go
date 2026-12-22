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
// is the engine's replaceAll. IndexAny searches with a RegExp of chars, and
// Trim, TrimLeft, TrimRight and LastIndexAny look for each rune at an end
// in the cutset, where Go fills a table of 256 booleans, an array of its own
// in JavaScript, at each call. Fields of an ASCII string and Repeat are the
// engine's match and repeat, EqualFold compares ASCII in the runtime, and
// FieldsFunc slices the fields as it finds them.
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

// IndexAny returns the index of the first instance of any Unicode code point
// from chars in s, or -1 if no Unicode code point from chars is present in s.
func IndexAny(s, chars string) int { return indexAny(s, chars) }

// LastIndexAny returns the index of the last instance of any Unicode code
// point from chars in s, or -1 if no Unicode code point from chars is
// present in s.
func LastIndexAny(s, chars string) int { return lastIndexAny(s, chars) }

// Trim returns a slice of the string s with all leading and
// trailing Unicode code points contained in cutset removed.
func Trim(s, cutset string) string { return trimAny(s, cutset, true, true) }

// TrimLeft returns a slice of the string s with all leading
// Unicode code points contained in cutset removed.
//
// To remove a prefix, use [TrimPrefix] instead.
func TrimLeft(s, cutset string) string { return trimAny(s, cutset, true, false) }

// TrimRight returns a slice of the string s, with all trailing
// Unicode code points contained in cutset removed.
//
// To remove a suffix, use [TrimSuffix] instead.
func TrimRight(s, cutset string) string { return trimAny(s, cutset, false, true) }

// TrimRightFunc returns a slice of the string s with all trailing
// Unicode code points c satisfying f(c) removed.
func TrimRightFunc(s string, f func(rune) bool) string {
	i := lastIndexFunc(s, f, false)
	switch {
	case i < 0:
		return ""
	case s[i] < utf8.RuneSelf:
		return s[:i+1]
	}
	_, wid := utf8.DecodeRuneInString(s[i:])
	return s[:i+wid]
}

// lastIndexFunc is the same as LastIndexFunc except that if
// truth==false, the sense of the predicate function is
// inverted.
func lastIndexFunc(s string, f func(rune) bool, truth bool) int {
	for i := len(s); i > 0; {
		r, size := rune(s[i-1]), 1
		if r >= utf8.RuneSelf {
			r, size = utf8.DecodeLastRuneInString(s[:i])
		}
		i -= size
		if f(r) == truth {
			return i
		}
	}
	return -1
}

// Fields splits the string s around each instance of one or more consecutive white space
// characters, as defined by [unicode.IsSpace], returning a slice of substrings of s or an
// empty slice if s contains only white space. Every element of the returned slice is
// non-empty. Unlike [Split], leading and trailing runs of white space characters
// are discarded.
func Fields(s string) []string {
	if isASCII(s) {
		return fieldsASCII(s)
	}
	return FieldsFunc(s, unicode.IsSpace)
}

// FieldsFunc splits the string s at each run of Unicode code points c satisfying f(c)
// and returns an array of slices of s. If all code points in s satisfy f(c) or the
// string is empty, an empty slice is returned. Every element of the returned slice is
// non-empty. Unlike [SplitFunc], leading and trailing runs of code points
// satisfying f(c) are discarded.
//
// FieldsFunc makes no guarantees about the order in which it calls f(c)
// and assumes that f always returns the same value for a given c.
func FieldsFunc(s string, f func(rune) bool) []string {
	a := []string{}
	start := -1 // the start of the field, if >= 0
	for i, r := range s {
		if f(r) {
			if start >= 0 {
				a = append(a, s[start:i])
				start = -1
			}
		} else if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		a = append(a, s[start:])
	}
	return a[:len(a):len(a)]
}

// Repeat returns a new string consisting of count copies of the string s.
//
// It panics if count is negative or if the result of (len(s) * count)
// overflows.
func Repeat(s string, count int) string {
	if count < 0 {
		panic("strings: negative Repeat count")
	}
	if len(s) > 0 && count > maxInt/len(s) {
		panic("strings: Repeat output length overflow")
	}
	return repeatString(s, count)
}

// EqualFold reports whether s and t, interpreted as UTF-8 strings,
// are equal under simple Unicode case-folding, which is a more general
// form of case-insensitivity.
func EqualFold(s, t string) bool {
	i := equalFoldASCII(s, t)
	if i < 0 {
		return i == -1
	}
	// s[i] or t[i] is not ASCII.
	s, t = s[i:], t[i:]
	for _, sr := range s {
		if len(t) == 0 {
			return false
		}
		tr, size := utf8.DecodeRuneInString(t)
		t = t[size:]
		if tr == sr {
			continue
		}
		// SimpleFold(x) returns the next equivalent rune > x or wraps
		// around to smaller values.
		if tr < sr {
			tr, sr = sr, tr
		}
		r := unicode.SimpleFold(sr)
		for r != sr && r < tr {
			r = unicode.SimpleFold(r)
		}
		if r != tr {
			return false
		}
	}
	return len(t) == 0
}

func indexAny(s, chars string) int
func lastIndexAny(s, chars string) int
func trimAny(s, cutset string, left, right bool) string
func fieldsASCII(s string) []string
func repeatString(s string, count int) string

// equalFoldASCII returns -1 if s and t are ASCII and equal under case
// folding, -2 if they differ before any byte that is not ASCII, and
// otherwise the index of the first such byte.
func equalFoldASCII(s, t string) int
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
