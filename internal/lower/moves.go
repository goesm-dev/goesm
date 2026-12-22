package lower

import (
	"go/ast"
	"go/token"
	"go/types"
)

// Struct and array variables used for the last time.
//
// A struct or array variable is a JS object of its own, so a use of its
// value copies it ($clone, $rt.copy): append(s, v), m[k] = v, T{f: v}. The
// copy cannot be told apart from the object itself when nothing reads or
// writes the variable afterwards, as at the end of a loop that fills a
// struct and appends it. Such a use takes the object, as the return of a
// local variable does (Program.ReturnsLocal).

// movedVars returns the identifiers in fd that are the last use of a struct
// or array variable declared in fd's body or in a function literal there: no
// pointer or function literal reaches the variable (Program.PrivateVar), no
// other use follows in the source, and no loop or function literal is around
// the use but not around the declaration, so that each execution of the use
// follows one of the declaration, which makes a new object. Parameters may
// be the caller's object (Program.ShareArgs) and do not qualify, and neither
// do functions with a goto.
func (pe *pkgEmitter) movedVars(fd *ast.FuncDecl) map[*ast.Ident]bool {
	info := pe.info
	decls := map[*types.Var]ast.Node{} // the loop body or function literal around the declaration
	type use struct {
		id    *ast.Ident
		in    ast.Node
		wrote bool // the statement may write the variable after reading it
	}
	last := map[*types.Var]use{}
	jumps := false
	var stack []ast.Node
	// around is the innermost loop body or function literal around the node
	// at the top of the stack. The condition and the post statement of a for
	// statement are loop bodies too.
	around := func() ast.Node {
		for i := len(stack) - 2; i >= 0; i-- {
			switch n := stack[i].(type) {
			case *ast.FuncLit:
				return n
			case *ast.ForStmt:
				if stack[i+1] != n.Init {
					return stack[i+1]
				}
			case *ast.RangeStmt:
				if stack[i+1] == n.Body {
					return n.Body
				}
			}
		}
		return nil
	}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		switch n := n.(type) {
		case *ast.BranchStmt:
			jumps = jumps || n.Tok == token.GOTO
		case *ast.Ident:
			if v, ok := info.Defs[n].(*types.Var); ok && isAggregate(v.Type()) {
				decls[v] = around()
				if r, ok := stack[len(stack)-2].(*ast.RangeStmt); ok {
					decls[v] = r.Body // declared by each iteration
				}
			} else if v, ok := info.Uses[n].(*types.Var); ok && isAggregate(v.Type()) {
				if u, ok := last[v]; !ok || u.id.Pos() < n.Pos() {
					last[v] = use{n, around(), assignedAround(info, stack, v)}
				}
			}
		}
		return true
	})
	if jumps {
		return nil
	}
	moved := map[*ast.Ident]bool{}
	for v, u := range last {
		if in, ok := decls[v]; ok && in == u.in && !u.wrote && v.Kind() == types.LocalVar && pe.prog.PrivateVar(info, v) {
			moved[u.id] = true
		}
	}
	return moved
}

// assignedAround reports whether a statement in stack, the nodes around a
// use of v, has v on its left side: v.n, s = 1, append(s, v).
func assignedAround(info *types.Info, stack []ast.Node, v *types.Var) bool {
	found := false
	has := func(e ast.Expr) {
		if e == nil {
			return
		}
		ast.Inspect(e, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			found = found || ok && info.Uses[id] == v
			return !found
		})
	}
	for _, n := range stack {
		switch n := n.(type) {
		case *ast.FuncLit:
			found = false
		case *ast.AssignStmt:
			for _, l := range n.Lhs {
				has(l)
			}
		case *ast.RangeStmt:
			if n.Tok == token.ASSIGN {
				has(n.Key)
				has(n.Value)
			}
		}
	}
	return found
}
