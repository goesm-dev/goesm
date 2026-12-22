package lower

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

// Where the values go that reachable code stores in interface values
// (reach.go). A call through an interface may reach the method of any type
// stored in an interface value, but reflection only sees what it is given,
// as an any: reflect.ValueOf takes one, and so do fmt, encoding/json and
// everything else that uses it. So reflection reaches the values of a type
// that is converted to any, or to an interface type whose values are
// converted or asserted to any, directly or by way of other interface types,
// and what those values hold. net/http keeps its *Transport in a
// RoundTripper, which nothing converts to any: fmt cannot come across the
// certificates of its TLS configuration and print the big.Int of one, and a
// program that sends requests with fetch leaves out math/big.
//
// A generic function stores the values of its type arguments only if it
// converts a value of a type that mentions a type parameter, so the
// conversions of its body are followed for each instantiation that
// reachable code makes (each).

// A storedFlow has the types that reachable code stores in values of each
// interface type, and those that reflection reaches from there.
type storedFlow struct {
	msets *typeutil.MethodSetCache
	// method is called for each method of each type stored in an interface
	// value.
	method  func(fn *types.Func)
	stored  typeutil.Map // the types stored
	retyped typeutil.Map // the types retype has seen
	nodes   typeutil.Map // an *ifaceNode for each interface type
	// fieldPtrs says that code outside the standard library converts
	// pointers from or to an unsafe.Pointer that may point to a field of any
	// struct: from there it may go on to the next field, which the runtime
	// finds in the type of the struct. A field that is a struct or an array
	// is an object of its own, which does not lead there.
	fieldPtrs bool
	// any is the node of the empty interface type. calls is that of the
	// type arguments whose methods generic code calls, as those of an
	// interface value, and other that of the interface values that code
	// reads as those of another interface type (retype).
	any, calls, other *ifaceNode
	// walk adds what reflection reaches from the types it is given.
	walk *ifaceTypes

	ctxt     *types.Context
	generics map[*types.Func]*genericFunc
	params   map[*types.TypeParam]*genericFunc
}

// An ifaceNode has the types stored in the values of an interface type.
type ifaceNode struct {
	types typeutil.Map
	from  map[*ifaceNode]bool // the interface types whose values flow to it
	// reflected is set once reflection may get its values.
	reflected bool
}

// A genericFunc is a generic function or a method of a generic type.
type genericFunc struct {
	params []*types.TypeParam // of its receiver and its own
	// insts are the type arguments of the instantiations that reachable
	// code makes, and seen the same as a set.
	insts [][]types.Type
	seen  typeutil.Map
	// uses are what its body does with types that mention its type
	// parameters.
	uses []genericUse
	// native says that the function has no body in Go.
	native bool
}

type genericUse struct {
	ts []types.Type
	f  func(ts []types.Type)
}

func (p *Program) newStoredFlow(method func(fn *types.Func), reached func(fn *types.Func)) *storedFlow {
	s := &storedFlow{
		msets:    &p.msets,
		method:   method,
		calls:    &ifaceNode{},
		other:    &ifaceNode{from: map[*ifaceNode]bool{}},
		ctxt:     types.NewContext(),
		generics: map[*types.Func]*genericFunc{},
		params:   map[*types.TypeParam]*genericFunc{},
	}
	s.any = s.node(types.Universe.Lookup("any").Type())
	s.walk = p.newIfaceTypes(p.liveReflects, func(_ types.Type, fn *types.Func) {
		s.instance(fn, recvTypeArgs(fn))
		reached(fn)
	})
	s.walk.iface = func(t types.Type) { s.reflect(s.node(t)) }
	s.walk.param = func(t *types.TypeParam) {
		s.each([]types.Type{t}, func(ts []types.Type) { s.walk.add(ts[0]) })
	}
	return s
}

// declare tells s about the function fn, whose body (native if it has none)
// may be reached.
func (s *storedFlow) declare(fn *types.Func, native bool) {
	sig := fn.Signature()
	if sig.RecvTypeParams().Len()+sig.TypeParams().Len() == 0 {
		return
	}
	g := &genericFunc{native: native}
	for _, tps := range []*types.TypeParamList{sig.RecvTypeParams(), sig.TypeParams()} {
		for i := 0; i < tps.Len(); i++ {
			g.params = append(g.params, tps.At(i))
			s.params[tps.At(i)] = g
		}
	}
	s.generics[fn] = g
}

func (s *storedFlow) node(t types.Type) *ifaceNode {
	if n := s.nodes.At(t); n != nil {
		return n.(*ifaceNode)
	}
	n := &ifaceNode{from: map[*ifaceNode]bool{}}
	s.nodes.Set(t, n)
	return n
}

// conv records that a value of type src is converted to type dst, or, for
// two interface types, asserted to it.
func (s *storedFlow) conv(src, dst types.Type) {
	if src == nil || dst == nil || src == dst || dst == typeOnly || !isTypeParam(dst) && !isIface(dst) {
		return
	}
	s.each([]types.Type{src, dst}, func(ts []types.Type) {
		switch src, dst := ts[0], ts[1]; {
		case !isIface(dst):
		case isIface(src):
			s.flow(s.node(src), s.node(dst))
		default:
			s.store(src, s.node(dst))
		}
	})
}

// flow records that values of from's interface type are stored in those of
// to's.
func (s *storedFlow) flow(from, to *ifaceNode) {
	if from == to || to.from[from] {
		return
	}
	to.from[from] = true
	if to.reflected {
		s.reflect(from)
	}
}

// retype records that code reads or stores the values that one of type t
// contains or refers to, or that a function in it takes and returns, as those
// of another type: it converts a pointer of type t from or to an
// unsafe.Pointer, or passes one to a function that a //go:linkname directive
// declares with other types.
func (s *storedFlow) retype(t types.Type) {
	s.each([]types.Type{t}, func(ts []types.Type) {
		var walk func(t types.Type)
		walk = func(t types.Type) {
			t = types.Unalias(t)
			if s.retyped.Set(t, true) != nil {
				return
			}
			if isTypeParam(t) {
				s.retype(t) // in a local type of a generic function
				return
			}
			switch u := t.Underlying().(type) {
			case *types.Interface:
				s.flow(s.node(t), s.other)
				s.flow(s.other, s.node(t))
			case *types.Signature:
				walk(u.Params())
				walk(u.Results())
			case *types.Tuple:
				for i := 0; i < u.Len(); i++ {
					walk(u.At(i).Type())
				}
			case *types.Pointer:
				walk(u.Elem())
			case *types.Slice:
				walk(u.Elem())
			case *types.Array:
				walk(u.Elem())
			case *types.Chan:
				walk(u.Elem())
			case *types.Map:
				walk(u.Key())
				walk(u.Elem())
			case *types.Struct:
				for i := 0; i < u.NumFields(); i++ {
					walk(u.Field(i).Type())
				}
			}
		}
		walk(ts[0])
	})
}

// call records a call of a method of a value of the type parameter t.
func (s *storedFlow) call(t types.Type) {
	s.each([]types.Type{t}, func(ts []types.Type) {
		if !isIface(ts[0]) {
			s.store(ts[0], s.calls)
		}
	})
}

// store records that a value of type t, not an interface type, is stored
// in a value of n's interface type.
func (s *storedFlow) store(t types.Type, n *ifaceNode) {
	t = types.Unalias(t)
	switch u := t.(type) {
	case *types.Basic:
		if u.Kind() == types.UntypedNil {
			return
		}
		t = types.Default(t)
	case *types.Tuple:
		for i := 0; i < u.Len(); i++ {
			s.store(u.At(i).Type(), n)
		}
		return
	}
	if n.types.Set(t, true) != nil {
		return
	}
	if s.stored.Set(t, true) == nil {
		ms := s.msets.MethodSet(t)
		for i := 0; i < ms.Len(); i++ {
			fn := ms.At(i).Obj().(*types.Func)
			s.instance(fn, recvTypeArgs(fn))
			s.method(fn)
		}
	}
	if n.reflected {
		s.walk.add(t)
	}
}

// reflect records that reflection may get the values of n's interface type.
func (s *storedFlow) reflect(n *ifaceNode) {
	if n.reflected {
		return
	}
	n.reflected = true
	for _, t := range n.types.Keys() {
		s.walk.add(t)
	}
	for from := range n.from {
		s.reflect(from)
	}
}

// each calls f with the types ts, which code of a generic function uses if
// they mention type parameters: with the types they are in each of its
// instantiations, once reachable code makes one.
func (s *storedFlow) each(ts []types.Type, f func(ts []types.Type)) {
	var g *genericFunc
	for _, t := range ts {
		if tp := typeParamIn(t); tp != nil {
			g = s.params[tp]
			break
		}
	}
	if g == nil {
		f(ts)
		return
	}
	u := genericUse{ts, f}
	g.uses = append(g.uses, u)
	for i := 0; i < len(g.insts); i++ {
		s.apply(g, u, g.insts[i])
	}
}

// apply calls the function of u, a use of g's type parameters, for the
// type arguments targs.
func (s *storedFlow) apply(g *genericFunc, u genericUse, targs []types.Type) {
	sub := &substituter{ctxt: s.ctxt, targs: map[*types.TypeParam]types.Type{}}
	for i, tp := range g.params {
		sub.targs[tp] = targs[i]
	}
	ts := make([]types.Type, len(u.ts))
	for i, t := range u.ts {
		ts[i] = sub.typ(t)
	}
	s.each(ts, u.f)
}

// instance records that reachable code refers to fn, or may call it through
// an interface value, with the type arguments targs of its receiver and its
// own.
func (s *storedFlow) instance(fn *types.Func, targs []types.Type) {
	if len(targs) == 0 {
		return
	}
	g := s.generics[fn.Origin()]
	if g == nil || len(targs) != len(g.params) {
		return
	}
	s.each(targs, func(targs []types.Type) {
		vars := make([]*types.Var, len(targs))
		for i, t := range targs {
			vars[i] = types.NewVar(token.NoPos, nil, "", t)
		}
		if g.seen.Set(types.NewTuple(vars...), true) != nil {
			return
		}
		g.insts = append(g.insts, targs)
		if g.native {
			for _, t := range targs {
				if !isIface(t) {
					s.store(t, s.any)
				}
			}
		}
		for i := 0; i < len(g.uses); i++ {
			s.apply(g, g.uses[i], targs)
		}
	})
}

// recvTypeArgs returns the type arguments of the receiver type of the method
// fn, if it is an instance of a generic type.
func recvTypeArgs(fn *types.Func) []types.Type {
	r := fn.Signature().Recv()
	if r == nil {
		return nil
	}
	t, _ := derefType(r.Type())
	n, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return nil
	}
	return typeList(n.TypeArgs())
}

func typeList(l *types.TypeList) []types.Type {
	var ts []types.Type
	for i := 0; i < l.Len(); i++ {
		ts = append(ts, l.At(i))
	}
	return ts
}

// typeParamIn returns a type parameter that t mentions, or nil. A local type
// of a generic function does not mention those that its fields do: they
// are substituted when reflection gets to them (ifaceTypes.param).
func typeParamIn(t types.Type) *types.TypeParam {
	tuple := func(tup *types.Tuple) *types.TypeParam {
		for i := 0; i < tup.Len(); i++ {
			if tp := typeParamIn(tup.At(i).Type()); tp != nil {
				return tp
			}
		}
		return nil
	}
	switch t := types.Unalias(t).(type) {
	case *types.TypeParam:
		return t
	case *types.Named:
		for i := 0; i < t.TypeArgs().Len(); i++ {
			if tp := typeParamIn(t.TypeArgs().At(i)); tp != nil {
				return tp
			}
		}
	case *types.Pointer:
		return typeParamIn(t.Elem())
	case *types.Slice:
		return typeParamIn(t.Elem())
	case *types.Array:
		return typeParamIn(t.Elem())
	case *types.Chan:
		return typeParamIn(t.Elem())
	case *types.Map:
		if tp := typeParamIn(t.Key()); tp != nil {
			return tp
		}
		return typeParamIn(t.Elem())
	case *types.Tuple:
		return tuple(t)
	case *types.Signature:
		if tp := tuple(t.Params()); tp != nil {
			return tp
		}
		return tuple(t.Results())
	case *types.Struct:
		for i := 0; i < t.NumFields(); i++ {
			if tp := typeParamIn(t.Field(i).Type()); tp != nil {
				return tp
			}
		}
	case *types.Interface:
		for i := 0; i < t.NumExplicitMethods(); i++ {
			if tp := typeParamIn(t.ExplicitMethod(i).Type()); tp != nil {
				return tp
			}
		}
		for i := 0; i < t.NumEmbeddeds(); i++ {
			if tp := typeParamIn(t.EmbeddedType(i)); tp != nil {
				return tp
			}
		}
	}
	return nil
}

// A substituter replaces type parameters by type arguments.
type substituter struct {
	ctxt  *types.Context
	targs map[*types.TypeParam]types.Type
}

func (s *substituter) typ(t types.Type) types.Type {
	if typeParamIn(t) == nil {
		return t
	}
	switch t := types.Unalias(t).(type) {
	case *types.TypeParam:
		if arg := s.targs[t]; arg != nil {
			return arg
		}
		return t
	case *types.Named:
		targs := typeList(t.TypeArgs())
		for i := range targs {
			targs[i] = s.typ(targs[i])
		}
		if inst, err := types.Instantiate(s.ctxt, t.Origin(), targs, false); err == nil {
			return inst
		}
		return t
	case *types.Pointer:
		return types.NewPointer(s.typ(t.Elem()))
	case *types.Slice:
		return types.NewSlice(s.typ(t.Elem()))
	case *types.Array:
		return types.NewArray(s.typ(t.Elem()), t.Len())
	case *types.Chan:
		return types.NewChan(t.Dir(), s.typ(t.Elem()))
	case *types.Map:
		return types.NewMap(s.typ(t.Key()), s.typ(t.Elem()))
	case *types.Tuple:
		return s.tuple(t)
	case *types.Signature:
		return types.NewSignatureType(nil, nil, nil, s.tuple(t.Params()), s.tuple(t.Results()), t.Variadic())
	case *types.Struct:
		fields := make([]*types.Var, t.NumFields())
		tags := make([]string, t.NumFields())
		for i := range fields {
			f := t.Field(i)
			fields[i] = types.NewField(f.Pos(), f.Pkg(), f.Name(), s.typ(f.Type()), f.Embedded())
			tags[i] = t.Tag(i)
		}
		return types.NewStruct(fields, tags)
	case *types.Interface:
		var methods []*types.Func
		for i := 0; i < t.NumExplicitMethods(); i++ {
			m := t.ExplicitMethod(i)
			sig := m.Signature()
			methods = append(methods, types.NewFunc(m.Pos(), m.Pkg(), m.Name(),
				types.NewSignatureType(nil, nil, nil, s.tuple(sig.Params()), s.tuple(sig.Results()), sig.Variadic())))
		}
		var embeddeds []types.Type
		for i := 0; i < t.NumEmbeddeds(); i++ {
			embeddeds = append(embeddeds, s.typ(t.EmbeddedType(i)))
		}
		return types.NewInterfaceType(methods, embeddeds).Complete()
	}
	return t
}

func (s *substituter) tuple(t *types.Tuple) *types.Tuple {
	vars := make([]*types.Var, t.Len())
	for i := range vars {
		v := t.At(i)
		vars[i] = types.NewVar(v.Pos(), v.Pkg(), v.Name(), s.typ(v.Type()))
	}
	return types.NewTuple(vars...)
}

// typeOnly stands for the any that a value is converted to only for the name
// of its type or the like: an argument that fmt prints with %T, or that of
// reflect.TypeOf(x).String() (typeOnlyArgs).
var typeOnly types.Type = types.NewNamed(types.NewTypeName(token.NoPos, nil, "typeOnly", nil), types.NewInterfaceType(nil, nil), nil)

// printfFormats are the functions that pass their variadic arguments to fmt
// with the format before them.
var printfFormats = map[string]bool{
	"fmt.Sprintf": true, "fmt.Errorf": true, "fmt.Printf": true, "fmt.Fprintf": true, "fmt.Appendf": true,
	"log.Printf": true, "log.Fatalf": true, "log.Panicf": true,
	"(*log.Logger).Printf": true, "(*log.Logger).Fatalf": true, "(*log.Logger).Panicf": true,
}

// typeFacts are the methods of a reflect.Type that tell something about the
// type itself, and nothing about its methods or the types it is made of.
var typeFacts = map[string]bool{
	"(reflect.Type).String": true, "(reflect.Type).Name": true, "(reflect.Type).PkgPath": true,
	"(reflect.Type).Kind": true, "(reflect.Type).Size": true, "(reflect.Type).Comparable": true,
}

// typeOnlyArgs returns the arguments in n that are converted to an interface
// type for typeOnly.
func typeOnlyArgs(info *types.Info, n ast.Node) map[ast.Expr]bool {
	var only map[ast.Expr]bool
	add := func(e ast.Expr) {
		if only == nil {
			only = map[ast.Expr]bool{}
		}
		only[e] = true
	}
	ast.Inspect(n, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		fn, ok := typeutil.Callee(info, call).(*types.Func)
		if !ok {
			return true
		}
		name := fn.FullName()
		if typeFacts[name] {
			if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
				if of, ok := ast.Unparen(sel.X).(*ast.CallExpr); ok && len(of.Args) == 1 {
					if fn, ok := typeutil.Callee(info, of).(*types.Func); ok && fn.FullName() == "reflect.TypeOf" {
						add(of.Args[0])
					}
				}
			}
		}
		if printfFormats[name] && !call.Ellipsis.IsValid() {
			// The variadic parameter is the last one.
			if first := fn.Signature().Params().Len() - 1; first < len(call.Args) {
				if tv := info.Types[call.Args[first-1]]; tv.Value != nil && tv.Value.Kind() == constant.String {
					for _, i := range typeVerbs(constant.StringVal(tv.Value)) {
						if first+i < len(call.Args) {
							add(call.Args[first+i])
						}
					}
				}
			}
		}
		return true
	})
	return only
}

// typeVerbs returns the numbers of the arguments that fmt prints with %T for
// format, which it reads as fmt does.
func typeVerbs(format string) []int {
	var args []int
	n := 0
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		skip := func(chars string) int {
			start := i
			for i < len(format) && strings.IndexByte(chars, format[i]) >= 0 {
				i++
			}
			return i - start
		}
		i++
		skip("+-# 0")
		size := skip("0123456789")
		if i < len(format) && format[i] == '.' {
			i++
			size = max(size, skip("0123456789"))
		}
		switch {
		case size > 6:
			return nil // too large: fmt takes what follows for no verb
		case i >= len(format) || format[i] == '%':
			continue
		case format[i] == '[' || format[i] == '*':
			return nil // the arguments are not printed in order
		case format[i] == 'T':
			args = append(args, n)
		}
		n++
	}
	return args
}
