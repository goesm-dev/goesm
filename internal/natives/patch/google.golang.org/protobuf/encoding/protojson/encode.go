//go:build goesm

package protojson

import (
	"google.golang.org/protobuf/internal/encoding/messageset"
	"google.golang.org/protobuf/internal/genid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

//goesm:requires EmitUnpopulated EmitDefaultValues skipNull UseProtoNames UseEnumNumbers TextName JSONName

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

// goesmPlan is what the runtime keeps of a message type.
type goesmPlan struct{ _ int }

func goesmNewPlan(x proto.Message, name string, oneofs []interface{}, ok bool) *goesmPlan
func goesmAddField(p *goesmPlan, num int, jsonName, textName, oneof string, kind, keyKind, flags int, enum protoreflect.EnumDescriptor, isNull bool)
func goesmEndPlan(p *goesmPlan)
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
	r := m.ProtoReflect()
	md := r.Descriptor()
	// Only the messages of package impl's MessageInfo have this method.
	g, ok := r.(interface{ GoesmOneofWrappers() []interface{} })
	var oneofs []interface{}
	if ok {
		oneofs = g.GoesmOneofWrappers()
		ok = !messageset.IsMessageSet(md)
	}
	p := goesmNewPlan(m, string(md.FullName()), oneofs, ok)
	if p == nil {
		return true
	}
	fds := md.Fields()
	for i := 0; i < fds.Len(); i++ {
		fd := fds.Get(i)
		flags := 0
		if fd.HasPresence() {
			flags |= 1
		}
		vd := fd
		keyKind := protoreflect.Kind(0)
		if fd.IsMap() {
			flags |= 4
			keyKind = fd.MapKey().Kind()
			vd = fd.MapValue()
		} else if fd.IsList() {
			flags |= 2
		}
		oneof := ""
		if od := fd.ContainingOneof(); od != nil {
			flags |= 8
			if !od.IsSynthetic() {
				oneof = string(od.Name())
			}
		}
		kind := vd.Kind()
		if fd.Cardinality() == protoreflect.Required {
			kind = 0 // the runtime does not check required fields
		}
		enum := vd.Enum()
		goesmAddField(p, int(fd.Number()), fd.JSONName(), fd.TextName(), oneof, int(kind), int(keyKind), flags, enum,
			enum != nil && enum.FullName() == genid.NullValue_enum_fullname)
	}
	goesmEndPlan(p)
	return true
}
