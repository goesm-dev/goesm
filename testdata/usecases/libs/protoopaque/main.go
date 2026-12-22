// Command protoopaque encodes and decodes messages of the opaque API, one of
// whose fields is decoded when it is read.
package main

import (
	"fmt"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	opaquev1 "usecases/gen/opaque/v1"
	"usecases/libs/protofill"
)

func main() {
	doc := &opaquev1.Doc{}
	protofill.Fill(doc.ProtoReflect(), 3)
	protofill.RoundTrip(doc)

	d := opaquev1.Doc_builder{
		Title:   proto.String("doc"),
		Version: 3,
		Tags:    []string{"a", "b"},
		Meta: opaquev1.Meta_builder{
			Author: proto.String("someone"),
			Parent: opaquev1.Meta_builder{Author: proto.String("else"), Score: proto.Float64(0.5)}.Build(),
		}.Build(),
		Counts: map[string]int32{"x": 1},
		Text:   proto.String("text"),
		State:  opaquev1.State_STATE_DONE.Enum(),
	}.Build()
	b := protofill.RoundTrip(d)

	// The lazy field is decoded by its first use, or not at all.
	for _, opts := range []proto.UnmarshalOptions{{}, {NoLazyDecoding: true}} {
		got := &opaquev1.Doc{}
		fmt.Println(protofill.Err(opts.Unmarshal(b, got)), proto.Size(got) == len(b))
		same, err := proto.MarshalOptions{Deterministic: true}.Marshal(got)
		fmt.Println(string(same) == string(b), protofill.Err(err))
		fmt.Println(got.HasMeta(), got.GetMeta().GetAuthor(), got.GetMeta().GetParent().GetScore(), got.WhichBody(), got.GetText())
		got.GetMeta().SetAuthor("changed")
		got.ClearTitle()
		got.SetTable(opaquev1.Meta_builder{Author: proto.String("t")}.Build())
		fmt.Println(got.HasTitle(), got.HasText(), got.GetTable().GetAuthor(), got.GetState())
		protofill.RoundTrip(got)
	}

	// The field twice, which merges, and one without its required field.
	twice := append(append([]byte(nil), b...), protowire.AppendBytes(protowire.AppendTag(nil, 5, protowire.BytesType), []byte{0x0a, 1, 'z'})...)
	got := &opaquev1.Doc{}
	fmt.Println(protofill.Err(proto.Unmarshal(twice, got)), got.GetMeta().GetAuthor(), got.GetMeta().GetParent().GetAuthor())
	partial := protowire.AppendBytes(protowire.AppendTag(nil, 5, protowire.BytesType), nil)
	fmt.Println(protofill.Err(proto.Unmarshal(partial, &opaquev1.Doc{})))
	fmt.Println(protofill.Err(proto.UnmarshalOptions{AllowPartial: true}.Unmarshal(partial, got)), got.HasMeta(), got.GetMeta().HasAuthor(), protofill.Err(proto.CheckInitialized(got)))
}
