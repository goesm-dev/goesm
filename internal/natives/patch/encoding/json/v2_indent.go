//go:build goesm

// Copyright 2010 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// goesm's patch of encoding/json's v2_indent.go: Compact and Indent format
// with the scanner of encoding/json's own implementation
// (GOEXPERIMENT=nojsonv2, indent.go) instead of json v2's encoder, which a
// program that has nothing else of package jsontext would carry for them.
package json

import (
	"bytes"
	"strings"
)

// Compact appends to dst the JSON-encoded src with
// insignificant space characters elided.
func Compact(dst *bytes.Buffer, src []byte) error {
	dst.Grow(len(src))
	b, err := appendCompact(dst.AvailableBuffer(), src, false)
	if err != nil {
		return err
	}
	dst.Write(b)
	return nil
}

// checkFormat is checkValid with the errors of json v2's encoder, which
// Compact, Indent and the output of MarshalJSON methods go through there.
// checkValid has the ones of its decoder. The encoder has another word for
// the elements of arrays, and puts the end of the input in a number after
// the last digit, not before the number.
func checkFormat(src []byte) error {
	err := checkValid(src)
	serr, ok := err.(*SyntaxError)
	if !ok {
		return err
	}
	serr.msg = strings.Replace(serr.msg, " after array element", " after array value", 1)
	if i := int(serr.Offset); serr.msg == "unexpected end of JSON input" && i < len(src) && (src[i] == '-' || '0' <= src[i] && src[i] <= '9') {
		serr.Offset += int64(len(bytes.TrimRight(src[i:], ".eE+-")))
	}
	return serr
}

func appendIndent(dst, src []byte, prefix, indent string) ([]byte, error) {
	if err := checkFormat(src); err != nil {
		return dst, err
	}
	scan := newScanner()
	defer freeScanner(scan)
	needIndent := false
	depth := 0
	for _, c := range src {
		v := scan.step(scan, c)
		if v == scanSkipSpace {
			continue
		}
		if needIndent && v != scanEndObject && v != scanEndArray {
			needIndent = false
			depth++
			dst = appendNewline(dst, prefix, indent, depth)
		}

		// Emit semantically uninteresting bytes
		// (in particular, punctuation in strings) unmodified.
		if v == scanContinue {
			dst = append(dst, c)
			continue
		}

		// Add spacing around real punctuation.
		switch c {
		case '{', '[':
			// delay indent so that empty object and array are formatted as {} and [].
			needIndent = true
			dst = append(dst, c)
		case ',':
			dst = append(dst, c)
			dst = appendNewline(dst, prefix, indent, depth)
		case ':':
			dst = append(dst, c, ' ')
		case '}', ']':
			if needIndent {
				// suppress indent in empty object/array
				needIndent = false
			} else {
				depth--
				dst = appendNewline(dst, prefix, indent, depth)
			}
			dst = append(dst, c)
		default:
			dst = append(dst, c)
		}
	}
	return dst, nil
}
