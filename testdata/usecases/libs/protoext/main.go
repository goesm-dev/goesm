// Command protoext encodes and decodes proto2 messages with groups, required
// fields and extensions of every kind and shape.
package main

import (
	"fmt"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoregistry"
	extv1 "usecases/gen/ext/v1"
	"usecases/libs/protofill"
)

func main() {
	base := &extv1.Base{}
	protofill.Fill(base.ProtoReflect(), 3)
	protofill.RoundTrip(base)

	for _, xt := range protofill.Extensions("ext.v1.Base") {
		m := &extv1.Base{Id: proto.String("x")}
		fd := xt.TypeDescriptor()
		fmt.Println(fd.FullName(), fd.Kind(), fd.Cardinality(), fd.IsPacked(), proto.HasExtension(m, xt))
		protofill.FillField(m.ProtoReflect(), fd, 2)
		b := protofill.RoundTrip(m)

		// Without a resolver that knows it, an extension is unknown.
		unknown := &extv1.Base{}
		fmt.Println(protofill.Err(proto.UnmarshalOptions{Resolver: new(protoregistry.Types)}.Unmarshal(b, unknown)))
		protofill.Print("  ", unknown.ProtoReflect())
	}

	m := &extv1.Base{Id: proto.String("typed")}
	fmt.Println(proto.GetExtension(m, extv1.E_XString), m.GetSize(), m.GetNote())
	proto.SetExtension(m, extv1.E_XString, "set")
	proto.SetExtension(m, extv1.E_LSint32, []int32{-1, 2})
	proto.SetExtension(m, extv1.E_XEnum, extv1.Level_LEVEL_HIGH)
	proto.SetExtension(m, extv1.E_XMessage, &extv1.Leaf{Text: proto.String("leaf")})
	fmt.Println(proto.GetExtension(m, extv1.E_XString), proto.GetExtension(m, extv1.E_LSint32), proto.GetExtension(m, extv1.E_XEnum))
	fmt.Println(proto.GetExtension(m, extv1.E_XMessage).(*extv1.Leaf).GetText())
	protofill.RoundTrip(m)
	proto.ClearExtension(m, extv1.E_XString)
	fmt.Println(proto.HasExtension(m, extv1.E_XString), proto.HasExtension(m, extv1.E_LSint32))

	// Required fields, of the message, of its groups and of its extensions.
	for _, m := range []proto.Message{
		&extv1.Base{},
		&extv1.Base{Id: proto.String("a"), Part: &extv1.Base_Part{Piece: []*extv1.Base_Part_Piece{{}}}},
		&extv1.Leaf{Text: proto.String("b"), Base: &extv1.Base{}},
	} {
		_, err := proto.Marshal(m)
		fmt.Println(protofill.Err(err), protofill.Err(proto.CheckInitialized(m)))
	}
	proto.SetExtension(m, extv1.E_LMessage, []*extv1.Leaf{{}})
	b, err := proto.Marshal(m)
	fmt.Println(len(b), protofill.Err(err))
	b, err = proto.MarshalOptions{AllowPartial: true, Deterministic: true}.Marshal(m)
	fmt.Printf("%x %s\n", b, protofill.Err(err))
	fmt.Println(protofill.Err(proto.Unmarshal(b, &extv1.Base{})))
}
