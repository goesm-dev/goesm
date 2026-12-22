package lower

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"sort"

	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/types/typeutil"
)

// What reflection and unsafe.Pointer do to the values of variables
// (valueflow.go). Reflection stores values in variables without a statement
// that names them, and hands Go code values it made; a pointer converted
// through unsafe.Pointer stores them as those of another type.

// reflectUses is what the references to package reflect in some code, that
// of the whole program or what of it is reachable, let the program do.
type reflectUses struct {
	// lookups are the exported methods it looks up, and values those it
	// makes method values of. If exprs is set, it reads Method.Func, the
	// method expression of a method that a Type looks up.
	lookups, values nameSet
	exprs           bool

	used      bool // uses a function of package reflect
	moves     bool // assigns or converts values to other types, in any way
	sets      bool // stores values in what a Value refers to
	calls     bool // calls functions or methods
	callsVals bool // calls functions other than methods it looks up
	methods   bool // reaches a struct convertible to a reflect.Method, whose Func it can set
	makesFunc bool // makes functions (MakeFunc)
	makesType bool // makes values of the parameter and result types of functions
	anyFields bool // may read the fields of any type it comes across (fieldtables.go)

	// The program gets the pointers of values, as an unsafe.Pointer or a
	// uintptr, or makes values of pointers (NewAt), in packages other than
	// typedPointers and the standard library, which only compares and
	// prints the pointers of values. Nor do these packages pass on a
	// function they find in a value, other than by calling it, and
	// usedOutside says that another package uses reflection.
	unsafePtrs, uintPtrs, newAt, usedOutside bool
}

// A nameSet is a set of names, or of all names.
type nameSet struct {
	all   bool
	names map[string]bool
}

func (s *nameSet) has(name string) bool { return s.all || s.names[name] }
func (s *nameSet) any() bool            { return s.all || len(s.names) > 0 }

// add adds name, or all names if it is not known, and reports whether that
// makes a difference.
func (s *nameSet) add(name string, known bool) bool {
	switch {
	case s.all || known && s.names[name]:
		return false
	case !known:
		s.all = true
	case s.names == nil:
		s.names = map[string]bool{name: true}
	default:
		s.names[name] = true
	}
	return true
}

// makesValue reports whether reflection makes function values of methods
// named name.
func (r *reflectUses) makesValue(name string) bool {
	return r.values.has(name) || r.exprs && r.lookups.has(name)
}

// callsValues reports whether reflection may call a function value that it
// read from a variable: the program calls one, or it calls methods, and
// looks up those of reflect.Value that call one, or sets the Func of a
// reflect.Method.
func (r *reflectUses) callsValues() bool {
	return r.callsVals || r.calls && (r.lookups.has("Call") || r.lookups.has("CallSlice") || r.sets && r.methods)
}

// typedPointers are the packages whose conversions of unsafe.Pointer, and
// calls of reflect.NewAt, give back a pointer of the type it was made from:
// openUnsafe does not take them to give a value another type.
var typedPointers = map[string]bool{
	"sync/atomic": true,
	"google.golang.org/protobuf/internal/impl":        true,
	"google.golang.org/protobuf/internal/protolazy":   true,
	"google.golang.org/protobuf/reflect/protoreflect": true,
}

// typeReaders are the packages outside the standard library that read the
// parameter and result types of functions, but make no value of them that
// they store in an interface value. In the standard library only typeMakers
// do so.
var typeReaders = map[string]bool{
	"google.golang.org/protobuf/internal/descfmt": true,
	"google.golang.org/protobuf/internal/impl":    true,
}

var typeMakers = map[string]bool{"net/rpc": true, "testing/quick": true}

// reflectRef adds to r what a reference to obj in package pkg lets the
// program do, and reports whether that is more than before. name is the first
// argument of the call of obj, if it is known at compile time, and method
// says that the reference is a callsMethod call.
func (p *Program) reflectRef(r *reflectUses, pkg *packages.Package, obj types.Object, name string, known, method bool) bool {
	more := false
	set := func(b *bool, v bool) {
		more = more || v && !*b
		*b = *b || v
	}
	if v, ok := obj.(*types.Var); ok {
		// reflect.Method.Func
		if v.IsField() && v.Name() == "Func" && v.Pkg() != nil && v.Pkg().Path() == "reflect" {
			set(&r.exprs, true)
		}
		return more
	}
	fn, ok := obj.(*types.Func)
	if !ok {
		return false
	}
	other := !p.std[pkg] && !typedPointers[pkg.PkgPath]
	if fn.Pkg() != nil && fn.Pkg().Path() == "reflect" {
		set(&r.used, true)
		set(&r.usedOutside, other)
	}
	callee := p.reflectFunc(fn)
	set(&r.anyFields, (callee == "reflect.DeepEqual" || readsFields[callee] && !p.std[pkg]) && !fieldReader(pkg.PkgPath))
	switch callee {
	case "(reflect.Type).Method", "(reflect.Type).Methods":
		more = r.lookups.add("", false) || more
	case "(reflect.Type).MethodByName":
		more = r.lookups.add(name, known) || more
	case "(reflect.Value).Method", "(reflect.Value).Methods":
		more = r.lookups.add("", false) || more
		more = r.values.add("", false) || more
	case "(reflect.Value).MethodByName":
		more = r.lookups.add(name, known) || more
		more = r.values.add(name, known) || more
	case "(reflect.Value).Set", "(reflect.Value).SetIterKey", "(reflect.Value).SetIterValue", "reflect.Copy":
		set(&r.sets, true)
		set(&r.moves, true)
	case "(reflect.Value).Call", "(reflect.Value).CallSlice":
		set(&r.calls, true)
		set(&r.callsVals, !method)
		set(&r.moves, true)
	case "reflect.MakeFunc":
		set(&r.makesFunc, true)
		set(&r.moves, true)
	case "(reflect.Value).Convert", "(reflect.Value).SetMapIndex", "(reflect.Value).Send", "(reflect.Value).TrySend",
		"reflect.Append", "reflect.AppendSlice":
		set(&r.moves, true)
	case "(reflect.Type).In", "(reflect.Type).Ins", "(reflect.Type).Out", "(reflect.Type).Outs":
		set(&r.makesType, typeMakers[pkg.PkgPath] || !p.std[pkg] && !typeReaders[pkg.PkgPath])
	case "(reflect.Value).UnsafePointer":
		set(&r.unsafePtrs, other)
	case "(reflect.Value).Pointer", "(reflect.Value).UnsafeAddr":
		set(&r.uintPtrs, other)
	case "reflect.NewAt":
		set(&r.newAt, other)
	}
	return more
}

// reflectFunc returns the full name of the function of package reflect that
// a reference to fn may refer to: that of fn, or, if fn is a method of an
// interface type of another package, as a program can declare to call the
// methods of reflect's types through, that of the method of Value or Type
// it can be. It returns "" if there is none.
func (p *Program) reflectFunc(fn *types.Func) string {
	if fn.Pkg() == nil {
		return ""
	}
	if fn.Pkg().Path() == "reflect" {
		return fn.FullName()
	}
	switch fn.Name() {
	case "Method", "Methods", "MethodByName", "Set", "SetIterKey", "SetIterValue", "SetMapIndex", "Convert", "Send", "TrySend",
		"Call", "CallSlice", "In", "Ins", "Out", "Outs", "UnsafePointer", "Pointer", "UnsafeAddr",
		"Field", "Fields", "FieldByIndex", "FieldByIndexErr", "FieldByName", "FieldByNameFunc":
	default:
		return ""
	}
	if !abstractMethod(fn) {
		return ""
	}
	for _, pkg := range p.Pkgs {
		if pkg.PkgPath != "reflect" {
			continue
		}
		for _, name := range []string{"Value", "Type"} {
			obj, _, _ := types.LookupFieldOrMethod(pkg.Types.Scope().Lookup(name).Type(), true, pkg.Types, fn.Name())
			if m, ok := obj.(*types.Func); ok && types.Identical(stripRecv(m.Signature()), stripRecv(fn.Signature())) {
				return m.FullName()
			}
		}
	}
	return ""
}

// callsMethod reports whether call, in body, is a call of the Call or
// CallSlice of a reflect.Value that is always a method reflection looked up,
// if nothing sets the Func of a reflect.Method (setsMethodFunc), and passes
// it no function that only reflection reads: the arguments are new values,
// or made of expressions of types other than interface types and those of
// package reflect, whose own methods (Value.Set) could store the function
// that a Value refers to.
func callsMethod(info *types.Info, body ast.Node, call *ast.CallExpr) bool {
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Call" && sel.Sel.Name != "CallSlice" || len(call.Args) != 1 {
		return false
	}
	callee := func(e ast.Expr) (string, *ast.CallExpr) {
		if call, ok := ast.Unparen(e).(*ast.CallExpr); ok {
			if fn, ok := typeutil.Callee(info, call).(*types.Func); ok {
				return fn.FullName(), call
			}
		}
		return "", nil
	}
	if !info.Types[call.Args[0]].IsNil() {
		args, ok := ast.Unparen(call.Args[0]).(*ast.CompositeLit)
		if !ok {
			return false
		}
		for _, arg := range args.Elts {
			switch name, call := callee(arg); name {
			case "reflect.New", "reflect.Zero":
			case "reflect.ValueOf":
				t := info.TypeOf(call.Args[0])
				if elem, ok := derefType(t); ok {
					t = elem
				}
				n, _ := types.Unalias(t).(*types.Named)
				if types.IsInterface(t) || n != nil && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == "reflect" {
					return false
				}
			default:
				return false
			}
		}
	}
	return comesFrom(info, body, sel.X, func(e ast.Expr) bool {
		name, _ := callee(e)
		return name == "(reflect.Value).Method" || name == "(reflect.Value).MethodByName" || isMethodFunc(info, e)
	})
}

// isMethodFunc reports whether e selects the Func of a reflect.Method.
func isMethodFunc(info *types.Info, e ast.Expr) bool {
	v := selectedFunc(info, e)
	return v != nil && v.Pkg() != nil && v.Pkg().Path() == "reflect"
}

// selectedFunc returns the field e selects if it may be the Func of a struct
// that is convertible to a reflect.Method (isFuncValue), or nil.
func selectedFunc(info *types.Info, e ast.Expr) *types.Var {
	if sel, ok := ast.Unparen(e).(*ast.SelectorExpr); ok {
		if v, ok := info.Uses[sel.Sel].(*types.Var); ok && isFuncValue(v) {
			return v
		}
	}
	return nil
}

// isFuncValue reports whether v is a field Func of type reflect.Value.
func isFuncValue(v *types.Var) bool {
	return v.IsField() && v.Name() == "Func" && isReflectType(v.Type(), "Value")
}

// funcValueField reports whether t has a field that isFuncValue.
func funcValueField(t *types.Struct) bool {
	for i := 0; i < t.NumFields(); i++ {
		if isFuncValue(t.Field(i)) {
			return true
		}
	}
	return false
}

func isReflectType(t types.Type, name string) bool {
	named, ok := types.Unalias(t).(*types.Named)
	return ok && named.Obj().Name() == name && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "reflect"
}

// setsMethodFunc reports whether n may set the Func of a reflect.Method, or
// of a struct that is converted to one, which then need not be a method.
func setsMethodFunc(info *types.Info, n ast.Node) bool {
	sets := func(e ast.Expr) bool { return e != nil && selectedFunc(info, e) != nil }
	switch n := n.(type) {
	case *ast.CompositeLit:
		if len(n.Elts) == 0 {
			return false
		}
		t := info.TypeOf(n).Underlying()
		if ptr, ok := t.(*types.Pointer); ok {
			t = ptr.Elem().Underlying()
		}
		st, ok := t.(*types.Struct)
		return ok && funcValueField(st)
	case *ast.AssignStmt:
		return slices.ContainsFunc(n.Lhs, sets)
	case *ast.RangeStmt:
		return sets(n.Key) || sets(n.Value)
	case *ast.UnaryExpr:
		return n.Op == token.AND && sets(n.X)
	}
	return false
}

// findReflectUses returns the uses of reflection of the whole program.
func (p *Program) findReflectUses() *reflectUses {
	uses := &reflectUses{}
	strs := &knownStrings{byTypes: p.byTypes}
	for _, pkg := range p.Pkgs {
		if pkg.PkgPath == "reflect" {
			continue
		}
		info := pkg.TypesInfo
		byName := false
		for _, obj := range info.Uses {
			if fn, ok := obj.(*types.Func); ok && fn.Name() == "MethodByName" && p.reflectFunc(fn) != "" {
				byName = true
				continue
			}
			p.reflectRef(uses, pkg, obj, "", false, false)
		}
		if !byName {
			continue
		}
		known := map[*ast.Ident]string{}
		for _, f := range pkg.Syntax {
			ast.Inspect(f, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					if id := identOf(n.Fun); id != nil && id.Name == "MethodByName" && len(n.Args) == 1 {
						if s, ok := strs.known(info, n.Args[0]); ok {
							known[id] = s
						}
					}
				case *ast.Ident:
					if n.Name == "MethodByName" {
						name, ok := known[n]
						p.reflectRef(uses, pkg, info.Uses[n], name, ok, false)
					}
				}
				return true
			})
		}
	}
	return uses
}

// A reflectWalk collects the function values and the fields of flowType that
// reflection gets from the values Go code stores in interface values, and
// that Go code gets from reflection.
type reflectWalk struct {
	uses  *reflectUses
	msets *typeutil.MethodSetCache
	// reads are the types with a method that reads its receiver.
	reads map[*types.TypeName]bool
	// seen are the types visited, by whether Go code gets values of them
	// that reflection made or changed.
	seen [2]typeutil.Map
	// structs are the struct types visited with fields the analysis
	// follows, and given those of the values Go code gets.
	structs, given []*types.Struct
	// fields are the exported fields of the structs visited, and set those
	// that reflection may have set in a struct Go code gets.
	fields []*types.Var
	set    map[*types.Var]bool
	// gets are the types of the function values reflection gets other than
	// from a field, and gives those of the ones Go code gets.
	gets, gives sigSet
}

// walkReflected sets p.reflectWalk to what reflection reaches from the types
// stored in interface values (findIfaceTypes), and from those Go code
// asserts an interface value to, which reflection may have made.
func (p *Program) walkReflected() {
	w := &reflectWalk{uses: p.reflects, msets: &p.msets, set: map[*types.Var]bool{}}
	p.reflectWalk = w
	if u := w.uses; !u.moves && !u.values.any() && !(u.exprs && u.lookups.any()) {
		return
	}
	w.reads = p.receiversRead()
	for _, t := range p.ifaceTypes.stored {
		w.visit(t, false, false)
	}
	p.eachAssertedType(func(t types.Type) { w.visit(t, true, false) })
	sort.Slice(w.fields, func(i, j int) bool { return w.fields[i].Pos() < w.fields[j].Pos() })
}

// receiversRead returns the types of the program with a method that uses its
// receiver.
func (p *Program) receiversRead() map[*types.TypeName]bool {
	reads := map[*types.TypeName]bool{}
	for _, pkg := range p.Pkgs {
		info := pkg.TypesInfo
		for _, f := range pkg.Syntax {
			for _, d := range f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok || fd.Recv == nil || deadDecl(d) || len(fd.Recv.List[0].Names) == 0 {
					continue
				}
				v, ok := info.Defs[fd.Recv.List[0].Names[0]].(*types.Var)
				if !ok {
					continue // _
				}
				t, _ := derefType(v.Type())
				n, ok := types.Unalias(t).(*types.Named)
				if !ok || reads[n.Obj()] {
					continue
				}
				fn, _ := info.Defs[fd.Name].(*types.Func)
				read := fn == nil || !p.goBody(fn, fd)
				if !read {
					ast.Inspect(fd.Body, func(m ast.Node) bool {
						if id, ok := m.(*ast.Ident); ok && info.Uses[id] == types.Object(v) {
							read = true
						}
						return !read
					})
				}
				if read {
					reads[n.Obj()] = true
				}
			}
		}
	}
	return reads
}

// visit visits a type of the values that reflection gets, of a struct field
// if field is set, and that Go code gets from reflection if given is.
func (w *reflectWalk) visit(t types.Type, given, field bool) {
	t = types.Unalias(t)
	if isTypeParam(t) {
		return // the instantiations' type arguments are stored types
	}
	if sig, ok := t.Underlying().(*types.Signature); ok && !field {
		w.gets.add(sig)
	}
	n, _ := t.(*types.Named)
	if n != nil && w.reads[n.Obj()] {
		// Reflection can make a value of any type it reaches, also of one
		// that is only stored by value: a method called through an
		// interface gets it as its receiver.
		given = true
	}
	dir := 0
	if given {
		dir = 1
	}
	if w.seen[dir].At(t) != nil {
		return
	}
	w.seen[dir].Set(t, true)
	if n != nil && !isIface(t) {
		ms := w.msets.MethodSet(types.NewPointer(n))
		for i := 0; i < ms.Len(); i++ {
			if fn := ms.At(i).Obj().(*types.Func); fn.Exported() && w.uses.lookups.has(fn.Name()) {
				w.call(fn.Signature(), true)
			}
		}
	}
	switch u := t.Underlying().(type) {
	case *types.Pointer:
		w.visit(u.Elem(), true, false)
	case *types.Slice:
		w.visit(u.Elem(), true, false)
	case *types.Array:
		w.visit(u.Elem(), given, false)
	case *types.Map:
		w.visit(u.Key(), true, false)
		w.visit(u.Elem(), true, false)
	case *types.Chan:
		w.visit(u.Elem(), true, false)
	case *types.Struct:
		if hasFlowField(u) {
			w.structs = append(w.structs, u)
			if given {
				w.given = append(w.given, u)
			}
		}
		for i := 0; i < u.NumFields(); i++ {
			f := u.Field(i)
			if f.Exported() && flowType(f.Type()) {
				w.fields = append(w.fields, f)
				if given && w.uses.sets {
					w.set[f] = true
				}
			}
			if f.Exported() || f.Embedded() {
				w.visit(f.Type(), given, true)
			}
		}
	case *types.Signature:
		if given {
			w.gives.add(u)
		}
		w.call(u, false)
	}
}

// call visits the types of the values that reflection passes and gets when
// it calls a function of signature sig, a method if method is set, or makes
// one for Go code to call, and when it makes values of the types sig names.
func (w *reflectWalk) call(sig *types.Signature, method bool) {
	u := w.uses
	makes := u.makesFunc && !method
	tuple := func(t *types.Tuple, gets, gives bool) {
		for i := 0; i < t.Len(); i++ {
			if gets || gives {
				w.visit(t.At(i).Type(), gives, false)
			}
		}
	}
	tuple(sig.Params(), makes, u.calls || u.makesType)
	tuple(sig.Results(), u.calls, makes || u.makesType)
}

// eachAssertedType calls f for each type other than an interface type that
// Go code asserts an interface value to, in a type assertion or switch:
// the type arguments of the program's instantiations for one that is a type
// parameter.
func (p *Program) eachAssertedType(f func(t types.Type)) {
	generic := false
	for _, pkg := range p.Pkgs {
		info := pkg.TypesInfo
		assert := func(e ast.Expr) {
			if tv, ok := info.Types[e]; !ok || !tv.IsType() || isIface(tv.Type) {
				return
			} else if hasTypeParam(tv.Type) {
				generic = true
			} else {
				f(tv.Type)
			}
		}
		for _, file := range pkg.Syntax {
			ast.Inspect(file, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.TypeAssertExpr:
					if n.Type != nil {
						assert(n.Type)
					}
				case *ast.CaseClause:
					for _, e := range n.List {
						assert(e)
					}
				}
				return true
			})
		}
	}
	if !generic {
		return
	}
	for _, pkg := range p.Pkgs {
		for _, inst := range pkg.TypesInfo.Instances {
			for i := 0; i < inst.TypeArgs.Len(); i++ {
				if t := inst.TypeArgs.At(i); !isIface(t) && !isTypeParam(t) {
					f(t)
				}
			}
		}
	}
}

// openReflected opens the fields that reflection can store an unknown value
// in. An interface field takes any value that implements its type; a
// function field takes a function value that reflection gets from elsewhere
// than a field, one it makes of a method or with MakeFunc, or that of a
// field it reads (valueFlow.copies).
func (p *Program) openReflected(flow *valueFlow) {
	w := p.reflectWalk
	var funcs []*types.Var
	for _, f := range w.fields {
		sig, ok := f.Type().Underlying().(*types.Signature)
		if ok {
			funcs = append(funcs, f)
		}
		if v := p.fieldVar(f); v != nil && w.set[f] && (!ok || p.reflectMakes(sig)) {
			flow.open[v] = true
		}
	}
	for _, f := range funcs {
		for _, g := range funcs {
			v, r := p.fieldVar(f), p.fieldVar(g)
			if w.set[f] && v != nil && r != nil && v != r && !flow.open[v] &&
				sigMatch(f.Type().Underlying().(*types.Signature), g.Type().Underlying().(*types.Signature)) {
				flow.copies[v] = append(flow.copies[v], r)
			}
		}
	}
	// It assigns and converts values of a struct type to another, with all
	// their fields.
	shapes := map[string][]*types.Struct{}
	for _, st := range w.structs {
		key := structShape(st)
		shapes[key] = append(shapes[key], st)
	}
	for _, st := range w.given {
		for _, o := range shapes[structShape(st)] {
			if !p.reflects.moves || o == st || !mayConvert(st, o) {
				continue
			}
			for i := 0; i < st.NumFields(); i++ {
				v, r := p.fieldVar(st.Field(i)), p.fieldVar(o.Field(i))
				if v != nil && r == nil {
					flow.open[v] = true // of a type parameter's type
				} else if v != r {
					flow.copies[v] = append(flow.copies[v], r)
				}
			}
		}
	}
}

// reflectMakes reports whether reflection can get a function value of
// signature sig other than from a struct field.
func (p *Program) reflectMakes(sig *types.Signature) bool {
	if p.reflects.makesFunc || p.reflectWalk.gets.match(sig) {
		return true
	}
	for name, impls := range p.ifaceImpls {
		if !p.reflects.makesValue(name) {
			continue
		}
		for _, im := range impls {
			if im.fn.Exported() && p.reflects.gives(im.fn, sig) {
				return true
			}
		}
	}
	return false
}

// gives reports whether a function value of signature sig may be one that
// reflection made of the method fn: its method value or, with the receiver
// as the first parameter, its method expression.
func (r *reflectUses) gives(fn *types.Func, sig *types.Signature) bool {
	own := fn.Signature()
	if r.values.has(fn.Name()) && sigMatch(sig, own) {
		return true
	}
	n := sig.Params().Len()
	if !r.exprs || !r.lookups.has(fn.Name()) || n == 0 {
		return false
	}
	var params []*types.Var
	for i := 1; i < n; i++ {
		params = append(params, sig.Params().At(i))
	}
	return sigMatch(types.NewSignatureType(nil, nil, nil, types.NewTuple(params...), sig.Results(), sig.Variadic()), own)
}

// reflectBinds reports whether a function value of signature s may be one
// that reflection made of the method fn (reflectUses.gives).
func (p *Program) reflectBinds(fn *types.Func, s *types.Signature) bool {
	if !fn.Exported() || !p.reflects.gives(fn, s) || !p.reflectWalk.gives.match(s) {
		return false
	}
	return p.live == nil || p.storedMethods[fn] && p.reflected(fn)
}

// A sigSet is a set of signatures without receivers.
type sigSet struct {
	seen typeutil.Map
	sigs []*types.Signature
}

func (s *sigSet) add(sig *types.Signature) {
	if s.seen.At(sig) != nil {
		return
	}
	s.seen.Set(sig, true)
	s.sigs = append(s.sigs, sig)
}

// match reports whether a signature of s may be that of a function value of
// signature sig (sigMatch).
func (s *sigSet) match(sig *types.Signature) bool {
	if s.seen.At(sig) != nil {
		return true
	}
	for _, o := range s.sigs {
		if sigMatch(sig, o) {
			return true
		}
	}
	return false
}

// openUnsafe opens the variables that a pointer converted from or to
// unsafe.Pointer reaches: the fields of the struct type it points to, and of
// what those contain and point to, may be stored and read as those of
// another type. A conversion in a generic function converts the type
// arguments that the generic functions and types of its package are
// instantiated with. A program that converts the pointers reflection gives
// it, or gives reflection pointers, may do so with any type reflection
// reaches.
func (p *Program) openUnsafe(flow *valueFlow) {
	var seen typeutil.Map
	generic := map[*types.Package]bool{} // of the type parameters reached
	var reach func(t types.Type)
	reach = func(t types.Type) {
		t = types.Unalias(t)
		if tp, ok := t.(*types.TypeParam); ok {
			generic[tp.Obj().Pkg()] = true
			return
		}
		if seen.At(t) != nil {
			return
		}
		seen.Set(t, true)
		switch u := t.Underlying().(type) {
		case *types.Pointer:
			reach(u.Elem())
		case *types.Slice:
			reach(u.Elem())
		case *types.Array:
			reach(u.Elem())
		case *types.Chan:
			reach(u.Elem())
		case *types.Map:
			reach(u.Key())
			reach(u.Elem())
		case *types.Struct:
			for i := 0; i < u.NumFields(); i++ {
				f := u.Field(i)
				if v := p.fieldVar(f); v != nil {
					flow.open[v] = true
				}
				reach(f.Type())
			}
		}
	}
	toPtr, fromUint := false, false // outside the standard library
	for _, pkg := range p.Pkgs {
		if typedPointers[pkg.PkgPath] {
			continue
		}
		info := pkg.TypesInfo
		for _, f := range pkg.Syntax {
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) != 1 {
					return true
				}
				if tv, ok := info.Types[unparen(call.Fun)]; !ok || !tv.IsType() {
					return true
				}
				dst, src := info.TypeOf(call.Fun), info.TypeOf(call.Args[0])
				if isUnsafePointer(under(dst)) {
					if isBasicKind(under(src), types.Uintptr) {
						fromUint = fromUint || !p.std[pkg]
					}
					reach(src)
				} else if isUnsafePointer(under(src)) {
					if _, ok := under(dst).(*types.Pointer); ok {
						toPtr = toPtr || !p.std[pkg]
					}
					reach(dst)
				}
				return true
			})
		}
	}
	// A //go:linkname pull may declare the types of the function it is
	// linked to as others.
	for pull, target := range p.linkTargets {
		a, b := pull.Signature(), target.Signature()
		if types.Identical(stripRecv(a), stripRecv(b)) {
			continue
		}
		for _, t := range []*types.Tuple{a.Params(), a.Results(), b.Params(), b.Results()} {
			for i := 0; i < t.Len(); i++ {
				reach(t.At(i).Type())
			}
		}
	}
	if r := p.reflects; r.newAt || toPtr && (r.unsafePtrs || fromUint && r.uintPtrs) {
		p.ifaceTypes.seen.Iterate(func(t types.Type, _ any) { reach(t) })
	}
	// The type arguments of the generic functions and types of the
	// packages that convert type parameters, which may be type parameters
	// of another package's.
	for grown := len(generic) > 0; grown; {
		grown = false
		for _, pkg := range p.Pkgs {
			for id, inst := range pkg.TypesInfo.Instances {
				obj := pkg.TypesInfo.Uses[id]
				if obj == nil || !generic[obj.Pkg()] {
					continue
				}
				for i := 0; i < inst.TypeArgs.Len(); i++ {
					before := len(generic)
					reach(inst.TypeArgs.At(i))
					grown = grown || len(generic) > before
				}
			}
		}
	}
}

func isBasicKind(t types.Type, k types.BasicKind) bool {
	b, ok := t.(*types.Basic)
	return ok && b.Kind() == k
}
