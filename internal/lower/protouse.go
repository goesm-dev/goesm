package lower

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/tools/go/packages"
)

// The protobuf runtime (internal/impl of google.golang.org/protobuf) works on
// every message there may be: those protoc-gen-go wrote before 2020, which
// have no ProtoReflect method and whose descriptor it derives or
// decompresses, those of the opaque API, fields that are decoded when they
// are read, extensions, messages other packages implement, and fields of all
// 18 kinds. It decides by reflection, at run time, so a client of one service
// with a few strings carried all of it. Which of these a program has can be
// told from its types: a message is a Go type with methods and struct tags
// that generated code declares. protoUse looks for them, and what no message
// of the program uses is left out: functions as stubs that panic (protoLeftOut),
// and the cases of the switches that choose the coder of a field by its kind
// (trimCoders), which then end in the runtime's own panic for a field it has
// no coder for.

const (
	protobufPath  = "google.golang.org/protobuf"
	protoImplPath = protobufPath + "/internal/impl"
	protoLazyPath = protobufPath + "/internal/protolazy"
)

// protoUse is what the messages of a program use of the protobuf runtime.
type protoUse struct {
	legacy     bool // messages without ProtoReflect
	opaque     bool // messages of the opaque API
	lazy       bool // messages with fields decoded when they are read
	foreign    bool // implementations of protoreflect.Message outside the runtime
	extensions bool // extension fields
	legacyExts bool // extension fields without a descriptor
	legacyEnum bool // enums without the methods of protoreflect.Enum
	maps       bool // map fields

	// The kinds of the fields, and of the values in interfaces: keys and
	// values of maps, and extension fields. Index 1 is of repeated fields.
	fields, values [2]protoKinds
}

// protoKinds is a set of kinds, as the names of protoreflect's constants
// without "Kind".
type protoKinds map[string]bool

// allProtoKinds are the kinds of fields.
var allProtoKinds = []string{
	"Bool", "Enum", "Int32", "Sint32", "Uint32", "Int64", "Sint64", "Uint64",
	"Sfixed32", "Fixed32", "Float", "Sfixed64", "Fixed64", "Double",
	"String", "Bytes", "Message", "Group",
}

func (k *protoKinds) add(kinds ...string) {
	if *k == nil {
		*k = protoKinds{}
	}
	for _, kind := range kinds {
		(*k)[kind] = true
	}
}

// protoUse returns what the program's messages use of the protobuf runtime,
// or nil if it is not a dependency of the program. The first call takes the
// cases for other kinds out of the runtime's syntax (trimCoders).
func (p *Program) protoUse() *protoUse {
	p.protoUseOnce.Do(func() {
		var impl *packages.Package
		for _, pkg := range p.Pkgs {
			if pkg.PkgPath == protoImplPath && p.Deps[pkg] {
				impl = pkg
			}
		}
		if impl == nil {
			return
		}
		u := &protoUse{}
		for _, pkg := range p.Pkgs {
			if !p.std[pkg] && pkg != impl {
				u.scan(pkg)
			}
		}
		u.legacyEnum = u.legacyEnum || u.legacy || u.legacyExts
		if u.legacy {
			// Their fields are what their authors made them.
			u.maps = true
			u.fields[0].add(allProtoKinds...)
			u.fields[1].add(allProtoKinds...)
			u.values[0].add(allProtoKinds...)
		}
		trimCoders(impl, u)
		p.protoUsed = u
	})
	return p.protoUsed
}

// String lists the uses, for the cache keys of the runtime's packages.
func (u *protoUse) String() string {
	if u == nil {
		return "none"
	}
	var b strings.Builder
	for _, f := range []struct {
		name string
		on   bool
	}{
		{"legacy", u.legacy}, {"opaque", u.opaque}, {"lazy", u.lazy}, {"foreign", u.foreign},
		{"extensions", u.extensions}, {"legacyExts", u.legacyExts}, {"legacyEnum", u.legacyEnum}, {"maps", u.maps},
	} {
		if f.on {
			b.WriteString(f.name + " ")
		}
	}
	for _, k := range []protoKinds{u.fields[0], u.fields[1], u.values[0], u.values[1]} {
		var names []string
		for name := range k {
			names = append(names, name)
		}
		sort.Strings(names)
		b.WriteString("[" + strings.Join(names, " ") + "]")
	}
	return b.String()
}

// scan adds the messages and extensions that pkg declares.
func (u *protoUse) scan(pkg *packages.Package) {
	info := pkg.TypesInfo
	if c, ok := pkg.Types.Scope().Lookup("hasProtoMethods").(*types.Const); ok && pkg.PkgPath == protobufPath+"/proto" && !constant.BoolVal(c.Val()) {
		u.foreign = true // built with the tag protoreflect: every message
	}
	for _, f := range pkg.Syntax {
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				if n.Recv == nil {
					break
				}
				switch n.Name.Name {
				case "ProtoMessage":
					if fn, ok := info.Defs[n.Name].(*types.Func); ok && legacyMessage(fn.Signature().Recv().Type(), pkg.Types) {
						u.legacy = true
					}
				case "ProtoMethods":
					u.foreign = true
				case "TypeDescriptor":
					// A protoreflect.ExtensionType: the kind of its field is
					// known when the program runs.
					u.extensions = true
					u.values[0].add(allProtoKinds...)
					u.values[1].add(allProtoKinds...)
				}
			case *ast.SelectorExpr:
				// protoimpl.X.EnumOf(e) and the like take any value.
				if fn, ok := info.Uses[n.Sel].(*types.Func); ok && protoEnumExports[fn.FullName()] && !strings.HasPrefix(pkg.PkgPath, protobufPath+"/") {
					u.legacyEnum = true
				}
			case *ast.StructType:
				if st, ok := info.TypeOf(n).(*types.Struct); ok {
					u.addStruct(st, pkg.Types)
				}
			}
			return true
		})
	}
	u.scanExtensions(pkg)
}

// protoEnumExports are the functions that give an enum of any Go type a
// descriptor. The runtime passes the types of fields.
var protoEnumExports = map[string]bool{
	"(" + protoImplPath + ".Export).EnumOf":           true,
	"(" + protoImplPath + ".Export).EnumDescriptorOf": true,
	"(" + protoImplPath + ".Export).EnumTypeOf":       true,
}

// legacyMessage reports whether a pointer to t has the method ProtoMessage
// of a message but no ProtoReflect.
func legacyMessage(t types.Type, pkg *types.Package) bool {
	if types.IsInterface(t) {
		return false
	}
	if ptr, ok := types.Unalias(t).(*types.Pointer); ok {
		t = ptr.Elem()
	}
	return hasMethod(t, pkg, "ProtoMessage") && !hasMethod(t, pkg, "ProtoReflect")
}

func hasMethod(t types.Type, pkg *types.Package, name string) bool {
	obj, _, _ := types.LookupFieldOrMethod(t, true, pkg, name)
	_, ok := obj.(*types.Func)
	return ok
}

// addStruct adds the fields of st, which may be the struct of a message, or
// the one a message's oneof keeps a field in.
func (u *protoUse) addStruct(st *types.Struct, pkg *types.Package) {
	for i := range st.NumFields() {
		f := st.Field(i)
		if f.Embedded() && !u.legacy && legacyMessage(st, pkg) {
			// It has the method of an embedded field.
			u.legacy = true
		}
		switch f.Name() {
		case "lazyFields", "XXX_lazyUnmarshalInfo":
			u.lazy = true
		}
		if st.Tag(i) == "" {
			continue
		}
		tags := reflect.StructTag(st.Tag(i))
		if i == 0 && strings.HasPrefix(tags.Get("protogen"), "opaque.") {
			u.opaque = true
		}
		tag, ok := tags.Lookup("protobuf")
		if !ok {
			continue
		}
		t := f.Type()
		if m, ok := pointed(t).Underlying().(*types.Map); ok {
			u.maps = true
			u.addField(&u.values, tags.Get("protobuf_key"), m.Key(), pkg)
			u.addField(&u.values, tags.Get("protobuf_val"), m.Elem(), pkg)
			continue
		}
		u.addField(&u.fields, tag, t, pkg)
	}
}

// addField adds a field with the struct tag tag, as in
// "varint,1,opt,name=id,proto3", and the Go type t, or nil if it is not known.
func (u *protoUse) addField(kinds *[2]protoKinds, tag string, t types.Type, pkg *types.Package) {
	tag, _, _ = strings.Cut(tag, ",def=") // which takes the rest of the tag
	parts := strings.Split(tag, ",")
	repeated, enum := 0, false
	for _, part := range parts[1:] {
		if part == "rep" {
			repeated = 1
		}
		enum = enum || strings.HasPrefix(part, "enum=")
	}
	basic := types.Invalid
	bytes, message := false, false
	if t != nil {
		if repeated == 1 {
			if s, ok := pointed(t).Underlying().(*types.Slice); ok {
				t = s.Elem()
			}
		}
		if enum && !hasMethod(pointed(t), pkg, "Descriptor") {
			u.legacyEnum = true
		}
		switch b := pointed(t).Underlying().(type) {
		case *types.Struct:
			message = pointed(t) != t
			if message && !hasMethod(pointed(t), pkg, "ProtoReflect") {
				u.legacy = true
			}
		case *types.Basic:
			basic = b.Kind()
		case *types.Slice:
			if e, ok := b.Elem().Underlying().(*types.Basic); ok && e.Kind() == types.Uint8 {
				bytes = true
			}
		}
	}
	// pick adds the kinds of an encoding: the ones of the Go type.
	pick := func(all map[types.BasicKind][]string) {
		if names, ok := all[basic]; ok {
			kinds[repeated].add(names...)
			return
		}
		for _, names := range all {
			kinds[repeated].add(names...)
		}
	}
	switch parts[0] {
	case "varint":
		pick(map[types.BasicKind][]string{
			types.Bool: {"Bool"}, types.Int32: {"Int32", "Enum"}, types.Int64: {"Int64"},
			types.Uint32: {"Uint32"}, types.Uint64: {"Uint64"},
		})
	case "zigzag32":
		kinds[repeated].add("Sint32")
	case "zigzag64":
		kinds[repeated].add("Sint64")
	case "fixed32":
		pick(map[types.BasicKind][]string{types.Int32: {"Sfixed32"}, types.Uint32: {"Fixed32"}, types.Float32: {"Float"}})
	case "fixed64":
		pick(map[types.BasicKind][]string{types.Int64: {"Sfixed64"}, types.Uint64: {"Fixed64"}, types.Float64: {"Double"}})
	case "bytes":
		switch {
		case basic == types.String:
			kinds[repeated].add("String")
		case bytes:
			kinds[repeated].add("Bytes")
		case message:
			kinds[repeated].add("Message")
		default:
			kinds[repeated].add("String", "Bytes", "Message")
		}
	case "group":
		kinds[repeated].add("Group")
	default:
		kinds[repeated].add(allProtoKinds...)
	}
}

// pointed returns the type t points to, or t.
func pointed(t types.Type) types.Type {
	if ptr, ok := types.Unalias(t).(*types.Pointer); ok {
		return ptr.Elem()
	}
	return t
}

// scanExtensions adds the extension fields that pkg declares: the elements
// of the slices of impl.ExtensionInfo that generated code hands to its
// TypeBuilder, which come with a descriptor, and other values of the type,
// which the runtime makes a descriptor for (the first protobuf API).
func (u *protoUse) scanExtensions(pkg *packages.Package) {
	switch pkg.PkgPath {
	case protobufPath + "/internal/filetype", protobufPath + "/runtime/protoimpl":
		return // which name the type, but make no value of it
	}
	info := pkg.TypesInfo
	isInfo := func(t types.Type) bool {
		named, ok := types.Unalias(t).(*types.Named)
		return ok && named.Obj().Name() == "ExtensionInfo" && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == protoImplPath
	}
	// all adds an extension of which nothing is known.
	all := func() {
		u.extensions, u.legacyExts = true, true
		u.values[0].add(allProtoKinds...)
		u.values[1].add(allProtoKinds...)
	}
	uses := false
	for _, obj := range info.Uses {
		if tn, ok := obj.(*types.TypeName); ok && isInfo(tn.Type()) {
			uses = true
			break
		}
	}
	if !uses {
		return
	}
	built := map[types.Object]bool{} // the slices a TypeBuilder gets
	for _, f := range pkg.Syntax {
		ast.Inspect(f, func(n ast.Node) bool {
			if kv, ok := n.(*ast.KeyValueExpr); ok {
				if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "ExtensionInfos" {
					if v, ok := ast.Unparen(kv.Value).(*ast.Ident); ok {
						built[info.Uses[v]] = true
					}
				}
			}
			return true
		})
	}
	// add adds the extension of a literal's elements.
	add := func(lit *ast.CompositeLit) {
		u.extensions = true
		var tag string
		var typ types.Type
		for _, e := range lit.Elts {
			kv, ok := e.(*ast.KeyValueExpr)
			if !ok {
				all()
				return
			}
			switch kv.Key.(*ast.Ident).Name {
			case "Tag":
				if tv := info.Types[kv.Value]; tv.Value != nil && tv.Value.Kind() == constant.String {
					tag = constant.StringVal(tv.Value)
				}
			case "ExtensionType":
				typ = info.TypeOf(kv.Value)
			}
		}
		if tag == "" || typ == nil || types.IsInterface(typ) {
			all()
			return
		}
		u.addField(&u.values, tag, typ, pkg.Types)
	}
	for _, f := range pkg.Syntax {
		var stack []ast.Node
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return true
			}
			stack = append(stack, n)
			switch n := n.(type) {
			case *ast.CompositeLit:
				if !isInfo(pointed(info.TypeOf(n))) {
					break
				}
				add(n)
				if !generatedExtension(info, stack, built) {
					u.legacyExts = true
				}
			case *ast.Ident:
				tn, ok := info.Uses[n].(*types.TypeName)
				if !ok || !isInfo(tn.Type()) {
					break
				}
				// A pointer to the type and the type of a literal make no
				// value that is not looked at.
				i := len(stack) - 2
				if sel, ok := stack[i].(*ast.SelectorExpr); ok && sel.Sel == n {
					i--
				}
				switch q := stack[i].(type) {
				case *ast.StarExpr, *ast.CompositeLit:
				case *ast.TypeSpec:
					if !q.Assign.IsValid() {
						all()
					}
				case *ast.ArrayType:
					if lit, ok := stack[i-1].(*ast.CompositeLit); !ok || lit.Type != q || q.Len != nil {
						all()
					}
				default:
					all()
				}
			}
			return true
		})
	}
}

// generatedExtension reports whether the literal of an extension at the end
// of stack is an element of a slice in built, declared as
//
//	var file_x_proto_extTypes = []protoimpl.ExtensionInfo{{...}, ...}
func generatedExtension(info *types.Info, stack []ast.Node, built map[types.Object]bool) bool {
	if len(stack) < 3 {
		return false
	}
	list, ok := stack[len(stack)-2].(*ast.CompositeLit)
	if !ok {
		return false
	}
	spec, ok := stack[len(stack)-3].(*ast.ValueSpec)
	return ok && len(spec.Names) == 1 && len(spec.Values) == 1 && spec.Values[0] == list && built[info.Defs[spec.Names[0]]]
}

// protoLeftOut returns the functions of the protobuf runtime that the
// program never calls, by protoUse.
func (p *Program) protoLeftOut() map[string]bool {
	u := p.protoUse()
	if u == nil {
		return nil
	}
	left := map[string]bool{}
	add := func(unused bool, pkg string, names ...string) {
		if !unused {
			return
		}
		for _, name := range names {
			if recv, method, ok := strings.Cut(name, "."); ok {
				if ptr, isPtr := strings.CutPrefix(recv, "*"); isPtr {
					name = "(*" + pkg + "." + ptr + ")." + method
				} else {
					name = "(" + pkg + "." + recv + ")." + method
				}
			} else {
				name = pkg + "." + name
			}
			left[name] = true
		}
	}
	add(!u.legacy, protoImplPath, "legacyWrapMessage", "legacyLoadMessageInfo", "legacyLoadMessageDesc")
	// Every message has methods of the runtime's.
	add(!u.legacy && !u.foreign, protobufPath+"/proto", "UnmarshalOptions.unmarshalMessageSlow",
		"MarshalOptions.marshalMessageSlow", "MarshalOptions.sizeMessageSlow", "checkInitializedSlow")
	add(!u.extensions, protoImplPath, "*ExtensionInfo.lazyInitSlow", "getExtensionFieldInfo")
	add(!u.legacyExts, protoImplPath, "*ExtensionInfo.initFromLegacy")
	add(!u.legacyEnum, protoImplPath, "legacyWrapEnum", "legacyLoadEnumType", "LegacyLoadEnumDesc")
	add(!u.opaque, protoImplPath, "opaqueInitHook")
	add(!u.lazy, protoImplPath, "*MessageInfo.unmarshalPointerLazy", "*MessageInfo.lazyUnmarshal")
	add(!u.lazy, protoLazyPath, "*XXX_lazyUnmarshalInfo.AllowedPartial", "*XXX_lazyUnmarshalInfo.SizeField", "*XXX_lazyUnmarshalInfo.AppendField")
	return left
}

// protoOpaqueHook is called for every message and reports whether it is of
// the opaque API. It returns false where the program has none.
const protoOpaqueHook = protoImplPath + ".opaqueInitHook"

// trimCoders takes the cases for kinds of fields that no message has out of
// the functions of impl that choose the coder of a field.
func trimCoders(impl *packages.Package, u *protoUse) {
	for _, f := range impl.Syntax {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Recv != nil || fd.Body == nil {
				continue
			}
			switch fd.Name.Name {
			case "fieldCoder":
				trimKinds(impl.TypesInfo, fd, u, &u.fields)
			case "encoderFuncsForValue":
				trimKinds(impl.TypesInfo, fd, u, &u.values)
			}
		}
	}
}

// trimKinds takes the cases for fields that the program does not have out of
// fd, whose body is a switch between the shapes of a field, as
//
//	switch {
//	case fd.IsMap():
//		return encoderFuncsForMap(fd, ft)
//	case fd.Cardinality() == protoreflect.Repeated && !fd.IsPacked():
//		switch fd.Kind() {
//		case protoreflect.BoolKind:
func trimKinds(info *types.Info, fd *ast.FuncDecl, u *protoUse, kinds *[2]protoKinds) {
	for _, s := range fd.Body.List {
		shapes, ok := s.(*ast.SwitchStmt)
		if !ok || shapes.Tag != nil {
			continue
		}
		var kept []ast.Stmt
		for _, s := range shapes.Body.List {
			shape := s.(*ast.CaseClause)
			set := kinds[0]
			unused := false
			for _, cond := range shape.List {
				ast.Inspect(cond, func(n ast.Node) bool {
					if sel, ok := n.(*ast.SelectorExpr); ok {
						switch sel.Sel.Name {
						case "Repeated":
							set = kinds[1]
						case "IsMap":
							unused = unused || !u.maps && cond == callOf(sel, cond)
						}
					}
					return true
				})
				if eq, ok := cond.(*ast.BinaryExpr); ok && eq.Op == token.EQL && len(shape.List) == 1 {
					if kind := kindConst(info, eq.Y); kind != "" && !set[kind] {
						unused = true
					}
				}
			}
			if unused {
				continue
			}
			kept = append(kept, shape)
			ast.Inspect(shape, func(n ast.Node) bool {
				sw, ok := n.(*ast.SwitchStmt)
				if !ok || sw.Tag == nil {
					return true
				}
				var used []ast.Stmt
				for _, s := range sw.Body.List {
					cc := s.(*ast.CaseClause)
					keep := cc.List == nil
					for _, e := range cc.List {
						if kind := kindConst(info, e); kind == "" || set[kind] {
							keep = true
						}
					}
					if keep {
						used = append(used, cc)
					}
				}
				sw.Body.List = used
				return true
			})
		}
		shapes.Body.List = kept
	}
}

// callOf returns cond if it is a call of sel.
func callOf(sel *ast.SelectorExpr, cond ast.Expr) ast.Expr {
	if call, ok := cond.(*ast.CallExpr); ok && call.Fun == sel {
		return cond
	}
	return nil
}

// kindConst returns the name of the constant e of protoreflect.Kind without
// "Kind", or "".
func kindConst(info *types.Info, e ast.Expr) string {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	c, ok := info.Uses[sel.Sel].(*types.Const)
	if !ok || c.Pkg() == nil || c.Pkg().Path() != protobufPath+"/reflect/protoreflect" {
		return ""
	}
	name, _ := strings.CutSuffix(c.Name(), "Kind")
	if _, err := strconv.Atoi(name); err == nil || name == c.Name() {
		return ""
	}
	return name
}
