package lower

import (
	"go/types"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

// Which struct types have a table of their fields at run time. The type
// descriptor T$type of a struct type names the fields with their types and
// tags. Reflection reads that, as do comparisons and map keys of values in
// interface values, conversions from and to JavaScript, and unsafe pointers.
// But most descriptors only say what is in an interface value, for a type
// assertion or the call of a method, and the table refers to the types of all
// fields, with their methods and theirs: net/http's Transport to crypto/tls,
// which refers to crypto/x509.
//
// So a type whose fields nothing reads that way (HasFields) has a descriptor
// without them. Where the lowering hands a descriptor to code that may look
// at the fields for other reasons, such as the zero value of a type
// argument, it refers to T$full: the same descriptor, in an expression that
// adds the fields and that bundlers drop if nothing refers to it. The runtime
// throws if it looks at fields that are not there ($rt.opaque).

// A descMode says what a descriptor is for.
type descMode int

const (
	descFull descMode = iota
	// descBody is for the parts of another type: what a pointer points to
	// is not one.
	descBody
	// descID is for the identity of the type and its methods.
	descID
)

func (s tpScope) as(m descMode) tpScope {
	s.mode = m
	return s
}

// HasFields reports whether the descriptor of the struct type T has its
// fields.
func (p *Program) HasFields(T *types.Named) bool {
	if T.TypeParams().Len() > 0 || len(outerTypeParams(T.Obj())) > 0 {
		return true
	}
	p.reachOnce.Do(p.reach)
	return p.withFields == nil || p.withFields[T.Obj()]
}

// noFields reports whether the descriptor T$type of t is one without the
// fields of a struct type.
func (p *Program) noFields(t types.Type) bool {
	named, ok := types.Unalias(t).(*types.Named)
	if !ok || named.TypeArgs().Len() > 0 || named.Obj().Pkg() == nil {
		return false
	}
	st, ok := named.Underlying().(*types.Struct)
	return ok && !zeroSizedStruct(st) && !p.HasFields(named)
}

// zeroSizedStruct reports whether the values of t have no size. Pointers to
// them are equal, which the runtime finds out from the fields.
func zeroSizedStruct(t *types.Struct) bool {
	for i := 0; i < t.NumFields(); i++ {
		f := t.Field(i).Type()
		for {
			a, ok := f.Underlying().(*types.Array)
			if !ok || a.Len() == 0 {
				break
			}
			f = a.Elem()
		}
		switch u := f.Underlying().(type) {
		case *types.Array:
		case *types.Struct:
			if !zeroSizedStruct(u) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// differs reports whether the descriptor of t for m is another expression
// than the one for its identity.
func (p *Program) differs(t types.Type, m descMode) bool {
	if m == descID {
		return false
	}
	switch u := types.Unalias(t).(type) {
	case *types.Named:
		for i := 0; i < u.TypeArgs().Len(); i++ {
			if p.differs(u.TypeArgs().At(i), descFull) {
				return true
			}
		}
		return p.noFields(u)
	case *types.Pointer:
		return m == descFull && p.differs(u.Elem(), m)
	case *types.Slice:
		return p.differs(u.Elem(), m)
	case *types.Array:
		return p.differs(u.Elem(), m)
	case *types.Chan:
		return p.differs(u.Elem(), m)
	case *types.Map:
		return p.differs(u.Key(), m) || p.differs(u.Elem(), m)
	case *types.Struct:
		for i := 0; i < u.NumFields(); i++ {
			if p.differs(u.Field(i).Type(), descBody) {
				return true
			}
		}
	}
	return false
}

// readsFields are the functions of reflect that give the fields of a struct
// type, from which code can go on to the types of these. DeepEqual does so
// itself, and those of the standard library's functions that follow the
// pointers of a value do it only from exported fields.
var readsFields = map[string]bool{
	"(reflect.Value).Field": true, "(reflect.Value).Fields": true, "(reflect.Value).FieldByIndex": true, "(reflect.Value).FieldByIndexErr": true,
	"(reflect.Value).FieldByName": true, "(reflect.Value).FieldByNameFunc": true,
	"(reflect.Type).Field": true, "(reflect.Type).Fields": true, "(reflect.Type).FieldByIndex": true,
	"(reflect.Type).FieldByName": true, "(reflect.Type).FieldByNameFunc": true, "reflect.VisibleFields": true,
}

// findFields returns the struct types whose fields code may read that gets
// their descriptor from an interface value, or that converts their values
// from and to JavaScript or other types. Nil stands for all of them.
func (s *storedFlow) findFields(p *Program) map[*types.TypeName]bool {
	fields := map[*types.TypeName]bool{}
	// held adds the struct types whose values are part of a value of type t.
	// Whoever reads the fields of a value may go on to these: a comparison,
	// and fmt, which prints the pointers it finds in a value as an address.
	var heldSeen typeutil.Map
	var held func(t types.Type)
	// reached adds the types of what reflection reaches from a value of type
	// t through exported fields, pointers, functions and the methods it looks
	// up, and with all, from code that reads the fields of other values than
	// those of its own types, through any field and method.
	var reachedSeen typeutil.Map
	var reached func(t types.Type, all bool)
	nodes := map[*ifaceNode]bool{}
	var node func(n *ifaceNode, all bool)

	method := func(fn *types.Func, all bool) {
		if all || p.liveReflects.lookups.has(fn.Name()) {
			reached(fn.Signature(), all)
		}
	}
	add := func(t types.Type) {
		if n, ok := t.(*types.Named); ok {
			if _, ok := n.Underlying().(*types.Struct); ok {
				fields[n.Obj()] = true
			}
		}
	}
	held = func(t types.Type) {
		t = types.Unalias(t)
		if heldSeen.Set(t, true) != nil {
			return
		}
		add(t)
		if isTypeParam(t) {
			s.each([]types.Type{t}, func(ts []types.Type) { held(ts[0]) })
			return
		}
		switch u := t.Underlying().(type) {
		case *types.Slice:
			held(u.Elem())
		case *types.Array:
			held(u.Elem())
		case *types.Map:
			held(u.Key())
			held(u.Elem())
		case *types.Struct:
			for i := 0; i < u.NumFields(); i++ {
				held(u.Field(i).Type())
			}
		}
	}
	node = func(n *ifaceNode, all bool) {
		if nodes[n] {
			return
		}
		nodes[n] = true
		for _, t := range n.types.Keys() {
			reached(t, all)
		}
		for from := range n.from {
			node(from, all)
		}
	}
	reached = func(t types.Type, all bool) {
		t = types.Unalias(t)
		if reachedSeen.Set(t, true) != nil {
			return
		}
		held(t)
		if isTypeParam(t) {
			s.each([]types.Type{t}, func(ts []types.Type) { reached(ts[0], all) })
			return
		}
		switch u := t.Underlying().(type) {
		case *types.Interface:
			node(s.node(t), all)
			for i := 0; i < u.NumMethods(); i++ {
				method(u.Method(i), all)
			}
		case *types.Pointer:
			reached(u.Elem(), all)
		case *types.Slice:
			reached(u.Elem(), all)
		case *types.Array:
			reached(u.Elem(), all)
		case *types.Chan:
			reached(u.Elem(), all)
		case *types.Map:
			reached(u.Key(), all)
			reached(u.Elem(), all)
		case *types.Struct:
			for i := 0; i < u.NumFields(); i++ {
				if f := u.Field(i); all || f.Exported() || f.Embedded() {
					reached(f.Type(), all)
				}
			}
		case *types.Signature:
			for _, tup := range []*types.Tuple{u.Params(), u.Results()} {
				for i := 0; i < tup.Len(); i++ {
					reached(tup.At(i).Type(), all)
				}
			}
		}
		if named, ok := t.(*types.Named); ok {
			for i := 0; i < named.NumMethods(); i++ {
				method(named.Method(i), all)
			}
		}
	}
	if r := p.liveReflects; s.fieldPtrs || r.unsafePtrs || r.uintPtrs || r.newAt {
		return nil
	}
	node(s.any, p.liveReflects.anyFields)
	for _, t := range s.walk.seen.Keys() {
		reached(t, p.liveReflects.anyFields)
	}
	for _, m := range []*typeutil.Map{&s.stored, &s.retyped, &p.abi.crossing[0], &p.abi.crossing[1]} {
		for _, t := range m.Keys() {
			held(t)
		}
	}
	return fields
}

// fieldReader reports whether the package at path, which calls DeepEqual or
// is not in the standard library, follows pointers in the fields of the
// values given to it only from exported fields, as the standard library
// does, or to types of which it gets a value in an any: a file of generated
// messages lists their types in its goTypes. encoding/asn1 compares values
// with their zero value, which has no pointers.
func fieldReader(path string) bool {
	return path == "encoding/asn1" || strings.HasPrefix(path, "google.golang.org/protobuf/")
}

// crossingDesc is typeDesc for a type whose values cross to JavaScript or
// from there, or that the runtime takes apart: their descriptors all have
// their fields.
func (pe *pkgEmitter) crossingDesc(t types.Type) string {
	var seen typeutil.Map
	var check func(t types.Type)
	check = func(t types.Type) {
		t = types.Unalias(t)
		if seen.Set(t, true) != nil {
			return
		}
		if pe.prog.noFields(t) {
			pe.errorf(0, "internal: the fields of %s, whose values cross to JavaScript or from there, were left out", t)
		}
		switch u := t.Underlying().(type) {
		case *types.Pointer:
			check(u.Elem())
		case *types.Slice:
			check(u.Elem())
		case *types.Array:
			check(u.Elem())
		case *types.Map:
			check(u.Key())
			check(u.Elem())
		case *types.Struct:
			for i := 0; i < u.NumFields() && !isJSValue(t); i++ {
				if f := u.Field(i); f.Exported() || promotes(f) {
					check(f.Type())
				}
			}
		}
	}
	check(t)
	return pe.typeDesc(t, tpScope{})
}
