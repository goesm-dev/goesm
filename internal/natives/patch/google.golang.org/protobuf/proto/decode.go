//go:build goesm

package proto

import (
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/runtime/protoiface"
)

//goesm:requires Merge DiscardUnknown RecursionLimit DefaultRecursionLimit

// unmarshal unmarshals into generated messages with the runtime's decoder
// (protoUnmarshalWire in runtime/src/protowire.ts), and everything else,
// errors included, with the original.
//
//goesm:original goesmUnmarshalWireOriginal
func (o UnmarshalOptions) unmarshal(b []byte, m protoreflect.Message) (out protoiface.UnmarshalOutput, err error) {
	// The runtime leaves messages nested more than 100 deep to the original,
	// which counts them.
	if !o.Merge && o.RecursionLimit >= protowire.DefaultRecursionLimit {
		x := m.Interface()
		for {
			ok, need := goesmUnmarshal(b, x, o.DiscardUnknown)
			if ok {
				out.Flags = protoiface.UnmarshalInitialized
				return out, nil
			}
			if need == nil {
				break
			}
			goesmDescribe(need)
		}
	}
	return o.goesmUnmarshalWireOriginal(b, m)
}

// goesmUnmarshal replaces the contents of m by the message that b encodes,
// and reports whether it did, or what to describe before another call (see
// goesmMarshal). m is unchanged if it did not.
func goesmUnmarshal(b []byte, m Message, discardUnknown bool) (bool, Message)
