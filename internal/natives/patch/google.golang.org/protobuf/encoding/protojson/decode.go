//go:build goesm

package protojson

import (
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

//goesm:requires DiscardUnknown RecursionLimit DefaultRecursionLimit discardUnknown isNullValue isKnownValue

// unmarshal unmarshals into generated messages with the runtime's decoder
// (protoUnmarshal in runtime/src/protojson.ts), and everything else, errors
// included, with the original.
//
//goesm:original goesmUnmarshalOriginal
func (o UnmarshalOptions) unmarshal(b []byte, m proto.Message) error {
	// The runtime leaves messages nested more than 100 deep to the original,
	// which counts them.
	if m != nil && (o.RecursionLimit == 0 || o.RecursionLimit >= protowire.DefaultRecursionLimit) {
		proto.Reset(m)
		opts := 0
		if o.DiscardUnknown {
			opts |= 1
		}
		for {
			ok, need, enum := goesmUnmarshal(b, m, opts)
			if ok {
				return nil
			}
			if !goesmDescribe(need, enum) {
				break
			}
		}
	}
	return o.goesmUnmarshalOriginal(b, m)
}

// goesmUnmarshal decodes b into m, which has been reset, and reports whether
// it did, or what to describe before another call (see goesmMarshal).
func goesmUnmarshal(b []byte, m proto.Message, opts int) (bool, proto.Message, protoreflect.EnumDescriptor)
