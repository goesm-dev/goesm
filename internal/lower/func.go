package lower

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"go/version"
	"regexp"
	"strings"
)

// funcEmitter lowers one function body. Nested function literals get a child
// emitter that shares the naming state of the enclosing declaration, so every
// Go object in a declaration has one unique JS name (Go's shadowing never
// has to be reproduced with JS scoping rules).
type funcEmitter struct {
	pe   *pkgEmitter
	info *types.Info
	w    *writer
	file *ast.File

	// own says how the function takes and returns halves, nil if it does
	// not (pairsig.go).
	own *pairSig

	names    map[types.Object]string
	used     map[string]bool
	override map[ast.Expr]string
	tmpN     *int
	// inBody: emitting a function body, which declares ir, the receiver
	// of interface calls (icall), and temps (see indexTemp), if any, with
	// var at its end.
	inBody bool
	// once: emitting the package's variable initialisers, which run once
	// (not the function literals in them).
	once  bool
	ir    string
	temps []string

	tp       tpScope
	sig      *types.Signature
	async    bool
	syncOnly bool // channel operations must complete at once (natives.Sync)
	// assume is set to the function whose synchronous clone is being
	// lowered (paramsync.go); not in its function literals.
	assume   *types.Func
	hasDefer bool
	// deferVar is set when the function's defer statement stores its
	// deferred call in $df (simpleDefer) instead of in a Defers.
	deferVar bool
	results  []string // JS references to the result variables, when materialised
	resultTs []types.Type
	named    bool                     // results are named Go variables (their address may escape)
	gotos    map[*ast.BranchStmt]bool // forward gotos, lowered to labelled breaks
	// Goto state machines (see gotoMachine): the targets of their labels,
	// the variables declared before them, and the enclosing breakable
	// statements, whose unlabelled break and continue a machine would capture.
	gotoTargets map[types.Object]gotoTarget
	hoisted     map[*types.Var]bool
	// sliceHdrs holds the headers of the slices loaded before the loop
	// being lowered (see hoistSliceHeaders).
	sliceHdrs map[*types.Var]sliceHeader
	// sharedRangeVars are the variables of range clauses in files before Go
	// 1.22, declared once around their loop.
	sharedRangeVars map[*types.Var]bool
	// fieldLocals maps the range variables whose fields are loaded into
	// locals to the locals, by field index (see scalarRangeVars).
	fieldLocals map[*types.Var]map[int]string
	// promoted maps the fields held in locals during a run of assignments
	// to the locals (see fieldRun).
	promoted map[promoKey]string
	// genYield is the yield parameter of the sequence lowered as a
	// generator, whose state is genState (see seqGenerator).
	genYield   *types.Var
	genState   string
	breakables []breakable
	rangeFn    *rangeFuncCtx // the range-over-func body being lowered
	// recoverTok identifies the function being lowered to recover(), which
	// only recovers when called by the deferred function itself.
	recoverTok string
	// rawCall is the call whose several results a return statement
	// passes on as they are (see passThrough).
	rawCall *ast.CallExpr
}

func (pe *pkgEmitter) newFuncEmitter(w *writer, sig *types.Signature) *funcEmitter {
	n := 0
	return &funcEmitter{
		pe:       pe,
		info:     pe.info,
		w:        w,
		names:    map[types.Object]string{},
		used:     map[string]bool{},
		override: map[ast.Expr]string{},
		tmpN:     &n,
		sig:      sig,

		fieldLocals: map[*types.Var]map[int]string{},
	}
}

func (fe *funcEmitter) child(w *writer, sig *types.Signature) *funcEmitter {
	return &funcEmitter{
		pe: fe.pe, info: fe.info, w: w, file: fe.file,
		names: fe.names, used: fe.used, override: fe.override, tmpN: fe.tmpN,
		tp: fe.tp, sig: sig, fieldLocals: fe.fieldLocals,
	}
}

// callBlocks reports whether call may block, in the clone being lowered
// if any.
func (fe *funcEmitter) callBlocks(call *ast.CallExpr) bool {
	return fe.pe.prog.CallBlocksIn(fe.info, call, fe.assume)
}

func (fe *funcEmitter) errorf(pos token.Pos, format string, args ...any) {
	fe.pe.errorf(pos, format, args...)
}

func (fe *funcEmitter) mark(n ast.Node) string {
	if n.Pos().IsValid() {
		fe.pe.lastPos = n.Pos()
	}
	return fe.pe.tab.mark(n.Pos())
}

func (fe *funcEmitter) tmp() string {
	*fe.tmpN++
	return fmt.Sprintf("$%d", *fe.tmpN)
}

func (fe *funcEmitter) declareName(base string) string {
	name := base
	for i := 1; fe.used[name] || fe.pe.reserved[name]; i++ {
		name = fmt.Sprintf("%s$%d", base, i)
	}
	fe.used[name] = true
	return name
}

func (fe *funcEmitter) declare(obj types.Object) string {
	if n, ok := fe.names[obj]; ok {
		return n
	}
	base := jsName(obj.Name())
	if obj.Name() == "_" || obj.Name() == "" {
		base = "$_"
	}
	n := fe.declareName(base)
	fe.names[obj] = n
	return n
}

// nameOf returns the JS reference for a Go object.
func (fe *funcEmitter) nameOf(obj types.Object) string {
	if n, ok := fe.names[obj]; ok {
		return n
	}
	if obj.Pkg() != nil && obj.Parent() == obj.Pkg().Scope() {
		if obj.Pkg() != fe.pe.pkg.Types {
			// Exported under its Go name (math.NaN), which is a valid
			// property name even where it is not a valid identifier.
			return fe.pe.qualify(obj.Pkg(), fe.pe.prog.goName(obj))
		}
		return jsName(obj.Name())
	}
	return fe.declare(obj)
}

func (fe *funcEmitter) boxed(v *types.Var) bool { return fe.pe.prog.boxed[v] }

func (fe *funcEmitter) varRef(v *types.Var) string {
	if fe.fieldLocals[v] != nil {
		fe.errorf(v.Pos(), "internal error: %s, whose fields are locals, used as a whole", v.Name())
	}
	n := fe.nameOf(v)
	if fe.boxed(v) {
		return n + ".v"
	}
	return n
}

func (fe *funcEmitter) goVersionAtLeast(v string) bool {
	if fe.file == nil {
		return true
	}
	fv := fe.info.FileVersions[fe.file]
	if fv == "" {
		return true
	}
	return version.Compare(fv, v) >= 0
}

func (fe *funcEmitter) desc(t types.Type) string { return fe.pe.typeDesc(t, fe.tp) }
func (fe *funcEmitter) zero(t types.Type) string { return fe.pe.zeroOf(t, fe.tp) }
func (fe *funcEmitter) zeroFn(t types.Type) string {
	return fe.pe.zeroFn(t, fe.tp)
}

// plainZero returns the zero value of t, and true, if the values of t are
// JS primitives or null, which are never undefined and never copied: a
// basic type other than a complex one, a pointer, slice, map, channel,
// function or interface. The runtime's mapGetV and assertOkV take the zero
// value itself instead of a function making it.
func (fe *funcEmitter) plainZero(t types.Type) (string, bool) {
	if hasTypeParam(t) {
		return "", false
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		if u.Info()&types.IsComplex != 0 {
			return "", false
		}
	case *types.Struct, *types.Array:
		return "", false
	}
	return fe.zero(t), true
}
func (fe *funcEmitter) ts(t types.Type) string { return fe.pe.tsType(t, fe.tp) }

// paramList declares parameters and returns their JS declarations.
//
// pairs says which arrive as halves, the low half first (pairsig.go).
func (fe *funcEmitter) paramList(fields *ast.FieldList, recv *types.Var, pairs []bool) []string {
	var out []string
	if fields == nil {
		return nil
	}
	add := func(name string, t types.Type) {
		if i := len(out); i < len(pairs) && pairs[i] {
			out = append(out, name+"$lo: number, "+name+"$hi: number")
			return
		}
		out = append(out, name+": "+fe.ts(t))
	}
	for _, f := range fields.List {
		t := fe.info.TypeOf(f.Type)
		if ell, ok := f.Type.(*ast.Ellipsis); ok {
			t = types.NewSlice(fe.info.TypeOf(ell.Elt))
		}
		if len(f.Names) == 0 {
			name := fe.declareName("$p")
			if recv != nil {
				fe.names[recv] = name
			}
			add(name, t)
			continue
		}
		for _, id := range f.Names {
			obj := fe.info.Defs[id]
			var name string
			if obj == nil {
				name = fe.declareName("$p")
			} else {
				name = fe.declare(obj)
			}
			add(name, t)
		}
	}
	return out
}

func (fe *funcEmitter) resultTSType(sig *types.Signature, async bool) string {
	return fe.pe.resultTSType(sig, fe.tp, async)
}

// regResults reports whether the function being lowered returns several
// results in the result registers (see multiResult).
func (fe *funcEmitter) regResults() bool {
	return !fe.async && fe.sig != nil && fe.sig.Results().Len() > 1
}

// resultTSType is the TypeScript result type of a function: void, the
// type, or for several results the type of the first (the others are in
// the result registers, see multiResult), or of a Promise for an async
// function, which resolves to a tuple of several results.
func (pe *pkgEmitter) resultTSType(sig *types.Signature, tp tpScope, async bool) string {
	var ret string
	switch n := sig.Results().Len(); {
	case n == 0:
		ret = "void"
	case n == 1 || !async:
		ret = pe.tsType(sig.Results().At(0).Type(), tp)
	default:
		var ts []string
		for i := 0; i < n; i++ {
			ts = append(ts, pe.tsType(sig.Results().At(i).Type(), tp))
		}
		ret = "[" + strings.Join(ts, ", ") + "]"
	}
	if async {
		return "Promise<" + ret + ">"
	}
	return ret
}

// multiResult is the return value of a function with the results vals,
// expressions that do not call Go code: an async function resolves to an
// array of them; any other function returns the first and leaves the
// others in the result registers $rt.$R (runtime/src/results.ts), r1 for
// the second and so on, which its caller reads right after the call. V8
// cannot optimize away the array of a call it does not inline.
func multiResult(vals []string, async bool) string {
	if len(vals) == 1 {
		return vals[0]
	}
	if async {
		return "[" + strings.Join(vals, ", ") + "]"
	}
	var b strings.Builder
	b.WriteString("(")
	for i, v := range vals[1:] {
		r := fmt.Sprintf("$rt.$R.r%d", i+1)
		if stripMarks(v) != r { // passed on as it is
			fmt.Fprintf(&b, "%s = %s, ", r, v)
		}
	}
	b.WriteString(vals[0] + ")")
	return b.String()
}

// simpleDefer reports whether the function being lowered, whose body
// contains a defer statement, runs its deferred call with a try statement
// instead of a Defers: a synchronous function with a single defer
// statement, directly in its body (not in a loop or another statement), and
// no goto, which could run it twice, whose deferred function cannot
// recover. A function literal, a declared function that does not call
// recover, and a builtin other than recover cannot; a function value or an
// interface method may. Most defer statements are of this kind (defer
// mu.Unlock(), defer f.Close(), defer func() { ... }()), and a Defers, with
// its two arrays and the closure it runs in a try statement of its own,
// cost tens of times the call itself.
func (fe *funcEmitter) simpleDefer(body *ast.BlockStmt) bool {
	if fe.async {
		return false
	}
	var top *ast.DeferStmt
	for _, s := range body.List {
		if d, ok := s.(*ast.DeferStmt); ok {
			if top != nil {
				return false
			}
			top = d
		}
	}
	if top == nil {
		return false
	}
	ok := true
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.DeferStmt:
			ok = ok && n == top
		case *ast.BranchStmt:
			ok = ok && n.Tok != token.GOTO
		}
		return ok
	})
	return ok && fe.cannotRecover(top.Call)
}

// cannotRecover reports whether the function a deferred call calls is
// known not to call recover.
func (fe *funcEmitter) cannotRecover(call *ast.CallExpr) bool {
	fun := unparen(call.Fun)
	if tv, ok := fe.info.Types[fun]; ok && tv.IsType() {
		return true // a conversion
	}
	switch f := fun.(type) {
	case *ast.FuncLit:
		return !fe.containsRecover(f.Body)
	case *ast.IndexExpr:
		fun = unparen(f.X)
	case *ast.IndexListExpr:
		fun = unparen(f.X)
	}
	var obj types.Object
	switch f := fun.(type) {
	case *ast.Ident:
		obj = fe.info.Uses[f]
	case *ast.SelectorExpr:
		if sel, ok := fe.info.Selections[f]; ok {
			if sel.Kind() == types.FieldVal {
				return false
			}
			obj = sel.Obj()
		} else {
			obj = fe.info.Uses[f.Sel]
		}
	}
	switch o := obj.(type) {
	case *types.Builtin:
		return o.Name() != "recover"
	case *types.Func:
		if recv := o.Signature().Recv(); recv != nil && isIface(recv.Type()) {
			return false
		}
		return !fe.pe.prog.Recovers(o.Origin())
	}
	return false
}

func containsDefer(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.DeferStmt:
			found = true
		}
		return !found
	})
	return found
}

// mutatesVar reports whether body may modify (part of) the value of v in
// place, or keep a reference to it beyond the call: assignment to v or its
// fields/array elements, &v, a pointer method call on v, slicing an array
// in v, or a reference to v from a function literal. Used to decide whether
// a value receiver must be copied (otherwise it aliases the caller's value).
func (fe *funcEmitter) mutatesVar(body *ast.BlockStmt, v *types.Var) bool {
	root := func(e ast.Expr) bool {
		for {
			switch x := unparen(e).(type) {
			case *ast.Ident:
				return fe.info.Uses[x] == v
			case *ast.SelectorExpr:
				if _, ok := fe.info.Selections[x]; !ok {
					return false
				}
				if _, isPtr := under(fe.info.TypeOf(x.X)).(*types.Pointer); isPtr {
					return false
				}
				e = x.X
			case *ast.IndexExpr:
				if _, ok := under(fe.info.TypeOf(x.X)).(*types.Array); !ok {
					return false
				}
				e = x.X
			default:
				return false
			}
		}
	}
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			ast.Inspect(n.Body, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && fe.info.Uses[id] == v {
					found = true
				}
				return !found
			})
		case *ast.SliceExpr:
			found = found || root(n.X)
		case *ast.AssignStmt:
			for _, l := range n.Lhs {
				if root(l) {
					found = true
				}
			}
		case *ast.IncDecStmt:
			found = found || root(n.X)
		case *ast.RangeStmt:
			if n.Tok == token.ASSIGN {
				found = found || (n.Key != nil && root(n.Key)) || (n.Value != nil && root(n.Value))
			}
		case *ast.UnaryExpr:
			found = found || (n.Op == token.AND && root(n.X))
		case *ast.SelectorExpr:
			if sel, ok := fe.info.Selections[n]; ok && sel.Kind() == types.MethodVal {
				if _, ptr := sel.Obj().(*types.Func).Signature().Recv().Type().(*types.Pointer); ptr && root(n.X) {
					found = true
				}
			}
		}
		return !found
	})
	return found
}

// funcBody emits the statements of a function (the caller wrote the
// signature line).
func (fe *funcEmitter) funcBody(recvList *ast.FieldList, ftype *ast.FuncType, body *ast.BlockStmt, sig *types.Signature) {
	w := fe.w
	fe.inBody, fe.ir, fe.temps = true, "", nil
	defer func() {
		vs := fe.temps
		if fe.ir != "" {
			vs = append([]string{fe.ir}, vs...)
		}
		if len(vs) > 0 {
			w.ln("var %s: any; // hoisted", strings.Join(vs, ": any, "))
		}
	}()
	if fe.async && fe.pe.prog.TracksGoroutines {
		w.ln("const $g = $rt.getG();") // the goroutine to restore after each await
	}
	// Parameters whose address is taken live in cells.
	box := func(fields *ast.FieldList) {
		if fields == nil {
			return
		}
		for _, f := range fields.List {
			for _, id := range f.Names {
				if v, ok := fe.info.Defs[id].(*types.Var); ok && fe.boxed(v) {
					n := fe.nameOf(v)
					w.ln("%s = $rt.cell(%s) as any;", n, n)
				}
			}
		}
	}
	var recvPair, paramPairs []bool
	if fe.own != nil {
		recvPair, paramPairs = []bool{fe.own.recv}, fe.own.params
		fe.pairParams(recvList, recvPair)
		fe.pairParams(ftype.Params, paramPairs)
	}
	box(recvList)
	box(ftype.Params)
	fe.splitParams(recvList, recvPair)
	fe.splitParams(ftype.Params, paramPairs)
	fe.int32Params(ftype.Params)
	if fe.containsRecover(body) {
		// Whether this call is the deferred call itself, the one frame in
		// which recover() recovers (see recover in runtime/src/panic.ts).
		w.ln("const $rf = $rt.recoverFrame(%s);", jsString(fe.recoverTok))
	}
	// A value receiver is a copy in Go; copy only if the body could tell.
	if recv := sig.Recv(); recv != nil && recvList != nil && isAggregate(recv.Type()) && !fe.boxed(recv) {
		if _, isPtr := recv.Type().(*types.Pointer); !isPtr {
			var rv *types.Var
			for _, f := range recvList.List {
				for _, id := range f.Names {
					rv, _ = fe.info.Defs[id].(*types.Var)
				}
			}
			// An async method may observe the caller's changes made while
			// it is blocked.
			if rv != nil && (fe.async || fe.mutatesVar(body, rv)) {
				n := fe.nameOf(rv)
				w.ln("%s = %s;", n, fe.pe.copyExpr(n, rv.Type(), fe.tp))
			}
		}
	}

	fe.loadParamHeaders(sig)
	fe.declareOwned(body)
	fe.hasDefer, fe.deferVar = containsDefer(body), false
	named := sig.Results().Len() > 0 && sig.Results().At(0).Name() != ""
	fe.results, fe.resultTs, fe.named = nil, nil, named
	if named || fe.hasDefer {
		for i := 0; i < sig.Results().Len(); i++ {
			r := sig.Results().At(i)
			var n string
			if named && r.Name() != "_" {
				n = fe.declare(r)
			} else {
				n = fe.declareName(fmt.Sprintf("$r%d", i))
			}
			if fe.isSplit(r) {
				w.ln("let %s;", fe.splitDecl(r, "0n"))
				fe.results = append(fe.results, fe.splitRead(r))
				fe.resultTs = append(fe.resultTs, r.Type())
				continue
			}
			init := fe.zero(r.Type())
			ref := n
			tsT := fe.ts(r.Type())
			if fe.boxed(r) {
				init = "$rt.cell(" + init + ")"
				ref = n + ".v"
				tsT = "$rt.Cell<" + tsT + ">"
			}
			w.ln("let %s: %s = %s;", n, tsT, init)
			fe.results = append(fe.results, ref)
			fe.resultTs = append(fe.resultTs, r.Type())
		}
	}
	if !fe.hasDefer {
		fe.stmts(body.List)
		if sig.Results().Len() > 0 && fe.mayFallOff(body.List) {
			// go/types guarantees a terminating statement; TypeScript's
			// flow analysis cannot always see it (a switch or type switch
			// whose every case returns).
			// globalThis: the package may declare its own Error.
			w.ln("throw new globalThis.Error(\"goesm: unreachable\");")
		}
		return
	}
	if fe.simpleDefer(body) {
		// One deferred call that cannot recover: a try statement runs it
		// (deferReturn and deferThrow in runtime/src/panic.ts).
		fe.deferVar = true
		w.ln("let $df: (() => unknown) | null = null;")
		if containsReturn(body) {
			w.ln("$body: try {")
		} else {
			w.ln("try {")
		}
		w.indent++
		fe.stmts(body.List)
		w.indent--
		w.ln("} catch ($e) { throw $rt.deferThrow($df, $e); }")
		w.ln("$rt.deferReturn($df);")
		if r := fe.resultsExpr(); r != "" {
			w.ln("return %s;", r)
		}
		return
	}
	w.ln("const $d = new $rt.Defers();")
	if containsReturn(body) {
		w.ln("$body: try {") // returns break out to run the deferred calls
	} else {
		w.ln("try {")
	}
	w.indent++
	fe.stmts(body.List)
	w.indent--
	if fe.async {
		if fe.pe.prog.TracksGoroutines {
			w.ln("} catch ($e) { $rt.resumeG($g, 0); $d.fail($e); } finally { %s; }", fe.await("$d.runAsync()"))
		} else {
			w.ln("} catch ($e) { $d.fail($e); } finally { await $d.runAsync(); }")
		}
	} else {
		w.ln("} catch ($e) { $d.fail($e); } finally { $d.run(); }")
	}
	if r := fe.resultsExpr(); r != "" {
		w.ln("return %s;", r)
	}
}

// resultsExpr returns the result variables as the function's return value.
// Named aggregate results are copied out: a pointer to the variable may
// have escaped and must not alias the caller's value.
func (fe *funcEmitter) resultsExpr() string {
	rs := fe.resultVals()
	if len(rs) == 0 {
		return ""
	}
	return multiResult(rs, !fe.regResults())
}

// resultsTuple is resultsExpr with several results in an array.
func (fe *funcEmitter) resultsTuple() string {
	rs := fe.resultVals()
	if len(rs) == 0 {
		return ""
	}
	return multiResult(rs, true)
}

func (fe *funcEmitter) resultVals() []string {
	var rs []string
	for i, r := range fe.results {
		// A result variable nothing else can reach is returned without a
		// copy, as nothing uses it after the return.
		if fe.named && isAggregate(fe.resultTs[i]) && !fe.privateResult(i) {
			r = fe.pe.copyExpr(r, fe.resultTs[i], fe.tp)
		}
		rs = append(rs, r)
	}
	return rs
}

// privateResult reports whether the i-th result variable is private
// (Program.PrivateVar) and no other result variable has its JS name.
func (fe *funcEmitter) privateResult(i int) bool {
	rs := fe.sig.Results()
	if i >= rs.Len() || rs.At(i).Name() == "" || rs.At(i).Name() == "_" {
		return false
	}
	return fe.pe.prog.PrivateVar(fe.info, rs.At(i))
}

// setResults stores return values into the result variables (named
// aggregates in place, so escaped pointers observe them).
func (fe *funcEmitter) setResults(m string, vals []string) {
	if len(vals) > 1 {
		for i, v := range vals {
			vals[i] = fe.forceTmp(v)
		}
	}
	for i, v := range vals {
		if stripMarks(v) == fe.results[i] {
			continue // return of the named result itself
		}
		if fe.named && isAggregate(fe.resultTs[i]) {
			fe.w.ln("%s%s;", m, fe.aggregateSet(fe.results[i], fe.resultTs[i], v))
		} else {
			fe.w.ln("%s%s;", m, fe.resultSetter(i, v))
		}
	}
}

// resultSetter returns the expression that assigns val to the i-th result
// variable.
func (fe *funcEmitter) resultSetter(i int, val string) string {
	if r := fe.sig.Results().At(i); fe.named && fe.isSplit(r) {
		return fe.splitSetter(r, val)
	}
	return fe.results[i] + " = " + val
}

// funcLit lowers a function literal to a JS arrow function.
func (fe *funcEmitter) funcLit(lit *ast.FuncLit) string {
	sig := fe.info.TypeOf(lit).(*types.Signature)
	w := newRawWriter(fe.pe.tab)
	w.indent = fe.w.indent + 1
	c := fe.child(w, sig)
	c.recoverTok = fe.pe.litRecoverTok(lit)
	c.async = fe.pe.prog.LitAsync(lit)
	c.syncOnly = fe.pe.prog.SyncOnly(lit)
	params := c.paramList(lit.Type.Params, nil, nil)
	c.funcBody(nil, lit.Type, lit.Body, sig)
	prefix := ""
	ret := c.resultTSType(sig, c.async)
	if c.async {
		prefix = "async "
	}
	f := fmt.Sprintf("%s%s(%s): %s => {\n%s%s}", fe.mark(lit), prefix, strings.Join(params, ", "), ret, w.String(), strings.Repeat("  ", fe.w.indent))
	if gen := fe.seqGenerator(lit, sig); gen != "" {
		return "$rt.withSeqGen(" + f + ", " + gen + ")"
	}
	return f
}

// simpleRef matches a variable or a chain of property accesses, which may
// go through pointers (p!.f, see nilChecked).
var simpleRef = regexp.MustCompile(`^[\w$]+!?(\.[\w$]+!?)*$`)

// jsLiteral matches numeric and string literals, which never change.
var jsLiteral = regexp.MustCompile(`^(\(?-?[0-9][0-9a-fA-Fxob._e+-]*\)?|"([^"\\]|\\.)*")$`)

// stable returns s, or a temporary holding s if s is not a plain reference.
func (fe *funcEmitter) stable(s string) string {
	if simpleRef.MatchString(stripMarks(s)) {
		return s
	}
	t := fe.tmp()
	// Temporaries are internal: typed any so that a constant tag or an
	// untyped tuple does not narrow what later code may do with them.
	fe.w.ln("const %s: any = %s;", t, s)
	return t
}

func (fe *funcEmitter) forceTmp(s string) string {
	t := fe.tmp()
	// Temporaries are internal: typed any so that a constant tag or an
	// untyped tuple does not narrow what later code may do with them.
	fe.w.ln("const %s: any = %s;", t, s)
	return t
}

// mayFallOff reports whether TypeScript may consider the end of a lowered
// function body reachable although Go's terminating-statement rule holds:
// the body does not end in a return, a panic call or an infinite for loop.
func (fe *funcEmitter) mayFallOff(list []ast.Stmt) bool {
	if len(list) == 0 {
		return true
	}
	switch s := list[len(list)-1].(type) {
	case *ast.ReturnStmt:
		return false
	case *ast.ForStmt:
		return s.Cond != nil
	case *ast.ExprStmt:
		if call, ok := unparen(s.X).(*ast.CallExpr); ok {
			if id, ok := unparen(call.Fun).(*ast.Ident); ok {
				if b, ok := fe.info.Uses[id].(*types.Builtin); ok && b.Name() == "panic" {
					return false
				}
			}
		}
	case *ast.BlockStmt:
		return fe.mayFallOff(s.List)
	case *ast.IfStmt:
		return s.Else == nil || fe.mayFallOff(s.Body.List) || fe.mayFallOff([]ast.Stmt{s.Else})
	case *ast.SwitchStmt:
		return !fe.jsSwitchEnds(s, "")
	case *ast.LabeledStmt:
		if sw, ok := s.Stmt.(*ast.SwitchStmt); ok {
			return !fe.jsSwitchEnds(sw, s.Label.Name)
		}
	}
	return true
}

// jsSwitchEnds reports whether s, lowered to a JS switch on its tag
// (switchStmt), never completes normally in JS's eyes: it has a default
// clause, every clause returns or falls through to the next, and no break
// leaves it.
func (fe *funcEmitter) jsSwitchEnds(s *ast.SwitchStmt, label string) bool {
	if !fe.directSwitch(s) {
		return false
	}
	def := false
	for i, cl := range s.Body.List {
		cc := cl.(*ast.CaseClause)
		def = def || cc.List == nil
		if n := len(cc.Body); n > 0 && i < len(s.Body.List)-1 {
			if b, ok := cc.Body[n-1].(*ast.BranchStmt); ok && b.Tok == token.FALLTHROUGH {
				continue
			}
		}
		if fe.mayFallOff(cc.Body) {
			return false
		}
	}
	return def && !breaks(s, label, true)
}

// recvExpr lowers a receive from ch to a [value, ok] pair.
func (fe *funcEmitter) recvExpr(ch string) string {
	if fe.syncOnly {
		return "$rt.recvNow(" + ch + ")"
	}
	return "(" + fe.awaitOp("$rt.recv("+ch+")") + ")"
}

// await awaits the JS expression s. When the program tracks goroutines, the
// running goroutine is restored once the await resumes.
func (fe *funcEmitter) await(s string) string {
	if fe.sig == nil {
		return fe.pe.prog.awaitMain(s) // a package variable's initializer
	}
	if fe.pe.prog.TracksGoroutines {
		return "$rt.resumeG($g, await " + s + ")"
	}
	return "await " + s
}

// awaitOp awaits the result of the channel operation s ($rt.send, recv or
// select), which is a Promise only when the operation waits: one that
// completes at once goes on without the turn of the event loop an await
// takes, as a goroutine in Go does.
func (fe *funcEmitter) awaitOp(s string) string {
	if !fe.inBody || fe.sig == nil {
		return fe.await(s)
	}
	t := fe.declareName("$c")
	fe.temps = append(fe.temps, t)
	return "((" + t + " = " + s + ") instanceof Promise ? " + fe.await(t) + " : " + t + ")"
}

// awaitMain awaits s at the top level of a module, on the main goroutine.
func (p *Program) awaitMain(s string) string {
	if p.TracksGoroutines {
		return "$rt.resumeG($rt.mainG, await " + s + ")"
	}
	return "await " + s
}

// containsRecover reports whether body calls recover itself (not in a
// function literal).
func (fe *funcEmitter) containsRecover(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			if id, ok := unparen(n.Fun).(*ast.Ident); ok {
				if b, ok := fe.info.Uses[id].(*types.Builtin); ok && b.Name() == "recover" {
					found = true
				}
			}
		}
		return !found
	})
	return found
}
