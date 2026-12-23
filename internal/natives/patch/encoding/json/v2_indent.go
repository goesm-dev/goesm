//go:build goesm

// Copyright 2010 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// goesm's patch of encoding/json's v2_indent.go: Compact and Indent check
// the syntax in the runtime (checkValid) and copy the text, without the
// encoder of encoding/json/jsontext.
package json

import (
	"bytes"
	"strings"
)

// Compact appends to dst the JSON-encoded src with
// insignificant space characters elided.
func Compact(dst *bytes.Buffer, src []byte) error {
	if err := checkFormat(src); err != nil {
		return err
	}
	dst.Grow(len(src))
	dst.Write(compact(dst.AvailableBuffer(), src, false, false))
	return nil
}

// compact appends src, valid JSON, to dst without white space, escaping <, >
// and &, and U+2028 and U+2029.
func compact(dst, src []byte, escapeHTML, escapeJS bool) []byte {
	start, inString := 0, false
	for i := 0; i < len(src); i++ {
		switch c := src[i]; {
		case c == '"':
			inString = !inString
		case !inString:
			if isSpace(c) {
				dst = append(dst, src[start:i]...)
				start = i + 1
			}
		case c == '\\':
			i++
		case escapeHTML && (c == '<' || c == '>' || c == '&'):
			dst = append(dst, src[start:i]...)
			dst = append(dst, '\\', 'u', '0', '0', hex[c>>4], hex[c&0xF])
			start = i + 1
		case escapeJS && c == 0xE2 && i+2 < len(src) && src[i+1] == 0x80 && src[i+2]&^1 == 0xA8:
			// U+2028 and U+2029 are E2 80 A8 and E2 80 A9.
			dst = append(dst, src[start:i]...)
			dst = append(dst, '\\', 'u', '2', '0', '2', hex[src[i+2]&0xF])
			start = i + 3
		}
	}
	return append(dst, src[start:]...)
}

// checkFormat is checkValid with the errors of jsontext.AppendFormat.
func checkFormat(src []byte) error {
	msg, offset := syntaxError(src)
	if msg == "" {
		return nil
	}
	if msg == unexpectedEnd {
		// A number that lacks digits is wrong after those it has.
		offset += len(bytes.TrimRight(src[offset:], "+-.eE"))
	}
	return &SyntaxError{msg: strings.Replace(msg, "after array element", "after array value", 1), Offset: int64(offset)}
}

// stringEnd returns the end of the string that starts at src[i], in valid
// JSON.
func stringEnd(src []byte, i int) int {
	for i++; src[i] != '"'; i++ {
		if src[i] == '\\' {
			i++
		}
	}
	return i + 1
}

func appendIndent(dst, src []byte, prefix, indent string) ([]byte, error) {
	if err := checkFormat(src); err != nil {
		return dst, err
	}
	depth := 0
	newline := func() {
		dst = append(dst, '\n')
		dst = append(dst, prefix...)
		for range depth {
			dst = append(dst, indent...)
		}
	}
	for i := 0; i < len(src); {
		c := src[i]
		start := i
		i++
		switch c {
		case ' ', '\t', '\r', '\n':
			continue
		case '{', '[':
			dst = append(dst, c)
			for isSpace(src[i]) {
				i++
			}
			if src[i] == c+2 { // } or ]
				dst = append(dst, src[i])
				i++
				continue
			}
			depth++
			newline()
		case '}', ']':
			depth--
			newline()
			dst = append(dst, c)
		case ',':
			dst = append(dst, c)
			newline()
		case ':':
			dst = append(dst, c, ' ')
		default:
			if c == '"' {
				i = stringEnd(src, start)
			}
			dst = append(dst, src[start:i]...)
		}
	}
	// v1 keeps trailing white space.
	return append(dst, src[len(bytes.TrimRight(src, " \n\r\t")):]...), nil
}
