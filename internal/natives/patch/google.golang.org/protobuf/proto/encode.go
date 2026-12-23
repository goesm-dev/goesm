//go:build goesm

package proto

import (
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/runtime/protoiface"
)

//goesm:requires Deterministic

// marshal marshals generated messages with the runtime's encoder
// (protoMarshalWire in runtime/src/protowire.ts), and everything else,
// errors included, with the original.
//
//goesm:original goesmMarshalWireOriginal
func (o MarshalOptions) marshal(b []byte, m protoreflect.Message) (out protoiface.MarshalOutput, err error) {
	x := m.Interface()
	for {
		buf, ok, need := goesmMarshal(b, x, o.Deterministic)
		if ok {
			out.Buf = buf
			return out, nil
		}
		if need == nil {
			return o.goesmMarshalWireOriginal(b, m)
		}
		goesmDescribe(need)
	}
}

// goesmMarshal appends m to b and reports whether it did, or what to describe
// before another call: a message, for its type. Without that, the original
// has to do it.
func goesmMarshal(b []byte, m Message, deterministic bool) ([]byte, bool, Message)

func goesmNoPlan(m Message)

// goesmDescribe describes the type of m to the runtime.
func goesmDescribe(m Message) {
	// Only the messages of package impl's MessageInfo have this method.
	if g, ok := m.ProtoReflect().(interface{ GoesmDescribe(Message) }); ok {
		g.GoesmDescribe(m)
	} else {
		goesmNoPlan(m)
	}
}
