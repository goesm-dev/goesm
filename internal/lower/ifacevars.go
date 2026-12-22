package lower

import (
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

// Interface variables with known dynamic types. A call of a method through
// an interface value may reach the method of every type the program stores
// in interface values (ifaceCallBlocks), so it blocks as soon as one of
// those methods does: one io.Reader whose Read waits made every Read
// through an io.Reader block, crypto/rand.Read's of its package variable
// Reader among them. A variable of interface type that can only hold values
// of known types is resolved to those instead: a call through it calls the
// method of one of them, and blocks only if one of those does. Such a
// variable is a local or package variable, a struct field that is
// unexported (encoding/json's decoder's reader) or of an unnamed struct type
// (struct{ io.Reader } hides a reader's other methods), or a parameter or
// result of a declared function, which only the stores of the valueFlow
// give values (valueflow.go), each nil, of a type that is neither an
// interface nor a type parameter, another such variable, or a call of a
// declared function whose result is one, whose values it then holds too.

// findIfaceVars sets p.ifaceVars.
func (p *Program) findIfaceVars(flow *valueFlow) {
	vals := map[*types.Var][]types.Type{}
	deps := map[*types.Var][]*types.Var{}
	bad := map[*types.Var]bool{}
	var canon typeutil.Map
	canonical := func(t types.Type) types.Type {
		if c := canon.At(t); c != nil {
			return c.(types.Type)
		}
		canon.Set(t, t)
		return t
	}
	for v := range flow.declared {
		if !isIface(v.Type()) {
			continue
		}
		if !flow.known(v) {
			bad[v] = true
			continue
		}
		for _, w := range flow.copies[v] {
			deps[v] = append(deps[v], w)
		}
		for _, s := range flow.stores[v] {
			x := ifaceExpr(s.info, s.x)
			if s.n == 1 {
				if id, ok := x.(*ast.Ident); ok {
					if _, isNil := s.info.Uses[id].(*types.Nil); isNil {
						continue
					}
				}
				t := s.info.TypeOf(x)
				if t == nil || isTypeParam(t) {
					bad[v] = true
					break
				}
				if !isIface(t) {
					vals[v] = append(vals[v], canonical(types.Default(t)))
					continue
				}
			}
			w := p.ifaceVarOf(s.info, x, s.i, s.n)
			if w == nil {
				bad[v] = true
				break
			}
			deps[v] = append(deps[v], w)
		}
	}

	// A variable some value of which is not known is not known either.
	for changed := true; changed; {
		changed = false
		for v := range deps {
			if bad[v] {
				continue
			}
			for _, d := range deps[v] {
				if bad[d] || !flow.known(d) {
					bad[v] = true
					changed = true
					break
				}
			}
		}
	}
	// The types of a variable flow into the variables depending on it.
	resolved := map[*types.Var]map[types.Type]bool{}
	for v := range flow.declared {
		if isIface(v.Type()) && !bad[v] {
			set := map[types.Type]bool{}
			for _, t := range vals[v] {
				set[t] = true
			}
			resolved[v] = set
		}
	}
	for changed := true; changed; {
		changed = false
		for v, set := range resolved {
			for _, d := range deps[v] {
				for t := range resolved[d] {
					if !set[t] {
						set[t] = true
						changed = true
					}
				}
			}
		}
	}
	p.ifaceVars = map[*types.Var][]types.Type{}
	for v, set := range resolved {
		ts := make([]types.Type, 0, len(set))
		for t := range set {
			ts = append(ts, t)
		}
		p.ifaceVars[v] = ts
	}
}

// ifaceExpr returns the expression whose value the interface value x holds:
// x without parentheses and conversions to an interface type.
func ifaceExpr(info *types.Info, x ast.Expr) ast.Expr {
	for {
		x = unparen(x)
		call, ok := x.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return x
		}
		if tv, ok := info.Types[unparen(call.Fun)]; !ok || !tv.IsType() || !isIface(tv.Type) {
			return x
		}
		x = call.Args[0]
	}
}

// ifaceVarOf returns the variable the interface value x comes from: the one
// it names or, for a call, result i of the n results of the declared
// function it calls; nil for any other value.
func (p *Program) ifaceVarOf(info *types.Info, x ast.Expr, i, n int) *types.Var {
	if call, ok := x.(*ast.CallExpr); ok {
		return resultVar(info, call, i, n)
	}
	if n > 1 {
		return nil
	}
	return p.varOf(info, x)
}

// knownTypes returns the dynamic types the interface value e may have when
// it is a variable, or a call of a declared function whose result is one,
// with known types (findIfaceVars).
func (p *Program) knownTypes(info *types.Info, e ast.Expr) ([]types.Type, bool) {
	ts, ok := p.ifaceVars[p.ifaceVarOf(info, unparen(e), 0, 1)]
	return ts, ok
}

// typesCallBlocks reports whether calling method m on a value of one of the
// types ts may block. via is the interface the value is asserted to before
// the call, or nil: a type without the method fails the assertion.
func (p *Program) typesCallBlocks(ts []types.Type, m *types.Func, via types.Type) bool {
	_, blocks := p.typesCallBlocker(ts, m, via, map[*types.Var]bool{})
	return blocks
}

// typesCallBlocker returns a blocking method that the call of
// typesCallBlocks may reach, if it knows it, and whether there is one. The
// embedded interface fields seen are being checked already: their types
// add nothing new.
func (p *Program) typesCallBlocker(ts []types.Type, m *types.Func, via types.Type, seen map[*types.Var]bool) (*types.Func, bool) {
	for _, t := range ts {
		obj, index, _ := types.LookupFieldOrMethod(t, true, m.Pkg(), m.Name())
		fn, ok := obj.(*types.Func)
		switch {
		case !ok && via == nil:
			return nil, true
		case !ok:
		case abstractMethod(fn):
			// Promoted from an embedded interface field, which may have
			// known types itself.
			var f *types.Var
			cur := t
			for _, k := range index[:len(index)-1] {
				base, _ := derefType(cur)
				st, ok := base.Underlying().(*types.Struct)
				if !ok {
					f = nil
					break
				}
				f = st.Field(k)
				cur = f.Type()
			}
			if f != nil {
				fv := p.fieldVar(f)
				if fts, ok := p.ifaceVars[fv]; ok {
					if !seen[fv] {
						seen[fv] = true
						if b, blocks := p.typesCallBlocker(fts, m, nil, seen); blocks {
							return b, true
						}
					}
					continue
				}
			}
			if b := p.ifaceCallBlocker(fn.Signature().Recv().Type(), fn, map[types.Type]bool{}); b != nil {
				return b, true
			}
		case p.async[fn.Origin()] && p.liveMethod(fn.Origin()):
			// A method reachable code cannot call does not count, as
			// for ifaceCallBlocks.
			return fn.Origin(), true
		}
	}
	return nil, false
}
