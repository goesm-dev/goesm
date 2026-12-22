//go:build goesm

// Copyright 2011 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// goesm's patch of unicode's graphic.go: the predicates of general
// categories ask the engine's Unicode tables (runeClass in
// runtime/src/natives.ts) instead of the package's own, of which a program
// calling IsLetter kept 13 KB and one calling IsPrint 32 KB minified. A
// character newer than the engine's Unicode version (Node.js 22 has Unicode
// 16, Go 1.27 Unicode 17) is in no category. The tables themselves, as in
// Is(Letter, r), are Go's.
package unicode

// The flags of runeClass. A rune has one general category, so at most one.
const (
	classLu = 1 << iota // an upper-case letter
	classLl             // a lower-case letter
	classLo             // another letter: title case, modifier or without case
	classM              // a mark
	classN              // a number
	classP              // punctuation
	classS              // a symbol
	classZs             // a spacing character

	classL     = classLu | classLl | classLo
	classPrint = classL | classM | classN | classP | classS
)

// runeClass returns the flag of the general category of r, 0 if it has
// another category or none.
func runeClass(r rune) uint8

// IsGraphic reports whether the rune is defined as a Graphic by Unicode.
// Such characters include letters, marks, numbers, punctuation, symbols, and
// spaces, from categories [L], [M], [N], [P], [S], [Zs].
func IsGraphic(r rune) bool { return runeClass(r) != 0 }

// IsPrint reports whether the rune is defined as printable by Go. Such
// characters include letters, marks, numbers, punctuation, symbols, and the
// ASCII space character, from categories [L], [M], [N], [P], [S] and the ASCII
// space character. This categorization is the same as [IsGraphic] except that
// the only spacing character is ASCII space, U+0020.
func IsPrint(r rune) bool {
	if r <= MaxASCII {
		return ' ' <= r && r <= '~'
	}
	return runeClass(r)&classPrint != 0
}

// IsControl reports whether the rune is a control character.
// The [C] ([Other]) Unicode category includes more code points
// such as surrogates; use [Is](C, r) to test for them.
func IsControl(r rune) bool { return 0 <= r && r < 0x20 || 0x7f <= r && r < 0xa0 }

// IsLetter reports whether the rune is a letter (category [L]).
func IsLetter(r rune) bool {
	if r <= MaxASCII {
		return 'a' <= r|0x20 && r|0x20 <= 'z'
	}
	return runeClass(r)&classL != 0
}

// IsMark reports whether the rune is a mark character (category [M]).
func IsMark(r rune) bool { return runeClass(r) == classM }

// IsNumber reports whether the rune is a number (category [N]).
func IsNumber(r rune) bool {
	if r <= MaxASCII {
		return '0' <= r && r <= '9'
	}
	return runeClass(r) == classN
}

// IsPunct reports whether the rune is a Unicode punctuation character
// (category [P]).
func IsPunct(r rune) bool { return runeClass(r) == classP }

// IsSpace reports whether the rune is a space character as defined
// by Unicode's White Space property; in the Latin-1 space
// this is
//
//	'\t', '\n', '\v', '\f', '\r', ' ', U+0085 (NEL), U+00A0 (NBSP).
//
// Other definitions of spacing characters are set by category
// Z and property [Pattern_White_Space].
func IsSpace(r rune) bool {
	if r < 0x1680 {
		return r == ' ' || '\t' <= r && r <= '\r' || r == 0x85 || r == 0xa0
	}
	// The property is stable: these are all of White_Space.
	return r == 0x1680 || 0x2000 <= r && r <= 0x200a || r == 0x2028 || r == 0x2029 || r == 0x202f || r == 0x205f || r == 0x3000
}

// IsSymbol reports whether the rune is a symbolic character.
func IsSymbol(r rune) bool { return runeClass(r) == classS }
