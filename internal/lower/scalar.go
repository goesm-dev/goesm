package lower

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
)

// scalarRangeVars finds the struct-typed value variables of range loops in a
// function body whose fields the loop can hold in locals:
//
//	for _, d := range deps { if d.src.version() != d.version { ... } }
//
// Such a variable needs no copy of the element ($clone, an allocation per
// iteration): the loop loads the fields it reads into locals instead, which
// is the same copy, made as the iteration starts, of what the body sees. It
// maps each variable to the indices of the fields read, in order.
//
// Every use of the variable must select a field of its own (not one promoted
// from an embedded struct) whose type is not an aggregate or a type
// parameter, and must not assign it, take its address, or call a pointer
// method on it. A use of the whole value where Go copies it (wholeUse), as in
//
//	for _, d := range deps { if d.used { out = append(out, d) } }
//
// makes a struct of the locals, if there are few of them: only the elements
// that the body keeps are copied.
func (pe *pkgEmitter) scalarRangeVars(body *ast.BlockStmt) map[*types.Var][]int {
	info := pe.info
	if body == nil {
		return nil
	}
	cands := map[*types.Var]*types.Struct{}
	ast.Inspect(body, func(n ast.Node) bool {
		r, ok := n.(*ast.RangeStmt)
		if !ok || r.Tok != token.DEFINE || r.Value == nil {
			return true
		}
		id, ok := r.Value.(*ast.Ident)
		if !ok || id.Name == "_" {
			return true
		}
		v, _ := info.Defs[id].(*types.Var)
		if v == nil {
			return true
		}
		switch under(info.TypeOf(r.X)).(type) {
		case *types.Slice, *types.Array, *types.Map:
		default:
			if _, ok := arrayType(info.TypeOf(r.X)); !ok {
				return true
			}
		}
		if _, ok := types.Unalias(v.Type()).(*types.TypeParam); ok {
			return true
		}
		if st, ok := v.Type().Underlying().(*types.Struct); ok {
			cands[v] = st
		}
		return true
	})
	if len(cands) == 0 {
		return nil
	}
	fields := map[*types.Var][]int{}
	bad := map[*types.Var]bool{}
	whole := map[*types.Var]bool{}
	passed := map[*types.Var]bool{} // passed to a function
	var stack []ast.Node
	ast.Inspect(body, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		id, ok := n.(*ast.Ident)
		if !ok {
			return true
		}
		v, _ := info.Uses[id].(*types.Var)
		if cands[v] == nil || bad[v] {
			return true
		}
		if i, ok := fieldRead(info, stack); ok {
			if !slices.Contains(fields[v], i) {
				fields[v] = append(fields[v], i)
			}
		} else if copies, ok := wholeUse(info, stack, v); ok && (copies || !passed[v]) && pe.fromLocals(v.Type()) {
			whole[v] = true
			passed[v] = passed[v] || !copies
		} else {
			bad[v] = true
		}
		return true
	})
	for v := range whole {
		fields[v] = nil
		for i := range cands[v].NumFields() {
			fields[v] = append(fields[v], i)
		}
	}
	out := map[*types.Var][]int{}
	for v := range cands {
		if !bad[v] {
			f := fields[v]
			slices.Sort(f)
			out[v] = f
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// fieldRead reports whether the identifier at the top of stack (its
// ancestors below it) is the operand of a read of a direct field whose
// value is not an aggregate, and returns the field's index.
func fieldRead(info *types.Info, stack []ast.Node) (int, bool) {
	n := len(stack)
	if n < 2 {
		return 0, false
	}
	sel, ok := stack[n-2].(*ast.SelectorExpr)
	if !ok || sel.X != stack[n-1] {
		return 0, false
	}
	s, ok := info.Selections[sel]
	if !ok || s.Kind() != types.FieldVal || len(s.Index()) != 1 {
		return 0, false
	}
	ft := s.Obj().Type()
	if _, ok := types.Unalias(ft).(*types.TypeParam); ok {
		return 0, false
	}
	switch ft.Underlying().(type) {
	case *types.Struct, *types.Array:
		return 0, false
	}
	if n >= 3 {
		switch p := stack[n-3].(type) {
		case *ast.AssignStmt:
			if slices.Contains(p.Lhs, ast.Expr(sel)) {
				return 0, false
			}
		case *ast.IncDecStmt:
			return 0, false
		case *ast.UnaryExpr:
			if p.Op == token.AND {
				return 0, false
			}
		case *ast.RangeStmt:
			if p.Tok == token.ASSIGN && (p.Key == sel || p.Value == sel) {
				return 0, false
			}
		case *ast.SelectorExpr: // d.f.M with a pointer method M takes &d.f
			if ms, ok := info.Selections[p]; ok && ms.Kind() == types.MethodVal {
				if fn, ok := ms.Obj().(*types.Func); ok && isPtrRecv(fn) {
					if _, ptr := ft.Underlying().(*types.Pointer); !ptr {
						return 0, false
					}
				}
			}
		case *ast.ParenExpr:
			return 0, false // (d.f) could be any of the above
		}
	}
	return s.Index()[0], true
}

// maxFromLocals is the number of fields up to which a range variable used
// as a whole is held in locals.
const maxFromLocals = 8

// fromLocals reports whether a value of struct type t can be made of locals
// holding its fields: they are few, have no aggregates among them, which
// would be copied, and no slices that own their headers.
func (pe *pkgEmitter) fromLocals(t types.Type) bool {
	st := t.Underlying().(*types.Struct)
	if n := st.NumFields(); n == 0 || n > maxFromLocals {
		return false
	}
	for i := range st.NumFields() {
		f := st.Field(i)
		if f.Name() == "_" || isAggregate(f.Type()) || isTypeParam(f.Type()) {
			return false
		}
		if _, ok := f.Type().Underlying().(*types.Slice); ok && !f.Exported() && (f.Pkg() != pe.pkg.Types || pe.ownedField(st, i)) {
			return false
		}
	}
	return true
}

// wholeUse reports whether the identifier of v at the top of stack is a use
// of v's value where Go makes a copy of it, or passes one to a function. In
// the first case the lowering makes a copy too; in the second it may not
// (Program.ShareArgs), so a second such call, or one in a loop, would make
// more copies than the variable's own.
func wholeUse(info *types.Info, stack []ast.Node, v *types.Var) (copies, ok bool) {
	n := len(stack)
	if n < 2 {
		return false, false
	}
	id := stack[n-1].(ast.Expr)
	switch p := stack[n-2].(type) {
	case *ast.AssignStmt:
		return true, (p.Tok == token.ASSIGN || p.Tok == token.DEFINE) && len(p.Lhs) == len(p.Rhs) && slices.Contains(p.Rhs, id)
	case *ast.ValueSpec:
		return true, len(p.Names) == len(p.Values)
	case *ast.CompositeLit:
		return true, true
	case *ast.KeyValueExpr:
		return true, p.Value == id
	case *ast.ReturnStmt:
		return true, true
	case *ast.SendStmt:
		return true, p.Value == id
	case *ast.CallExpr:
		if !slices.Contains(p.Args, id) || p.Ellipsis.IsValid() {
			return false, false
		}
		if tv, ok := info.Types[unparen(p.Fun)]; ok && tv.IsType() {
			return true, isIface(tv.Type)
		}
		if b := builtinOf(info, unparen(p.Fun)); b != nil {
			return true, b.Name() == "append"
		}
		for i := n - 2; i >= 0; i-- {
			switch s := stack[i].(type) {
			case *ast.ForStmt, *ast.FuncLit:
				return false, false
			case *ast.RangeStmt:
				if e, ok := s.Value.(*ast.Ident); ok && info.Defs[e] == v {
					return false, true
				}
				return false, false
			}
		}
	}
	return false, false
}
