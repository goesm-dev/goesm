package lower

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/types/typeutil"

	"github.com/goesm-dev/goesm/internal/natives"
)

// The values of variables. A call through a function value may reach every
// function of its signature that is used as a value, and a call through an
// interface value the method of every type stored in interface values. A
// variable that can only hold known values is resolved to those instead:
// funcvars.go does so for the variables of function type, ifacevars.go for
// those of interface type. Both read what the program stores in a variable
// from the valueFlow this file collects.
//
// A call resolved to fewer functions than it can reach has no await when
// one of the others blocks, and hands a Promise to code that expects the
// result. So a variable is known only if every way a value can get into it
// is a store collected here:
//
//   - an assignment to it or its declaration,
//   - for a field, a composite literal of its struct type,
//   - for a parameter of a declared function, an argument of a call that
//     names the function, and
//   - for a result of one, a return statement.
//
// Any other way opens the variable, which may then hold anything:
//
//   - a pointer to it: & of the variable, or a method with a pointer
//     receiver selected on it (a type func() can have methods);
//   - a call that does not name the function (findUnseen): of a function
//     value, method value or method expression, through an interface or a
//     type parameter, by reflection, from JavaScript, through
//     //go:linkname, or one the lowering adds. It opens the parameters;
//   - reflection (openReflected), the values JavaScript passes (abi),
//     unsafe.Pointer (openUnsafe), and //go:linkname of a variable;
//   - a declaration the analysis does not follow: the parameters of a
//     function literal, a variable of a range or type switch statement, and
//     whatever has the type of a type parameter.
//
// A conversion of a struct to another struct type is none of these, as the
// fields of the struct types that the program converts into each other are
// one variable (findFieldVars).

// A valueStore is a value a statement stores in a variable: the value of x,
// or, if n is more than 1, result i of the n results of the call x. info is
// that of the package x is in.
type valueStore struct {
	info *types.Info
	x    ast.Expr
	i, n int
}

// A valueFlow is what the statements of the program store in its variables
// of function type and of interface types with methods.
type valueFlow struct {
	// declared are the variables whose stores are collected: any other
	// variable is open.
	declared map[*types.Var]bool
	stores   map[*types.Var][]valueStore
	open     map[*types.Var]bool
	// in are the variables that also get values the analysis does not see
	// while it sees everything that reads them, as the parameters of a
	// function that is called through a function value.
	in map[*types.Var]bool
	// owner has the declared function that a variable is a local variable
	// or a result of; not for parameters, which get their values from
	// another run.
	owner map[*types.Var]*types.Func
	// copies are the variables whose values a variable may hold other
	// than by a store (openReflected).
	copies map[*types.Var][]*types.Var
	// leaks are the variables whose values are read where the analysis
	// does not see it.
	leaks map[*types.Var]bool
	// lhs are the expressions assigned to.
	lhs map[ast.Expr]bool
}

// known reports whether the analysis sees every store in v.
func (f *valueFlow) known(v *types.Var) bool { return f.followed(v) && !f.in[v] }

// followed reports whether the analysis sees every use of the values stored
// in v: v is read by name, or by the code that leaks says reads it.
func (f *valueFlow) followed(v *types.Var) bool { return f.declared[v] && !f.open[v] }

// copy makes variable i of vars, if there is one, hold the values of w.
func (f *valueFlow) copy(vars *types.Tuple, i int, w *types.Var) {
	if i < vars.Len() {
		f.copies[vars.At(i)] = append(f.copies[vars.At(i)], w)
	}
}

// flowType reports whether the analysis follows the variables of type t:
// those of function type, and those of an interface type with methods.
func flowType(t types.Type) bool {
	if isTypeParam(t) {
		return false
	}
	switch u := t.Underlying().(type) {
	case *types.Signature:
		return true
	case *types.Interface:
		return u.NumMethods() > 0
	}
	return false
}

// deadDecl reports whether d is a function named _, which nothing calls: a
// natives patch replaced it (loader.patch).
func deadDecl(d ast.Decl) bool {
	fd, ok := d.(*ast.FuncDecl)
	return ok && fd.Name.Name == "_"
}

// goBody reports whether goesm lowers the body of the function fn, declared
// by fd: without one, or with one that natives.ts overrides, its parameters
// go to JavaScript, which its results come from.
func (p *Program) goBody(fn *types.Func, fd *ast.FuncDecl) bool {
	return fd.Body != nil && !(natives.Override(fn.FullName()) && p.std[p.byTypes[fn.Pkg()]])
}

// varOf returns the variable that e names, that of fieldVars for a field,
// or nil if e does not name one.
func (p *Program) varOf(info *types.Info, e ast.Expr) *types.Var {
	switch e := unparen(e).(type) {
	case *ast.Ident:
		v, _ := info.ObjectOf(e).(*types.Var)
		return v
	case *ast.SelectorExpr:
		sel, ok := info.Selections[e]
		if !ok {
			v, _ := info.Uses[e.Sel].(*types.Var)
			return v
		}
		if sel.Kind() == types.FieldVal {
			return p.fieldVar(sel.Obj().(*types.Var))
		}
	}
	return nil
}

// fieldVar returns the variable that the struct field f, of a generic type
// or an instance, belongs to (findFieldVars), or nil if it has none, as a
// field of another type than flowType's.
func (p *Program) fieldVar(f *types.Var) *types.Var { return p.fieldVars[f.Origin()] }

// directCallee returns the declared function, or method of a type that is
// neither an interface nor a type parameter, that call calls by its name,
// and the identifier that names it.
func directCallee(info *types.Info, call *ast.CallExpr) (*types.Func, *ast.Ident) {
	fun := unparen(call.Fun)
	switch x := fun.(type) {
	case *ast.IndexExpr:
		fun = unparen(x.X)
	case *ast.IndexListExpr:
		fun = unparen(x.X)
	}
	id := identOf(fun)
	if id == nil {
		return nil, nil
	}
	fn, ok := info.Uses[id].(*types.Func)
	if !ok {
		return nil, nil
	}
	if s, ok := fun.(*ast.SelectorExpr); ok {
		if sel, ok := info.Selections[s]; ok && (sel.Kind() != types.MethodVal || abstractMethod(fn)) {
			return nil, nil
		}
	}
	return fn, id
}

// resultVar returns result i of the function that call calls by its name,
// if that has n results, or nil. The results of an instance of a generic
// function are those of the generic function.
func resultVar(info *types.Info, call *ast.CallExpr, i, n int) *types.Var {
	fn, _ := directCallee(info, call)
	if fn == nil {
		return nil
	}
	res := fn.Origin().Signature().Results()
	if res.Len() != n {
		return nil
	}
	return res.At(i)
}

// A structConv is a conversion between two struct types, or pointers to
// them, by the fields of each that become one: those of flowType in one of
// the types, with their origin (types.Var.Origin).
type structConv [2]*types.Var

// structConvs are the conversions of the program between struct types.
type structConvs struct {
	fields map[structConv]bool
	order  []structConv
	// all is set if a type parameter whose type set has struct types is
	// instantiated: generic code makes and converts values of the type
	// argument as those of another struct type.
	all bool
}

// conv records a conversion from src to dst (see findConversions).
func (c *structConvs) conv(src, dst types.Type) {
	if src == nil || dst == nil || src == dst {
		return
	}
	a, b := structOf(src), structOf(dst)
	if a == nil || b == nil || a == b || a.NumFields() != b.NumFields() {
		return
	}
	for i := 0; i < a.NumFields(); i++ {
		f, g := a.Field(i), b.Field(i)
		if f = f.Origin(); f == g.Origin() || !flowType(f.Type()) && !flowType(g.Type()) {
			continue
		}
		k := structConv{f, g.Origin()}
		if !c.fields[k] {
			c.fields[k] = true
			c.order = append(c.order, k)
		}
	}
}

// inst records an instantiation of the generic function or type obj.
func (c *structConvs) inst(obj types.Object) {
	var tps *types.TypeParamList
	switch t := obj.Type().(type) {
	case *types.Signature:
		tps = t.TypeParams()
	case *types.Named:
		tps = t.TypeParams()
	case *types.Alias:
		tps = t.TypeParams()
	}
	for i := 0; i < tps.Len() && !c.all; i++ {
		c.all = hasStructTerm(tps.At(i).Constraint())
	}
}

// structOf returns the struct type that t is or points to, or nil.
func structOf(t types.Type) *types.Struct {
	u := t.Underlying()
	if ptr, ok := u.(*types.Pointer); ok {
		u = ptr.Elem().Underlying()
	}
	st, _ := u.(*types.Struct)
	return st
}

// hasStructTerm reports whether a term of the constraint t is a struct type
// or a pointer to one.
func hasStructTerm(t types.Type) bool {
	if u, ok := t.(*types.Union); ok {
		for i := 0; i < u.Len(); i++ {
			if hasStructTerm(u.Term(i).Type()) {
				return true
			}
		}
		return false
	}
	if iface, ok := t.Underlying().(*types.Interface); ok {
		for i := 0; i < iface.NumEmbeddeds(); i++ {
			if hasStructTerm(iface.EmbeddedType(i)) {
				return true
			}
		}
		return false
	}
	return structOf(t) != nil
}

// findFieldVars sets p.fieldVars: the fields of function type and of
// interface types with methods of all struct types of the program, each by
// the variable it is one with. A value converted to another struct type has
// the values of its fields, so the fields of the struct types that the
// program converts into each other are one variable, and so are those of the
// unnamed struct types with the same field names and, tags aside, the same
// field types, which may be the same type.
func (p *Program) findFieldVars(flow *valueFlow, convs *structConvs) {
	p.fieldVars = map[*types.Var]*types.Var{}
	parent := map[*types.Var]*types.Var{}
	var find func(f *types.Var) *types.Var
	find = func(f *types.Var) *types.Var {
		if o := parent[f]; o != nil && o != f {
			parent[f] = find(o)
			return parent[f]
		}
		return f
	}
	union := func(f, g *types.Var) {
		if f, g = find(f), find(g); f != g {
			parent[g] = f
		}
	}
	shapes := map[string][]*types.Struct{}
	var fields []*types.Var
	for _, pkg := range p.Pkgs {
		for _, f := range pkg.Syntax {
			defined := map[ast.Expr]bool{}
			ast.Inspect(f, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.TypeSpec:
					if !n.Assign.IsValid() {
						defined[unparen(n.Type)] = true
					}
				case *ast.StructType:
					st, ok := pkg.TypesInfo.TypeOf(n).(*types.Struct)
					if !ok || !hasFlowField(st) {
						return true
					}
					for i := 0; i < st.NumFields(); i++ {
						if _, ok := parent[st.Field(i)]; !ok {
							parent[st.Field(i)] = st.Field(i)
							fields = append(fields, st.Field(i))
						}
					}
					if defined[n] && !convs.all {
						return true
					}
					key := structShape(st)
					for _, o := range shapes[key] {
						if mayConvert(st, o) {
							for i := 0; i < st.NumFields(); i++ {
								union(o.Field(i), st.Field(i))
							}
						}
					}
					shapes[key] = append(shapes[key], st)
				}
				return true
			})
		}
	}
	for _, c := range convs.order {
		union(c[0], c[1])
	}
	vars := map[*types.Var]*types.Var{}
	open := map[*types.Var]bool{}
	for _, f := range fields {
		root := find(f)
		if !flowType(f.Type()) {
			open[root] = open[root] || isTypeParam(f.Type())
			continue
		}
		// The variable is the field of a type outside the standard library
		// if there is one, as reach.go leaves out the functions only
		// standard library types hold.
		if v := vars[root]; v == nil || p.stdField(v) && !p.stdField(f) {
			vars[root] = f
		}
		if isIface(vars[root].Type()) != isIface(f.Type()) {
			open[root] = true // mayConvert takes more types for the same than are
		}
		// The methods that a function type gives the struct embedding it
		// read and, by a pointer receiver, set the field where no selector
		// names it.
		if f.Embedded() && isSignature(f.Type()) {
			open[root] = true
		}
	}
	for _, f := range fields {
		root := find(f)
		if v := vars[root]; v != nil {
			p.fieldVars[f] = v
			flow.declared[v] = true
			if open[root] {
				flow.open[v] = true
			}
		}
	}
}

// hasFlowField reports whether a field of st is of a type flowType reports,
// or may be in an instance.
func hasFlowField(st *types.Struct) bool {
	for i := 0; i < st.NumFields(); i++ {
		if t := st.Field(i).Type(); flowType(t) || isTypeParam(t) {
			return true
		}
	}
	return false
}

// structShape returns a string that is the same for two struct types only if
// their fields have the same names and are embedded alike.
func structShape(st *types.Struct) string {
	var b strings.Builder
	for i := 0; i < st.NumFields(); i++ {
		f := st.Field(i)
		if f.Embedded() {
			b.WriteString("embedded ")
		}
		b.WriteString(f.Id())
		b.WriteByte(';')
	}
	return b.String()
}

// mayConvert reports whether a value of the struct type a, or of an
// instance of it, may be converted to b or an instance of it, two types of
// the same structShape.
func mayConvert(a, b *types.Struct) bool {
	for i := 0; i < a.NumFields(); i++ {
		if !mayUnify(a.Field(i).Type(), b.Field(i).Type(), nil, nil) {
			return false
		}
	}
	return true
}

// stdField reports whether f is a field of a struct type of the standard
// library.
func (p *Program) stdField(f *types.Var) bool {
	pkg := p.byTypes[f.Pkg()]
	return pkg != nil && p.std[pkg]
}

// linkedVars returns the package variables that a //go:linkname directive
// gives another name.
func (p *Program) linkedVars() map[*types.Var]bool {
	vars := map[*types.Var]bool{}
	symbols := map[string]bool{}
	prefix := func(pkg *packages.Package) string {
		if pkg.Types.Name() == "main" {
			return "main."
		}
		return pkg.PkgPath + "."
	}
	for _, pkg := range p.Pkgs {
		for _, f := range pkg.Syntax {
			for _, d := range linkDirectives(f) {
				if d.target == "" || d.target == prefix(pkg)+d.local {
					continue // the variable's own symbol
				}
				symbols[d.target] = true
				if v, ok := pkg.Types.Scope().Lookup(d.local).(*types.Var); ok {
					vars[v] = true
				}
			}
		}
	}
	for _, pkg := range p.Pkgs {
		scope := pkg.Types.Scope()
		for _, name := range scope.Names() {
			if v, ok := scope.Lookup(name).(*types.Var); ok && symbols[prefix(pkg)+name] {
				vars[v] = true
			}
		}
	}
	return vars
}

// lowerCalled are the functions with a function or interface parameter that
// lowered code calls where the Go code calls another one: doSlow for Do
// (onceWait), whose argument it passes on, and lockerSlow for a Locker's
// Lock (lockcheck.go). The others are loweringHelpers.
var lowerCalled = map[string]bool{
	"(*sync.Once).Do": true, "(*sync.Once).doSlow": true, "(*sync.waiter).lockerSlow": true,
}

// findUnseen sets p.unseen, the declared functions that a call that does
// not name them may call, with arguments and for results the analysis does
// not follow: those used other than as the callee of a call (as a function
// value, method value or method expression, or in a range clause), and those
// called through an interface or a type parameter, by reflection, from
// JavaScript, or by code the lowering adds. A //go:linkname pull hands its
// own arguments and results on (declareFunc).
func (p *Program) findUnseen() {
	p.unseen = map[*types.Func]bool{}
	for _, pkg := range p.Pkgs {
		info := pkg.TypesInfo
		for _, f := range pkg.Syntax {
			for _, d := range f.Decls {
				if deadDecl(d) {
					continue
				}
				callees := map[*ast.Ident]bool{}
				ast.Inspect(d, func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.CallExpr:
						if _, id := directCallee(info, n); id != nil {
							callees[id] = true
						}
					case *ast.Ident:
						if fn, ok := info.Uses[n].(*types.Func); ok && !callees[n] {
							p.unseen[fn.Origin()] = true
						}
					}
					return true
				})
			}
		}
	}
	// The methods of the types stored in interface values, which also
	// stand for the type arguments of instantiations.
	for _, impls := range p.ifaceImpls {
		for _, im := range impls {
			if fn := im.fn.Origin(); matchMethod(p.ifaceMethods[fn.Name()], fn) || fn.Exported() && p.reflects.lookups.has(fn.Name()) {
				p.unseen[fn] = true
			}
		}
	}
	for _, pkg := range p.Pkgs {
		for _, f := range pkg.Syntax {
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok {
					if fn, ok := pkg.TypesInfo.Defs[fd.Name].(*types.Func); ok &&
						(p.abi.calls[fn] || fn.Exported() && p.Entries[pkg.PkgPath] || isLoweringHelper(fn) || lowerCalled[fn.FullName()]) {
						p.unseen[fn] = true
					}
				}
			}
		}
	}
}

// An entryABI is what the JavaScript ABI of the program can give Go: of the
// entry packages, whose exported functions and methods JavaScript calls,
// and of the functions JavaScript implements (//goesm:import).
type entryABI struct {
	// calls are the functions and methods JavaScript calls, by their
	// origin: their arguments are JavaScript's, and it gets their results.
	calls map[*types.Func]bool
	// fields are the fields of flowType of the structs that cross, which
	// JavaScript reads and gives values of its own.
	fields []*types.Var
	// boxes are the types of the handles and struct objects that
	// JavaScript may pass where Go takes an interface value (jsToGo in
	// runtime/src/jsabi.ts): it stores them in one without a conversion in
	// Go.
	boxes []types.Type
	// gives are the function types whose values JavaScript gets, and may
	// call. If givesAny is set, it gets values of an empty interface type,
	// which may be functions of any type.
	gives    []types.Type
	givesAny bool
	// ifaces are the interface types whose values cross.
	ifaces []types.Type
}

// findABI sets p.abi.
func (p *Program) findABI() {
	abi := &entryABI{calls: map[*types.Func]bool{}}
	p.abi = abi
	takesIface := false
	var seen [2]typeutil.Map // of the types that cross to JavaScript and to Go
	boxed := map[*types.Named]bool{}
	// walk visits what a value of type t that crosses to Go (in) or to
	// JavaScript is made of.
	var walk func(t types.Type, in bool)
	walkSig := func(sig *types.Signature, in bool) {
		for i := 0; i < sig.Params().Len(); i++ {
			walk(sig.Params().At(i).Type(), in)
		}
		for i := 0; i < sig.Results().Len(); i++ {
			walk(sig.Results().At(i).Type(), !in)
		}
	}
	walkMethods := func(n *types.Named) {
		if !boxed[n] {
			boxed[n] = true
			abi.boxes = append(abi.boxes, n, types.NewPointer(n))
		}
		for _, fn := range handleMethods(n) {
			abi.calls[fn.Origin()] = true
			// JavaScript calls a method of a value on a struct object of
			// its own as well.
			walk(fn.Signature().Recv().Type(), true)
			walkSig(fn.Signature(), true)
		}
	}
	walk = func(t types.Type, in bool) {
		t = types.Unalias(t)
		dir := 0
		if in {
			dir = 1
		}
		if seen[dir].At(t) != nil || isJSValue(t) {
			return
		}
		seen[dir].Set(t, true)
		switch u := t.Underlying().(type) {
		case *types.Pointer:
			if n, ok := types.Unalias(u.Elem()).(*types.Named); ok && isHandleType(t) {
				walkMethods(n)
			}
			walk(u.Elem(), in)
		case *types.Slice:
			walk(u.Elem(), in)
		case *types.Array:
			walk(u.Elem(), in)
		case *types.Map:
			walk(u.Key(), in)
			walk(u.Elem(), in)
		case *types.Struct:
			for i := 0; i < u.NumFields(); i++ {
				if f := u.Field(i); f.Exported() || promotes(f) {
					if flowType(f.Type()) {
						abi.fields = append(abi.fields, f)
					}
					walk(f.Type(), in)
				}
			}
		case *types.Signature:
			if !in {
				abi.gives = append(abi.gives, t)
			}
			// A function JavaScript gives Go takes what Go passes it.
			walkSig(u, !in)
		case *types.Interface:
			takesIface = takesIface || in && !isErrorType(t)
			abi.givesAny = abi.givesAny || !in && u.NumMethods() == 0
			abi.ifaces = append(abi.ifaces, t)
		}
	}
	for _, pkg := range p.Pkgs {
		if !p.std[pkg] {
			for _, f := range pkg.Syntax {
				for _, d := range f.Decls {
					if fd, ok := d.(*ast.FuncDecl); ok && funcJSImport(fd) != nil {
						if fn, ok := pkg.TypesInfo.Defs[fd.Name].(*types.Func); ok {
							walkSig(fn.Signature(), false)
						}
					}
				}
			}
		}
		if !p.Entries[pkg.PkgPath] {
			continue
		}
		scope := pkg.Types.Scope()
		for _, name := range scope.Names() {
			switch obj := scope.Lookup(name).(type) {
			case *types.Func:
				if obj.Exported() && obj.Signature().TypeParams().Len() == 0 {
					abi.calls[obj] = true
					walkSig(obj.Signature(), true)
				}
			case *types.Var:
				if obj.Exported() {
					walk(obj.Type(), false)
				}
			case *types.TypeName:
				// Every struct type of the package has JavaScript methods.
				if n, ok := obj.Type().(*types.Named); ok && n.TypeParams().Len() == 0 {
					walkMethods(n)
				}
			}
		}
	}
	// The handles that cross inside interface values have methods
	// JavaScript calls too (anyHandleMethods), which no signature above
	// names.
	for fn := range p.anyHandleMethods() {
		abi.calls[fn.Origin()] = true
		walkSig(fn.Signature(), true)
	}
	if !takesIface {
		abi.boxes = nil
	}
}

// findFlow collects the stores of the program's variables, and sets
// p.fieldVars and p.unseen.
func (p *Program) findFlow(convs *structConvs) *valueFlow {
	flow := &valueFlow{
		declared: map[*types.Var]bool{},
		stores:   map[*types.Var][]valueStore{},
		open:     map[*types.Var]bool{},
		in:       map[*types.Var]bool{},
		owner:    map[*types.Var]*types.Func{},
		copies:   map[*types.Var][]*types.Var{},
		leaks:    map[*types.Var]bool{},
		lhs:      map[ast.Expr]bool{},
	}
	p.findFieldVars(flow, convs)
	p.findUnseen()
	for _, pkg := range p.Pkgs {
		for _, f := range pkg.Syntax {
			for _, d := range f.Decls {
				if deadDecl(d) {
					continue
				}
				if fd, ok := d.(*ast.FuncDecl); ok {
					if fn, ok := pkg.TypesInfo.Defs[fd.Name].(*types.Func); ok {
						p.declareFunc(flow, pkg.TypesInfo, fn, fd)
					}
				}
				p.collectStores(flow, pkg.TypesInfo, d)
			}
		}
		// JavaScript reads the exported variables of an entry.
		if p.Entries[pkg.PkgPath] {
			scope := pkg.Types.Scope()
			for _, name := range scope.Names() {
				if v, ok := scope.Lookup(name).(*types.Var); ok && v.Exported() {
					flow.leaks[v] = true
				}
			}
		}
	}
	// Reflection reads the exported fields of the structs it reaches, and
	// JavaScript those of the structs in the interface values it gets,
	// which are not among these in a program without reflection.
	inIface := !p.ifaceTypes.reflection && len(p.abi.ifaces) > 0
	for f, v := range p.fieldVars {
		if f.Exported() && (inIface || p.ifaceTypes.fields[f]) {
			flow.leaks[v] = true
		}
	}
	for _, f := range p.abi.fields {
		if v := p.fieldVar(f); v != nil {
			flow.open[v] = true
		}
	}
	for v := range p.linkedVars() {
		flow.open[v] = true
	}
	p.openReflected(flow)
	p.openUnsafe(flow)
	return flow
}

// declareFunc declares the parameters and results of fn, declared by fd,
// and collects the return statements that store its results.
func (p *Program) declareFunc(flow *valueFlow, info *types.Info, fn *types.Func, fd *ast.FuncDecl) {
	params, results := fn.Signature().Params(), fn.Signature().Results()
	// A //go:linkname pull passes its arguments on to the function it is
	// linked to, and returns its results.
	target := p.linkTargets[fn]
	body := target != nil || p.goBody(fn, fd)
	for i := 0; i < params.Len(); i++ {
		if v := params.At(i); flowType(v.Type()) {
			flow.declared[v] = true
			if !body {
				flow.open[v] = true
			}
			if p.unseen[fn] {
				flow.in[v] = true
			}
			if target != nil {
				flow.leaks[v] = true // the pull may declare other types
				flow.copy(target.Signature().Params(), i, v)
			}
		}
	}
	has := false
	for i := 0; i < results.Len(); i++ {
		if v := results.At(i); flowType(v.Type()) && body {
			has = true
			flow.declared[v] = true
			flow.owner[v] = fn
			if p.unseen[fn] {
				flow.leaks[v] = true
			}
			if target != nil {
				if tr := target.Signature().Results(); i < tr.Len() {
					flow.copies[v] = append(flow.copies[v], tr.At(i))
				} else {
					flow.open[v] = true
				}
			}
		}
	}
	if !has || target != nil {
		return
	}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt:
			if len(n.Results) > 0 {
				storeAll(flow, info, results.Len(), func(i int) *types.Var { return results.At(i) }, n.Results)
			}
		}
		return true
	})
}

// storeAll collects the stores of the values xs, or of the results of the
// one call among them, in the n variables to returns.
func storeAll(flow *valueFlow, info *types.Info, n int, to func(i int) *types.Var, xs []ast.Expr) {
	for i := 0; i < n; i++ {
		v := to(i)
		if v == nil || !flowType(v.Type()) {
			continue
		}
		if len(xs) == n {
			flow.stores[v] = append(flow.stores[v], valueStore{info: info, x: xs[i], n: 1})
		} else {
			flow.stores[v] = append(flow.stores[v], valueStore{info: info, x: xs[0], i: i, n: n})
		}
	}
}

// collectStores collects the stores of the statements in d, declares the
// variables d declares, and opens those whose address it takes.
func (p *Program) collectStores(flow *valueFlow, info *types.Info, d ast.Decl) {
	var owner *types.Func
	if fd, ok := d.(*ast.FuncDecl); ok {
		owner, _ = info.Defs[fd.Name].(*types.Func)
	}
	declare := func(id *ast.Ident) {
		if v, ok := info.Defs[id].(*types.Var); ok && flowType(v.Type()) {
			flow.declared[v] = true
			flow.owner[v] = owner
		}
	}
	open := func(v *types.Var) {
		if v != nil {
			flow.open[v] = true
		}
	}
	ast.Inspect(d, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ValueSpec:
			for _, id := range n.Names {
				declare(id)
			}
			if len(n.Values) > 0 {
				storeAll(flow, info, len(n.Names), func(i int) *types.Var { return p.varOf(info, n.Names[i]) }, n.Values)
			}
		case *ast.AssignStmt:
			for _, l := range n.Lhs {
				flow.lhs[unparen(l)] = true
				if id, ok := l.(*ast.Ident); ok && n.Tok == token.DEFINE {
					declare(id)
				}
			}
			storeAll(flow, info, len(n.Lhs), func(i int) *types.Var { return p.varOf(info, n.Lhs[i]) }, n.Rhs)
		case *ast.RangeStmt:
			for _, l := range []ast.Expr{n.Key, n.Value} {
				if l != nil && n.Tok == token.ASSIGN {
					flow.lhs[unparen(l)] = true
					if v := p.varOf(info, l); v != nil {
						flow.in[v] = true
					}
				}
			}
		case *ast.UnaryExpr:
			if n.Op == token.AND {
				open(p.varOf(info, n.X))
			}
		case *ast.SelectorExpr:
			// x.M is (&x).M for a pointer method M of x's type.
			if sel, ok := info.Selections[n]; ok && sel.Kind() == types.MethodVal && len(sel.Index()) == 1 {
				if r := sel.Obj().(*types.Func).Signature().Recv(); r != nil {
					if _, ok := types.Unalias(r.Type()).(*types.Pointer); ok {
						open(p.varOf(info, n.X))
					}
				}
			}
		case *ast.CompositeLit:
			p.collectFields(flow, info, n)
		case *ast.CallExpr:
			fn, _ := directCallee(info, n)
			if fn == nil {
				break
			}
			sig := fn.Origin().Signature()
			params := sig.Params()
			if len(n.Args) == 1 && params.Len() > 1 {
				if t, ok := info.TypeOf(n.Args[0]).(*types.Tuple); ok {
					// f(g()) with several results. Those that a variadic
					// parameter takes are elements of its slice.
					storeAll(flow, info, t.Len(), func(i int) *types.Var {
						if i < params.Len() {
							return params.At(i)
						}
						return nil
					}, n.Args)
					break
				}
			}
			for i, a := range n.Args {
				if i < params.Len() {
					storeAll(flow, info, 1, func(int) *types.Var { return params.At(i) }, []ast.Expr{a})
				}
			}
		}
		return true
	})
}

// collectFields collects the stores of the composite literal n in the
// fields of a struct type.
func (p *Program) collectFields(flow *valueFlow, info *types.Info, n *ast.CompositeLit) {
	st, ok := literalType(info.TypeOf(n)).(*types.Struct)
	if !ok {
		return
	}
	for i, elt := range n.Elts {
		var f *types.Var
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			elt = kv.Value
			if id, ok := kv.Key.(*ast.Ident); ok {
				f, _ = info.Uses[id].(*types.Var)
			}
		} else if i < st.NumFields() {
			f = st.Field(i)
		}
		if f != nil {
			storeAll(flow, info, 1, func(int) *types.Var { return p.fieldVar(f) }, []ast.Expr{elt})
		}
	}
}

// literalType returns the underlying type of a composite literal of type t:
// an element of a composite literal of pointers elides &T, and has type *T.
func literalType(t types.Type) types.Type {
	if t == nil {
		return nil
	}
	u := under(t)
	if ptr, ok := u.(*types.Pointer); ok {
		return under(ptr.Elem())
	}
	return u
}
