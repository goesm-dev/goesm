package lower

import (
	"go/ast"
	"go/token"
	"go/types"
)

// Appending to a slice in place.
//
// A slice value is a Slice object, its header, which the lowering never
// changes: append returns a new header, and assigning a slice copies the
// reference. A loop of x = append(x, v) therefore allocated a header for
// each element, which JavaScriptCore does several times slower than V8.
//
// A local variable that no function literal refers to and whose address is
// not taken can own its header: no other Go variable holds the header
// object it holds. x = append(x, v) then stores v and increases the
// header's length in place when the capacity allows, as Go does to the
// array anyway, and x = x[i:j], the pop of a stack or a queue, changes the
// header's offset and length; nothing can observe the old header. The
// variable owns its header once one of these made it, and stops owning it
// whenever its value may be copied somewhere else: at any use of the
// variable but len, cap, indexing, slicing, string conversion, copy, a
// spread argument of append and comparison with nil, and at an assignment
// of another value. Ownership is a boolean local next to the variable, set
// by the appends and cleared by those uses and assignments, so that a
// variable can be passed to a function, returned or stored and keep being
// appended to: the next append after such a use makes a new header again.
//
// An append that exceeds the capacity of the slice copies its elements to a
// new array, since other slices of the old one keep it, unless the variable
// also owns the array: it does once an append of its own made it, until a use
// of the variable copies its header, slices it (y := x[i:j]) or takes the
// address of an element or of a part of one (&x[i], a pointer method called
// on x[i]). The array then grows in place, as a JS array that is pushed to
// does. The flag of a variable is a number: 1 if it owns its header, 3 if it
// owns the array too. A []byte, whose array is a Uint8Array of a fixed length,
// only owns its header, and its flag is a boolean.

// ownedSlices are the local slice variables of a function declaration and
// its function literals that can own their headers.
type ownedSlices struct {
	// vars are the variables, by the function body that declares them,
	// and flags the names of their flags.
	vars  map[*ast.BlockStmt][]*types.Var
	flags map[*types.Var]string
	// appends are the statements x = append(x, ...) and x = x[i:j] of
	// those variables; escapes are the uses after which a variable no longer owns its
	// header, and resets the statements assigning it another value.
	appends map[*ast.AssignStmt]*types.Var
	escapes map[*ast.Ident]*types.Var
	resets  map[ast.Stmt][]*types.Var
	// shares are the uses after which another variable may hold an element
	// of a variable that still owns its header.
	shares map[*ast.Ident]*types.Var
}

// findOwnedSlices finds the slice variables of fd that can own their
// headers.
func (pe *pkgEmitter) findOwnedSlices(fd *ast.FuncDecl) *ownedSlices {
	o := &ownedSlices{
		vars:    map[*ast.BlockStmt][]*types.Var{},
		flags:   map[*types.Var]string{},
		appends: map[*ast.AssignStmt]*types.Var{},
		escapes: map[*ast.Ident]*types.Var{},
		resets:  map[ast.Stmt][]*types.Var{},
		shares:  map[*ast.Ident]*types.Var{},
	}
	pe.ownedIn(o, fd.Recv, fd.Type, fd.Body)
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		if lit, ok := n.(*ast.FuncLit); ok {
			pe.ownedIn(o, nil, lit.Type, lit.Body)
		}
		return true
	})
	if len(o.appends) == 0 {
		return nil
	}
	return o
}

// ownedCandidate reports whether v is a slice variable that may own its
// header.
func (pe *pkgEmitter) ownedCandidate(v *types.Var) bool {
	if v == nil || v.Name() == "_" || pe.prog.boxed[v] || pe.byteBools[v] || isTypeParam(v.Type()) {
		return false
	}
	_, ok := under(v.Type()).(*types.Slice)
	return ok
}

// ownedIn analyzes one function body, without its function literals.
func (pe *pkgEmitter) ownedIn(o *ownedSlices, recv *ast.FieldList, ft *ast.FuncType, body *ast.BlockStmt) {
	info := pe.info
	cands := map[*types.Var]bool{}
	bad := map[*types.Var]bool{}
	var order []*types.Var
	add := func(id *ast.Ident) {
		if v, ok := info.Defs[id].(*types.Var); ok && pe.ownedCandidate(v) && !cands[v] {
			cands[v] = true
			order = append(order, v)
		}
	}
	for _, fl := range []*ast.FieldList{recv, ft.Params, ft.Results} {
		if fl == nil {
			continue
		}
		for _, f := range fl.List {
			for _, id := range f.Names {
				add(id)
			}
		}
	}
	inspectBody := func(f func(ast.Node) bool) {
		ast.Inspect(body, func(n ast.Node) bool {
			if _, ok := n.(*ast.FuncLit); ok {
				return false
			}
			return f(n)
		})
	}
	inspectBody(func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			if n.Tok == token.DEFINE {
				for _, l := range n.Lhs {
					if id, ok := l.(*ast.Ident); ok {
						add(id)
					}
				}
			}
		case *ast.ValueSpec:
			for _, id := range n.Names {
				add(id)
			}
		}
		return true
	})
	if len(cands) == 0 {
		return
	}
	varOf := func(e ast.Expr) *types.Var {
		if e == nil {
			return nil
		}
		id, ok := ast.Unparen(e).(*ast.Ident)
		if !ok {
			return nil
		}
		v, _ := info.Uses[id].(*types.Var)
		if v == nil {
			v, _ = info.Defs[id].(*types.Var)
		}
		if !cands[v] {
			return nil
		}
		return v
	}
	// A function literal referring to a variable shares it.
	ast.Inspect(body, func(n ast.Node) bool {
		lit, ok := n.(*ast.FuncLit)
		if !ok {
			return true
		}
		ast.Inspect(lit.Body, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				if v, ok := info.Uses[id].(*types.Var); ok && cands[v] {
					bad[v] = true
				}
			}
			return true
		})
		return false
	})
	// A statement declaring a variable outside loops, in a body without
	// goto, runs before any append to it, once: the flag is still false.
	once, inLoop := map[ast.Stmt]bool{}, map[ast.Stmt]bool{}
	gotos := false
	depth := 0
	var stack []ast.Node
	inspectBody(func(n ast.Node) bool {
		if n == nil {
			switch stack[len(stack)-1].(type) {
			case *ast.ForStmt, *ast.RangeStmt:
				depth--
			}
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		switch n := n.(type) {
		case *ast.ForStmt, *ast.RangeStmt:
			depth++
		case *ast.BranchStmt:
			gotos = gotos || n.Tok == token.GOTO
		case *ast.AssignStmt:
			once[n] = depth == 0 && n.Tok == token.DEFINE
			inLoop[n] = depth > 0
		case *ast.DeclStmt:
			once[n] = depth == 0
		}
		return true
	})
	declares := func(s ast.Stmt) bool { return once[s] && !gotos }
	appends := map[*ast.AssignStmt]*types.Var{}
	// used are the variables worth a flag: those appended to, or resliced in
	// a loop.
	used := map[*types.Var]bool{}
	escapes := map[*ast.Ident]*types.Var{}
	resets := map[ast.Stmt][]*types.Var{}
	allowed := map[*ast.Ident]bool{} // the uses that keep a header owned
	shares := map[*ast.Ident]*types.Var{}
	resliced := map[ast.Expr]bool{} // the right sides of x = x[i:j]
	share := func(e ast.Expr) {
		if v := varOf(e); v != nil {
			shares[ast.Unparen(e).(*ast.Ident)] = v
		}
	}
	allow := func(e ast.Expr) {
		if varOf(e) != nil {
			allowed[ast.Unparen(e).(*ast.Ident)] = true
		}
	}
	// Assignments the lowering does not make as statements of their own
	// (per-iteration variables of a for statement, the receives of select
	// cases, range clauses) leave a variable out.
	leaveOut := func(s ast.Stmt) {
		if as, ok := s.(*ast.AssignStmt); ok {
			for _, l := range as.Lhs {
				if v := varOf(l); v != nil {
					bad[v] = true
				}
			}
		}
	}
	inspectBody(func(n ast.Node) bool {
		share(elementRef(info, n))
		switch n := n.(type) {
		case *ast.ForStmt:
			if n.Init != nil {
				leaveOut(n.Init)
			}
		case *ast.CommClause:
			if n.Comm != nil {
				leaveOut(n.Comm)
			}
		case *ast.RangeStmt:
			for _, e := range []ast.Expr{n.Key, n.Value} {
				if v := varOf(e); v != nil {
					bad[v] = true
				}
			}
		case *ast.AssignStmt:
			if n.Tok != token.ASSIGN && n.Tok != token.DEFINE {
				return true
			}
			if len(n.Lhs) != len(n.Rhs) {
				for _, l := range n.Lhs {
					if v := varOf(l); v != nil {
						bad[v] = true
					}
				}
				return true
			}
			for i, l := range n.Lhs {
				v := varOf(l)
				if v == nil {
					continue
				}
				allow(l)
				if len(n.Lhs) == 1 && n.Tok == token.ASSIGN {
					if x := selfAppendOrSlice(info, n.Rhs[i]); x != nil && varOf(x) == v {
						appends[n] = v
						allow(x)
						resliced[ast.Unparen(n.Rhs[i])] = true
						if inLoop[n] || !isSliceExpr(n.Rhs[i]) {
							used[v] = true
						}
						continue
					}
				}
				if !declares(n) || info.Defs[l.(*ast.Ident)] == nil {
					resets[n] = append(resets[n], v)
				}
			}
		case *ast.DeclStmt:
			gd, ok := n.Decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.VAR {
				return true
			}
			for _, spec := range gd.Specs {
				vs := spec.(*ast.ValueSpec)
				for _, id := range vs.Names {
					if v := varOf(id); v != nil {
						allow(id)
						if len(vs.Values) != 0 && len(vs.Values) != len(vs.Names) {
							bad[v] = true
						}
						if !declares(n) {
							resets[n] = append(resets[n], v)
						}
					}
				}
			}
		case *ast.CallExpr:
			if tv, ok := info.Types[ast.Unparen(n.Fun)]; ok && tv.IsType() {
				if b, ok := under(tv.Type).(*types.Basic); ok && b.Info()&types.IsString != 0 && len(n.Args) == 1 {
					allow(n.Args[0]) // string(x) copies the elements
				}
				return true
			}
			if b := builtinOf(info, ast.Unparen(n.Fun)); b != nil {
				switch b.Name() {
				case "len", "cap", "copy":
					for _, a := range n.Args {
						allow(a)
					}
				case "append":
					if n.Ellipsis.IsValid() && len(n.Args) == 2 {
						allow(n.Args[1]) // its elements are copied
					}
				}
			}
		case *ast.ReturnStmt:
			// The function ends: no append follows, and no function
			// literal refers to the variable.
			for _, r := range n.Results {
				allow(r)
			}
		case *ast.IndexExpr:
			allow(n.X)
		case *ast.SliceExpr:
			allow(n.X) // a new header
			if !resliced[n] {
				share(n.X)
			}
		case *ast.BinaryExpr:
			if (n.Op == token.EQL || n.Op == token.NEQ) && (isNilIdent(info, n.X) || isNilIdent(info, n.Y)) {
				allow(n.X)
				allow(n.Y)
			}
		case *ast.Ident:
			if v := varOf(n); v != nil && info.Uses[n] != nil {
				escapes[n] = v
			}
		}
		return true
	})
	for v := range bad {
		delete(used, v)
	}
	if len(used) == 0 {
		return
	}
	for _, v := range order {
		if used[v] {
			o.vars[body] = append(o.vars[body], v)
		}
	}
	for s, v := range appends {
		if used[v] {
			o.appends[s] = v
		}
	}
	for id, v := range escapes {
		if used[v] && !allowed[id] {
			o.escapes[id] = v
		}
	}
	for id, v := range shares {
		if used[v] && pe.ownsArray(v.Type()) {
			o.shares[id] = v
		}
	}
	for s, vs := range resets {
		for _, v := range vs {
			if used[v] {
				o.resets[s] = append(o.resets[s], v)
			}
		}
	}
}

// ownsArray reports whether a variable of slice type t can own the array of
// the slice: any but a []byte.
func (pe *pkgEmitter) ownsArray(t types.Type) bool {
	e := under(t).(*types.Slice).Elem()
	b, ok := e.Underlying().(*types.Basic)
	return isTypeParam(e) || !ok || b.Kind() != types.Uint8
}

// elementRef returns the slice x if node n makes a reference to an element
// of x or to a part of one: &x[i], &x[i].f, x[i].arr[:] or a pointer method
// of x[i].
func elementRef(info *types.Info, n ast.Node) ast.Expr {
	var e ast.Expr
	switch n := n.(type) {
	case *ast.UnaryExpr:
		if n.Op == token.AND {
			e = n.X
		}
	case *ast.SliceExpr:
		if _, ok := under(info.TypeOf(n.X)).(*types.Array); ok {
			e = n.X
		}
	case *ast.SelectorExpr:
		if sel, ok := info.Selections[n]; ok && sel.Kind() == types.MethodVal && isPtrRecv(sel.Obj().(*types.Func)) {
			e = n.X
		}
	}
	for e != nil {
		switch x := ast.Unparen(e).(type) {
		case *ast.SelectorExpr:
			e = x.X
		case *ast.IndexExpr:
			if _, ok := under(info.TypeOf(x.X)).(*types.Slice); ok {
				return x.X
			}
			e = x.X
		default:
			return nil
		}
	}
	return nil
}

// selfAppendOrSlice returns the slice x of append(x, ...) and of x[i:j], or
// nil if e is neither.
func selfAppendOrSlice(info *types.Info, e ast.Expr) ast.Expr {
	switch e := ast.Unparen(e).(type) {
	case *ast.CallExpr:
		if b := builtinOf(info, ast.Unparen(e.Fun)); b != nil && b.Name() == "append" && len(e.Args) > 1 {
			return e.Args[0]
		}
	case *ast.SliceExpr:
		if e.Max == nil {
			return e.X
		}
	}
	return nil
}

func isSliceExpr(e ast.Expr) bool {
	_, ok := ast.Unparen(e).(*ast.SliceExpr)
	return ok
}

// declareOwned declares the flags of the variables of body that can own
// their headers. The names are those of the whole function declaration, so
// function literals in it do not shadow them.
func (fe *funcEmitter) declareOwned(body *ast.BlockStmt) {
	o := fe.pe.owned
	if o == nil {
		return
	}
	for _, v := range o.vars[body] {
		n := fe.declareName(jsName(v.Name()) + "$own")
		o.flags[v] = n
		fe.w.ln("let %s = %s;", n, fe.pe.notOwned(v.Type()))
	}
}

// ownedEscape returns the read of variable v at id, clearing its flag if
// the use may copy its header.
func (fe *funcEmitter) ownedEscape(id *ast.Ident, v *types.Var, ref string) string {
	o := fe.pe.owned
	if o == nil || o.flags[v] == "" {
		return ref
	}
	switch v {
	case o.escapes[id]:
		return "(" + o.flags[v] + " = " + fe.pe.notOwned(v.Type()) + ", " + ref + ")"
	case o.shares[id]:
		return "(" + o.flags[v] + " &= 1, " + ref + ")"
	}
	return ref
}

// notOwned is the flag of a slice of type t that owns nothing.
func (pe *pkgEmitter) notOwned(t types.Type) string {
	if pe.ownsArray(t) {
		return "0"
	}
	return "false"
}

// inPlaceStmt writes x = e for a slice x of type t with the flag flag, e
// being append(x, ...) or x[i:j]. The runtime returns the header it was given
// if the flag stays as it is, and its new value in a register if not.
func (fe *funcEmitter) inPlaceStmt(m, x, flag string, e ast.Expr, t types.Type) {
	set := x + " = " + fe.mark(ast.Unparen(e)) + fe.inPlace(e, t, x, flag)
	switch {
	case !fe.pe.ownsArray(t):
		fe.w.ln("%s%s;", m, set)
		fe.w.ln("%s = true;", flag)
	case isSliceExpr(e):
		fe.w.ln("%s%s;", m, set)
		fe.w.ln("%s ||= 1;", flag)
	default:
		fe.w.ln("%sif (%s !== (%s)) %s = $rt.$R.r1;", m, x, set, flag)
	}
}

// ownedAppend lowers s, x = append(x, ...) or x = x[i:j], of a variable that
// can own its header, reporting whether it did. The flag is the last
// argument, as an element or an index may be computed from a use of x that
// copies its header.
func (fe *funcEmitter) ownedAppend(s *ast.AssignStmt, m string) bool {
	o := fe.pe.owned
	if o == nil {
		return false
	}
	v, ok := o.appends[s]
	if !ok || o.flags[v] == "" {
		return false
	}
	flag, x := o.flags[v], fe.varRef(v)
	fe.inPlaceStmt(m, x, flag, s.Rhs[0], v.Type())
	return true
}

// inPlace returns the call of the runtime that computes e, append(x, ...) or
// x[i:j] of the slice x of type t, in place if flag is set.
func (fe *funcEmitter) inPlace(e ast.Expr, t types.Type, x, flag string) string {
	if se, ok := ast.Unparen(e).(*ast.SliceExpr); ok {
		bound := func(e ast.Expr) string {
			if e == nil {
				return "undefined"
			}
			return fe.intNumber(e)
		}
		return "$rt.sliceIn(" + x + ", " + bound(se.Low) + ", " + bound(se.High) + ", " + flag + ")"
	}
	call := ast.Unparen(e).(*ast.CallExpr)
	elem := under(t).(*types.Slice).Elem()
	zero, ts, et := fe.zeroFn(elem), fe.ts(elem), fe.elemTypeArg(elem)
	if call.Ellipsis.IsValid() {
		src := fe.expr(call.Args[1])
		st := fe.info.TypeOf(call.Args[1])
		if b, ok := under(st).(*types.Basic); ok && b.Info()&types.IsString != 0 {
			return "$rt.appendStringIn(" + x + ", " + src + ", " + flag + ")"
		}
		if et == "" && !isTypeParam(st) {
			return "$rt.appendSliceIn<" + ts + ">(" + x + ", " + src + ", " + zero + ", " + flag + ")"
		}
		if isTypeParam(st) {
			src += " as any" // ~string | ~[]byte: toArray handles both
		}
		if et == "" {
			return "$rt.appendIn<" + ts + ">(" + x + ", $rt.toArray(" + src + "), " + zero + ", " + flag + ")"
		}
		return "$rt.appendIn<" + ts + ">(" + x + ", $rt.copies(" + src + et + "), " + zero + ", " + flag + et + ")"
	}
	if len(call.Args) == 2 {
		v := fe.valueOf(call.Args[1], elem)
		if et != "" { // valueOf made the value for the call alone
			return "$rt.appendNewIn1<" + ts + ">(" + x + ", " + v + ", " + zero + ", " + flag + et + ")"
		}
		if !fe.pe.ownsArray(t) {
			return "$rt.appendByteIn(" + x + ", " + v + ", " + flag + ")"
		}
		return "$rt.appendIn1<" + ts + ">(" + x + ", " + v + ", " + zero + ", " + flag + ")"
	}
	vals := ""
	for i, a := range call.Args[1:] {
		if i > 0 {
			vals += ", "
		}
		vals += fe.valueOf(a, elem)
	}
	return "$rt.appendIn<" + ts + ">(" + x + ", [" + vals + "], " + zero + ", " + flag + et + ")"
}

// ownedResets clears the flags of the variables and fields s assigns
// another value.
func (fe *funcEmitter) ownedResets(s ast.Stmt) {
	if o := fe.pe.owned; o != nil {
		for _, v := range o.resets[s] {
			if n := o.flags[v]; n != "" {
				fe.w.ln("%s = %s;", n, fe.pe.notOwned(v.Type()))
			}
		}
	}
	for _, sel := range fe.pe.fieldOwnership().resets[s] {
		obj, prop := fe.fieldBase(sel)
		fe.w.ln("%s.%s$own = %s;", obj, prop, fe.pe.notOwned(fe.info.TypeOf(sel)))
	}
}

// Fields that own their headers.
//
// An unexported slice field of a struct type of the package can own its
// header too: x.f = append(x.f, ...) then appends in place while a flag
// property next to the field, f$own, is set. Only the package refers to
// the field, so its uses are known: the same uses as a local's keep the
// header owned, and the others clear the flag of the struct they read it
// from. A copy of the struct value ($clone, $set) gets a header of its own,
// so the original keeps owning its header. The field qualifies when every
// use selects it directly (not promoted) from a local variable or
// parameter of pointer type that no function literal refers to and whose
// address is not taken, so that evaluating the variable again gives the
// same struct, and when the values a self-append appends are computed
// without calls, which could append to the field of the same struct
// through another pointer between the read of the field and the append.

// ownedFields are the fields of a package that can own their headers.
type ownedFields struct {
	fields  map[*types.Var]bool
	appends map[*ast.AssignStmt]*ast.SelectorExpr
	escapes map[*ast.SelectorExpr]bool
	resets  map[ast.Stmt][]*ast.SelectorExpr
	shares  map[*ast.SelectorExpr]bool
}

// fieldOwnership finds the fields of the package that can own their
// headers, once.
func (pe *pkgEmitter) fieldOwnership() *ownedFields {
	if pe.ownFields != nil {
		return pe.ownFields
	}
	o := &ownedFields{
		fields:  map[*types.Var]bool{},
		appends: map[*ast.AssignStmt]*ast.SelectorExpr{},
		escapes: map[*ast.SelectorExpr]bool{},
		resets:  map[ast.Stmt][]*ast.SelectorExpr{},
		shares:  map[*ast.SelectorExpr]bool{},
	}
	pe.ownFields = o
	info := pe.info
	cands := map[*types.Var]bool{}
	scope := pe.pkg.Types.Scope()
	for _, name := range scope.Names() {
		tn, ok := scope.Lookup(name).(*types.TypeName)
		if !ok || tn.IsAlias() {
			continue
		}
		named, ok := tn.Type().(*types.Named)
		if !ok || named.TypeParams().Len() > 0 {
			continue
		}
		st, ok := named.Underlying().(*types.Struct)
		if !ok {
			continue
		}
		for i := 0; i < st.NumFields(); i++ {
			f := st.Field(i)
			if f.Exported() || f.Embedded() || f.Name() == "_" {
				continue
			}
			if _, ok := f.Type().Underlying().(*types.Slice); ok {
				cands[f] = true
			}
		}
	}
	if len(cands) == 0 {
		return o
	}
	// The variables function literals refer to, of the functions around
	// them.
	captured := map[*types.Var]bool{}
	for _, f := range pe.pkg.Syntax {
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.FuncLit)
			if !ok {
				return true
			}
			ast.Inspect(lit.Body, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok {
					if v, ok := info.Uses[id].(*types.Var); ok && (v.Pos() < lit.Pos() || v.Pos() >= lit.End()) {
						captured[v] = true
					}
				}
				return true
			})
			return true
		})
	}
	bad := map[*types.Var]bool{}
	// fieldOf returns the candidate field e selects, marking it bad if the
	// selection does not qualify.
	fieldOf := func(e ast.Expr) (*types.Var, *ast.SelectorExpr) {
		s, ok := ast.Unparen(e).(*ast.SelectorExpr)
		if !ok {
			return nil, nil
		}
		sel, ok := info.Selections[s]
		if !ok || sel.Kind() != types.FieldVal {
			return nil, nil
		}
		f, _ := sel.Obj().(*types.Var)
		if !cands[f] {
			return nil, nil
		}
		if len(sel.Index()) != 1 || pe.selBase(s) == nil {
			bad[f] = true
		} else if v := pe.selBase(s); captured[v] || pe.prog.boxed[v] {
			bad[f] = true
		}
		return f, s
	}
	appends := map[*ast.AssignStmt]*ast.SelectorExpr{}
	resets := map[ast.Stmt][]*ast.SelectorExpr{}
	allowed := map[*ast.SelectorExpr]bool{}
	var uses, shares []*ast.SelectorExpr
	resliced := map[ast.Expr]bool{}
	share := func(e ast.Expr) {
		if e != nil {
			if f, s := fieldOf(e); f != nil {
				shares = append(shares, s)
			}
		}
	}
	allow := func(e ast.Expr) {
		if f, s := fieldOf(e); f != nil {
			allowed[s] = true
		}
	}
	leaveOut := func(s ast.Stmt) {
		if as, ok := s.(*ast.AssignStmt); ok {
			for _, l := range as.Lhs {
				if f, _ := fieldOf(l); f != nil {
					bad[f] = true
				}
			}
		}
	}
	for _, file := range pe.pkg.Syntax {
		ast.Inspect(file, func(n ast.Node) bool {
			share(elementRef(info, n))
			switch n := n.(type) {
			case *ast.ForStmt:
				if n.Init != nil {
					leaveOut(n.Init)
				}
			case *ast.CommClause:
				if n.Comm != nil {
					leaveOut(n.Comm)
				}
			case *ast.RangeStmt:
				for _, e := range []ast.Expr{n.Key, n.Value} {
					if f, _ := fieldOf(e); f != nil {
						bad[f] = true
					}
				}
			case *ast.UnaryExpr:
				if n.Op == token.AND {
					if f, _ := fieldOf(n.X); f != nil {
						bad[f] = true
					}
				}
			case *ast.AssignStmt:
				for i, l := range n.Lhs {
					f, s := fieldOf(l)
					if f == nil {
						continue
					}
					if len(n.Lhs) != 1 || len(n.Rhs) != 1 || n.Tok != token.ASSIGN {
						bad[f] = true
						continue
					}
					allowed[s] = true
					if x := selfAppendOrSlice(info, n.Rhs[i]); x != nil {
						if f2, s2 := fieldOf(x); f2 == f && pe.selBase(s2) == pe.selBase(s) && callFree(info, operands(n.Rhs[i])) {
							appends[n] = s
							allowed[s2] = true
							resliced[ast.Unparen(n.Rhs[i])] = true
							continue
						}
					}
					resets[n] = append(resets[n], s)
				}
			case *ast.CallExpr:
				if tv, ok := info.Types[ast.Unparen(n.Fun)]; ok && tv.IsType() {
					if b, ok := under(tv.Type).(*types.Basic); ok && b.Info()&types.IsString != 0 && len(n.Args) == 1 {
						allow(n.Args[0])
					}
					return true
				}
				if b := builtinOf(info, ast.Unparen(n.Fun)); b != nil {
					switch b.Name() {
					case "len", "cap", "copy":
						for _, a := range n.Args {
							allow(a)
						}
					case "append":
						if n.Ellipsis.IsValid() && len(n.Args) == 2 {
							allow(n.Args[1])
						}
					}
				}
			case *ast.IndexExpr:
				allow(n.X)
			case *ast.SliceExpr:
				allow(n.X)
				if !resliced[n] {
					share(n.X)
				}
			case *ast.BinaryExpr:
				if n.Op == token.EQL || n.Op == token.NEQ {
					if isNilIdent(info, n.X) || isNilIdent(info, n.Y) {
						allow(n.X)
						allow(n.Y)
					}
				}
			case *ast.SelectorExpr:
				if f, s := fieldOf(n); f != nil {
					uses = append(uses, s)
				}
			}
			return true
		})
	}
	fieldOfSel := func(s *ast.SelectorExpr) *types.Var {
		return info.Selections[s].Obj().(*types.Var)
	}
	used := map[*types.Var]bool{}
	for _, s := range appends {
		if f := fieldOfSel(s); !bad[f] {
			used[f] = true
		}
	}
	for f := range used {
		o.fields[f] = true
	}
	for st, s := range appends {
		if used[fieldOfSel(s)] {
			o.appends[st] = s
		}
	}
	for _, s := range uses {
		if used[fieldOfSel(s)] && !allowed[s] {
			o.escapes[s] = true
		}
	}
	for _, s := range shares {
		if used[fieldOfSel(s)] && pe.ownsArray(info.TypeOf(s)) {
			o.shares[s] = true
		}
	}
	for st, ss := range resets {
		for _, s := range ss {
			if used[fieldOfSel(s)] {
				o.resets[st] = append(o.resets[st], s)
			}
		}
	}
	return o
}

// selBase returns the local variable or parameter of pointer type that s
// selects a field from, or nil.
func (pe *pkgEmitter) selBase(s *ast.SelectorExpr) *types.Var {
	id, ok := ast.Unparen(s.X).(*ast.Ident)
	if !ok {
		return nil
	}
	v, ok := pe.info.Uses[id].(*types.Var)
	if !ok || v.Parent() == pe.pkg.Types.Scope() || v.IsField() {
		return nil
	}
	if _, ok := v.Type().Underlying().(*types.Pointer); !ok {
		return nil
	}
	return v
}

// callFree reports whether computing es calls no function: only
// conversions and the builtins len and cap.
func callFree(info *types.Info, es []ast.Expr) bool {
	free := true
	for _, e := range es {
		ast.Inspect(e, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				if tv, ok := info.Types[ast.Unparen(n.Fun)]; ok && tv.IsType() {
					return true
				}
				if b := builtinOf(info, ast.Unparen(n.Fun)); b != nil && (b.Name() == "len" || b.Name() == "cap") {
					return true
				}
				free = false
			case *ast.FuncLit:
				free = false
			case *ast.UnaryExpr:
				free = free && n.Op != token.ARROW
			}
			return free
		})
	}
	return free
}

// operands returns the operands of e, append(x, ...) or x[i:j], but x.
func operands(e ast.Expr) []ast.Expr {
	switch e := ast.Unparen(e).(type) {
	case *ast.CallExpr:
		return e.Args[1:]
	case *ast.SliceExpr:
		var es []ast.Expr
		for _, b := range []ast.Expr{e.Low, e.High} {
			if b != nil {
				es = append(es, b)
			}
		}
		return es
	}
	return nil
}

// isNilIdent reports whether e is the predeclared nil.
func isNilIdent(info *types.Info, e ast.Expr) bool {
	id, ok := ast.Unparen(e).(*ast.Ident)
	if !ok {
		return false
	}
	_, ok = info.Uses[id].(*types.Nil)
	return ok
}

// ownedField reports whether field i of struct s owns its header.
func (pe *pkgEmitter) ownedField(s *types.Struct, i int) bool {
	return pe.fieldOwnership().fields[s.Field(i)]
}

// fieldEscape returns the read prop of obj at s, clearing the field's flag
// if the use may copy its header.
func (fe *funcEmitter) fieldEscape(s *ast.SelectorExpr, obj, prop string) string {
	o, f := fe.pe.fieldOwnership(), obj+"."+prop
	switch {
	case o.escapes[s]:
		return "(" + f + "$own = " + fe.pe.notOwned(fe.info.TypeOf(s)) + ", " + f + ")"
	case o.shares[s]:
		return "(" + f + "$own &= 1, " + f + ")"
	}
	return f
}

// ownedFieldAppend is ownedAppend for x.f = append(x.f, ...) and
// x.f = x.f[i:j].
func (fe *funcEmitter) ownedFieldAppend(s *ast.AssignStmt, m string) bool {
	sel, ok := fe.pe.fieldOwnership().appends[s]
	if !ok {
		return false
	}
	obj, prop := fe.fieldBase(sel)
	x, flag := obj+"."+prop, obj+"."+prop+"$own"
	fe.inPlaceStmt(m, x, flag, s.Rhs[0], fe.info.TypeOf(sel))
	return true
}
