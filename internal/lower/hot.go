package lower

import (
	"go/ast"
	"go/types"
)

// maxHeat is the highest level findHot tells apart.
const maxHeat = 5

// findHot estimates how often the functions run: heat is the number of loops
// around the deepest call of a function, through its callers. The code of a
// value on two halves is faster but longer, so outside loops, split64Vars
// only uses it in the functions computing on int64 or uint64 that may run
// many times (hot), and findPairSigs weights each function by its heat.
//
// A method called through an interface counts as every method of the name,
// and a function used as a value as called in a loop, as is one that calls
// itself. JavaScript is taken to call the exported functions of an entry
// once.
func (p *Program) findHot() {
	p.hot = map[*types.Func]bool{}
	p.heat = map[*types.Func]int{}
	p.uses64 = map[*types.Func]bool{}
	p.methodHeat = map[string]int{}
	p.valueHeat = map[*types.Func]int{}
	type call struct {
		callee any // a *types.Func or the name of an interface method
		depth  int
		value  bool
	}
	calls := map[*types.Func][]call{}
	heat := map[any]int{}
	var work []any
	raise := func(key any, to int, value bool) {
		to = min(to, maxHeat)
		if fn, ok := key.(*types.Func); ok && value {
			p.valueHeat[fn] = max(p.valueHeat[fn], to)
		}
		if to > heat[key] {
			heat[key] = to
			work = append(work, key)
		}
	}
	methods := map[string][]*types.Func{}
	for _, pkg := range p.Pkgs {
		for _, f := range pkg.Syntax {
			for _, d := range f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok {
					// Variable initializers run once, but not their literals.
					h := &heatWalk{info: pkg.TypesInfo, call: raise}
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
				h := &heatWalk{info: pkg.TypesInfo, call: func(callee any, depth int, value bool) {
					if callee == any(fn) {
						depth = max(depth, 1)
					}
					calls[fn] = append(calls[fn], call{callee, depth, value})
					raise(callee, depth, value)
				}}
				h.walk(fd.Body, 0)
				p.uses64[fn] = h.uses64
			}
		}
	}
	for len(work) > 0 {
		key := work[len(work)-1]
		work = work[:len(work)-1]
		if name, ok := key.(string); ok {
			for _, fn := range methods[name] {
				raise(fn, heat[name], false)
			}
			continue
		}
		fn := key.(*types.Func)
		for _, c := range calls[fn] {
			if c.callee != any(fn) {
				raise(c.callee, heat[fn]+c.depth, c.value)
			}
		}
	}
	for key, h := range heat {
		switch key := key.(type) {
		case string:
			p.methodHeat[key] = h
		case *types.Func:
			p.heat[key] = h
			if p.uses64[key] {
				p.hot[key] = true
			}
		}
	}
}

// heatWalk finds the calls in a function and the number of loops around
// them, and the functions used as values.
type heatWalk struct {
	info   *types.Info
	call   func(callee any, depth int, value bool)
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
				h.use(fn, depth, false)
			}
		case *ast.FuncLit:
			h.walk(n.Body, depth+1)
			return false
		case *ast.Ident:
			switch obj := h.info.Uses[n].(type) {
			case *types.Func:
				if !h.callee[n] {
					h.use(obj, depth+1, true)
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

func (h *heatWalk) use(fn *types.Func, depth int, value bool) {
	if r := fn.Signature().Recv(); r != nil && types.IsInterface(r.Type()) {
		h.call(fn.Name(), depth, value)
		return
	}
	h.call(fn.Origin(), depth, value)
}
