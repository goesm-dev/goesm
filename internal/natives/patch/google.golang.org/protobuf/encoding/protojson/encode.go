//go:build goesm

package protojson

import (
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

//goesm:requires EmitUnpopulated EmitDefaultValues skipNull UseProtoNames UseEnumNumbers

// marshal marshals generated messages with the runtime's encoder
// (protoMarshal in runtime/src/protojson.ts), and everything else, errors
// included, with the original. The runtime does not write the space after
// commas that the original adds in some builds.
//
//goesm:original goesmMarshalOriginal
func (o MarshalOptions) marshal(b []byte, m proto.Message) ([]byte, error) {
	if m != nil && !o.Multiline && o.Indent == "" {
		opts := 0
		if o.UseProtoNames {
			opts |= 1
		}
		if o.UseEnumNumbers {
			opts |= 2
		}
		if o.EmitUnpopulated {
			opts |= 4
		}
		if o.EmitDefaultValues {
			opts |= 8
		}
		for {
			out, need, enum := goesmMarshal(b, m, opts)
			if out != nil {
				return out, nil
			}
			if !goesmDescribe(need, enum) {
				break
			}
		}
	}
	return o.goesmMarshalOriginal(b, m)
}

// goesmMarshal returns m in JSON appended to b, or nil and what to describe
// before another call: a message, for its type, or an enum. Without those,
// the original has to do it.
func goesmMarshal(b []byte, m proto.Message, opts int) ([]byte, proto.Message, protoreflect.EnumDescriptor)

func goesmNoPlan(m proto.Message)
func goesmNewEnum(enum protoreflect.EnumDescriptor)
func goesmAddEnumValue(enum protoreflect.EnumDescriptor, name string, num int)

// goesmDescribe describes the type of m or the enum to the runtime. It
// reports whether there was something to describe.
func goesmDescribe(m proto.Message, enum protoreflect.EnumDescriptor) bool {
	if enum != nil {
		goesmNewEnum(enum)
		vs := enum.Values()
		for i := 0; i < vs.Len(); i++ {
			v := vs.Get(i)
			goesmAddEnumValue(enum, string(v.Name()), int(v.Number()))
		}
		return true
	}
	if m == nil {
		return false
	}
	// Only the messages of package impl's MessageInfo have this method.
	if g, ok := m.ProtoReflect().(interface{ GoesmDescribe(proto.Message) }); ok {
		g.GoesmDescribe(m)
	} else {
		goesmNoPlan(m)
	}
	return true
}
