//go:build goesm

// Copyright 2009 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// goesm's patch of unicode's letter.go: the case of a rune beyond ASCII is the
// engine's (runeClass, upperRune and lowerRune in runtime/src/natives.ts), so
// that a program asking for or converting case does not keep the tables of
// letters or CaseRanges, about 10 KB minified each. Where the engine maps a
// rune to several runes (full case mapping), lowerRune and upperRune give
// Go's simple mapping. A letter or a case pair added in a Unicode version newer
// than the engine's is left alone. To and SpecialCase keep Go's tables.
package unicode

// IsUpper reports whether the rune is an upper case letter.
func IsUpper(r rune) bool {
	if r <= MaxASCII {
		return 'A' <= r && r <= 'Z'
	}
	return runeClass(r) == classLu
}

// IsLower reports whether the rune is a lower case letter.
func IsLower(r rune) bool {
	if r <= MaxASCII {
		return 'a' <= r && r <= 'z'
	}
	return runeClass(r) == classLl
}

// ToUpper maps the rune to upper case.
func ToUpper(r rune) rune {
	if r <= MaxASCII {
		if 'a' <= r && r <= 'z' {
			r -= 'a' - 'A'
		}
		return r
	}
	return upperRune(r)
}

// ToLower maps the rune to lower case.
func ToLower(r rune) rune {
	if r <= MaxASCII {
		if 'A' <= r && r <= 'Z' {
			r += 'a' - 'A'
		}
		return r
	}
	return lowerRune(r)
}

// ToTitle maps the rune to title case.
func ToTitle(r rune) rune {
	switch {
	case 0x1c4 <= r && r <= 0x1cc: // DŽ, LJ and NJ: upper, title and lower case
		return 0x1c5 + (r-0x1c4)/3*3
	case 0x1f1 <= r && r <= 0x1f3: // DZ
		return 0x1f2
	case 0x10d0 <= r && r <= 0x10ff: // Georgian: upper case only as a whole word
		return r
	}
	return ToUpper(r)
}

// SimpleFold iterates over Unicode code points equivalent under
// the Unicode-defined simple case folding. Among the code points
// equivalent to rune (including rune itself), SimpleFold returns the
// smallest rune > r if one exists, or else the smallest rune >= 0.
// If r is not a valid Unicode code point, SimpleFold(r) returns r.
//
// For example:
//
//	SimpleFold('A') = 'a'
//	SimpleFold('a') = 'A'
//
//	SimpleFold('K') = 'k'
//	SimpleFold('k') = '\u212A' (Kelvin symbol, K)
//	SimpleFold('\u212A') = 'K'
//
//	SimpleFold('1') = '1'
//
//	SimpleFold(-2) = -2
func SimpleFold(r rune) rune {
	if r <= MaxASCII {
		switch {
		case r == 'k':
			return 0x212a // Kelvin symbol
		case r == 's':
			return 0x17f // long s
		case 'a' <= r && r <= 'z':
			return r - ('a' - 'A')
		case 'A' <= r && r <= 'Z':
			return r + ('a' - 'A')
		}
		return r
	}

	// Consult caseOrbit table for special cases.
	lo := 0
	hi := len(caseOrbit)
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		if rune(caseOrbit[m].From) < r {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo < len(caseOrbit) && rune(caseOrbit[lo].From) == r {
		return rune(caseOrbit[lo].To)
	}

	// No folding specified. This is a one- or two-element
	// equivalence class containing rune and ToLower(rune)
	// and ToUpper(rune) if they are different from rune.
	if l := lowerRune(r); l != r {
		return l
	}
	return upperRune(r)
}

func upperRune(r rune) rune
func lowerRune(r rune) rune
