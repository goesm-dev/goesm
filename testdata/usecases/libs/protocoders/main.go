// Command protocoders encodes, decodes, compares and merges messages with
// fields of every kind and shape. The program has no extensions and no
// messages of the first or the opaque protobuf API, whose code goesm leaves
// out (internal/lower/protouse.go), as it does the coders of kinds that no
// message has.
package main

import (
	"fmt"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	codersv1 "usecases/gen/coders/v1"
	"usecases/libs/protofill"
)

func main() {
	bytes := map[string][]byte{}
	for _, m := range []proto.Message{&codersv1.Singular{}, &codersv1.Optional{}, &codersv1.Repeated{}, &codersv1.Unpacked{}, &codersv1.Maps{}} {
		protofill.Fill(m.ProtoReflect(), 2)
		bytes[string(m.ProtoReflect().Descriptor().Name())] = protofill.RoundTrip(m)
	}
	fds := (&codersv1.Oneof{}).ProtoReflect().Descriptor().Fields()
	for i := range fds.Len() {
		m := &codersv1.Oneof{}
		protofill.FillField(m.ProtoReflect(), fds.Get(i), 2)
		protofill.RoundTrip(m)
	}

	// Packed fields decode what unpacked ones encode, and the other way
	// round.
	unpacked, packed := &codersv1.Unpacked{}, &codersv1.Repeated{}
	fmt.Println(protofill.Err(proto.Unmarshal(bytes["Unpacked"], packed)), protofill.Err(proto.Unmarshal(bytes["Repeated"], unpacked)))
	protofill.Print("  ", packed.ProtoReflect())
	protofill.Print("  ", unpacked.ProtoReflect())
	b, err := proto.Marshal(unpacked)
	fmt.Printf("%x %s\n", b, protofill.Err(err))

	// Zero values are encoded only where a field has presence.
	fmt.Println(proto.Size(&codersv1.Singular{FBytes: []byte{}, FMessage: &codersv1.Item{}}))
	fmt.Println(proto.Size(&codersv1.Optional{FBool: proto.Bool(false), FString: proto.String(""), FBytes: []byte{}, FEnum: codersv1.Color_COLOR_UNSPECIFIED.Enum()}))

	// A string that is not UTF-8, a field of another wire type, and an
	// unknown field.
	bad := protowire.AppendString(protowire.AppendTag(nil, 15, protowire.BytesType), "a\xff")
	fmt.Println(protofill.Err(proto.Unmarshal(bad, &codersv1.Singular{})))
	_, err = proto.Marshal(&codersv1.Singular{FString: "\xff"})
	fmt.Println(protofill.Err(err))
	other := protowire.AppendVarint(protowire.AppendTag(nil, 15, protowire.VarintType), 300)
	other = protowire.AppendString(protowire.AppendTag(other, 99, protowire.BytesType), "new")
	for _, discard := range []bool{false, true} {
		m := &codersv1.Singular{}
		fmt.Println(protofill.Err(proto.UnmarshalOptions{DiscardUnknown: discard}.Unmarshal(other, m)))
		protofill.Print("  ", m.ProtoReflect())
	}

	fmt.Println(codersv1.Color(-2), codersv1.Color(9), codersv1.Color_COLOR_BLUE.Descriptor().FullName())
}
