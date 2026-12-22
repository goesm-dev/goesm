// Command jsonformat formats JSON text and changed copies of it with
// json.Compact, json.Indent and json.MarshalIndent, and prints the results
// and errors. goesm formats with encoding/json's own scanner (the patch of
// v2_indent.go), Go with json v2's encoder.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math/rand"
	"strings"
)

var texts = []string{
	`{ "a" : [ 1 , 2.5e+3 , -0 ] , "b" : { "x" : null } , "c" : "q\u00e9\n\\ \ud83d\ude00" , "a" : true , "d":false }`,
	`[]`, `{}`, " [ [ ] , { } ] \n\t", `"abc"`, `-12.50E-7`, ` null `, "\"\xff\xc3\"", `"\ud800"`, "\"<>&\u2028\"",
	`[1,2,3]`, `{"k":"v","k2":[{"z":[]}]}`, `tru`, ``, ` `, `{ "日本" : "語 語" }`,
}

var styles = [][2]string{{"", ""}, {"", "  "}, {"\t", " "}, {">", "\t"}, {"é", "--"}, {"\n", " \n"}}

func describe(err error) string {
	if serr, ok := err.(*json.SyntaxError); ok {
		return fmt.Sprintf("%v at %d", serr, serr.Offset)
	}
	return fmt.Sprintf("%T %v", err, err)
}

// format formats in with style, and returns the texts and errors.
func format(in []byte, style [2]string) string {
	c, i := bytes.NewBufferString("compact: "), bytes.NewBufferString("indent: ")
	cerr := json.Compact(c, in)
	ierr := json.Indent(i, in, style[0], style[1])
	return fmt.Sprintf("%q %s %q %s", c, describe(cerr), i, describe(ierr))
}

func main() {
	for i, text := range texts {
		for n := range len(text) + 1 {
			fmt.Printf("%q %s\n", text[:n], format([]byte(text[:n]), styles[(i+n)%len(styles)]))
		}
	}

	// Changed texts: every 100th in full, all of them in a hash.
	const chars = "{}[],:\"\\ \n\t0123456789.eE+-truefalsn/ub\x00\x1f\x7f\xff\xc3\xa9"
	r := rand.New(rand.NewSource(1))
	h := fnv.New64a()
	for i := range 6000 {
		in := []byte(texts[r.Intn(len(texts))])
		for range 1 + r.Intn(3) {
			at, c := r.Intn(len(in)+1), chars[r.Intn(len(chars))]
			switch op := r.Intn(4); {
			case op == 0 && at < len(in):
				in[at] = c
			case op == 1 && at < len(in):
				in = append(in[:at], in[at+1:]...)
			case op == 2:
				in = in[:at]
			default:
				in = append(in[:at], append([]byte{c}, in[at:]...)...)
			}
		}
		out := format(in, styles[i%len(styles)])
		h.Write([]byte(out))
		if i%100 == 0 {
			fmt.Printf("%q %s %x\n", in, out, h.Sum64())
		}
	}
	fmt.Printf("%x\n", h.Sum64())

	for _, depth := range []int{10000, 10001} {
		for _, in := range []string{
			strings.Repeat("[", depth) + strings.Repeat("]", depth),
			strings.Repeat(`{"":`, depth) + "1" + strings.Repeat("}", depth),
		} {
			var b bytes.Buffer
			err := json.Compact(&b, []byte(in))
			fmt.Println(depth, b.Len(), describe(err))
			b.Reset()
			err = json.Indent(&b, []byte(in), "", "")
			fmt.Println(depth, b.Len(), describe(err))
		}
	}

	for _, style := range styles {
		b, err := json.MarshalIndent(map[string]any{"a": []any{}, "b": []int{1, 2}, "c": map[string]int{}, "<": "\u2028>"}, style[0], style[1])
		fmt.Printf("%q %v\n", b, err)
	}
	// The same errors in the output of a MarshalJSON method.
	for _, in := range []string{`[1 2]`, `[-1.5e+`, ``, `{"a"}`, ` tru `, `"\x"`} {
		raw := json.RawMessage(in)
		for _, v := range []any{raw, []any{1, &raw}, map[string]any{"k<": []json.RawMessage{raw}}, struct{ A, B any }{1, raw}} {
			_, err := json.MarshalIndent(v, "", " ")
			var serr *json.SyntaxError
			fmt.Println(err, errors.As(err, &serr), serr.Offset)
		}
	}
}
