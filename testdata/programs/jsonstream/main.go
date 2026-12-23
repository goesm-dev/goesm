// json.Decoder and json.Encoder (goesm's patch of encoding/json's
// v2_stream.go): the tokens, values, offsets and errors for valid and broken
// input that arrives in pieces.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"strings"
	"time"
)

// pieces reads s in pieces of n bytes, and returns err at the end.
type pieces struct {
	s   string
	n   int
	err error
}

func (p *pieces) Read(b []byte) (int, error) {
	if p.s == "" {
		return 0, p.err
	}
	n := copy(b, p.s[:min(p.n, len(p.s))])
	p.s = p.s[n:]
	return n, nil
}

func describe(err error) string {
	var syn *json.SyntaxError
	var typ *json.UnmarshalTypeError
	switch {
	case err == nil:
		return "ok"
	case err == io.EOF:
		return "EOF"
	case err == io.ErrUnexpectedEOF:
		return "unexpected EOF"
	case errors.As(err, &syn):
		return fmt.Sprintf("syntax error at %d: %v", syn.Offset, err)
	case errors.As(err, &typ):
		return fmt.Sprintf("type error at %d in %q: %v", typ.Offset, typ.Field, err)
	}
	return fmt.Sprintf("%T %v", err, err)
}

var broken = errors.New("broken pipe")

var texts = []string{
	``, ` `, `1`, ` 12 34 `, `"a" "b"`, `null true false`, `[]`, `{}`, `[1,2,3]`,
	`{"a":1,"b":[true,null,{"c":"d"}],"e":{}} [4] 5`,
	`{"text":"\u00e9\ud83d\ude00\ud800 <é> \n\"","n":-1.5e+3,"zero":0,"big":1e999}`,
	`[1 2]`, `[1,]`, `[,1]`, `[1`, `[1,`, `["a`, `["a\`, `["a\u12`, `{`, `{"a"`, `{"a":`, `{"a":1`, `{"a":1,`,
	`{"a" 1}`, `{"a":1 "b":2}`, `{"a":1,}`, `{,}`, `{1:2}`, `{"a":1]`, `[1}`, `]`, `}`, `:`, `,`, `1,2`, `1 : 2`,
	`{"a":}`, `{"a"}`, `{"a":1}}`, `[[1],[2,[3]]]]`, `nul`, `nulx`, `tru `, `falsy`, `[nul]`, `-`, `-x`, `01`, `1.`, `1.x`, `1e`, `1e+`, `1ex`, `0x1`,
	"\"a\nb\"", `"\q"`, `"\u12g4"`, `"\u12`, "\"\xff\xc3\"", `é`, "\xff", `[é]`, `{"a":é}`, `{é`, `{"a":1 é`, `[1 é`,
	`  {  "a"  :  [ 1 , 2 ]  ,  "b" : "c" }  `, `{null:1}`, `{[]:1}`, `{{}:1}`, `[1:2]`, `{"a",1}`, `{"a":1:2}`,
	`[{"a":[{"b":[1,{"c":null}]}]},"` + strings.Repeat("long ", 60) + `",` + strings.Repeat("7", 80) + `]`,
}

// step does operation op with dec.
func step(dec *json.Decoder, op int) (string, error) {
	switch op {
	case 0:
		tok, err := dec.Token()
		return fmt.Sprintf("token %T %v", tok, tok), err
	case 1:
		var v any
		err := dec.Decode(&v)
		return fmt.Sprintf("value %T %v", v, v), err
	case 2:
		return fmt.Sprintf("more %v", dec.More()), nil
	case 3:
		var v json.RawMessage
		err := dec.Decode(&v)
		return fmt.Sprintf("raw %s", v), err
	case 4:
		var v struct{ A int }
		err := dec.Decode(&v)
		return fmt.Sprintf("struct %v", v), err
	}
	rest, _ := io.ReadAll(dec.Buffered())
	return fmt.Sprintf("buffered %q", rest), nil
}

func trace(text string, n int, end error, setup func(*json.Decoder), op func(i int) int) {
	dec := json.NewDecoder(&pieces{text, n, end})
	setup(dec)
	failed := 0
	for i := 0; i < 60 && failed < 3; i++ {
		s, err := step(dec, op(i))
		if err != nil {
			failed++
		}
		fmt.Println(" ", s, describe(err), dec.InputOffset())
	}
}

func plain(*json.Decoder) {}

func streams() {
	for _, text := range texts {
		for _, n := range []int{1, 5, 1000} {
			short := text
			if len(short) > 100 {
				short = short[:100]
			}
			fmt.Printf("tokens of %q by %d\n", short, n)
			trace(text, n, io.EOF, plain, func(int) int { return 0 })
			fmt.Printf("values of %q by %d\n", short, n)
			trace(text, n, io.EOF, plain, func(int) int { return 1 })
			fmt.Printf("more of %q by %d\n", short, n)
			trace(text, n, broken, plain, func(i int) int { return []int{2, 0}[i%2] })
			trace(text, n, io.ErrUnexpectedEOF, plain, func(i int) int { return []int{0, 2, 1}[i%3] })
			trace(text, n, io.EOF, func(d *json.Decoder) { d.UseNumber(); d.DisallowUnknownFields() }, func(i int) int { return []int{0, 5, 4, 2, 3}[i%5] })
		}
	}
}

// random mixes the operations and changes the texts.
func random(seed int64, count int) {
	r := rand.New(rand.NewSource(seed))
	for range count {
		text := texts[r.Intn(len(texts))] + []string{"", " ", ",", "]", "\n"}[r.Intn(5)] + texts[r.Intn(len(texts))]
		if b := []byte(text); len(b) > 0 && r.Intn(2) == 0 {
			b[r.Intn(len(b))] = `[]{}:,"\0 1ntf-.eu`[r.Intn(18)]
			text = string(b)
		}
		n := 1 + r.Intn(40)
		fmt.Printf("random %q by %d\n", text, n)
		trace(text, n, io.EOF, plain, func(int) int { return []int{0, 0, 0, 1, 2, 2, 3, 4, 5}[r.Intn(9)] })
	}
}

func deep() {
	for _, n := range []int{9999, 10000, 10001} {
		for _, c := range []string{"[", `{"a":`} {
			text := strings.Repeat(c, n) + "1"
			dec := json.NewDecoder(strings.NewReader(text))
			var v any
			fmt.Println("deep", n, describe(dec.Decode(&v)))
			dec = json.NewDecoder(strings.NewReader(text))
			var err error
			for err == nil {
				_, err = dec.Token()
			}
			fmt.Println(describe(err), dec.InputOffset())
			dec = json.NewDecoder(strings.NewReader(text))
			for range 10 {
				dec.Token()
			}
			fmt.Println(describe(dec.Decode(&v)), dec.InputOffset())
		}
	}
}

type shout string

func (s shout) MarshalJSON() ([]byte, error) {
	if s == "" {
		return nil, errors.New("nothing to shout")
	}
	return []byte(`{ "shout" : "` + strings.ToUpper(string(s)) + `!" }`), nil
}

func (s *shout) UnmarshalJSON(b []byte) error {
	*s = shout(strings.ToLower(string(b)))
	return nil
}

type entry struct {
	Name  string          `json:"name"`
	When  time.Time       `json:"when"`
	Shout shout           `json:"shout"`
	Raw   json.RawMessage `json:"raw,omitempty"`
	Tags  map[string]any  `json:"tags,omitempty"`
}

func types() {
	text := `{"name":"a<b>","when":"2026-12-22T01:02:03Z","shout":{"X":1},"raw":[1, 2],"tags":{"k":[1.5]}}
{"name":5,"when":"yesterday"} {"other":1,"name":"c"}
{"name":"d","tags":[]}`
	for _, strict := range []bool{false, true} {
		dec := json.NewDecoder(&pieces{text, 9, io.EOF})
		if strict {
			dec.DisallowUnknownFields()
			dec.UseNumber()
		}
		for range 5 {
			var e entry
			err := dec.Decode(&e)
			fmt.Printf("%+v %s\n", e, describe(err))
		}
	}
	fmt.Println(describe(json.NewDecoder(strings.NewReader("1 2")).Decode(nil)))
	fmt.Println(describe(json.NewDecoder(strings.NewReader("{")).Decode(nil)))
	func() {
		defer func() { fmt.Println(recover()) }()
		json.NewDecoder(nil)
	}()
}

type limited struct {
	bytes.Buffer
	left int
}

func (l *limited) Write(b []byte) (int, error) {
	if l.left--; l.left < 0 {
		return 0, broken
	}
	return l.Buffer.Write(b)
}

func encode() {
	values := []any{
		1, "a<b>&\u2028", []any{nil, true, "x"}, map[string]any{"b": 1, "a": []int{}},
		entry{Name: "<n>", Shout: "hi & \u2028 <bye>", Raw: json.RawMessage("[ 1, \"<\u2028>\" ]")},
		&entry{Shout: ""}, make(chan int), json.RawMessage("[1,"), json.RawMessage(" [ 1 ] "), struct{ F func() }{},
	}
	for _, html := range []bool{true, false} {
		for _, indent := range []string{"", "  "} {
			var b strings.Builder
			enc := json.NewEncoder(&b)
			enc.SetEscapeHTML(html)
			enc.SetIndent("", indent)
			for _, v := range values {
				if err := enc.Encode(v); err != nil {
					fmt.Fprintf(&b, "%T %v\n", err, err)
				}
			}
			fmt.Print(b.String())
		}
	}
	l := &limited{left: 2}
	enc := json.NewEncoder(l)
	for i := range 4 {
		fmt.Println(enc.Encode(i), l.Len())
	}
}

// waiting reads from a pipe whose writer waits between the pieces.
func waiting() {
	r, w := io.Pipe()
	go func() {
		for _, s := range []string{`{"name":"on`, `e"}{"na`, `me":"two"} [1`, `,2`, `]`} {
			time.Sleep(time.Millisecond)
			io.WriteString(w, s)
		}
		w.Close()
	}()
	dec := json.NewDecoder(r)
	for {
		var v any
		err := dec.Decode(&v)
		fmt.Println(v, describe(err))
		if err != nil {
			return
		}
	}
}

func main() {
	streams()
	random(1, 150)
	deep()
	types()
	encode()
	format()
	waiting()
}

// format compacts and indents the texts and changes of a longer one.
func format() {
	long := ` {"a" : [1, 2,{ }, [ ] ] , "b":null, "c" : "<é\u00e9\" > ` + "\u2028" + `"} ` + "\n"
	r := rand.New(rand.NewSource(2))
	all := append([]string{long, "[-1.5e+", "[-", " 12.", `{"a":1e`, " [ "}, texts...)
	for range 200 {
		b := []byte(long)
		b[r.Intn(len(b))] = `[]{}:,"\0 1ntf-.eu`[r.Intn(18)]
		all = append(all, string(b))
	}
	for _, text := range all {
		var c, i, h bytes.Buffer
		c.WriteString("> ")
		fmt.Printf("%s %q\n", describe(json.Compact(&c, []byte(text))), c.String())
		fmt.Printf("%s %q\n", describe(json.Indent(&i, []byte(text), "", "  ")), i.String())
		i.Reset()
		fmt.Printf("%s %q\n", describe(json.Indent(&i, []byte(text), "#", "--")), i.String())
		json.HTMLEscape(&h, []byte(text))
		fmt.Printf("%q %v\n", h.String(), json.Valid([]byte(text)))
	}
	b, err := json.MarshalIndent(map[string]any{"list": []int{1, 2}, "none": []int{}, "raw": json.RawMessage(`{"x": [ ]}`)}, ">", "\t")
	fmt.Printf("%s %v\n", b, err)
}
