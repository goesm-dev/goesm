//go:build goesm

// Copyright 2024 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// goesm's patch of internal/stringslite's strings.go: Index, HasPrefix and
// HasSuffix are the engine's indexOf, startsWith and endsWith, which compare
// the same bytes, as a Go string's code units are its bytes. Go's Index
// looks for the first byte and goes over to Rabin-Karp hashing, and its
// HasPrefix and HasSuffix compare a substring, which the engine has to make.
// Clone returns s: a Go string is an immutable engine string, which holds no
// larger string's memory that a copy would let go of.
package stringslite

func HasPrefix(s, prefix string) bool {
	return hasPrefix(s, prefix)
}

func HasSuffix(s, suffix string) bool {
	return hasSuffix(s, suffix)
}

func Index(s, substr string) int {
	return indexString(s, substr)
}

func Clone(s string) string {
	return s
}

func hasPrefix(s, prefix string) bool
func hasSuffix(s, suffix string) bool
func indexString(s, substr string) int
