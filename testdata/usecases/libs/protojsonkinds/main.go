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
	"hash/fnv"
	"math"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/timestamppb"
	kindsv1 "usecases/gen/kinds/v1"
)

var rnd = rand.New(rand.NewPCG(1, 2))

var strs = []string{
	"", "a", "plain text", "quote\"s and \\ slashes /", "line\nbreak\ttab\r\b\f\x00\x01\x1f\x7f", "日本語", "é", "🎉 party", "\u2028<&>", "\ufffd",
	"Infinity", "NaN", "-1", "null", "[x]", "2024-02-29T12:00:00Z",
}

func str() string {
	if rnd.IntN(300) == 0 {
		return "invalid \xff\xfe"
	}
	if rnd.IntN(4) == 0 {
		return strings.Repeat(strs[rnd.IntN(len(strs))], 1+rnd.IntN(9))
	}
	return strs[rnd.IntN(len(strs))]
}

func float() float64 {
	switch rnd.IntN(8) {
	case 0:
		return []float64{0, math.Copysign(0, -1), math.NaN(), math.Inf(1), math.Inf(-1), math.MaxFloat64, math.SmallestNonzeroFloat64, 1e21, 1e20, 1e-6, 1e-7, 123456789012}[rnd.IntN(12)]
	case 1:
		return math.Ldexp(1, rnd.IntN(400)-200)
	case 2:
		return math.Float64frombits(rnd.Uint64())
	case 3:
		return float64(rnd.IntN(2000)) / 100
	}
	return float64(rnd.IntN(200) - 100)
}

func float32s() float32 {
	switch rnd.IntN(6) {
	case 0:
		return []float32{0, float32(math.Copysign(0, -1)), float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), math.MaxFloat32, math.SmallestNonzeroFloat32, 1e21, 1e20, 1e-6, 1e-7, 16777216, 16777217, 33554434}[rnd.IntN(14)]
	case 1:
		return float32(math.Ldexp(1, rnd.IntN(277)-149))
	case 2:
		return math.Float32frombits(rnd.Uint32())
	}
	return float32(rnd.IntN(2000)) / 100
}

func integer() int64 {
	switch rnd.IntN(5) {
	case 0:
		return []int64{0, -1, math.MaxInt32, math.MinInt32, math.MaxInt64, math.MinInt64, 1<<53 - 1, 1 << 53, 1<<53 + 1, -1 << 53, 999999999999999, 1000000000000000}[rnd.IntN(12)]
	case 1:
		return int64(rnd.Uint64())
	}
	return rnd.Int64N(1000) - 500
}

func raw() []byte {
	b := make([]byte, rnd.IntN(9))
	for i := range b {
		b[i] = byte(rnd.Uint32())
	}
	return b
}

func scalar(fd protoreflect.FieldDescriptor) protoreflect.Value {
	switch fd.Kind() {
	case protoreflect.BoolKind:
		return protoreflect.ValueOfBool(rnd.IntN(2) == 0)
	case protoreflect.EnumKind:
		vs := fd.Enum().Values()
		if !fd.Enum().IsClosed() && rnd.IntN(8) == 0 {
			return protoreflect.ValueOfEnum(protoreflect.EnumNumber(rnd.IntN(9) - 4))
		}
		return protoreflect.ValueOfEnum(vs.Get(rnd.IntN(vs.Len())).Number())
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		return protoreflect.ValueOfInt32(int32(integer()))
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return protoreflect.ValueOfUint32(uint32(integer()))
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return protoreflect.ValueOfInt64(integer())
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return protoreflect.ValueOfUint64(uint64(integer()))
	case protoreflect.FloatKind:
		return protoreflect.ValueOfFloat32(float32s())
	case protoreflect.DoubleKind:
		return protoreflect.ValueOfFloat64(float())
	case protoreflect.StringKind:
		return protoreflect.ValueOfString(str())
	case protoreflect.BytesKind:
		return protoreflect.ValueOfBytes(raw())
	}
	panic(fd.Kind())
}

// fill sets random fields of m, each with a chance of 1 in sparse.
func fill(m protoreflect.Message, depth, sparse int) {
	md := m.Descriptor()
	set := func(name protoreflect.Name, v protoreflect.Value) { m.Set(md.Fields().ByName(name), v) }
	switch md.FullName() {
	case "google.protobuf.Timestamp":
		s := rnd.Int64N(4e9) - 1e9
		if rnd.IntN(6) == 0 {
			s = []int64{0, -1, -62135596800, 253402300799, -62135596801, 253402300800, 951782400, -86400, 4107542400}[rnd.IntN(9)]
		}
		set("seconds", protoreflect.ValueOfInt64(s))
		set("nanos", protoreflect.ValueOfInt32([]int32{0, 0, 1, 999999999, 120000000, 123456000, 5000, -1, 1000000000}[min(rnd.IntN(60), 8)%9*(rnd.IntN(8)+1)/8%9]))
		return
	case "google.protobuf.Duration":
		s := rnd.Int64N(2000) - 1000
		if rnd.IntN(8) == 0 {
			s = []int64{315576000000, -315576000000, 315576000001}[rnd.IntN(3)]
		}
		n := []int32{0, 500000000, 1000, 1, 999999999}[rnd.IntN(5)]
		if s < 0 || s == 0 && rnd.IntN(2) == 0 {
			n = -n
		}
		if rnd.IntN(50) == 0 {
			n = -n
		}
		set("seconds", protoreflect.ValueOfInt64(s))
		set("nanos", protoreflect.ValueOfInt32(n))
		return
	case "google.protobuf.FieldMask":
		l := m.Mutable(md.Fields().ByName("paths")).List()
		for range rnd.IntN(4) {
			l.Append(protoreflect.ValueOfString([]string{"a", "foo_bar", "foo_bar.baz_qux_x", "a1.b_2c", "_x", "x_"}[min(rnd.IntN(30), rnd.IntN(6))]))
		}
		if rnd.IntN(20) == 0 {
			l.Append(protoreflect.ValueOfString([]string{"fooBar", "a__b", "", "a b", "a_1"}[rnd.IntN(5)]))
		}
		return
	case "google.protobuf.Value":
		f := md.Fields()
		fd := f.Get(rnd.IntN(f.Len()))
		if rnd.IntN(40) == 0 {
			return // no kind: an error
		}
		if fd.Message() != nil {
			if depth <= 0 {
				fd = f.ByName("string_value")
			} else {
				fill(m.Mutable(fd).Message(), depth-1, 2)
				return
			}
		}
		if fd.Kind() == protoreflect.DoubleKind && rnd.IntN(10) != 0 {
			m.Set(fd, protoreflect.ValueOfFloat64(float64(rnd.IntN(1000))/8))
			return
		}
		m.Set(fd, scalar(fd))
		return
	case "google.protobuf.Any":
		if rnd.IntN(4) != 0 {
			a, _ := anypb.New(&kindsv1.Edition{Explicit: proto.String(str()), Number: proto.Int64(integer())})
			if rnd.IntN(2) == 0 {
				a, _ = anypb.New(&timestamppb.Timestamp{Seconds: integer() % 1e9, Nanos: 5000})
			}
			proto.Merge(m.Interface(), a)
		}
		return
	}
	for i := range md.Fields().Len() {
		fd := md.Fields().Get(i)
		if fd.Cardinality() == protoreflect.Required && rnd.IntN(4) != 0 {
			m.Set(fd, scalar(fd))
			continue
		}
		if rnd.IntN(sparse) != 0 {
			continue
		}
		switch {
		case fd.IsList():
			l := m.Mutable(fd).List()
			for range rnd.IntN(4) {
				if fd.Message() != nil {
					if depth > 0 {
						fill(l.AppendMutable().Message(), depth-1, sparse+1)
					}
				} else {
					l.Append(scalar(fd))
				}
			}
		case fd.IsMap():
			mm := m.Mutable(fd).Map()
			for range rnd.IntN(5) {
				k := scalar(fd.MapKey()).MapKey()
				if fd.MapValue().Message() != nil {
					if depth > 0 {
						fill(mm.Mutable(k).Message(), depth-1, sparse+1)
					}
				} else {
					mm.Set(k, scalar(fd.MapValue()))
				}
			}
		case fd.Message() != nil:
			if depth > 0 {
				fill(m.Mutable(fd).Message(), depth-1, sparse+1)
			}
		default:
			m.Set(fd, scalar(fd))
		}
	}
	if md.FullName() == "kinds.v1.Extendable" && rnd.IntN(3) == 0 {
		proto.SetExtension(m.Interface(), kindsv1.E_ExtText, str())
		proto.SetExtension(m.Interface(), kindsv1.E_ExtNumbers, []int32{1, int32(integer())})
	}
}

var verbose = os.Getenv("VERBOSE") != ""

// A part hashes the lines it is given.
type part struct {
	name string
	sum  uint64
	n    int
	errs int
}

func (p *part) add(s string) {
	if verbose {
		fmt.Printf("%s %d: %s\n", p.name, p.n, s)
	}
	h := fnv.New64a()
	h.Write([]byte(strconv.FormatUint(p.sum, 16)))
	h.Write([]byte(s))
	p.sum = h.Sum64()
	p.n++
}

// errText is the text of err. protobuf's errors put a space or a no-break
// space after "proto:" by the hash of the binary.
func (p *part) errText(err error) string {
	p.errs++
	return "error: " + strings.ReplaceAll(err.Error(), "\u00a0", " ")
}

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
	for range 1 + rnd.IntN(3) {
		if in == "" {
			return in
		}
		i := rnd.IntN(len(in))
		switch rnd.IntN(5) {
		case 0: // drop some bytes
			in = in[:i] + in[min(len(in), i+1+rnd.IntN(4)):]
		case 1: // insert something
			in = in[:i] + snippets[rnd.IntN(len(snippets))] + in[i:]
		case 2: // replace the value after a colon
			if j := strings.IndexByte(in[i:], ':'); j >= 0 {
				k := i + j + 1
				e := k
				for e < len(in) && in[e] != ',' && in[e] != '}' && in[e] != ']' {
					e++
				}
				in = in[:k] + snippets[rnd.IntN(len(snippets))] + in[e:]
			}
		case 3: // repeat a part
			e := min(len(in), i+rnd.IntN(40))
			in = in[:e] + in[i:]
		case 4: // insert something where a member or an element starts
			if j := strings.IndexAny(in[i:], ",{["); j >= 0 {
				k := i + j + 1
				in = in[:k] + snippets[rnd.IntN(len(snippets))] + in[k:]
			}
		}
	}
	return in
}

// decoded decodes in into a message like like and returns the message in
// the binary format, or the error.
func (p *part) decoded(in string, like proto.Message, o protojson.UnmarshalOptions) string {
	m := like.ProtoReflect().New().Interface()
	if err := o.Unmarshal([]byte(in), m); err != nil {
		return p.errText(err)
	}
	b, err := proto.MarshalOptions{Deterministic: true, AllowPartial: true}.Marshal(m)
	if err != nil {
		return p.errText(err)
	}
	// Some JavaScript engines do not keep the payload of math.NaN.
	b = bytes.ReplaceAll(b, []byte("\x01\x00\x00\x00\x00\x00\xf8\x7f"), []byte("\x00\x00\x00\x00\x00\x00\xf8\x7f"))
	// Encoding m checks what the decoder left in the fields too.
	j, err := protojson.MarshalOptions{AllowPartial: true}.Marshal(m)
	if err != nil {
		return fmt.Sprintf("%x %v", b, p.errText(err))
	}
	return fmt.Sprintf("%x %s", b, text(j))
}

func check(name string, count int, make func() proto.Message) {
	enc, dec, bad := &part{name: name + " encode"}, &part{name: name + " decode"}, &part{name: name + " broken"}
	for i := range count {
		m := make()
		var in string
		for k, o := range optionSets {
			b, err := o.Marshal(m)
			if err != nil {
				enc.add(enc.errText(err))
				continue
			}
			s := text(b)
			if k == i%len(optionSets) {
				in = s
			}
			enc.add(s)
			if k == 0 {
				// Appended to a slice with and without room.
				b, err := o.MarshalAppend(append([]byte(nil), "<>"...), m)
				c, _ := o.MarshalAppend(append(bytes.Repeat([]byte(" "), len(s)*2+100)[:0], "<>"...), m)
				enc.add(fmt.Sprint(string(b[:2]), text(b[2:]) == s, bytes.Equal(b, c), err))
			}
		}
		if in == "" {
			continue
		}
		dec.add(dec.decoded(in, m, protojson.UnmarshalOptions{}))
		for k := range 6 {
			bad.add(bad.decoded(broken(in), m, protojson.UnmarshalOptions{DiscardUnknown: k%2 == 1, AllowPartial: k == 5}))
		}
	}
	for _, p := range []*part{enc, dec, bad} {
		fmt.Printf("%s: %d results, %d errors, %016x\n", p.name, p.n, p.errs, p.sum)
	}
}

func main() {
	plain()
	if os.Getenv("PLAIN") != "" {
		return
	}
	count := 60
	if n, err := strconv.Atoi(os.Getenv("COUNT")); err == nil {
		count = n
	}
	filled := func(m proto.Message, depth, sparse int) func() proto.Message {
		return func() proto.Message {
			x := m.ProtoReflect().New()
			fill(x, depth, sparse)
			return x.Interface()
		}
	}
	for _, c := range []struct {
		m             proto.Message
		depth, sparse int
	}{
		{&kindsv1.Scalars{}, 0, 2},
		{&kindsv1.Optionals{}, 1, 2},
		{&kindsv1.Lists{}, 2, 2},
		{&kindsv1.Maps{}, 2, 2},
		{&kindsv1.OneOf{}, 2, 2},
		{&kindsv1.Known{}, 3, 3},
		{&kindsv1.Everything{}, 4, 3},
		{&kindsv1.Edition{}, 3, 2},
		{&kindsv1.Mixed{}, 3, 2},
	} {
		check(string(c.m.ProtoReflect().Descriptor().Name()), count, filled(c.m, c.depth, c.sparse))
	}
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
	p := &part{name: "special"}
	show := func(b []byte, err error) {
		if err != nil {
			fmt.Println(p.errText(err))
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
	fmt.Println(p.errText(err), text([]byte(protojson.Format(m))))

	for _, depth := range []int{99, 100, 101, 1000} {
		in := strings.Repeat(`{"child":`, depth) + "{}" + strings.Repeat("}", depth)
		if err := protojson.Unmarshal([]byte(in), m); err != nil {
			fmt.Println(depth, p.errText(err))
			continue
		}
		n := 0
		for c := m; c.Child != nil; c = c.Child {
			n++
		}
		b, err := protojson.Marshal(m)
		fmt.Println(depth, n, len(b), err)
	}
	fmt.Println(p.errText(protojson.UnmarshalOptions{RecursionLimit: 2}.Unmarshal([]byte(`{"child":{"child":{}}}`), m)))
	fmt.Println(protojson.UnmarshalOptions{RecursionLimit: 3}.Unmarshal([]byte(`{"child":{"child":{}}}`), m))

	// Every power of two, and the float32s next to it.
	f := &part{name: "float32"}
	for e := -149; e < 128; e++ {
		x := float32(math.Ldexp(1, e))
		for _, v := range []float32{math.Nextafter32(x, 0), x, math.Nextafter32(x, math.MaxFloat32)} {
			b, err := protojson.Marshal(&kindsv1.Scalars{F: v})
			f.add(fmt.Sprint(text(b), err))
			f.add(f.decoded(string(b), &kindsv1.Scalars{}, protojson.UnmarshalOptions{}))
			// Halfway to the next one, and close to that.
			mid := (float64(v) + float64(math.Nextafter32(v, math.MaxFloat32))) / 2
			for _, t := range []string{strconv.FormatFloat(mid, 'f', -1, 64), strconv.FormatFloat(mid, 'g', -1, 64) + "1", strconv.FormatFloat(math.Nextafter(mid, 0), 'g', -1, 64)} {
				f.add(f.decoded(`{"f":`+t+"}", &kindsv1.Scalars{}, protojson.UnmarshalOptions{}))
			}
		}
	}
	fmt.Printf("%s: %d results, %d errors, %016x\n", f.name, f.n, f.errs, f.sum)
}
