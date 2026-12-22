package lower

import (
	"fmt"
	"go/ast"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

// TestProtoUse checks what protoUse finds in the types of a package, and
// which coders of protobuf's runtime it leaves for them.
func TestProtoUse(t *testing.T) {
	const message = `func (*M) ProtoMessage() {}
func (*M) ProtoReflect() protoreflect.Message { return nil }
`
	cases := []struct {
		name, src, want string
		coders          string // the coder variables fieldCoder and encoderFuncsForValue keep
	}{
		{"none", message + `type M struct{ A int }`, "[][][][]", ""},
		{"string", message + "type M struct{ A string `protobuf:\"bytes,1,opt,name=a,proto3\"` }", "[String][][][]",
			// A string may be a []byte in Go.
			"coderBytes coderBytesNoZero coderBytesNoZeroValidateUTF8 coderBytesValidateUTF8 " +
				"coderString coderStringNoZero coderStringNoZeroValidateUTF8 coderStringPtr coderStringPtrValidateUTF8 coderStringValidateUTF8"},
		{"lists", message + "type M struct{ A []string `protobuf:\"bytes,1,rep,name=a\"`; B []float32 `protobuf:\"fixed32,2,rep,packed,name=b\"` }", "[][Float String][][]",
			"coderBytesSlice coderBytesSliceValidateUTF8 coderFloatPackedSlice coderFloatSlice coderStringSlice coderStringSliceValidateUTF8"},
		{"group", message + "type M struct{ A *M `protobuf:\"group,1,opt,name=a\"` }", "[Group][][][]", "makeGroupFieldCoder"},
		{"messages", message + "type M struct{ A *M `protobuf:\"bytes,1,opt,name=a\"`; B []*M `protobuf:\"bytes,1,rep,name=b\"` }", "[Message][Message][][]",
			"makeMessageFieldCoder makeMessageSliceFieldCoder"},
		{"map", message + "type M struct{ A map[string]int64 `protobuf:\"bytes,1,rep,name=a\" protobuf_key:\"bytes,1,opt,name=key\" protobuf_val:\"zigzag64,2,opt,name=value\"` }", "maps [][][Sint64 String][]",
			"coderSint64Value coderStringValue coderStringValueValidateUTF8 encoderFuncsForMap"},
		{"default", message + "type M struct{ A *string `protobuf:\"bytes,1,opt,name=a,def=x,rep,y\"` }", "[String][][][]", ""},
		{"every encoding", message + `type M struct {
	B bool ` + "`protobuf:\"varint,1,opt,name=b\"`" + `
	U32 *uint32 ` + "`protobuf:\"varint,1,opt,name=b\"`" + `
	U64 uint64 ` + "`protobuf:\"varint,1,opt,name=b\"`" + `
	S32 int32 ` + "`protobuf:\"zigzag32,1,opt,name=b\"`" + `
	Data []byte ` + "`protobuf:\"bytes,1,opt,name=b\"`" + `
	SF32 int32 ` + "`protobuf:\"fixed32,1,opt,name=b\"`" + `
	F32 uint32 ` + "`protobuf:\"fixed32,1,opt,name=b\"`" + `
	SF64 int64 ` + "`protobuf:\"fixed64,1,opt,name=b\"`" + `
	F64 uint64 ` + "`protobuf:\"fixed64,1,opt,name=b\"`" + `
	D *float64 ` + "`protobuf:\"fixed64,1,opt,name=b\"`" + `
	I64 []int64 ` + "`protobuf:\"varint,1,rep,packed,name=b\"`" + `
}`, "[Bool Bytes Double Fixed32 Fixed64 Sfixed32 Sfixed64 Sint32 Uint32 Uint64][Int64][][]", ""},
		{"enum", message + `type M struct { E E ` + "`protobuf:\"varint,1,opt,name=e,enum=p.E\"`" + ` }
type E int32
func (E) Descriptor() protoreflect.EnumDescriptor { return nil }`, "[Enum Int32][][][]", ""},
		{"legacy enum", message + `type M struct { E *E ` + "`protobuf:\"varint,1,opt,name=e,enum=p.E\"`" + ` }
type E int32`, "legacyEnum [Enum Int32][][][]", ""},
		{"enum of any type", `var _ = protoimpl.X.EnumDescriptorOf(any(nil))`, "legacyEnum [][][][]", ""},
		{"oneof", message + "type M struct{ A any `protobuf_oneof:\"a\"` }\ntype w struct { D float64 `protobuf:\"fixed64,1,opt,name=d,oneof\"` }", "[Double][][][]", ""},
		{"legacy", `type M struct{}
func (*M) ProtoMessage() {}`, "legacy [][][][]", ""},
		{"legacy value", `type M struct{}
func (M) ProtoMessage() {}`, "legacy [][][][]", ""},
		{"legacy by embedding", `type M struct{ protoiface.MessageV1 }`, "legacy [][][][]", ""},
		{"legacy field", message + "type M struct{ A *N `protobuf:\"bytes,1,opt,name=a\"` }\ntype N struct{}", "legacy [Message][][][]", ""},
		{"embedded message", message + `type M struct{}
type N struct{ *M }`, "[][][][]", ""},
		{"opaque", message + "type M struct { state protoimpl.MessageState `protogen:\"opaque.v1\"`; list *[]*M `protobuf:\"bytes,1,rep,name=list\"` }", "opaque [][Message][][]", ""},
		{"hybrid", message + "type M struct { state protoimpl.MessageState `protogen:\"hybrid.v1\"` }", "[][][][]", ""},
		{"lazy", message + `type M struct { XXX_lazyUnmarshalInfo protoimpl.LazyUnmarshalInfo }`, "lazy [][][][]", ""},
		{"foreign", message + `type M struct{}
func (*M) ProtoMethods() *protoiface.Methods { return nil }`, "foreign [][][][]", ""},
		{"extensions", `var exts = []protoimpl.ExtensionInfo{
	{ExtensionType: (*int32)(nil), Tag: "zigzag32,1,opt,name=a"},
	{ExtensionType: ([]bool)(nil), Tag: "varint,1,rep,packed,name=b"},
	{ExtensionType: ([]byte)(nil), Tag: "bytes,1,opt,name=c"},
}
var E_a = &exts[0]
var _ = protoimpl.TypeBuilder{ExtensionInfos: exts}
func f(x *protoimpl.ExtensionInfo, y []*protoimpl.ExtensionInfo) {}`, "extensions [][][Bytes Sint32][Bool]",
			"coderBoolPackedSliceValue coderBoolSliceValue coderBytesValue coderSint32Value"},
		{"extension of the first API", `var E_a = &protoimpl.ExtensionInfo{ExtensionType: (*string)(nil), Tag: "bytes,1,opt,name=a"}`, "extensions legacyExts [][][String][]", ""},
		{"extensions of the first API", `var exts = []*protoimpl.ExtensionInfo{{ExtensionType: (*string)(nil), Tag: "bytes,1,opt,name=a"}}`, "extensions legacyExts [][][String][]", ""},
		{"extension alias", `type desc = protoimpl.ExtensionInfo
var E_a = &desc{ExtensionType: (*string)(nil), Tag: "bytes,1,opt,name=a"}`, "extensions legacyExts [][][String][]", ""},
		{"extension without a tag", `var E_a = &protoimpl.ExtensionInfo{ExtensionType: (*string)(nil)}`, "all", ""},
		{"new extension", `var E_a = new(protoimpl.ExtensionInfo)`, "all", ""},
		{"extension variable", `var a protoimpl.ExtensionInfo`, "all", ""},
		{"extension slice", `var a = make([]protoimpl.ExtensionInfo, 1)`, "all", ""},
		{"extension array", `var a = [2]protoimpl.ExtensionInfo{1: {ExtensionType: (*string)(nil), Tag: "bytes,1,opt,name=a"}}`, "all", ""},
		{"extension type", `type T struct{ protoreflect.ExtensionType }
func (T) TypeDescriptor() protoreflect.ExtensionTypeDescriptor { return nil }`, "extensions", ""},
	}
	dir, err := filepath.Abs("../../testdata/usecases")
	if err != nil {
		t.Fatal(err)
	}
	overlay := map[string][]byte{}
	var patterns []string
	for i, c := range cases {
		p := fmt.Sprintf("p%d", i)
		overlay[filepath.Join(dir, "scan", p, "p.go")] = []byte(`package p

import (
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/runtime/protoiface"
	"google.golang.org/protobuf/runtime/protoimpl"
)

var _ protoreflect.Message
var _ protoiface.Methods
var _ protoimpl.MessageState

` + c.src)
		patterns = append(patterns, "./scan/"+p)
	}
	pkgs, err := packages.Load(&packages.Config{
		Mode: packages.LoadAllSyntax, Dir: dir, Overlay: overlay,
	}, append(patterns, protoImplPath)...)
	if err != nil {
		t.Fatal(err)
	}
	var impl *packages.Package
	byPath := map[string]*packages.Package{}
	for _, pkg := range pkgs {
		for _, err := range pkg.Errors {
			t.Fatal(err)
		}
		byPath[pkg.PkgPath] = pkg
		if pkg.PkgPath == protoImplPath {
			impl = pkg
		}
	}
	all := "[" + strings.Join(slices.Sorted(slices.Values(allProtoKinds)), " ") + "]"
	switches := protoSwitches(impl)
	for i, c := range cases {
		u := &protoUse{}
		u.scan(byPath[fmt.Sprintf("usecases/scan/p%d", i)])
		want := c.want
		switch want {
		case "all":
			want = "extensions legacyExts [][]" + all + all
		case "extensions":
			want = "extensions [][]" + all + all
		}
		if got := u.String(); got != want {
			t.Errorf("%s: %s, want %s", c.name, got, want)
		}
		if c.coders == "" {
			continue
		}
		restore := switches()
		trimCoders(impl, u)
		if got := strings.Join(protoCoders(impl), " "); got != c.coders {
			t.Errorf("%s: coders %s, want %s", c.name, got, c.coders)
		}
		restore()
	}
	// The source of the runtime has the switches that trimCoders looks for.
	restore := switches()
	trimCoders(impl, &protoUse{})
	if got := protoCoders(impl); len(got) > 0 {
		t.Errorf("a program without fields keeps %v", got)
	}
	restore()
	if n := len(protoCoders(impl)); n < 100 {
		t.Errorf("only %d coders", n)
	}
}

// protoSwitches returns a function that remembers the cases of the switches
// in impl's coder functions and returns one that puts them back.
func protoSwitches(impl *packages.Package) func() func() {
	return func() func() {
		saved := map[*ast.BlockStmt][]ast.Stmt{}
		eachCoderFunc(impl, func(fd *ast.FuncDecl) {
			ast.Inspect(fd, func(n ast.Node) bool {
				if sw, ok := n.(*ast.SwitchStmt); ok {
					saved[sw.Body] = sw.Body.List
				}
				return true
			})
		})
		return func() {
			for b, list := range saved {
				b.List = list
			}
		}
	}
}

// protoCoders returns the names of what fieldCoder and encoderFuncsForValue
// of impl choose from.
func protoCoders(impl *packages.Package) []string {
	names := map[string]bool{}
	eachCoderFunc(impl, func(fd *ast.FuncDecl) {
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && (strings.HasPrefix(id.Name, "coder") || strings.HasPrefix(id.Name, "make") || id.Name == "encoderFuncsForMap") {
				names[id.Name] = true
			}
			return true
		})
	})
	var list []string
	for name := range names {
		list = append(list, name)
	}
	sort.Strings(list)
	return list
}

func eachCoderFunc(impl *packages.Package, f func(*ast.FuncDecl)) {
	for _, file := range impl.Syntax {
		for _, d := range file.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && (fd.Name.Name == "fieldCoder" || fd.Name.Name == "encoderFuncsForValue") {
				f(fd)
			}
		}
	}
}
