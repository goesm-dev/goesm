package lower

import (
	"go/ast"
	"go/types"
)

// findHot finds the functions computing on int64 or uint64 that may run many
// times: those called in a loop, by themselves, or by such a function. The
// code of a value on two halves is faster but longer, so outside loops,
// split64Vars only uses it in these.
//
// A method called through an interface counts as every method of the name,
// and a function used as a value as called in a loop. JavaScript is taken to
// call the exported functions of an entry once.
func (p *Program) findHot() {
	p.hot = map[*types.Func]bool{}
	// calls are the functions, or names of interface methods, that each
	// function calls.
	calls := map[any][]any{}
	hot := map[any]bool{}
	var work []any
	heat := func(key any) {
		if !hot[key] {
			hot[key] = true
			work = append(work, key)
		}
	}
	methods := map[string][]*types.Func{}
	uses64 := map[*types.Func]bool{}
	for _, pkg := range p.Pkgs {
		for _, f := range pkg.Syntax {
			for _, d := range f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok {
					// Variable initializers run once, but not their literals.
					h := &heatWalk{info: pkg.TypesInfo, call: func(callee any, loop bool) {
						if loop {
							heat(callee)
						}
					}}
					h.walk(d, 0)
					continue
				}
				if fd.Body == nil {
					continue
				}
				fn, ok := pkg.TypesInfo.Defs[fd.Name].(*types.Func)
				if !ok || !p.live(fn) {
					continue
				}
				if fd.Recv != nil {
					methods[fn.Name()] = append(methods[fn.Name()], fn)
				}
				h := &heatWalk{info: pkg.TypesInfo, call: func(callee any, loop bool) {
					if loop || callee == any(fn) {
						heat(callee)
					} else {
						calls[fn] = append(calls[fn], callee)
					}
				}}
				h.walk(fd.Body, 0)
				uses64[fn] = h.uses64
			}
		}
	}
	for len(work) > 0 {
		key := work[len(work)-1]
		work = work[:len(work)-1]
		if name, ok := key.(string); ok {
			for _, fn := range methods[name] {
				heat(fn)
			}
			continue
		}
		fn := key.(*types.Func)
		if uses64[fn] {
			p.hot[fn] = true
		}
		for _, callee := range calls[fn] {
			heat(callee)
		}
	}
}

// heatWalk finds the calls in a function and whether they are in a loop.
type heatWalk struct {
	info   *types.Info
	call   func(callee any, loop bool)
	uses64 bool
	callee map[ast.Expr]bool // the functions of the calls
}

func (h *heatWalk) walk(n ast.Node, depth int) {
	if n == nil || isNilNode(n) {
		return
	}
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ForStmt:
			h.walk(n.Init, depth)
			h.walk(n.Cond, depth+1)
			h.walk(n.Post, depth+1)
			h.walk(n.Body, depth+1)
			return false
		case *ast.RangeStmt:
			h.walk(n.X, depth)
			h.walk(n.Key, depth+1)
			h.walk(n.Value, depth+1)
			h.walk(n.Body, depth+1)
			return false
		case *ast.CallExpr:
			fun := unparen(n.Fun)
			if lit, ok := fun.(*ast.FuncLit); ok { // called once, here
				h.walk(lit.Body, depth)
				for _, a := range n.Args {
					h.walk(a, depth)
				}
				return false
			}
			if fn := calledFunc(h.info, n); fn != nil {
				if h.callee == nil {
					h.callee = map[ast.Expr]bool{}
				}
				h.callee[identOf(funcIdent(fun))] = true
				h.use(fn, depth > 0)
			}
		case *ast.FuncLit:
			h.walk(n.Body, depth+1)
			return false
		case *ast.Ident:
			switch obj := h.info.Uses[n].(type) {
			case *types.Func:
				if !h.callee[n] {
					h.use(obj, true)
				}
			case *types.Var:
				h.uses64 = h.uses64 || isSplitType(obj.Type())
			}
			if v, ok := h.info.Defs[n].(*types.Var); ok {
				h.uses64 = h.uses64 || isSplitType(v.Type())
			}
		case ast.Expr:
			h.uses64 = h.uses64 || isSplitType(h.info.TypeOf(n))
		}
		return true
	})
}

func (h *heatWalk) use(fn *types.Func, loop bool) {
	if r := fn.Signature().Recv(); r != nil && types.IsInterface(r.Type()) {
		h.call(fn.Name(), loop)
		return
	}
	h.call(fn.Origin(), loop)
}
