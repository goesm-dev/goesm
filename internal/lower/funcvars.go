package lower

import (
	"go/ast"
	"go/token"
	"go/types"
)

// Function variables with known values. A call through a function value is
// resolved by signature over the whole program (dynSigBlocks), so it may
// block as soon as any function of that signature does. A variable of
// function type that can only hold known functions is resolved to those
// instead: a call of it calls one of them, and blocks only if one of them
// does. Such a variable is a local or package variable, a field of a
// struct type (sync.Pool's New, which Pool.Get calls), or a parameter or
// result of a declared function, which only the stores of the valueFlow
// give values (valueflow.go), each a function literal, a declared function or
// method, nil, another such variable, or a call of a declared function whose
// result is one (var f = sync.OnceFunc(g)), whose values it then holds too.
//
// This keeps, for example, a component's update := func() {...} called from
// its event handlers synchronous in a program where some other func() value
// blocks, and Pool.Get synchronous unless some pool's New blocks. The
// function values only such variables hold do not count for the calls of
// other function values either (findContainedFuncs).

// findFuncVars sets p.funcVars, p.heldFuncs, p.containedFuncs and
// p.funcFieldStores.
func (p *Program) findFuncVars(flow *valueFlow) {
	vals := map[*types.Var][]any{}
	deps := map[*types.Var][]funcDep{}
	bad := map[*types.Var]bool{}
	fieldStores := map[*ast.Ident]*types.Var{}
	// stored are the values that vals and deps have for a variable whose
	// uses the analysis sees.
	stored := map[storedValue]bool{}
	for v := range flow.declared {
		if !isSignature(v.Type()) {
			continue
		}
		if !flow.known(v) {
			bad[v] = true
			if flow.open[v] {
				continue
			}
		}
		dep := func(d funcDep) {
			if d.v == nil {
				bad[v] = true
			} else {
				deps[v] = append(deps[v], d)
			}
		}
		for _, w := range flow.copies[v] {
			dep(funcDep{v: w, foreign: true})
		}
		for _, s := range flow.stores[v] {
			x := funcExpr(s.info, s.x)
			if call, ok := x.(*ast.CallExpr); ok {
				w := resultVar(s.info, call, s.i, s.n)
				stored[storedValue{call, s.i}] = w != nil
				dep(funcDep{v: w, call: call, info: s.info})
				continue
			}
			if s.n > 1 {
				bad[v] = true
				continue
			}
			if lit, ok := x.(*ast.FuncLit); ok {
				stored[storedValue{x, 0}] = true
				vals[v] = append(vals[v], p.litValue(lit))
				continue
			}
			id := identOf(x)
			if id == nil {
				bad[v] = true
				continue
			}
			switch obj := s.info.Uses[id].(type) {
			case *types.Nil:
			case *types.Func:
				if !p.funcKnown(s.info, x, id, obj) {
					bad[v] = true
					break
				}
				stored[storedValue{x, 0}] = true
				vals[v] = append(vals[v], obj.Origin())
				if v.IsField() && obj.Signature().Recv() == nil {
					fieldStores[id] = v
				}
			default:
				w := p.varOf(s.info, x)
				stored[storedValue{x, 0}] = w != nil
				dep(funcDep{v: w})
			}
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
				if bad[d.v] || !flow.known(d.v) {
					bad[v] = true
					changed = true
					break
				}
			}
		}
	}
	// The values of a variable flow into the variables depending on it. held
	// also has the variables that hold other values than these. The closures
	// of a run of a function are such only in the variables of that run.
	held := map[*types.Var]map[any]bool{}
	in := func(v *types.Var, f any) any {
		if c, ok := f.(*closure); ok && c.home != flow.owner[v] {
			return p.foreignValue(f)
		}
		return f
	}
	for v := range flow.declared {
		if isSignature(v.Type()) && !flow.open[v] {
			set := map[any]bool{}
			for _, f := range vals[v] {
				set[in(v, f)] = true
			}
			held[v] = set
		}
	}
	for changed := true; changed; {
		changed = false
		for v, set := range held {
			for _, d := range deps[v] {
				for f := range held[d.v] {
					switch {
					case d.call != nil:
						f = p.resultValue(d.info, d.call, f)
					case d.foreign:
						f = p.foreignValue(f)
					}
					if f = in(v, f); !set[f] {
						set[f] = true
						changed = true
					}
				}
			}
		}
	}
	escapes := p.findContainedFuncs(flow, held, stored)
	p.funcVars, p.heldFuncs = map[*types.Var][]any{}, map[*types.Var][]any{}
	p.returned = map[*types.Func][]*closure{}
	for v, set := range held {
		var fns []any
		for f := range set {
			if c, ok := f.(*closure); ok && c.home != nil && isResult(c.home, v) {
				p.returned[c.home] = append(p.returned[c.home], c)
			}
			// A call through a variable with other values reaches the
			// functions that escape by their type.
			if !bad[v] || !escapes[valueFunc(f)] && !escapes[p.foreignValue(f)] {
				fns = append(fns, f)
			}
		}
		sortValues(fns)
		if bad[v] {
			p.heldFuncs[v] = fns
		} else {
			p.funcVars[v] = fns
		}
	}
	p.funcFieldStores = map[*ast.Ident]*types.Var{}
	for id, v := range fieldStores {
		if _, ok := p.funcVars[v]; ok {
			p.funcFieldStores[id] = v
		}
	}
}

// isResult reports whether v is a result of fn.
func isResult(fn *types.Func, v *types.Var) bool {
	res := fn.Signature().Results()
	for i := 0; i < res.Len(); i++ {
		if res.At(i) == v {
			return true
		}
	}
	return false
}

// A funcDep is a variable whose values, or the call of a function whose
// result variable's values, are stored in another variable.
type funcDep struct {
	v    *types.Var
	call *ast.CallExpr
	info *types.Info
	// foreign is set if the values may come from another run of the
	// function around the variable.
	foreign bool
}

// A storedValue is the value of x, or result i of the call x, that a
// statement stores in a function variable.
type storedValue struct {
	x ast.Expr
	i int
}

// funcExpr returns the expression whose function value x is: x without
// parentheses and conversions from one function type to another.
func funcExpr(info *types.Info, x ast.Expr) ast.Expr {
	for {
		x = unparen(x)
		call, ok := x.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return x
		}
		if tv, ok := info.Types[unparen(call.Fun)]; !ok || !tv.IsType() || !isSignature(tv.Type) || !isSignature(info.TypeOf(call.Args[0])) {
			return x
		}
		x = call.Args[0]
	}
}

// funcKnown reports whether the function value x, named by id, calls the
// declared function or method fn, as classifyFunc takes a call of x to: not
// that of an instance of a generic function, a method of an interface or
// type parameter, which calls that of a dynamic type, or a Lock of a
// mutex, which may be its waiting variant (waitLockVals), as lockcheck.go
// decides later.
func (p *Program) funcKnown(info *types.Info, x ast.Expr, id *ast.Ident, fn *types.Func) bool {
	if _, inst := info.Instances[id]; inst || fn.Signature().TypeParams().Len() > 0 {
		return false
	}
	if _, ok := x.(*ast.SelectorExpr); !ok || fn.Signature().Recv() == nil {
		return true
	}
	return !abstractMethod(fn) && !(fn.Pkg() != nil && fn.Pkg().Path() == "sync" && isLock(fn.Name()))
}

// findContainedFuncs sets p.containedFuncs, the function values that no call
// of an unknown function value can call (dynSigBlocks): each use of them as a value
// stores them in a function variable whose uses the analysis sees (held),
// and each use of such a variable that holds them is a call of it, a store
// of it in another such variable, an assignment to it or a comparison with
// nil. A blocking func(string) string kept in a package variable then does
// not make every call of some other func(string) string value block, nor
// does a func() passed to time.AfterFunc, although other callers pass it
// functions that are not known: a call through a variable that holds
// unknown functions too may call them besides those of its type
// (heldFuncs). The variables that code the analysis does not follow reads
// leak their values (valueFlow.leaks): the exported fields that reflection
// reads, among them. A literal that only escapes as the closures of some
// calls is contained, and p.escaped has these. stored are the values stored
// in function variables. The result has all that escape.
func (p *Program) findContainedFuncs(flow *valueFlow, held map[*types.Var]map[any]bool, stored map[storedValue]bool) map[any]bool {
	escapes := map[any]bool{}
	leaks := map[*types.Var]bool{}
	known := func(e ast.Expr) bool { return stored[storedValue{e, 0}] }
	leak := func(v *types.Var) {
		if v != nil && held[v] != nil {
			leaks[v] = true
		}
	}
	for v := range flow.leaks {
		leak(v)
	}
	for v, ws := range flow.copies {
		if held[v] == nil {
			for _, w := range ws {
				leak(w)
			}
		}
	}
	for _, pkg := range p.Pkgs {
		info := pkg.TypesInfo
		for _, f := range pkg.Syntax {
			for _, d := range f.Decls {
				if deadDecl(d) {
					continue
				}
				// skip are the literals, identifiers and calls whose
				// function value is called, and the field names of
				// composite literals.
				skip := map[ast.Node]bool{}
				nilCmp := map[ast.Expr]bool{}
				parent := map[*ast.Ident]ast.Expr{}
				called := func(fun ast.Expr) {
					fun = unparen(fun)
					switch x := fun.(type) {
					case *ast.IndexExpr:
						fun = unparen(x.X)
					case *ast.IndexListExpr:
						fun = unparen(x.X)
					}
					switch x := fun.(type) {
					case *ast.FuncLit, *ast.CallExpr:
						skip[x] = true
					default:
						if id := identOf(fun); id != nil {
							skip[id] = true
						}
					}
				}
				ast.Inspect(d, func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.CallExpr:
						called(n.Fun)
						// The call of a function whose function results are
						// known gives those results.
						leakResult := func(i, of int) {
							if v := resultVar(info, n, i, of); v != nil && !stored[storedValue{n, i}] {
								for f := range held[v] {
									escapes[p.foreignValue(p.resultValue(info, n, f))] = true
								}
							}
						}
						if t, ok := info.TypeOf(n).(*types.Tuple); ok {
							for i := 0; i < t.Len(); i++ {
								leakResult(i, t.Len())
							}
						} else if !skip[n] {
							leakResult(0, 1)
						}
					case *ast.RangeStmt:
						if isSignature(info.TypeOf(n.X)) {
							called(n.X)
						}
					case *ast.BinaryExpr:
						if n.Op == token.EQL || n.Op == token.NEQ {
							for _, pair := range [2][2]ast.Expr{{n.X, n.Y}, {n.Y, n.X}} {
								if id, ok := unparen(pair[1]).(*ast.Ident); ok {
									if _, isNil := info.Uses[id].(*types.Nil); isNil {
										nilCmp[unparen(pair[0])] = true
									}
								}
							}
						}
					case *ast.CompositeLit:
						if _, ok := literalType(info.TypeOf(n)).(*types.Struct); ok {
							for _, elt := range n.Elts {
								if kv, ok := elt.(*ast.KeyValueExpr); ok {
									skip[kv.Key] = true
								}
							}
						}
					case *ast.FuncLit:
						if !skip[n] && !known(n) {
							escapes[n] = true
						}
					case *ast.SelectorExpr:
						parent[n.Sel] = n
					case *ast.Ident:
						if skip[n] {
							break
						}
						var e ast.Expr = n
						if s, ok := parent[n]; ok {
							e = s
						}
						switch obj := info.Uses[n].(type) {
						case *types.Func:
							if !known(e) {
								escapes[obj.Origin()] = true
							}
						case *types.Var:
							if !flow.lhs[e] && !nilCmp[e] && !known(e) {
								if obj.IsField() {
									obj = p.fieldVar(obj)
								}
								leak(obj)
							}
						}
					}
					return true
				})
			}
		}
	}
	for v := range leaks {
		for f := range held[v] {
			escapes[p.foreignValue(f)] = true
		}
	}
	p.containedFuncs, p.escaped = map[any]bool{}, map[*ast.FuncLit][]any{}
	for _, set := range held {
		for f := range set {
			if fn := valueFunc(f); !escapes[fn] {
				p.containedFuncs[fn] = true
			}
		}
	}
	for f := range escapes {
		if c, ok := f.(*closure); ok {
			p.escaped[c.lit] = append(p.escaped[c.lit], c)
		}
	}
	for _, cs := range p.escaped {
		sortValues(cs)
	}
	return escapes
}
