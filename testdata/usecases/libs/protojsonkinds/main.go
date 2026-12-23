// Command protojsonkinds encodes random messages with every kind of field to
// JSON, decodes the JSON again, and decodes JSON broken in random places.
// goesm encodes and decodes generated messages in its runtime and leaves
// what that does not cover, errors included, to protojson's own code
// (runtime/src/protojson.ts), so both must give what protojson gives
// natively. It prints a hash of the results of each part. In the
// environment, VERBOSE=1 prints the results, COUNT is the number of random
// messages of each type, and PLAIN=1 leaves the random messages out.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
	kindsv1 "usecases/gen/kinds/v1"
	"usecases/libs/protorandom"
)

// text is b, JSON of protojson, whose spaces after commas depend on the hash
// of the binary, without them.
func text(b []byte) string {
	var out bytes.Buffer
	if err := json.Compact(&out, b); err != nil {
		return "invalid JSON: " + err.Error() + ": " + string(b)
	}
	return out.String()
}

var optionSets = []protojson.MarshalOptions{
	{},
	{UseProtoNames: true},
	{UseEnumNumbers: true},
	{EmitUnpopulated: true},
	{EmitDefaultValues: true, AllowPartial: true},
	{Multiline: true},
}

var snippets = []string{
	"null", "true", "false", "0", "-0", "1", "1.0", "1e2", "-1", "1.5", "01", "1e400", "2147483648", "9007199254740993", "18446744073709551616", `""`, `"1"`, `" 1"`, `"1.0"`, `"abc"`,
	`"NaN"`, `"Infinity"`, `"-Infinity"`, "[]", "{}", "[null]", `{"a":1}`, ",", ":", "[", "]", "{", "}", `"`, " ", "\n", "\t", "\x01", "\xff", `\u0041`, `\ud83c\udf89`, `\ud800`, `\q`,
	`"COLOR_BLUE"`, `"COLOR_NONE"`, `"2024-02-29T23:59:59.5Z"`, `"2023-02-29T00:00:00Z"`, `"2024-01-01T00:00:00+09:00"`, `"2024-01-01T00:00:00.1234567891Z"`, `"0001-01-01T00:00:00+01:00"`, `"1.5s"`,
	`"-.5s"`, `"1.s"`, `"+3s"`, `"fooBar,baz"`, `"foo_bar"`, `"unknown":[{"x":"\n"},1.5e3,null],`, `"[kinds.v1.ext_text]":"x",`, `"@type":"x",`, `"AQI"`, `"AQI="`, `"_-8="`, `"+/8"`, `"A"`, "1.40129846432481707e-45", "16777217", "0.1",
}

// broken returns in with one to three random edits.
func broken(in string) string {
	for range 1 + protorandom.Rnd.IntN(3) {
		if in == "" {
			return in
		}
		i := protorandom.Rnd.IntN(len(in))
		switch protorandom.Rnd.IntN(5) {
		case 0: // drop some bytes
			in = in[:i] + in[min(len(in), i+1+protorandom.Rnd.IntN(4)):]
		case 1: // insert something
			in = in[:i] + snippets[protorandom.Rnd.IntN(len(snippets))] + in[i:]
		case 2: // replace the value after a colon
			if j := strings.IndexByte(in[i:], ':'); j >= 0 {
				k := i + j + 1
				e := k
				for e < len(in) && in[e] != ',' && in[e] != '}' && in[e] != ']' {
					e++
				}
				in = in[:k] + snippets[protorandom.Rnd.IntN(len(snippets))] + in[e:]
			}
		case 3: // repeat a part
			e := min(len(in), i+protorandom.Rnd.IntN(40))
			in = in[:e] + in[i:]
		case 4: // insert something where a member or an element starts
			if j := strings.IndexAny(in[i:], ",{["); j >= 0 {
				k := i + j + 1
				in = in[:k] + snippets[protorandom.Rnd.IntN(len(snippets))] + in[k:]
			}
		}
	}
	return in
}

// decoded decodes in into a message like like and returns the message in
// the binary format, or the error.
func decoded(p *protorandom.Part, in string, like proto.Message, o protojson.UnmarshalOptions) string {
	m := like.ProtoReflect().New().Interface()
	if err := o.Unmarshal([]byte(in), m); err != nil {
		return p.ErrText(err)
	}
	b, err := proto.MarshalOptions{Deterministic: true, AllowPartial: true}.Marshal(m)
	if err != nil {
		return p.ErrText(err)
	}
	// Some JavaScript engines do not keep the payload of math.NaN.
	b = bytes.ReplaceAll(b, []byte("\x01\x00\x00\x00\x00\x00\xf8\x7f"), []byte("\x00\x00\x00\x00\x00\x00\xf8\x7f"))
	// Encoding m checks what the decoder left in the fields too.
	j, err := protojson.MarshalOptions{AllowPartial: true}.Marshal(m)
	if err != nil {
		return fmt.Sprintf("%x %v", b, p.ErrText(err))
	}
	return fmt.Sprintf("%x %s", b, text(j))
}

func check(name string, count int, make func() proto.Message) {
	enc, dec, bad := &protorandom.Part{Name: name + " encode"}, &protorandom.Part{Name: name + " decode"}, &protorandom.Part{Name: name + " broken"}
	for i := range count {
		m := make()
		var in string
		for k, o := range optionSets {
			b, err := o.Marshal(m)
			if err != nil {
				enc.Add(enc.ErrText(err))
				continue
			}
			s := text(b)
			if k == i%len(optionSets) {
				in = s
			}
			enc.Add(s)
			if k == 0 {
				// Appended to a slice with and without room.
				b, err := o.MarshalAppend(append([]byte(nil), "<>"...), m)
				c, _ := o.MarshalAppend(append(bytes.Repeat([]byte(" "), len(s)*2+100)[:0], "<>"...), m)
				enc.Add(fmt.Sprint(string(b[:2]), text(b[2:]) == s, bytes.Equal(b, c), err))
			}
		}
		if in == "" {
			continue
		}
		dec.Add(decoded(dec, in, m, protojson.UnmarshalOptions{}))
		for k := range 6 {
			bad.Add(decoded(bad, broken(in), m, protojson.UnmarshalOptions{DiscardUnknown: k%2 == 1, AllowPartial: k == 5}))
		}
	}
	for _, p := range []*protorandom.Part{enc, dec, bad} {
		fmt.Println(p)
	}
}

func main() {
	plain()
	if os.Getenv("PLAIN") != "" {
		return
	}
	protorandom.Each(60, check)
	special()
}

// plain decodes and encodes messages that need nothing of protojson's own
// code under goesm.
func plain() {
	const scalars = `{"d":-1.25e-7,"f":0.1,"i32":-5,"i64":"-9007199254740993","u32":4294967295,"u64":"18446744073709551615","s32":7,"s64":"8","x32":9,"x64":"10","sx32":-11,"sx64":"-12","b":true,"s":"quote\" 日本 \u2028 🎉","rawBytes":"AP/+","color":"COLOR_BLUE"}`
	const known = `{"timestamp":"2024-02-29T12:34:56.789Z","duration":"-1.500s","mask":"a,fooBar.bazQux","struct":{"a":[1,null,{"b":true}],"c":"d"},"value":[1.5,"x"],"list":[{},[]],"empty":{},"doubleValue":1.5,"floatValue":"-Infinity","int64Value":"5","uint64Value":"6","int32Value":0,"uint32Value":8,"boolValue":false,"stringValue":"s","bytesValue":""}`
	for _, c := range []struct {
		m  proto.Message
		in string
	}{
		{&kindsv1.Scalars{}, scalars},
		{&kindsv1.Optionals{}, `{"d":0,"f":0,"i32":0,"i64":"0","u32":0,"u64":"0","b":false,"s":"","raw":"","color":"COLOR_UNSPECIFIED","msg":{},"nothing":null}`},
		{&kindsv1.Lists{}, `{"d":[1,"NaN"],"f":[1.5],"i32":[1,2,3],"i64":["1"],"u32":[1],"u64":["1"],"b":[true,false],"s":["","a"],"raw":["AQ=="],"colors":["COLOR_RED",5],"msgs":[{},` + scalars + `],"times":["1969-12-31T23:59:59Z"],"values":[null,1]}`},
		{&kindsv1.Maps{}, `{"ss":{"b":"1","a":"2"},"i32":{"-1":"5","1":"6"},"i64":{"-9007199254740993":1},"u32":{"1":true},"u64":{"18446744073709551615":"AA=="},"b":{"false":"COLOR_RED","true":"COLOR_BLUE"},"msgs":{"3":{},"-3":` + scalars + `},"values":{"n":null},"x32":{"1":"3s"}}`},
		{&kindsv1.OneOf{}, `{"before":"b","number":0,"empty":{},"after":"a"}`},
		{&kindsv1.OneOf{}, `{"scalars":` + scalars + `,"yes":false}`},
		{&kindsv1.OneOf{}, `{"null":null}`},
		{&kindsv1.OneOf{}, `{"value":null}`},
		{&kindsv1.Known{}, known},
		{&kindsv1.Everything{}, `{"scalars":` + scalars + `,"known":` + known + `,"child":{"child":{"f12":1}},"children":[{},{"f33":33}],"other-name":"r","swap_a":"b","swap_b":"a","LASTField":"l"}`},
		{&kindsv1.Edition{}, `{"explicit":"","implicit":"i","number":"0","nested":{"list":[{}]},"raw":"","implicitRaw":"AQ=="}`},
		{&kindsv1.Extendable{}, `{"text":"","closed":"CLOSED_A","raw":"","more":["CLOSED_B"],"d":0}`},
	} {
		if err := protojson.Unmarshal([]byte(c.in), c.m); err != nil {
			fmt.Println(err)
			continue
		}
		for _, o := range optionSets[:4] {
			b, err := o.Marshal(c.m)
			if err != nil {
				fmt.Println(err)
				continue
			}
			fmt.Println(text(b))
			m := c.m.ProtoReflect().New().Interface()
			err = protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(b, m)
			fmt.Println(err, proto.Equal(m, c.m))
		}
	}
}

// special prints cases that random messages do not reach.
func special() {
	p := &protorandom.Part{Name: "special"}
	show := func(b []byte, err error) {
		if err != nil {
			fmt.Println(p.ErrText(err))
			return
		}
		fmt.Println(text(b))
	}
	show(protojson.Marshal(nil))
	show(protojson.Marshal((*kindsv1.Scalars)(nil)))
	show(protojson.Marshal(&kindsv1.Lists{Msgs: []*kindsv1.Scalars{nil, {I32: 1}}, Times: []*timestamppb.Timestamp{nil}}))
	show(protojson.Marshal(&kindsv1.OneOf{Choice: (*kindsv1.OneOf_Text)(nil), SecondChoice: &kindsv1.OneOf_Empty{}}))
	show(protojson.Marshal(&kindsv1.OneOf{Choice: &kindsv1.OneOf_Scalars{}}))
	show(protojson.Marshal((*timestamppb.Timestamp)(nil)))

	// Unmarshal clears the message first, also when it fails, and an error
	// leaves what was decoded before it.
	m := &kindsv1.Everything{Child: &kindsv1.Everything{F12: 3}, F13: 5}
	fmt.Println(protojson.Unmarshal([]byte(`{"f14":7}`), m), text([]byte(protojson.Format(m))))
	err := protojson.Unmarshal([]byte(`{"f15":7,"child":{"f16":8},"f17":"x"}`), m)
	fmt.Println(p.ErrText(err), text([]byte(protojson.Format(m))))

	for _, depth := range []int{99, 100, 101, 1000} {
		in := strings.Repeat(`{"child":`, depth) + "{}" + strings.Repeat("}", depth)
		if err := protojson.Unmarshal([]byte(in), m); err != nil {
			fmt.Println(depth, p.ErrText(err))
			continue
		}
		n := 0
		for c := m; c.Child != nil; c = c.Child {
			n++
		}
		b, err := protojson.Marshal(m)
		fmt.Println(depth, n, len(b), err)
	}
	fmt.Println(p.ErrText(protojson.UnmarshalOptions{RecursionLimit: 2}.Unmarshal([]byte(`{"child":{"child":{}}}`), m)))
	fmt.Println(protojson.UnmarshalOptions{RecursionLimit: 3}.Unmarshal([]byte(`{"child":{"child":{}}}`), m))

	// Every power of two, and the float32s next to it.
	f := &protorandom.Part{Name: "float32"}
	for e := -149; e < 128; e++ {
		x := float32(math.Ldexp(1, e))
		for _, v := range []float32{math.Nextafter32(x, 0), x, math.Nextafter32(x, math.MaxFloat32)} {
			b, err := protojson.Marshal(&kindsv1.Scalars{F: v})
			f.Add(fmt.Sprint(text(b), err))
			f.Add(decoded(f, string(b), &kindsv1.Scalars{}, protojson.UnmarshalOptions{}))
			// Halfway to the next one, and close to that.
			mid := (float64(v) + float64(math.Nextafter32(v, math.MaxFloat32))) / 2
			for _, t := range []string{strconv.FormatFloat(mid, 'f', -1, 64), strconv.FormatFloat(mid, 'g', -1, 64) + "1", strconv.FormatFloat(math.Nextafter(mid, 0), 'g', -1, 64)} {
				f.Add(decoded(f, `{"f":`+t+"}", &kindsv1.Scalars{}, protojson.UnmarshalOptions{}))
			}
		}
	}
	fmt.Println(f)
}
