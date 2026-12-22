// Command protodynamic uses messages and extensions of descriptors that have
// no Go types (dynamicpb), which the protobuf runtime reads through the
// protoreflect interfaces, next to generated ones.
package main

import (
	"fmt"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/dynamicpb"
	codersv1 "usecases/gen/coders/v1"
	extv1 "usecases/gen/ext/v1"
	"usecases/libs/protofill"
)

func main() {
	for _, m := range []proto.Message{&codersv1.Singular{}, &codersv1.Repeated{}, &codersv1.Unpacked{}, &codersv1.Maps{}} {
		protofill.Fill(m.ProtoReflect(), 2)
		b, err := proto.MarshalOptions{Deterministic: true}.Marshal(m)
		d := dynamicpb.NewMessage(m.ProtoReflect().Descriptor())
		protofill.Fill(d, 2)
		b2 := protofill.RoundTrip(d)
		fmt.Println(string(b) == string(b2), protofill.Err(err), proto.Equal(m, d))
	}

	for _, xt := range protofill.Extensions("ext.v1.Base") {
		m := &extv1.Base{Id: proto.String("x")}
		dt := dynamicpb.NewExtensionType(xt.TypeDescriptor())
		protofill.FillField(m.ProtoReflect(), dt.TypeDescriptor(), 2)
		b, err := proto.MarshalOptions{Deterministic: true}.Marshal(m)
		fmt.Printf("%s %x %s\n", xt.TypeDescriptor().Name(), b, protofill.Err(err))
	}

	d := dynamicpb.NewMessage((&extv1.Base{}).ProtoReflect().Descriptor())
	fmt.Println(protofill.Err(proto.CheckInitialized(d)))
	_, err := proto.Marshal(d)
	fmt.Println(protofill.Err(err))
}
