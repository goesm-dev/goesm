// Package protofill fills and prints messages for the programs that test the
// protobuf runtime (protocoders, protoext, protoopaque and protodynamic).
package protofill

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// Err returns the text of err. protobuf puts a no-break space in its errors
// or not, by a hash of the program's file.
func Err(err error) string {
	if err == nil {
		return "ok"
	}
	return strings.ReplaceAll(err.Error(), "\u00a0", " ")
}

// Value returns the n-th sample value of a field that is not a message.
func Value(fd protoreflect.FieldDescriptor, n int) protoreflect.Value {
	sign := int64(1 - n%2*2) // negative for odd n
	switch fd.Kind() {
	case protoreflect.BoolKind:
		return protoreflect.ValueOfBool(n%2 == 0)
	case protoreflect.EnumKind:
		vs := fd.Enum().Values()
		return protoreflect.ValueOfEnum(vs.Get((n + 1) % vs.Len()).Number())
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		return protoreflect.ValueOfInt32(int32(sign * (math.MaxInt32 - int64(n)*1000)))
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return protoreflect.ValueOfUint32(math.MaxUint32 - uint32(n))
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return protoreflect.ValueOfInt64(sign * (math.MaxInt64 - int64(n)*1000))
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return protoreflect.ValueOfUint64(math.MaxUint64 - uint64(n))
	case protoreflect.FloatKind:
		return protoreflect.ValueOfFloat32(float32(sign) * (1.5 + float32(n)))
	case protoreflect.DoubleKind:
		return protoreflect.ValueOfFloat64(float64(sign) * (0.1 + float64(n)))
	case protoreflect.StringKind:
		return protoreflect.ValueOfString(fmt.Sprintf("%s é%d", fd.Name(), n))
	case protoreflect.BytesKind:
		return protoreflect.ValueOfBytes([]byte{0, 0xff, byte(n)})
	}
	panic(fd.Kind())
}

// Fill sets every field of m to sample values, in messages up to depth deep,
// and of the fields of a oneof the last.
func Fill(m protoreflect.Message, depth int) {
	fds := m.Descriptor().Fields()
	for i := range fds.Len() {
		FillField(m, fds.Get(i), depth)
	}
}

// FillField sets the field fd of m, which may be an extension.
func FillField(m protoreflect.Message, fd protoreflect.FieldDescriptor, depth int) {
	message := func(new func() protoreflect.Value) protoreflect.Value {
		v := new()
		Fill(v.Message(), depth-1)
		return v
	}
	switch {
	case depth == 0 && (fd.Message() != nil && !fd.IsMap() || fd.IsMap() && fd.MapValue().Message() != nil):
	case fd.IsMap():
		mp := m.Mutable(fd).Map()
		for n := range 2 {
			k := Value(fd.MapKey(), n).MapKey()
			if fd.MapValue().Message() != nil {
				mp.Set(k, message(mp.NewValue))
			} else {
				mp.Set(k, Value(fd.MapValue(), n))
			}
		}
	case fd.IsList():
		l := m.Mutable(fd).List()
		for n := range 3 {
			if fd.Message() != nil {
				l.Append(message(l.NewElement))
			} else {
				l.Append(Value(fd, n))
			}
		}
	case fd.Message() != nil:
		m.Set(fd, message(func() protoreflect.Value { return m.NewField(fd) }))
	default:
		m.Set(fd, Value(fd, 0))
	}
}

// Extensions returns the registered extensions of the message name by number.
func Extensions(name protoreflect.FullName) []protoreflect.ExtensionType {
	var xts []protoreflect.ExtensionType
	protoregistry.GlobalTypes.RangeExtensionsByMessage(name, func(xt protoreflect.ExtensionType) bool {
		xts = append(xts, xt)
		return true
	})
	sort.Slice(xts, func(i, j int) bool { return xts[i].TypeDescriptor().Number() < xts[j].TypeDescriptor().Number() })
	return xts
}

// Print prints the fields of m by number, those of its extensions too.
func Print(indent string, m protoreflect.Message) {
	fds := m.Descriptor().Fields()
	for i := range fds.Len() {
		printField(indent, m, fds.Get(i))
	}
	for _, xt := range Extensions(m.Descriptor().FullName()) {
		printField(indent, m, xt.TypeDescriptor())
	}
	if u := m.GetUnknown(); len(u) > 0 {
		fmt.Printf("%sunknown %x\n", indent, []byte(u))
	}
}

func printField(indent string, m protoreflect.Message, fd protoreflect.FieldDescriptor) {
	if !m.Has(fd) {
		if d := m.Get(fd); fd.HasDefault() {
			fmt.Printf("%s%s default %v\n", indent, fd.Name(), d)
		}
		return
	}
	one := func(label string, fd protoreflect.FieldDescriptor, v protoreflect.Value) {
		if fd.Message() != nil {
			fmt.Printf("%s%s:\n", indent, label)
			Print(indent+"  ", v.Message())
			return
		}
		fmt.Printf("%s%s = %v\n", indent, label, v.Interface())
	}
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
			one(fmt.Sprintf("%s[%v]", fd.Name(), k), fd.MapValue(), v.Map().Get(k))
		}
	case fd.IsList():
		for i := range v.List().Len() {
			one(fmt.Sprintf("%s[%d]", fd.Name(), i), fd, v.List().Get(i))
		}
	default:
		one(string(fd.Name()), fd, v)
	}
}

// RoundTrip encodes m, decodes it into a new message, and prints both and
// what Size, Equal, Clone and Merge say of them.
func RoundTrip(m proto.Message) []byte {
	name := m.ProtoReflect().Descriptor().Name()
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(m)
	fmt.Printf("%s: %d bytes %x %s\n", name, len(b), b, Err(err))
	got := m.ProtoReflect().New().Interface()
	if err := proto.Unmarshal(b, got); err != nil {
		fmt.Printf("%s: %s\n", name, Err(err))
	}
	Print("  ", got.ProtoReflect())
	c := proto.Clone(got)
	fmt.Println(name, proto.Size(m) == len(b), proto.Equal(m, got), proto.Equal(m, c))
	proto.Merge(c, m)
	b2, err := proto.MarshalOptions{Deterministic: true}.Marshal(c)
	fmt.Printf("%s merged twice: %x %s\n", name, b2, Err(err))
	proto.Reset(c)
	fmt.Println(name, "reset:", proto.Size(c), proto.Equal(m, c))
	// What is cut off is an error, or a shorter message.
	failed := 0
	for n := range len(b) {
		if proto.Unmarshal(b[:n], m.ProtoReflect().New().Interface()) != nil {
			failed++
		}
	}
	fmt.Println(name, "cut off:", failed)
	return b
}
