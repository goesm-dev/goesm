//go:build goesm

package impl

import (
	"google.golang.org/protobuf/internal/encoding/messageset"
	"google.golang.org/protobuf/internal/genid"
	"google.golang.org/protobuf/internal/strs"
	"google.golang.org/protobuf/reflect/protoreflect"
)

//goesm:requires OneofWrappers Desc

// goesmPlan is what the runtime keeps of a message type (Plan in
// runtime/src/protoplan.ts).
type goesmPlan struct{ _ int }

func goesmNewPlan(x protoreflect.ProtoMessage, name string, oneofs []interface{}, ok bool) *goesmPlan
func goesmAddField(p *goesmPlan, num int, jsonName, textName, oneof string, kind, keyKind, flags int, enum protoreflect.EnumDescriptor, isNull bool)
func goesmEndPlan(p *goesmPlan)

// GoesmDescribe describes the type of x, the message of m, to the runtime's
// encoders and decoders, which the patches of the packages protojson and
// proto call.
func (m *messageState) GoesmDescribe(x protoreflect.ProtoMessage) {
	mi := m.messageInfo()
	md := mi.Desc
	p := goesmNewPlan(x, string(md.FullName()), mi.OneofWrappers, !messageset.IsMessageSet(md))
	if p == nil {
		return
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
		utf8 := false
		if fd.IsMap() {
			flags |= 4
			keyKind = fd.MapKey().Kind()
			utf8 = keyKind == protoreflect.StringKind && strs.EnforceUTF8(fd.MapKey())
			vd = fd.MapValue()
		} else if fd.IsList() {
			flags |= 2
		}
		if fd.IsPacked() {
			flags |= 16
		}
		if utf8 || vd.Kind() == protoreflect.StringKind && strs.EnforceUTF8(vd) {
			flags |= 32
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
		text := string(fd.Name())
		if t, ok := fd.(interface{ TextName() string }); ok { // since v1.26
			text = t.TextName()
		}
		goesmAddField(p, int(fd.Number()), fd.JSONName(), text, oneof, int(kind), int(keyKind), flags, enum,
			enum != nil && enum.FullName() == genid.NullValue_enum_fullname)
	}
	goesmEndPlan(p)
}
