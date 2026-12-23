//go:build goesm

// Copyright 2010 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// goesm's patch of encoding/json's v2_stream.go. In Go, Decoder and Encoder
// are json v2's with v1 options. Its decoder reads the input deep inside the
// functions that parse it, which Unmarshal uses too: a Decoder whose Reader
// waits (a request's body) made all of them wait. The Decoder here only
// waits where it reads the input (fetch): it looks for the end of a value
// (valueScan), and decodes the value once it has all of it, as Unmarshal
// does. It reads the same pieces of the input as Go's, and returns the same
// tokens, offsets and errors. The Encoder encodes as Marshal does. Neither
// needs json v2, unless Marshal and Unmarshal do (jsonV2, v2_decode.go).
//
//goesm:replacefile
package json

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"io"
	"reflect"
	"strconv"
)

// A Decoder reads and decodes JSON values from an input stream.
type Decoder struct {
	r    io.Reader
	buf  []byte      // read from r; buf[pos:] is not decoded yet
	pos  int         // the end of the last token or value
	base int64       // the offset of buf in the input
	open []container // the arrays and objects that Token has entered
	err  error

	useNumber             bool
	disallowUnknownFields bool

	// hadPeeked reports whether [Decoder.More] was called.
	// It is reset by [Decoder.Decode] and [Decoder.Token].
	hadPeeked bool

	// hadEOF reports whether [Decoder.Token] had hit [io.EOF].
	// It is reset by [Decoder.Decode] and [Decoder.Token].
	hadEOF bool
}

// A container is an array or an object being read token by token.
type container struct {
	kind byte // '[' or '{'
	n    int  // how many elements, or names and values, were read
}

// NewDecoder returns a new decoder that reads from r.
//
// The decoder introduces its own buffering and may
// read data from r beyond the JSON values requested.
func NewDecoder(r io.Reader) *Decoder {
	if r == nil {
		panic("jsontext: invalid nil io.Reader")
	}
	return &Decoder{r: r}
}

// UseNumber causes the Decoder to unmarshal a number into an
// interface value as a [Number] instead of as a float64.
func (dec *Decoder) UseNumber() { dec.useNumber = true }

// DisallowUnknownFields causes the Decoder to return an error when the destination
// is a struct and the input contains object keys which do not match any
// non-ignored, exported fields in the destination.
func (dec *Decoder) DisallowUnknownFields() { dec.disallowUnknownFields = true }

// Decode reads the next JSON-encoded value from its
// input and stores it in the value pointed to by v.
//
// See the documentation for [Unmarshal] for details about
// the conversion of JSON into a Go value.
func (dec *Decoder) Decode(v any) error {
	if dec.err != nil {
		return dec.err
	}
	b, err := dec.readValue()
	if err != nil {
		dec.err = err
		if err.Error() == unexpectedEnd {
			// NOTE: Decode has always been inconsistent with Unmarshal
			// with regard to the exact error value for truncated input.
			dec.err = io.ErrUnexpectedEOF
		}
		return dec.err
	}
	dec.hadPeeked = false
	dec.hadEOF = false
	if !dec.useNumber && !dec.disallowUnknownFields && goesmErrors && fastUnmarshal(b, v) {
		return nil
	}
	if jsonV2() {
		return decodeV2(b, v, dec.useNumber, dec.disallowUnknownFields)
	}
	return decodeLegacy(b, v, dec.useNumber, dec.disallowUnknownFields)
}

// Buffered returns a reader of the data remaining in the unread buffer,
// which may contain zero or more bytes.
// This is the data already consumed from the input [io.Reader],
// but not yet read by a [Decoder.Decode] or [Decoder.Token] call.
// It may contain bytes that do not form valid JSON as it has not yet
// been validated according to the JSON grammar.
// The exact amount of buffered data is an implementation detail
// of the Decoder and may change over time.
//
// It is the caller's responsibility to concatenate this buffer with
// the remainder of the input Reader to obtain the full sequence
// of bytes after the last decoded JSON value.
//
// The reader is valid until the next call to [Decoder.Decode] or [Decoder.Token].
func (dec *Decoder) Buffered() io.Reader {
	return bytes.NewReader(dec.buf[dec.pos:])
}

// ---- reading the input ----

// errTruncated is fetch's error at the end of the input.
var errTruncated = errors.New(unexpectedEnd)

const unexpectedEnd = "unexpected end of JSON input"

// fetch reads at least one byte more, as jsontext's decoder does: into the
// rest of the buffer, once what was decoded is moved out of it, or into a
// larger one. It is the only function here that waits for the input.
func (dec *Decoder) fetch() error {
	if cap(dec.buf) == 0 {
		dec.buf = make([]byte, 0, 64)
	}
	const maxBufferSize = 4 << 10
	n := cap(dec.buf)
	if n <= maxBufferSize/2 && int64(n) < (dec.base+int64(dec.pos))/2 || dec.pos == 0 && len(dec.buf) >= 3*n/4 {
		dec.buf = append(make([]byte, 0, 2*n), dec.buf[dec.pos:]...)
	} else {
		dec.buf = dec.buf[:copy(dec.buf[:n], dec.buf[dec.pos:])]
	}
	dec.base += int64(dec.pos)
	dec.pos = 0
	for {
		n, err := dec.r.Read(dec.buf[len(dec.buf):cap(dec.buf)])
		switch {
		case n > 0:
			dec.buf = dec.buf[:len(dec.buf)+n]
			return nil // ignore errors if any bytes are read
		case err == io.EOF:
			return errTruncated
		case err != nil:
			return &readError{err}
		}
	}
}

// A readError is an error of the Reader, which Go returns as it is.
type readError struct{ err error }

func (e *readError) Error() string { return e.err.Error() }

// more fetches more input while buf[pos:] is being read, and returns where
// pos is in buf after that.
func (dec *Decoder) more(pos int) (int, error) {
	pos -= dec.pos
	err := dec.fetch()
	return pos + dec.pos, err
}

// space returns the position of the first byte from pos on that is not
// white space.
func (dec *Decoder) space(pos int) (int, error) {
	for {
		for pos < len(dec.buf) && isSpace(dec.buf[pos]) {
			pos++
		}
		if pos < len(dec.buf) {
			return pos, nil
		}
		var err error
		if pos, err = dec.more(pos); err != nil {
			return pos, err
		}
	}
}

// next returns the position of the next token, after the comma or colon
// before it.
func (dec *Decoder) next() (int, error) {
	pos, err := dec.space(dec.pos)
	if err != nil {
		if err == errTruncated && len(dec.open) == 0 {
			return pos, io.EOF
		}
		return pos, dec.failed(err, pos)
	}
	var delim byte
	if c := dec.buf[pos]; c == ':' || c == ',' {
		delim = c
		if pos, err = dec.space(pos + 1); err != nil {
			// A string may always be next.
			if dec.delim('"') != delim {
				return pos, dec.delimError('"')
			}
			return pos, dec.failed(err, pos)
		}
	}
	if c := dec.buf[pos]; dec.delim(c) != delim {
		return pos, dec.delimError(c)
	}
	return pos, nil
}

// delim returns the comma or colon that belongs before a token starting
// with next, or 0.
func (dec *Decoder) delim(next byte) byte {
	if len(dec.open) == 0 {
		return 0
	}
	switch in := dec.open[len(dec.open)-1]; {
	case in.kind == '{' && in.n%2 == 1:
		return ':'
	case in.n > 0 && next != ']' && next != '}':
		return ','
	}
	return 0
}

// wantsName reports whether the name of an object member is next.
func (dec *Decoder) wantsName() bool {
	if len(dec.open) == 0 {
		return false
	}
	in := dec.open[len(dec.open)-1]
	return in.kind == '{' && in.n%2 == 0
}

// count records that a name, value or element was read.
func (dec *Decoder) count() {
	if len(dec.open) > 0 {
		dec.open[len(dec.open)-1].n++
	}
}

// readValue returns the next value.
func (dec *Decoder) readValue() ([]byte, error) {
	pos, err := dec.next()
	if err != nil {
		return nil, err
	}
	c := dec.buf[pos]
	if len(dec.open) > 0 && (c == ']' || c == '}') && c != dec.open[len(dec.open)-1].kind+2 {
		return nil, dec.mismatch(pos)
	}
	pos, end, err := dec.scan(pos)
	if err != nil {
		return nil, err
	}
	if dec.wantsName() && c != '"' {
		return nil, dec.structError("object member name must be a string", pos)
	}
	dec.count()
	dec.pos = end
	return dec.buf[pos:end:end], nil
}

// scan returns where the value at buf[pos:] starts and ends once buf has
// all of it.
func (dec *Decoder) scan(pos int) (start, end int, err error) {
	s := valueScan{depth: len(dec.open)}
	end = pos
	for {
		end = s.scan(dec.buf, end)
		switch s.state {
		case valueDone:
			return pos, end, nil
		case valueBad:
			return pos, end, dec.syntaxError("", pos)
		case valueTooDeep:
			return pos, end, dec.structError("exceeded max depth", end)
		}
		n := end - pos
		pos, err = dec.more(pos)
		end = pos + n
		if err != nil {
			if err == errTruncated && s.numberEnds() {
				return pos, end, nil
			}
			return pos, end, dec.failed(err, end)
		}
	}
}

// ---- errors ----

// failed returns the error for err, fetch's error at buf[pos].
func (dec *Decoder) failed(err error, pos int) error {
	if r, ok := err.(*readError); ok {
		return r.err
	}
	return &SyntaxError{msg: unexpectedEnd, Offset: dec.base + int64(pos)}
}

// syntaxError returns the error for buf[pos:] after the JSON text before.
func (dec *Decoder) syntaxError(before string, pos int) error {
	msg, offset := syntaxError(append([]byte(before), dec.buf[pos:]...))
	return &SyntaxError{msg: msg, Offset: dec.base + int64(pos+offset-len(before))}
}

// structError returns an error for the token at pos, which is valid but not
// there.
func (dec *Decoder) structError(msg string, pos int) error {
	return &SyntaxError{msg: msg, Offset: dec.base + int64(pos) + 1}
}

// delimError returns the error for the wrong comma or colon, or none, before
// a token starting with next.
func (dec *Decoder) delimError(next byte) error {
	before := ""
	switch dec.delim(next) {
	case ':':
		before = `{""`
	case ',':
		before = dec.afterValue()
	}
	pos := dec.pos
	for isSpace(dec.buf[pos]) {
		pos++
	}
	return dec.syntaxError(before, pos)
}

// afterValue returns JSON text that ends after a value in an array or object
// like the innermost open one.
func (dec *Decoder) afterValue() string {
	if dec.open[len(dec.open)-1].kind == '{' {
		return `{"":""`
	}
	return `[""`
}

// mismatch returns the error for the ] or } at pos, which does not end the
// innermost open array or object.
func (dec *Decoder) mismatch(pos int) error {
	before := ""
	if len(dec.open) > 0 && dec.open[len(dec.open)-1].n > 0 {
		before = dec.afterValue()
	}
	return dec.syntaxError(before, pos)
}

// ---- the end of a value ----

// A valueScan finds the end of a value whose text arrives in pieces,
// checking its syntax.
type valueScan struct {
	state byte
	name  bool   // the string being read is a name
	rest  string // of the literal being read
	open  []byte // the first bytes of the open arrays and objects in the value
	depth int    // how many are open around it
}

// What a valueScan reads next.
const (
	valueStart   = iota
	arrayStart   // a value or ]
	objectStart  // a name or }
	nameStart    // a name
	nameEnd      // a colon
	valueEnd     // a comma, ] or }
	inString     // the rest of a string
	inEscape     // what follows \ in a string
	inHex        // the 4 digits after \u
	inHex2       // 3 of them
	inHex3       // 2
	inHex4       // the last
	inLiteral    // the rest of null, true or false
	afterMinus   // the first digit of a number
	afterZero    // what may follow the first digit 0
	inInteger    // more digits of the integer part
	afterDot     // the first digit after the decimal point
	inFraction   // more of them
	afterE       // the sign of the exponent, or a digit
	afterSign    // the first digit of the exponent
	inExponent   // more of them
	valueDone    // nothing
	valueBad     // it is not JSON
	valueTooDeep // it has too many arrays and objects in each other
)

// numberEnds reports whether the value is a number that is complete if the
// input ends here.
func (s *valueScan) numberEnds() bool {
	switch s.state {
	case afterZero, inInteger, inFraction, inExponent:
		return len(s.open) == 0
	}
	return false
}

// scan reads data from i on, and returns the end of the value if it has it
// (valueDone), the position of what is wrong, or len(data).
func (s *valueScan) scan(data []byte, i int) int {
	state := s.state
	for i < len(data) {
		c := data[i]
		switch state {
		case valueStart, arrayStart:
			switch {
			case c == '"':
				state = inString
				s.name = false
			case c == '{' || c == '[':
				if len(s.open)+s.depth == maxNestingDepth {
					s.state = valueTooDeep
					return i
				}
				s.open = append(s.open, c)
				state = arrayStart
				if c == '{' {
					state = objectStart
				}
			case isSpace(c):
			case c == '-':
				state = afterMinus
			case c == '0':
				state = afterZero
			case c >= '1' && c <= '9':
				state = inInteger
			case c == 'n':
				state, s.rest = inLiteral, "ull"
			case c == 't':
				state, s.rest = inLiteral, "rue"
			case c == 'f':
				state, s.rest = inLiteral, "alse"
			case c == ']' && state == arrayStart:
				state = s.closed()
			default:
				state = valueBad
			}
		case objectStart, nameStart:
			switch {
			case c == '"':
				state = inString
				s.name = true
			case isSpace(c):
			case c == '}' && state == objectStart:
				state = s.closed()
			default:
				state = valueBad
			}
		case nameEnd:
			switch {
			case c == ':':
				state = valueStart
			case !isSpace(c):
				state = valueBad
			}
		case valueEnd:
			in := s.open[len(s.open)-1]
			switch {
			case c == ',':
				state = valueStart
				if in == '{' {
					state = nameStart
				}
			case c == in+2: // ] or }
				state = s.closed()
			case !isSpace(c):
				state = valueBad
			}
		case inString:
			for c != '"' && c != '\\' && c >= ' ' {
				if i++; i == len(data) {
					s.state = inString
					return i
				}
				c = data[i]
			}
			switch {
			case c == '\\':
				state = inEscape
			case c < ' ':
				state = valueBad
			case s.name:
				state = nameEnd
			default:
				state = s.ended()
			}
		case inEscape:
			switch c {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				state = inString
			case 'u':
				state = inHex
			default:
				state = valueBad
			}
		case inHex, inHex2, inHex3, inHex4:
			switch {
			case !(c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'f'):
				state = valueBad
			case state == inHex4:
				state = inString
			default:
				state++
			}
		case inLiteral:
			if c != s.rest[0] {
				state = valueBad
			} else if s.rest = s.rest[1:]; s.rest == "" {
				state = s.ended()
			}
		default: // a number
			digit := c >= '0' && c <= '9'
			switch {
			case digit && state != afterZero:
				switch state {
				case afterMinus:
					state = inInteger
					if c == '0' {
						state = afterZero
					}
				case afterDot:
					state = inFraction
				case afterE, afterSign:
					state = inExponent
				}
			case state == afterMinus || state == afterDot || state == afterSign:
				state = valueBad
			case state == afterE:
				state = afterSign
				if c != '+' && c != '-' {
					state = valueBad
				}
			case c == '.' && (state == afterZero || state == inInteger):
				state = afterDot
			case c|0x20 == 'e' && state != inExponent:
				state = afterE
			default:
				state = s.ended()
				i-- // c is not part of the number
			}
		}
		if state == valueBad {
			break
		}
		i++
		if state == valueDone {
			break
		}
	}
	s.state = state
	return i
}

// ended returns what is next after a value.
func (s *valueScan) ended() byte {
	if len(s.open) == 0 {
		return valueDone
	}
	return valueEnd
}

// closed ends the innermost array or object, and returns what is next.
func (s *valueScan) closed() byte {
	s.open = s.open[:len(s.open)-1]
	return s.ended()
}

// An Encoder writes JSON values to an output stream.
type Encoder struct {
	w            io.Writer
	keepHTML     bool // SetEscapeHTML(false)
	err          error
	indentBuf    bytes.Buffer
	indentPrefix string
	indentValue  string
}

// NewEncoder returns a new encoder that writes to w.
func NewEncoder(w io.Writer) *Encoder { return &Encoder{w: w} }

// Encode writes the JSON encoding of v to the stream,
// followed by a newline character.
//
// See the documentation for [Marshal] for details about the
// conversion of Go values to JSON.
func (enc *Encoder) Encode(v any) error {
	if enc.err != nil {
		return enc.err
	}
	b := fastEncode(v, !enc.keepHTML)
	if b == nil {
		var err error
		if jsonV2() {
			b, err = marshalV2(v, !enc.keepHTML)
		} else {
			b, err = marshalLegacy(v, !enc.keepHTML)
		}
		if err != nil {
			return err
		}
	}
	if len(enc.indentPrefix)+len(enc.indentValue) > 0 {
		enc.indentBuf.Reset()
		if err := Indent(&enc.indentBuf, b, enc.indentPrefix, enc.indentValue); err != nil {
			return err
		}
		b = enc.indentBuf.Bytes()
	}
	b = append(b, '\n')

	if _, err := enc.w.Write(b); err != nil {
		enc.err = err
		return err
	}
	return nil
}

// fastEncode is Marshal(v) for the values the runtime encodes, without
// escaping <, > and & unless escapeHTML is set, or nil.
func fastEncode(v any, escapeHTML bool) []byte

// SetIndent instructs the encoder to format each subsequent encoded
// value as if indented by the package-level function Indent(dst, src, prefix, indent).
// Calling SetIndent("", "") disables indentation.
func (enc *Encoder) SetIndent(prefix, indent string) {
	enc.indentPrefix = prefix
	enc.indentValue = indent
}

// SetEscapeHTML specifies whether problematic HTML characters
// should be escaped inside JSON quoted strings.
// The default behavior is to escape &, <, and > to \u0026, \u003c, and \u003e
// to avoid certain safety problems that can arise when embedding JSON in HTML.
//
// In non-HTML settings where the escaping interferes with the readability
// of the output, SetEscapeHTML(false) disables this behavior.
func (enc *Encoder) SetEscapeHTML(on bool) { enc.keepHTML = !on }

// RawMessage is a raw encoded JSON value.
// It implements [Marshaler] and [Unmarshaler] and can
// be used to delay JSON decoding or precompute a JSON encoding.
type RawMessage = jsontext.Value

// A Token holds a value of one of these types:
//
//   - [Delim], for the four JSON delimiters [ ] { }
//   - bool, for JSON booleans
//   - float64, for JSON numbers
//   - [Number], for JSON numbers
//   - string, for JSON string literals
//   - nil, for JSON null
type Token any

// A Delim is a JSON array or object delimiter, one of [ ] { or }.
type Delim rune

func (d Delim) String() string {
	return string(d)
}

// Token returns the next JSON token in the input stream.
// At the end of the input stream, Token returns nil, [io.EOF].
//
// Token guarantees that the delimiters [ ] { } it returns are
// properly nested and matched: if Token encounters an unexpected
// delimiter in the input, it will return an error.
//
// The input stream consists of basic JSON values—bool, string,
// number, and null—along with delimiters [ ] { } of type [Delim]
// to mark the start and end of arrays and objects.
// Commas and colons are elided.
func (dec *Decoder) Token() (Token, error) {
	if dec.err != nil {
		return nil, dec.err
	}
	b, err := dec.readToken()
	if err != nil {
		// Historically, v1 would report just [io.EOF] if
		// the stream is a prefix of a valid JSON value.
		// It reports an unwrapped [io.ErrUnexpectedEOF] if
		// truncated within a JSON token such as a literal, number, or string.
		if e, ok := err.(*SyntaxError); ok && e.msg == unexpectedEnd {
			if len(bytes.Trim(dec.buf[dec.pos:], " \r\n\t,:")) == 0 {
				dec.hadEOF = true
				return nil, io.EOF
			}
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}
	dec.hadPeeked = false
	dec.hadEOF = false
	switch b[0] {
	case 'n':
		return nil, nil
	case 'f':
		return false, nil
	case 't':
		return true, nil
	case '"':
		s, _ := unquote(b)
		return s, nil
	case '{', '}', '[', ']':
		return Delim(b[0]), nil
	}
	if dec.useNumber {
		return Number(b), nil
	}
	v, err := strconv.ParseFloat(string(b), 64)
	if err != nil {
		return nil, &UnmarshalTypeError{Value: "number " + string(b), Type: reflect.TypeFor[float64](), Offset: dec.InputOffset()}
	}
	return v, nil
}

// readToken returns the text of the next token.
func (dec *Decoder) readToken() ([]byte, error) {
	pos, err := dec.next()
	if err != nil {
		return nil, err
	}
	c, end := dec.buf[pos], pos+1
	switch c {
	case '{', '[':
		if dec.wantsName() {
			return nil, dec.structError("object member name must be a string", pos)
		}
		if len(dec.open) == maxNestingDepth {
			return nil, dec.structError("exceeded max depth", pos)
		}
		dec.count()
		dec.open = append(dec.open, container{kind: c})
	case ']', '}':
		if len(dec.open) == 0 || dec.open[len(dec.open)-1].kind != c-2 {
			return nil, dec.mismatch(pos)
		}
		if in := dec.open[len(dec.open)-1]; c == '}' && in.n%2 == 1 {
			return nil, dec.structError("missing value after object key", pos)
		}
		dec.open = dec.open[:len(dec.open)-1]
	default:
		if pos, end, err = dec.scan(pos); err != nil {
			return nil, err
		}
		if dec.wantsName() && c != '"' {
			return nil, dec.structError("object member name must be a string", pos)
		}
		dec.count()
	}
	dec.pos = end
	return dec.buf[pos:end], nil
}

// More reports whether there is another element in the
// current array or object being parsed.
func (dec *Decoder) More() bool {
	dec.hadPeeked = true
	pos, err := dec.next()
	if err == nil {
		switch c := dec.buf[pos]; c {
		case '{', '[', '"', 'n', 't', 'f', '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
			return true
		case ']', '}':
			return false
		}
		err = dec.syntaxError("", pos)
	}
	if dec.err == nil {
		dec.err = err
	}
	return dec.err != io.EOF
}

// InputOffset returns the input stream byte offset of the current decoder position.
// The offset gives the location of the end of the most recently returned token
// and the beginning of the next token.
func (dec *Decoder) InputOffset() int64 {
	offset := dec.base + int64(dec.pos)
	if dec.hadPeeked || dec.hadEOF {
		// Historically, InputOffset reported the location of
		// the end of the most recently returned token
		// unless [Decoder.More] is called, in which case, it reported
		// the beginning of the next token.
		unread := dec.buf[dec.pos:]
		trailing := bytes.TrimLeft(unread, " \n\r\t")
		if len(trailing) > 0 {
			offset += int64(len(unread) - len(trailing))

			// If [Decoder.Token] had encountered [io.EOF],
			// then it also includes the upcoming comma or colon.
			if dec.hadEOF && (trailing[0] == ',' || trailing[0] == ':') {
				offset++
			}
		}
	}
	return offset
}
