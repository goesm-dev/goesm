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

// findFuncVars sets p.funcVars, p.containedFuncs and p.funcFieldStores.
func (p *Program) findFuncVars(flow *valueFlow) {
	vals := map[*types.Var][]any{}
	deps := map[*types.Var][]*types.Var{}
	bad := map[*types.Var]bool{}
	fieldStores := map[*ast.Ident]*types.Var{}
	// stored are the expressions stored in function variables.
	stored := map[ast.Expr]*types.Var{}
	for v := range flow.declared {
		if !isSignature(v.Type()) {
			continue
		}
		if flow.open[v] {
			bad[v] = true
			continue
		}
		dep := func(w *types.Var) {
			if w == nil {
				bad[v] = true
			} else {
				deps[v] = append(deps[v], w)
			}
		}
		for _, w := range flow.copies[v] {
			dep(w)
		}
		for _, s := range flow.stores[v] {
			x := funcExpr(s.info, s.x)
			if s.n == 1 {
				stored[x] = v
			}
			if call, ok := x.(*ast.CallExpr); ok {
				dep(resultVar(s.info, call, s.i, s.n))
				continue
			}
			if s.n > 1 {
				bad[v] = true
				continue
			}
			if lit, ok := x.(*ast.FuncLit); ok {
				vals[v] = append(vals[v], lit)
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
				vals[v] = append(vals[v], obj.Origin())
				if v.IsField() && obj.Signature().Recv() == nil {
					fieldStores[id] = v
				}
			default:
				dep(p.varOf(s.info, x))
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
				if bad[d] || !flow.known(d) {
					bad[v] = true
					changed = true
					break
				}
			}
		}
	}
	// The values of a variable flow into the variables depending on it.
	resolved := map[*types.Var]map[any]bool{}
	for v := range flow.declared {
		if isSignature(v.Type()) && !bad[v] {
			set := map[any]bool{}
			for _, f := range vals[v] {
				set[f] = true
			}
			resolved[v] = set
		}
	}
	for changed := true; changed; {
		changed = false
		for v, set := range resolved {
			for _, d := range deps[v] {
				for f := range resolved[d] {
					if !set[f] {
						set[f] = true
						changed = true
					}
				}
			}
		}
	}
	p.containedFuncs = p.findContainedFuncs(flow, resolved, stored)
	p.funcFieldStores = map[*ast.Ident]*types.Var{}
	for id, v := range fieldStores {
		if resolved[v] != nil {
			p.funcFieldStores[id] = v
		}
	}
	p.funcVars = map[*types.Var][]any{}
	for v, set := range resolved {
		var fns []any
		seen := map[any]bool{}
		for _, f := range vals[v] {
			if !seen[f] {
				seen[f] = true
				fns = append(fns, f)
			}
		}
		// Values from deps, in a stable order: by the order the variables
		// they came from were stored.
		var walk func(d *types.Var, visited map[*types.Var]bool)
		walk = func(d *types.Var, visited map[*types.Var]bool) {
			if visited[d] {
				return
			}
			visited[d] = true
			for _, f := range vals[d] {
				if set[f] && !seen[f] {
					seen[f] = true
					fns = append(fns, f)
				}
			}
			for _, dd := range deps[d] {
				walk(dd, visited)
			}
		}
		visited := map[*types.Var]bool{v: true}
		for _, d := range deps[v] {
			walk(d, visited)
		}
		p.funcVars[v] = fns
	}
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

// findContainedFuncs returns the function values that no call of an unknown
// function value can call (dynSigBlocks): each use of them as a value
// stores them in a function variable with known values (resolved), and
// each use of such a variable that holds them is a call of it, a store of
// it in another such variable, an assignment to it or a comparison with
// nil. A blocking func(string) string kept in a package variable then does
// not make every call of some other func(string) string value block. The
// variables that code the analysis does not follow reads leak their values
// (valueFlow.leaks): the exported fields, which reflection reads, among
// them. stored are the expressions stored in function variables.
func (p *Program) findContainedFuncs(flow *valueFlow, resolved map[*types.Var]map[any]bool, stored map[ast.Expr]*types.Var) map[any]bool {
	escapes := map[any]bool{}
	leaks := map[*types.Var]bool{}
	known := func(e ast.Expr) bool {
		v := stored[e]
		return v != nil && resolved[v] != nil
	}
	leak := func(v *types.Var) {
		if v != nil && resolved[v] != nil {
			leaks[v] = true
		}
	}
	for v := range flow.leaks {
		leak(v)
	}
	for v, ws := range flow.copies {
		if resolved[v] == nil {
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
				// skip are the literals and identifiers called, and the
				// field names of composite literals.
				skip := map[ast.Node]bool{}
				nilCmp := map[ast.Expr]bool{}
				parent := map[*ast.Ident]ast.Expr{}
				ast.Inspect(d, func(n ast.Node) bool {
					switch n := n.(type) {
					case *ast.CallExpr:
						fun := unparen(n.Fun)
						switch x := fun.(type) {
						case *ast.IndexExpr:
							fun = unparen(x.X)
						case *ast.IndexListExpr:
							fun = unparen(x.X)
						}
						if lit, ok := fun.(*ast.FuncLit); ok {
							skip[lit] = true
						} else if id := identOf(fun); id != nil {
							skip[id] = true
						}
						// The call of a function whose function results are
						// known gives those results.
						if t, ok := info.TypeOf(n).(*types.Tuple); ok {
							for i := 0; i < t.Len(); i++ {
								leak(resultVar(info, n, i, t.Len()))
							}
						} else if !known(n) {
							leak(resultVar(info, n, 0, 1))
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
		for fn := range resolved[v] {
			escapes[fn] = true
		}
	}
	// Methods stay function values: reflection makes method values of
	// them too.
	contained := map[any]bool{}
	for _, set := range resolved {
		for fn := range set {
			if f, ok := fn.(*types.Func); ok && f.Signature().Recv() != nil {
				continue
			}
			if !escapes[fn] {
				contained[fn] = true
			}
		}
	}
	return contained
}
