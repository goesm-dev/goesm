// Command protowirekinds encodes random messages with every kind of field to
// the binary format, decodes them again, and decodes bytes broken in random
// places. goesm encodes and decodes generated messages in its runtime and
// leaves what that does not cover, errors included, to protobuf's own code
// (runtime/src/protowire.ts), so both must give what proto gives natively.
// It prints a hash of the results of each part. In the environment,
// VERBOSE=1 prints the results, COUNT is the number of random messages of
// each type, and PLAIN=1 leaves the random messages out.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/timestamppb"
	kindsv1 "usecases/gen/kinds/v1"
	"usecases/libs/protorandom"
)

var rnd = protorandom.Rnd

// dump writes what the fields of m hold, which the program reads through
// reflection: which are set, and of the lists, maps and byte slices which are
// nil.
func dump(w *strings.Builder, m protoreflect.Message) {
	fds := m.Descriptor().Fields()
	w.WriteByte('{')
	for i := range fds.Len() {
		fd := fds.Get(i)
		if !m.Has(fd) {
			continue
		}
		fmt.Fprintf(w, "%d:", fd.Number())
		v := m.Get(fd)
		switch {
		case fd.IsMap():
			var keys []protoreflect.MapKey
			v.Map().Range(func(k protoreflect.MapKey, _ protoreflect.Value) bool {
				keys = append(keys, k)
				return true
			})
			sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
			for _, k := range keys {
				fmt.Fprintf(w, "%q=", k.String())
				value(w, fd.MapValue(), v.Map().Get(k))
			}
		case fd.IsList():
			w.WriteByte('[')
			for i := range v.List().Len() {
				value(w, fd, v.List().Get(i))
			}
			w.WriteByte(']')
		default:
			value(w, fd, v)
		}
	}
	if u := m.GetUnknown(); u != nil {
		fmt.Fprintf(w, "unknown:%x", []byte(u))
	}
	w.WriteByte('}')
}

func value(w *strings.Builder, fd protoreflect.FieldDescriptor, v protoreflect.Value) {
	switch x := v.Interface().(type) {
	case protoreflect.Message:
		if !x.IsValid() {
			w.WriteString("nil")
		}
		dump(w, x)
	case string:
		fmt.Fprintf(w, "%q ", x)
	case []byte:
		fmt.Fprintf(w, "%x(%v) ", x, x == nil)
	default:
		fmt.Fprintf(w, "%v ", x)
	}
}

// hex is b, in which a NaN may have lost the payload of math.NaN: some
// JavaScript engines do not keep it.
func hex(b []byte) string {
	return fmt.Sprintf("%x", bytes.ReplaceAll(b, []byte("\x01\x00\x00\x00\x00\x00\xf8\x7f"), []byte("\x00\x00\x00\x00\x00\x00\xf8\x7f")))
}

// decoded decodes in into a message like like, which holds something
// already, and returns its fields or the error.
func decoded(p *protorandom.Part, in []byte, like proto.Message, o proto.UnmarshalOptions) string {
	m := proto.Clone(like)
	if err := o.Unmarshal(in, m); err != nil {
		return p.ErrText(err)
	}
	var w strings.Builder
	dump(&w, m.ProtoReflect())
	s := w.String()
	if strings.Contains(s, "NaN") {
		return s
	}
	b, err := proto.MarshalOptions{Deterministic: true, AllowPartial: true}.Marshal(m)
	if err != nil {
		return s + p.ErrText(err)
	}
	return s + hex(b)
}

// broken returns in with one to three random edits. other is another
// message.
func broken(in, other []byte) []byte {
	in = bytes.Clone(in)
	for range 1 + rnd.IntN(3) {
		i := rnd.IntN(len(in) + 1)
		insert := func(b ...byte) { in = append(in[:i:i], append(b, in[i:]...)...) }
		switch rnd.IntN(9) {
		case 0: // cut it off
			in = in[:i]
		case 1: // drop some bytes
			in = append(in[:i:i], in[min(len(in), i+1+rnd.IntN(4)):]...)
		case 2: // change a byte
			if i < len(in) {
				in[i] = byte(rnd.Uint32())
			}
		case 3: // change a bit
			if i < len(in) {
				in[i] ^= 1 << rnd.IntN(8)
			}
		case 4: // insert bytes
			insert(byte(rnd.Uint32()), byte(rnd.Uint32()))
		case 5: // the fields of another message after those of this one
			in = append(in, other...)
		case 6: // an unknown field, or one of another type
			num := protowire.Number(1 + rnd.IntN(45))
			if rnd.IntN(4) == 0 {
				num = protowire.MaxValidNumber + protowire.Number(rnd.IntN(2))
			}
			in = append(in, protowire.AppendTag(nil, num, protowire.Type(rnd.IntN(8)))...)
			in = append(in, []byte{3, 1, 2, 3, 4, 5, 6, 7}[:rnd.IntN(9)]...)
		case 7: // a long form of a varint
			if i < len(in) && in[i] < 0x80 {
				b := in[i]
				in[i] |= 0x80
				i++
				long := bytes.Repeat([]byte{0x80}, rnd.IntN(10))
				insert(append(long, []byte{0, 0, 0, 1}[rnd.IntN(4)])...)
				_ = b
			}
		case 8: // a varint of ten bytes
			b := binary.AppendUvarint([]byte{byte(rnd.IntN(16)) << 3}, rnd.Uint64()|1<<63)
			insert(b...)
		}
	}
	return in
}

func check(name string, count int, make func() proto.Message) {
	enc, dec, bad := &protorandom.Part{Name: name + " encode"}, &protorandom.Part{Name: name + " decode"}, &protorandom.Part{Name: name + " broken"}
	var last []byte
	for range count {
		m := make()
		o := proto.MarshalOptions{Deterministic: true}
		b, err := o.Marshal(m)
		if err != nil {
			enc.Add(enc.ErrText(err))
			if b, err = (proto.MarshalOptions{Deterministic: true, AllowPartial: true}).Marshal(m); err != nil {
				enc.Add(enc.ErrText(err))
				continue
			}
		}
		enc.Add(hex(b))
		// Appended to a slice with and without room, and in any order.
		c, err := o.MarshalAppend(append([]byte(nil), "<>"...), m)
		d, _ := o.MarshalAppend(append(bytes.Repeat([]byte(" "), len(b)*2+100)[:0], "<>"...), m)
		e, _ := proto.Marshal(m)
		enc.Add(fmt.Sprint(string(c[:2]), bytes.Equal(c, d), err != nil || bytes.Equal(c[2:], b), proto.Size(m) == len(b), len(e)))

		dec.Add(decoded(dec, b, m, proto.UnmarshalOptions{}))
		dec.Add(decoded(dec, b, m, proto.UnmarshalOptions{Merge: true, AllowPartial: true}))
		for k := range 8 {
			bad.Add(decoded(bad, broken(b, last), m, proto.UnmarshalOptions{DiscardUnknown: k%2 == 1, AllowPartial: k > 5}))
		}
		last = b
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

// plain encodes and decodes messages that need nothing of protobuf's own
// code under goesm.
func plain() {
	scalars := &kindsv1.Scalars{D: -1.25e-7, F: 0.1, I32: -5, I64: -9007199254740993, U32: 4294967295, U64: 18446744073709551615, S32: -7, S64: math.MinInt64,
		X32: 9, X64: 1 << 60, Sx32: -11, Sx64: -12, B: true, S: "日本 🎉", RawBytes: []byte{0, 255, 254}, Color: kindsv1.Color_COLOR_NEGATIVE}
	long := strings.Repeat("long text, ", 1000)
	any, _ := anypb.New(scalars)
	for _, m := range []proto.Message{
		scalars,
		&kindsv1.Scalars{},
		&kindsv1.Scalars{S: long, RawBytes: []byte(long + "é")},
		&kindsv1.Optionals{D: proto.Float64(0), I64: proto.Int64(0), S: proto.String(""), Raw: []byte{}, Color: kindsv1.Color_COLOR_UNSPECIFIED.Enum(), Msg: &kindsv1.Scalars{}},
		&kindsv1.Lists{D: []float64{1, math.Inf(1)}, F: []float32{1.5}, I32: []int32{1, -2, 300}, I64: []int64{1, -1}, U32: []uint32{1 << 31}, U64: []uint64{1 << 63}, B: []bool{true, false},
			S: []string{"", "a", long}, Raw: [][]byte{nil, {}, {1}}, Colors: []kindsv1.Color{1, 5}, Msgs: []*kindsv1.Scalars{{}, scalars}, Times: []*timestamppb.Timestamp{{Seconds: 5}}},
		&kindsv1.Maps{Ss: map[string]string{"b": "1", "a": "2", "": ""}, I32: map[int32]int64{-1: 5, 1: 6}, I64: map[int64]float64{-9007199254740993: 1}, U32: map[uint32]bool{1: true, 2: false},
			U64: map[uint64][]byte{1 << 63: {0}}, B: map[bool]kindsv1.Color{false: 1, true: 2}, Msgs: map[int64]*kindsv1.Scalars{3: {}, -3: scalars}},
		&kindsv1.OneOf{Before: "b", Choice: &kindsv1.OneOf_Number{}, After: "a", SecondChoice: &kindsv1.OneOf_Yes{Yes: true}},
		&kindsv1.OneOf{Choice: &kindsv1.OneOf_Scalars{Scalars: scalars}},
		&kindsv1.OneOf{Choice: &kindsv1.OneOf_Data{Data: []byte{}}},
		&kindsv1.Everything{Scalars: scalars, Child: &kindsv1.Everything{F12: 1, Child: &kindsv1.Everything{}}, Children: []*kindsv1.Everything{{}, {F33: 33}}, LASTField: "l"},
		any,
	} {
		b, err := proto.MarshalOptions{Deterministic: true}.Marshal(m)
		sum := &protorandom.Part{Name: "plain"}
		sum.Add(hex(b))
		x := m.ProtoReflect().New().Interface()
		fmt.Println(sum, len(b), err, proto.Unmarshal(b, x), proto.Equal(x, m))
		// Unknown fields, and fields after those of another message.
		b = append(append(b, 0xf8, 0x3f, 0x80, 0x01), "\xfa\x3f\x02ab\xfd\x3f\x01\x02\x03\x04\xf9\x3f\x01\x02\x03\x04\x05\x06\x07\x08"...)
		fmt.Println(proto.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(b, x), proto.Equal(x, m), proto.Unmarshal(b, x), fmt.Sprintf("%x", []byte(x.ProtoReflect().GetUnknown())))
		c, err := proto.MarshalOptions{Deterministic: true}.Marshal(x)
		fmt.Println(bytes.Equal(b, c), err)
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
		fmt.Printf("%x %v\n", b, b == nil)
	}
	show(proto.Marshal(nil))
	show(proto.Marshal((*kindsv1.Scalars)(nil)))
	show(proto.Marshal(&kindsv1.Scalars{}))
	show(proto.MarshalOptions{}.MarshalAppend(nil, &kindsv1.Scalars{}))
	show(proto.Marshal(&kindsv1.Lists{Msgs: []*kindsv1.Scalars{nil, {I32: 1}}, Times: []*timestamppb.Timestamp{nil}}))
	show(proto.Marshal(&kindsv1.Maps{Msgs: map[int64]*kindsv1.Scalars{1: nil}}))
	show(proto.Marshal(&kindsv1.OneOf{Choice: (*kindsv1.OneOf_Text)(nil), SecondChoice: &kindsv1.OneOf_Empty{}}))
	show(proto.Marshal(&kindsv1.OneOf{Choice: &kindsv1.OneOf_Scalars{}}))
	show(proto.Marshal(&kindsv1.Needy{}))
	show(proto.Marshal(&kindsv1.Scalars{S: "\xff"}))

	// The bytes of a slice literal, of part of a slice, and what a decoded
	// message shares with them.
	in := []byte{9, 9, 0x7a, 2, 1, 2, 0x72, 1, 'x', 9}
	m := &kindsv1.Scalars{I32: 5}
	err := proto.Unmarshal(in[2:9], m)
	in[4] = 7
	fmt.Println(err, m.RawBytes, m.S, m.I32, append(m.RawBytes, 3))
	err = proto.Unmarshal(nil, m)
	fmt.Println(err, m.RawBytes == nil, m.S == "")

	// Unmarshal clears the message first, also when it fails, and an error
	// leaves what was decoded before it.
	err = proto.Unmarshal([]byte{0x18, 1, 0x7a, 5}, m)
	fmt.Println(p.ErrText(err), m.I32, m.S == "")

	// Messages in several parts are merged.
	x := &kindsv1.Everything{}
	a, _ := proto.Marshal(&kindsv1.Everything{Child: &kindsv1.Everything{F12: 1, Children: []*kindsv1.Everything{{F13: 1}}}, OneOf: &kindsv1.OneOf{Choice: &kindsv1.OneOf_Scalars{Scalars: &kindsv1.Scalars{I32: 1}}}})
	b, _ := proto.Marshal(&kindsv1.Everything{Child: &kindsv1.Everything{F13: 2, Children: []*kindsv1.Everything{{F13: 2}}}, OneOf: &kindsv1.OneOf{Choice: &kindsv1.OneOf_Scalars{Scalars: &kindsv1.Scalars{S: "s"}}}})
	err = proto.Unmarshal(append(a, b...), x)
	fmt.Println(err, x.Child.F12, x.Child.F13, len(x.Child.Children), x.OneOf.GetScalars().GetI32(), x.OneOf.GetScalars().GetS())

	for _, depth := range []int{99, 100, 101, 200} {
		var in []byte
		for range depth {
			in = append(protowire.AppendVarint([]byte{0x3a}, uint64(len(in))), in...)
		}
		if err := proto.Unmarshal(in, x); err != nil {
			fmt.Println(depth, p.ErrText(err))
			continue
		}
		n := 0
		for c := x; c.Child != nil; c = c.Child {
			n++
		}
		b, err := proto.Marshal(x)
		fmt.Println(depth, n, bytes.Equal(b, in), err)
	}
	fmt.Println(p.ErrText(proto.UnmarshalOptions{RecursionLimit: 2}.Unmarshal([]byte{0x3a, 2, 0x3a, 0}, x)))
	fmt.Println(proto.UnmarshalOptions{RecursionLimit: 3}.Unmarshal([]byte{0x3a, 2, 0x3a, 0}, x))
}
