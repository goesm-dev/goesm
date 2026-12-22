package lower

import (
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

// Interface method calls in the blocking analysis. A call x.M() through an
// interface may block only if some concrete type that can be stored in an
// interface value implements x's interface with a method M that blocks. The
// types that can be stored in interface values are those converted to an
// interface type somewhere in the program (assignment, argument, return,
// composite literal element, send, map key, explicit conversion, append,
// panic), the type arguments of every instantiation (a type parameter's
// methods are called like an interface's), and, in a program that links
// package reflect, the types reachable from those through fields, elements
// and pointers. Without reflect only Go code puts a value in an interface:
// a chan time.Time stored in an interface value does not store a Time.
//
// Matching only by method name would make every io.Writer.Write call async
// as soon as the program links io.PipeWriter, whose Write blocks on a
// channel; fmt.Println would then be async everywhere.

// ifaceImpl is a method of a type stored in interface values.
type ifaceImpl struct {
	typ types.Type
	fn  *types.Func // the concrete method, or an interface's for an embedded interface
}

// findIfaceTypes collects the types stored in interface values and indexes
// their methods by name. It returns the conversions between struct types,
// which it comes across as well (findFieldVars).
func (p *Program) findIfaceTypes() *structConvs {
	p.ifaceImpls = map[string][]ifaceImpl{}
	ts := p.newIfaceTypes(p.reflects, func(t types.Type, fn *types.Func) {
		p.ifaceImpls[fn.Name()] = append(p.ifaceImpls[fn.Name()], ifaceImpl{t, fn})
	})
	convs := &structConvs{fields: map[structConv]bool{}}
	conv := func(src, dst types.Type) {
		ts.conv(src, dst)
		convs.conv(src, dst)
	}
	for _, pkg := range p.Pkgs {
		info := pkg.TypesInfo
		for id, inst := range info.Instances {
			ts.addInst(inst)
			convs.inst(info.Uses[id])
		}
		for _, f := range pkg.Syntax {
			for _, d := range f.Decls {
				switch d := d.(type) {
				case *ast.FuncDecl:
					if d.Body != nil {
						fn := info.Defs[d.Name].(*types.Func)
						p.findConversions(info, d.Body, fn.Signature(), conv)
					}
				case *ast.GenDecl:
					p.findConversions(info, d, nil, conv)
				}
			}
		}
	}
	// JavaScript passes its handles for interface values.
	for _, t := range p.abi.boxes {
		ts.addStored(t)
	}
	p.ifaceTypes = ts
	return convs
}

// ifaceTypes is a set of types stored in interface values, with what
// reflection, used as uses says, reaches from them in a program that links
// package reflect. method is called once for each method of each type added.
type ifaceTypes struct {
	msets      *typeutil.MethodSetCache
	reflection bool
	uses       *reflectUses
	seen       typeutil.Map
	method     func(t types.Type, fn *types.Func)
	// structs, iface and param, if not nil, are called for each struct type,
	// interface type and type parameter that reflection reaches.
	structs func(t *types.Struct)
	iface   func(t types.Type)
	param   func(t *types.TypeParam)
	// stored are the types stored in interface values, without what
	// reflection reaches from them.
	stored    []types.Type
	storedMap typeutil.Map
	// fields are the exported fields of flowType of the structs seen.
	fields map[*types.Var]bool
	// sigs are the function types seen, and exported the exported methods
	// of the types seen (addCall).
	sigs     []*types.Signature
	exported []*types.Func
}

func (p *Program) newIfaceTypes(uses *reflectUses, method func(t types.Type, fn *types.Func)) *ifaceTypes {
	reflection := false
	for _, pkg := range p.Pkgs {
		reflection = reflection || pkg.PkgPath == "reflect"
	}
	return &ifaceTypes{msets: &p.msets, reflection: reflection, uses: uses, method: method, fields: map[*types.Var]bool{}}
}

// conv records a conversion from src to dst (see findConversions).
func (s *ifaceTypes) conv(src, dst types.Type) {
	if src != nil && dst != nil && dst != typeOnly && isIface(dst) && !isIface(src) {
		s.addStored(src)
	}
}

// addInst adds the type arguments of an instantiation, whose code may store
// their values in interface values. A type without methods has no code, as
// iter.Seq, unless another generic type is part of it.
func (s *ifaceTypes) addInst(inst types.Instance) {
	if t, ok := inst.Type.(*types.Named); ok && t.NumMethods() == 0 && !hasInstance(t.Origin().Underlying()) {
		return
	}
	for i := 0; i < inst.TypeArgs.Len(); i++ {
		if t := inst.TypeArgs.At(i); !isIface(t) {
			s.addStored(t)
		}
	}
}

// hasInstance reports whether t, the underlying type of a generic type, is
// made of types that may be instances of generic types: any named types.
func hasInstance(t types.Type) bool {
	switch t := types.Unalias(t).(type) {
	case *types.Basic, *types.TypeParam:
		return false
	case *types.Pointer:
		return hasInstance(t.Elem())
	case *types.Slice:
		return hasInstance(t.Elem())
	case *types.Array:
		return hasInstance(t.Elem())
	case *types.Chan:
		return hasInstance(t.Elem())
	case *types.Map:
		return hasInstance(t.Key()) || hasInstance(t.Elem())
	case *types.Struct:
		for i := 0; i < t.NumFields(); i++ {
			if hasInstance(t.Field(i).Type()) {
				return true
			}
		}
		return false
	case *types.Signature:
		for _, tup := range []*types.Tuple{t.Params(), t.Results()} {
			for i := 0; i < tup.Len(); i++ {
				if hasInstance(tup.At(i).Type()) {
					return true
				}
			}
		}
		return false
	}
	return true // a named type or an interface type
}

// addStored adds t, the type of a value stored in an interface value.
func (s *ifaceTypes) addStored(t types.Type) {
	if s.storedMap.At(t) == nil {
		s.storedMap.Set(t, true)
		s.stored = append(s.stored, t)
	}
	s.add(t)
}

// add adds t, the type of a value that is stored in an interface value or
// that reflection reaches from one.
func (s *ifaceTypes) add(t types.Type) {
	if t == nil {
		return
	}
	t = types.Unalias(t)
	if s.seen.At(t) != nil {
		return
	}
	switch u := t.(type) {
	case *types.TypeParam:
		// Otherwise covered by the instantiations' type arguments.
		if s.param != nil {
			s.seen.Set(t, true)
			s.param(u)
		}
		return
	case *types.Basic:
		if u.Info()&types.IsUntyped != 0 {
			if u.Kind() == types.UntypedNil {
				return
			}
			t = types.Default(t)
		}
	case *types.Tuple:
		for i := 0; i < u.Len(); i++ {
			s.add(u.At(i).Type())
		}
		return
	}
	s.seen.Set(t, true)
	if isIface(t) {
		if s.iface != nil {
			s.iface(t)
		}
	} else {
		ms := s.msets.MethodSet(t)
		for i := 0; i < ms.Len(); i++ {
			fn := ms.At(i).Obj().(*types.Func)
			s.method(t, fn)
			if fn.Exported() && s.reflection {
				s.exported = append(s.exported, fn)
				s.addMethod(fn)
			}
		}
	}
	// Reflection can reach (and take the address of) what a stored value
	// contains.
	if !s.reflection {
		return
	}
	if _, ok := t.(*types.Named); ok {
		s.add(types.NewPointer(t))
	}
	switch u := t.Underlying().(type) {
	case *types.Pointer:
		s.add(u.Elem())
	case *types.Struct:
		// reflect's Interface panics for the value of an unexported field
		// (one not embedded, whose exported fields stay reachable), and its
		// Call for the methods of one, so reflection stores only the
		// values of the others.
		if s.structs != nil {
			s.structs(u)
		}
		for i := 0; i < u.NumFields(); i++ {
			if f := u.Field(i); f.Exported() || f.Embedded() {
				if flowType(f.Type()) {
					s.fields[f.Origin()] = true
				}
				s.add(f.Type())
				s.add(types.NewPointer(f.Type()))
			}
		}
	case *types.Array:
		s.add(u.Elem())
		s.add(types.NewPointer(u.Elem()))
	case *types.Slice:
		s.add(u.Elem())
		s.add(types.NewPointer(u.Elem()))
	case *types.Map:
		s.add(u.Key())
		s.add(u.Elem())
	case *types.Chan:
		s.add(u.Elem())
	case *types.Signature:
		s.sigs = append(s.sigs, u)
		s.addCall(u, false)
	}
}

// recheck adds what reflection reaches from the types seen now that its
// uses are more.
func (s *ifaceTypes) recheck() {
	if !s.uses.calls && !s.uses.makesFunc && !s.uses.makesType {
		return
	}
	for i := 0; i < len(s.sigs); i++ {
		s.addCall(s.sigs[i], false)
	}
	for i := 0; i < len(s.exported); i++ {
		s.addMethod(s.exported[i])
	}
}

func (s *ifaceTypes) addMethod(fn *types.Func) {
	if s.uses.lookups.has(fn.Name()) {
		s.addCall(fn.Signature(), true)
	}
}

// addCall adds the types of the values that reflection gets when it calls a
// function of signature sig, a method if method is set, or makes one for Go
// code to call, and those it makes values of because sig names them.
func (s *ifaceTypes) addCall(sig *types.Signature, method bool) {
	if s.uses.calls || s.uses.makesType {
		for i := 0; i < sig.Results().Len(); i++ {
			s.add(sig.Results().At(i).Type())
		}
	}
	if s.uses.makesFunc && !method || s.uses.makesType {
		for i := 0; i < sig.Params().Len(); i++ {
			s.add(sig.Params().At(i).Type())
		}
	}
}

// findConversions reports to conv every implicit or explicit conversion in
// n, whose enclosing function has signature sig. The typeOnlyArgs are
// converted to typeOnly.
func (p *Program) findConversions(info *types.Info, n ast.Node, sig *types.Signature, conv func(src, dst types.Type)) {
	p.findConversionsIn(info, n, sig, typeOnlyArgs(info, n), conv)
}

func (p *Program) findConversionsIn(info *types.Info, n ast.Node, sig *types.Signature, only map[ast.Expr]bool, conv func(src, dst types.Type)) {
	tuple := func(dst func(i int) types.Type, srcs []ast.Expr, n int) {
		if len(srcs) == 1 && n > 1 {
			if t, ok := info.TypeOf(srcs[0]).(*types.Tuple); ok {
				for i := 0; i < t.Len() && i < n; i++ {
					conv(t.At(i).Type(), dst(i))
				}
			}
			return
		}
		for i, e := range srcs {
			if i < n {
				conv(info.TypeOf(e), dst(i))
			}
		}
	}
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			if s, ok := info.TypeOf(n).(*types.Signature); ok {
				p.findConversionsIn(info, n.Body, s, only, conv)
			}
			return false
		case *ast.AssignStmt:
			if n.Tok == token.ASSIGN || n.Tok == token.DEFINE {
				tuple(func(i int) types.Type { return info.TypeOf(n.Lhs[i]) }, n.Rhs, len(n.Lhs))
			}
		case *ast.ValueSpec:
			if n.Type != nil {
				t := info.TypeOf(n.Type)
				tuple(func(int) types.Type { return t }, n.Values, len(n.Names))
			}
		case *ast.ReturnStmt:
			if sig != nil {
				tuple(func(i int) types.Type { return sig.Results().At(i).Type() }, n.Results, sig.Results().Len())
			}
		case *ast.SendStmt:
			if ch, ok := under(info.TypeOf(n.Chan)).(*types.Chan); ok {
				conv(info.TypeOf(n.Value), ch.Elem())
			}
		case *ast.IndexExpr:
			if m, ok := under(info.TypeOf(n.X)).(*types.Map); ok {
				conv(info.TypeOf(n.Index), m.Key())
			}
		case *ast.RangeStmt:
			if n.Tok == token.ASSIGN {
				var k, v types.Type
				switch x := under(info.TypeOf(n.X)).(type) {
				case *types.Map:
					k, v = x.Key(), x.Elem()
				case *types.Chan:
					k = x.Elem()
				case *types.Slice:
					v = x.Elem()
				case *types.Array:
					v = x.Elem()
				case *types.Pointer:
					if a, ok := x.Elem().Underlying().(*types.Array); ok {
						v = a.Elem()
					}
				case *types.Basic:
					if x.Info()&types.IsInteger != 0 {
						k = info.TypeOf(n.X)
					}
				case *types.Signature: // range over a function: the yield parameters
					if x.Params().Len() == 1 {
						if yield, ok := under(x.Params().At(0).Type()).(*types.Signature); ok {
							if yield.Params().Len() > 0 {
								k = yield.Params().At(0).Type()
							}
							if yield.Params().Len() > 1 {
								v = yield.Params().At(1).Type()
							}
						}
					}
				}
				if n.Key != nil && k != nil {
					conv(k, info.TypeOf(n.Key))
				}
				if n.Value != nil && v != nil {
					conv(v, info.TypeOf(n.Value))
				}
			}
		case *ast.CompositeLit:
			switch t := literalType(info.TypeOf(n)).(type) {
			case *types.Struct:
				for i, e := range n.Elts {
					if kv, ok := e.(*ast.KeyValueExpr); ok {
						if fv, ok := info.Uses[kv.Key.(*ast.Ident)].(*types.Var); ok {
							conv(info.TypeOf(kv.Value), fv.Type())
						}
					} else if i < t.NumFields() {
						conv(info.TypeOf(e), t.Field(i).Type())
					}
				}
			case *types.Map:
				for _, e := range n.Elts {
					if kv, ok := e.(*ast.KeyValueExpr); ok {
						conv(info.TypeOf(kv.Key), t.Key())
						conv(info.TypeOf(kv.Value), t.Elem())
					}
				}
			case *types.Slice, *types.Array:
				elem := t.(interface{ Elem() types.Type }).Elem()
				for _, e := range n.Elts {
					if kv, ok := e.(*ast.KeyValueExpr); ok {
						e = kv.Value
					}
					conv(info.TypeOf(e), elem)
				}
			}
		case *ast.CallExpr:
			if tv, ok := info.Types[unparen(n.Fun)]; ok && tv.IsType() {
				if len(n.Args) == 1 {
					conv(info.TypeOf(n.Args[0]), tv.Type)
				}
				return true
			}
			if id := identOf(n.Fun); id != nil {
				if b, ok := info.Uses[id].(*types.Builtin); ok {
					switch b.Name() {
					case "append":
						if s, ok := under(info.TypeOf(n.Args[0])).(*types.Slice); ok && !n.Ellipsis.IsValid() {
							for _, a := range n.Args[1:] {
								conv(info.TypeOf(a), s.Elem())
							}
						}
					case "panic":
						conv(info.TypeOf(n.Args[0]), types.Universe.Lookup("any").Type())
					}
					return true
				}
			}
			s, ok := under(info.TypeOf(n.Fun)).(*types.Signature)
			if !ok {
				return true
			}
			params := s.Params()
			param := func(i int) types.Type {
				if only[n.Args[min(i, len(n.Args)-1)]] {
					return typeOnly
				}
				if s.Variadic() && i >= params.Len()-1 {
					last := params.At(params.Len() - 1).Type()
					if n.Ellipsis.IsValid() {
						return last
					}
					return last.Underlying().(*types.Slice).Elem()
				}
				return params.At(i).Type()
			}
			nargs := params.Len()
			if len(n.Args) == 0 {
				return true
			}
			if s.Variadic() && !n.Ellipsis.IsValid() {
				nargs = len(n.Args)
				if t, ok := info.TypeOf(n.Args[0]).(*types.Tuple); ok && len(n.Args) == 1 {
					nargs = t.Len()
				}
			}
			tuple(param, n.Args, nargs)
		}
		return true
	})
}

// ifaceCall is a call of method fn through a value of interface or type
// parameter type recv.
type ifaceCall struct {
	recv types.Type
	fn   *types.Func
	// known is set when the value called through is a variable whose
	// dynamic types are known (ifacevars.go): types.
	known bool
	types []types.Type
}

// ifaceCallBlocks reports whether calling method m through a value of
// interface (or type parameter) type recv may reach a blocking method.
func (p *Program) ifaceCallBlocks(recv types.Type, m *types.Func, seen map[types.Type]bool) bool {
	return p.ifaceCallBlocker(recv, m, seen) != nil
}

// ifaceCallBlocker returns a blocking method that calling method m through
// a value of interface (or type parameter) type recv may reach, or nil.
func (p *Program) ifaceCallBlocker(recv types.Type, m *types.Func, seen map[types.Type]bool) *types.Func {
	if seen[recv] {
		return nil
	}
	seen[recv] = true
	iface, _ := recv.Underlying().(*types.Interface)
	generic := iface == nil || hasTypeParam(recv)
	for _, impl := range p.ifaceImpls[m.Name()] {
		if !m.Exported() && impl.fn.Pkg() != m.Pkg() {
			continue
		}
		if !generic && !hasTypeParam(impl.typ) && !p.implements(impl.typ, iface) {
			continue
		}
		if r := impl.fn.Signature().Recv(); r != nil && isIface(r.Type()) {
			// Promoted from an embedded interface.
			if b := p.ifaceCallBlocker(r.Type(), impl.fn, seen); b != nil {
				return b
			}
			continue
		}
		if p.async[impl.fn.Origin()] && p.liveMethod(impl.fn.Origin()) {
			return impl.fn.Origin()
		}
	}
	return nil
}

// liveMethod reports whether a call through an interface may reach the
// concrete method fn (refineBlocking): whether reachable code stores its
// type in an interface value and reaches the method.
func (p *Program) liveMethod(fn *types.Func) bool {
	if p.live == nil {
		return true
	}
	return p.live(fn) && p.storedMethods[fn]
}

func (p *Program) implements(t types.Type, iface *types.Interface) bool {
	key := [2]any{t, iface}
	r, ok := p.implCache[key]
	if !ok {
		r = types.Implements(t, iface)
		p.implCache[key] = r
	}
	return r
}
