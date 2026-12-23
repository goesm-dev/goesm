package lower

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/packages"

	"github.com/goesm-dev/goesm/internal/natives"
)

// Functions that take and return 64-bit integers as halves.
//
// The arguments and results of a function are BigInts, so a hash or random
// number function called in a loop makes a BigInt of each value it computes
// on halves, and its caller splits it again. A function whose callers and
// body are better off with halves is therefore lowered with some of its
// int64 and uint64 parameters and results as halves: name$h takes the low
// and the high half of such a parameter in two parameters, and returns the
// low half of such a result, leaving the high half where $rt.hi64 reads it.
// The halves of the results after the first are in registers of their own
// ($rt.hiR, $rt.loR).
//
// The calls that name the function call name$h. Function values, method
// tables, go:linkname and JavaScript have the function name with BigInts,
// which calls name$h.
//
// findPairSigs chooses the parameters and results by a minimum cut of the
// graph of pairFlow, for all functions computing on 64-bit integers at once:
// a parameter is a node between the arguments of the calls and the variable,
// a result one between the values returned and the uses of the calls.

// pairSig says which parameters and results of a function are halves.
type pairSig struct {
	recv            bool
	params, results []bool
}

func (s *pairSig) String() string {
	return fmt.Sprint(s.recv, s.params, s.results)
}

// severalPairs reports whether s has several results, of which some are
// halves.
func (s *pairSig) severalPairs() bool {
	return len(s.results) > 1 && slices.Contains(s.results, true)
}

// onePair reports whether s has one result, halves.
func (s *pairSig) onePair() bool {
	return len(s.results) == 1 && s.results[0]
}

// maxPairResults is the number of results with registers for halves.
const maxPairResults = 8

// findPairSigs finds the functions that take or return halves.
func (p *Program) findPairSigs() {
	p.pairSigs = map[*types.Func]*pairSig{}
	if p.split64 == "off" {
		return
	}
	cut := newMinCut()
	convs := map[*types.Func]*convention{}
	var fns []*types.Func // those of convs
	type decl struct {
		pkg *packages.Package
		fd  *ast.FuncDecl
		fn  *types.Func
	}
	var decls []decl
	for _, pkg := range p.Pkgs {
		for _, f := range pkg.Syntax {
			for _, d := range f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					continue
				}
				fn, ok := pkg.TypesInfo.Defs[fd.Name].(*types.Func)
				if !ok || !p.uses64[fn] {
					continue
				}
				decls = append(decls, decl{pkg, fd, fn})
				if c := p.pairable(pkg, fd, fn, cut); c != nil {
					convs[fn] = c
					fns = append(fns, fn)
				}
			}
		}
	}
	if len(fns) == 0 {
		return
	}
	if p.split64 != "all" {
		for _, d := range decls {
			info := d.pkg.TypesInfo
			f := newPairFlow(info, cut, func(call *ast.CallExpr) *convention {
				fn := staticCallee(info, call)
				if fn == nil || convs[fn] == nil || spreads(info, call) {
					return nil
				}
				return convs[fn]
			})
			f.max = 1 << 40
			f.w = heatWeight(p.heat[d.fn])
			if containsGoto(d.fd.Body) {
				continue // computed on BigInts
			}
			f.decl(d.fd, p.boxed, convs[d.fn])
		}
	}
	exported := p.entryFuncs()
	for _, fn := range fns {
		// The calls that pass BigInts: of the function as a value or a
		// method of an interface, and from JavaScript.
		w, other := 0, false
		if h, ok := p.valueHeat[fn]; ok {
			w, other = heatWeight(h), true
		}
		if fn.Signature().Recv() != nil && (p.DynMethod(fn) || p.CalledMethod(fn)) {
			w, other = max(w, heatWeight(p.methodHeat[fn.Name()])), true
		}
		if exported[fn] || p.linkProvidesAll[fn] != "" {
			w, other = max(w, 1), true
		}
		if !other {
			continue
		}
		f := &pairFlow{cut: cut, w: w}
		c := convs[fn]
		for _, n := range append([]int{c.recv}, c.params...) {
			if n != noPair {
				f.pass(noPair, n, 0, costEnter)
				cut.addEdge(n, noPair, costSize)
			}
		}
		for _, n := range c.results {
			if n != noPair {
				f.pass(n, noPair, costLeave, 0)
				cut.addEdge(n, noPair, costSize)
			}
		}
	}
	pairs := cut.solve(asPair, noPair)
	for _, fn := range fns {
		c := convs[fn]
		on := func(n int) bool { return n != noPair && (pairs[n] || p.split64 == "all") }
		s := &pairSig{recv: on(c.recv)}
		some := s.recv
		for _, n := range c.params {
			s.params = append(s.params, on(n))
			some = some || on(n)
		}
		for _, n := range c.results {
			s.results = append(s.results, on(n))
			some = some || on(n)
		}
		if some {
			p.pairSigs[fn] = s
		}
	}
}

func heatWeight(heat int) int {
	w := 1
	for range heat {
		w *= loopWeight
	}
	return w
}

// entryFuncs returns the functions JavaScript calls.
func (p *Program) entryFuncs() map[*types.Func]bool {
	fns := map[*types.Func]bool{}
	for _, pkg := range p.Pkgs {
		if !p.Entries[pkg.PkgPath] {
			continue
		}
		for id, obj := range pkg.TypesInfo.Defs {
			if fn, ok := obj.(*types.Func); ok && id.IsExported() {
				fns[fn] = true
			}
		}
	}
	return fns
}

// pairable returns nodes for the parameters and results of fn that can be
// halves, or nil if there are none.
func (p *Program) pairable(pkg *packages.Package, fd *ast.FuncDecl, fn *types.Func, cut *minCut) *convention {
	sig := fn.Signature()
	if sig.TypeParams().Len() > 0 || sig.RecvTypeParams().Len() > 0 || fd.Name.Name == "_" || fd.Recv == nil && fd.Name.Name == "init" ||
		p.IsAsync(fn) || p.HasClone(fn) || p.syncOnly[fn] || p.Recovers(fn) || isLoweringHelper(fn) || containsGoto(fd.Body) ||
		p.std[pkg] && natives.Override(fn.FullName()) || pkg.PkgPath == "math/bits" || pkg.PkgPath == "math" || pkg.PkgPath == "unsafe" {
		return nil
	}
	c := &convention{recv: noPair}
	some := false
	node := func(t types.Type) int {
		if !isSplitType(t) {
			return noPair
		}
		some = true
		return cut.addNode()
	}
	if r := sig.Recv(); r != nil {
		c.recv = node(r.Type())
	}
	for i := 0; i < sig.Params().Len(); i++ {
		c.params = append(c.params, node(sig.Params().At(i).Type()))
	}
	results := p.pairResults(pkg.TypesInfo, fd, sig)
	for i := 0; i < sig.Results().Len(); i++ {
		n := noPair
		if results {
			n = node(sig.Results().At(i).Type())
		}
		c.results = append(c.results, n)
	}
	if !some {
		return nil
	}
	return c
}

// pairResults reports whether the results of the function fd can be halves:
// each return statement returns them itself, and nothing else reads a result
// variable after it. A deferred function may, a function literal that shares
// the variable, or a pointer to it; and the body of a range over a function
// returns through variables.
func (p *Program) pairResults(info *types.Info, fd *ast.FuncDecl, sig *types.Signature) bool {
	if sig.Results().Len() > maxPairResults || containsDefer(fd.Body) {
		return false
	}
	named := map[types.Object]bool{}
	for i := 0; i < sig.Results().Len(); i++ {
		r := sig.Results().At(i)
		if p.boxed[r] {
			return false
		}
		named[r] = true
	}
	ok := true
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.RangeStmt:
			if _, isFunc := under(info.TypeOf(n.X)).(*types.Signature); isFunc {
				ok = false
			}
		case *ast.FuncLit:
			ast.Inspect(n.Body, func(n ast.Node) bool {
				if id, isID := n.(*ast.Ident); isID && named[info.Uses[id]] {
					ok = false
				}
				return ok
			})
		}
		return ok
	})
	return ok
}

// spreads reports whether call is f(g()) with several results of g.
func spreads(info *types.Info, call *ast.CallExpr) bool {
	if len(call.Args) != 1 {
		return false
	}
	_, ok := info.TypeOf(call.Args[0]).(*types.Tuple)
	return ok
}

// callSig returns how call passes halves, or nil if it passes BigInts.
func (p *Program) callSig(info *types.Info, call *ast.CallExpr) *pairSig {
	fn := staticCallee(info, call)
	if fn == nil {
		return nil
	}
	s := p.pairSigs[fn]
	if s == nil || spreads(info, call) {
		return nil
	}
	return s
}

// conv returns s with the nodes of pairFlow's terminals.
func (s *pairSig) conv() *convention {
	node := func(pair bool) int {
		if pair {
			return asPair
		}
		return noPair
	}
	if s == nil {
		return nil
	}
	c := &convention{recv: node(s.recv)}
	for _, b := range s.params {
		c.params = append(c.params, node(b))
	}
	for _, b := range s.results {
		c.results = append(c.results, node(b))
	}
	return c
}

// ---- lowering ----

// callSig returns how the call e passes halves, or nil if it passes BigInts.
func (fe *funcEmitter) callSig(e *ast.CallExpr) *pairSig {
	if !fe.inBody {
		return nil // no temporaries
	}
	if _, ok := fe.override[unparen(e.Fun)]; ok {
		return nil // a method value evaluated earlier (defer)
	}
	return fe.pe.prog.callSig(fe.info, e)
}

// call lowers the call e of a function that takes or returns halves as s
// says, after the temporaries of g.
func (g *pairGen) call(e *ast.CallExpr, s *pairSig) string {
	fe := g.fe
	fn := staticCallee(fe.info, e)
	last := -2 // the last argument on halves, the receiver being -1
	if s.recv {
		last = -1
	}
	for i, pair := range s.params {
		if pair && i < len(e.Args) {
			last = i
		}
	}
	// The temporaries of an argument on halves are computed before the
	// call's text, so a call in an argument before it is, too.
	inOrder := func(i int, a ast.Expr, v string) string {
		if i < last && hasCall(fe.info, a) {
			return g.temp(v)
		}
		return v
	}
	halves := func(a ast.Expr, t types.Type) string {
		hi, lo := g.value(a, t)
		return lo + ", " + hi
	}
	var args []string
	name := ""
	if recv := fn.Signature().Recv(); recv != nil {
		f := unparen(e.Fun).(*ast.SelectorExpr)
		sel := fe.info.Selections[f]
		name = fe.pe.methodFuncName(fn)
		if s.recv && len(sel.Index()) == 1 && types.Identical(fe.info.TypeOf(f.X), recv.Type()) {
			args = append(args, halves(f.X, recv.Type()))
		} else {
			_, r, _ := fe.methodTarget(f, sel)
			if s.recv {
				hi, lo := g.fromBig(r)
				r = lo + ", " + hi
			} else {
				r = inOrder(-1, f.X, r)
			}
			args = append(args, r)
		}
	} else {
		name = fe.nameOf(fn)
	}
	args = append(args, fe.argValues(e, fn.Signature(), func(i int, a ast.Expr, t types.Type, v func() string) string {
		if i < len(s.params) && s.params[i] {
			return halves(a, t)
		}
		return inOrder(i, a, v())
	})...)
	return fe.mark(e) + name + "$h(" + strings.Join(args, ", ") + ")"
}

// hasCall reports whether e has a call or a receive operation.
func hasCall(info *types.Info, e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			found = found || !info.Types[n.Fun].IsType()
		case *ast.UnaryExpr:
			found = found || n.Op == token.ARROW
		}
		return !found
	})
	return found
}

// pairCallValue lowers the call e of a function that takes or returns halves
// to its value, a BigInt if it has one result on halves. ok is false if it
// takes and returns BigInts, or has several results of which some are on
// halves, which only statements take (pairCallResults).
func (fe *funcEmitter) pairCallValue(e *ast.CallExpr) (string, bool) {
	s := fe.callSig(e)
	if s == nil || s.severalPairs() {
		return "", false
	}
	g := &pairGen{fe: fe}
	v := g.call(e, s)
	if s.onePair() {
		v = bigResult(v, staticCallee(fe.info, e).Signature().Results().At(0).Type())
	}
	return wrapPre2(g, v), true
}

// bigResult is the BigInt of the result of a call that returns halves.
func bigResult(call string, t types.Type) string {
	if intKindSigned(t) {
		return "$rt.bigI64(" + call + ")"
	}
	return "$rt.bigU64(" + call + ")"
}

// pairValue is a value as halves, or, with big set, as itself.
type pairValue struct{ hi, lo, big string }

// halves returns the halves of v, a BigInt if it has none yet.
func (v pairValue) halves(g *pairGen) (string, string) {
	if v.big != "" {
		return g.fromBig(v.big)
	}
	return v.hi, v.lo
}

// value returns v as a BigInt of type t, or itself.
func (v pairValue) value(fe *funcEmitter, t types.Type) string {
	if v.big != "" {
		return v.big
	}
	return fe.materialize(v.hi, v.lo, t)
}

// pairCallResults calls e, a function with several results of which s says
// some are on halves, and returns its results, which are to be read before
// anything else can call Go code.
func (fe *funcEmitter) pairCallResults(e *ast.CallExpr, s *pairSig, m string) []pairValue {
	g := &pairGen{fe: fe}
	call := g.call(e, s)
	if pre := g.flush(call); pre != "" {
		fe.w.ln("%s%s;", m, pre)
		m = ""
	}
	first := fe.tmp()
	if s.results[0] {
		hi := fe.tmp()
		fe.w.ln("%sconst %s = %s, %s = $rt.hi64();", m, first, call, hi)
		return append([]pairValue{{hi: hi, lo: first}}, restResults(s)...)
	}
	fe.w.ln("%sconst %s = %s;", m, first, call)
	return append([]pairValue{{big: first}}, restResults(s)...)
}

// restResults returns the results after the first of a function s describes.
func restResults(s *pairSig) []pairValue {
	var vs []pairValue
	for i := 1; i < len(s.results); i++ {
		if s.results[i] {
			vs = append(vs, pairValue{hi: fmt.Sprintf("$rt.hiR(%d)", i), lo: fmt.Sprintf("$rt.loR(%d)", i)})
		} else {
			vs = append(vs, pairValue{big: tupleElem("", i, true)})
		}
	}
	return vs
}

// assignPairs lowers the assignment or definition of the results of rhs, a
// call with several, to lhs, reporting whether some are on halves.
func (fe *funcEmitter) assignPairs(tok token.Token, lhs []ast.Expr, rhs ast.Expr, m string) bool {
	call, ok := unparen(rhs).(*ast.CallExpr)
	if !ok || len(lhs) < 2 {
		return false
	}
	s := fe.callSig(call)
	if s == nil || !s.severalPairs() {
		return false
	}
	// The operands of the targets are evaluated before the call.
	lvs := make([]*lvalue, len(lhs))
	for i, l := range lhs {
		if _, ok := unparen(l).(*ast.Ident); !ok {
			lv := fe.lvalue(l, true)
			lvs[i] = &lv
		}
	}
	res := staticCallee(fe.info, call).Signature().Results()
	for i, v := range fe.pairCallResults(call, s, m) {
		l := lhs[i]
		if isBlank(l) {
			continue
		}
		t := res.At(i).Type()
		if sv := fe.splitVar(l); sv != nil && v.big == "" {
			define := tok == token.DEFINE && fe.info.Defs[unparen(l).(*ast.Ident)] != nil
			fe.splitSet("", sv, v.hi, v.lo, &pairGen{fe: fe}, define)
			continue
		}
		val := fe.convert(v.value(fe, t), t, fe.lhsType(l, t))
		if lvs[i] != nil {
			fe.w.ln("%s;", lvs[i].set(val))
			continue
		}
		fe.assignOne(tok, l, val, "")
	}
	return true
}

// pairReturn lowers a return statement of a function that returns halves.
func (fe *funcEmitter) pairReturn(st *ast.ReturnStmt, m string) {
	own, res := fe.own.results, fe.sig.Results()
	var vals []pairValue
	switch {
	case len(st.Results) == 0:
		for i, r := range fe.resultVals() {
			v := pairValue{big: r}
			if rv := res.At(i); fe.isSplit(rv) {
				hi, lo := fe.splitNames(rv)
				v = pairValue{hi: hi, lo: lo}
			}
			vals = append(vals, v)
		}
	case len(st.Results) == 1:
		call, _ := unparen(st.Results[0]).(*ast.CallExpr)
		if call != nil {
			if s := fe.callSig(call); s != nil && slices.Equal(s.results, own) && fe.sameResults(call) {
				// The caller of this function reads the results where the
				// call left them.
				g := &pairGen{fe: fe}
				c := g.call(call, s)
				if pre := g.flush(c); pre != "" {
					fe.w.ln("%s%s;", m, pre)
					m = ""
				}
				fe.w.ln("%sreturn %s;", m, c)
				return
			}
		}
		if res.Len() == 1 {
			g := &pairGen{fe: fe}
			v := g.returned(g.value(st.Results[0], res.At(0).Type()))
			if pre := g.flush(v); pre != "" {
				fe.w.ln("%s%s;", m, pre)
				m = ""
			}
			fe.w.ln("%sreturn %s;", m, v)
			return
		}
		tt := fe.info.TypeOf(call).(*types.Tuple)
		if s := fe.callSig(call); s != nil && s.severalPairs() {
			vals = fe.pairCallResults(call, s, m)
		} else {
			vals = []pairValue{{big: fe.forceTmp(fe.expr(call))}}
			for i := 1; i < res.Len(); i++ {
				vals = append(vals, pairValue{big: tupleElem("", i, true)})
			}
		}
		m = ""
		for i := range vals {
			if vals[i].big != "" {
				vals[i].big = fe.convert(vals[i].big, tt.At(i).Type(), res.At(i).Type())
			}
		}
	default:
		// The values are computed in order, and held where one after them
		// may call Go code, which overwrites the result registers and may
		// change variables.
		last := -1
		for i, r := range st.Results {
			if mayCallGo(fe.info, r) {
				last = i
			}
		}
		for i, r := range st.Results {
			if isSplitType(res.At(i).Type()) && (fe.isPair(r) || own[i] && fe.info.Types[r].Value != nil) {
				g := &pairGen{fe: fe}
				hi, lo := g.expr(r)
				if i < last {
					hi, lo = g.held(hi), g.held(lo)
				}
				if pre := g.flush(hi, lo); pre != "" {
					fe.w.ln("%s%s;", m, pre)
					m = ""
				}
				vals = append(vals, pairValue{hi: hi, lo: lo})
				continue
			}
			var v string
			if fe.returnsLocal(st, i) {
				v = fe.convert(fe.expr(r), fe.info.TypeOf(r), res.At(i).Type())
			} else {
				v = fe.valueOf(r, res.At(i).Type())
			}
			if (i <= last || i == 0 && last >= 0) && !jsLiteral.MatchString(stripMarks(v)) {
				v = fe.forceTmp(v)
			}
			vals = append(vals, pairValue{big: v})
		}
	}
	// The results after the first go to their registers, which the values
	// not evaluated yet do not read before they are written: those are
	// registers of the same index only.
	var sets []string
	for i := 1; i < len(vals); i++ {
		r := tupleElem("", i, true)
		if !own[i] {
			if v := vals[i].value(fe, res.At(i).Type()); stripMarks(v) != r {
				sets = append(sets, r+" = "+v)
			}
			continue
		}
		g := &pairGen{fe: fe}
		hi, lo := vals[i].halves(g)
		if hi != fmt.Sprintf("$rt.hiR(%d)", i) {
			set := fmt.Sprintf("$rt.setR(%d, %s, %s)", i, hi, lo)
			if pre := g.flush(set); pre != "" {
				sets = append(sets, pre)
			}
			sets = append(sets, set)
		}
	}
	v := ""
	if own[0] {
		g := &pairGen{fe: fe}
		v = g.returned(vals[0].halves(g))
		if pre := g.flush(v); pre != "" {
			sets = append(sets, pre)
		}
	} else {
		v = vals[0].value(fe, res.At(0).Type())
	}
	if len(sets) > 0 {
		v = "(" + strings.Join(sets, ", ") + ", " + v + ")"
	}
	fe.w.ln("%sreturn %s;", m, v)
}

// returned is the code returning the halves hi and lo as a result: if they
// are where the last call left them, that call.
func (g *pairGen) returned(hi, lo string) string {
	if n := len(g.pre) - 2; n >= 0 && g.pre[n].name == lo && g.pre[n+1].name == hi && g.pre[n+1].val == "$rt.hi64()" {
		v := g.pre[n].val
		g.drop(hi)
		g.drop(lo)
		g.pre = g.pre[:n]
		return v
	}
	return "$rt.pair(" + hi + ", " + lo + ")"
}

// sameResults reports whether the results of call have the types of the
// results of the function being lowered, but for those of halves, whose type
// does not matter.
func (fe *funcEmitter) sameResults(call *ast.CallExpr) bool {
	from, to := staticCallee(fe.info, call).Signature().Results(), fe.sig.Results()
	for i := 0; i < to.Len(); i++ {
		if !fe.own.results[i] && !types.Identical(from.At(i).Type(), to.At(i).Type()) {
			return false
		}
	}
	return true
}

// pairParams declares the variables of the parameters l that arrive as the
// halves pairs says but are BigInts in the function.
func (fe *funcEmitter) pairParams(l *ast.FieldList, pairs []bool) {
	i := 0
	eachParam(l, func(id *ast.Ident) {
		if i < len(pairs) && pairs[i] && id != nil {
			if v, ok := fe.info.Defs[id].(*types.Var); ok && !fe.isSplit(v) && id.Name != "_" {
				hi, lo := fe.splitNames(v)
				fe.w.ln("let %s: any = %s;", fe.nameOf(v), fe.materialize(hi, lo, v.Type()))
			}
		}
		i++
	})
}

// eachParam calls do with the name of each parameter of l, nil for an
// unnamed one.
func eachParam(l *ast.FieldList, do func(*ast.Ident)) {
	if l == nil {
		return
	}
	for _, f := range l.List {
		if len(f.Names) == 0 {
			do(nil)
		}
		for _, id := range f.Names {
			do(id)
		}
	}
}

// emitPairWrapper emits the function name with BigInts, which calls name$h.
func (pe *pkgEmitter) emitPairWrapper(w *writer, fd *ast.FuncDecl, fn *types.Func, name string, s *pairSig) {
	sig := fn.Signature()
	var params, args []string
	param := func(t types.Type, pair bool) {
		p := fmt.Sprintf("a%d", len(params))
		params = append(params, p+": "+pe.tsType(t, tpScope{}))
		if pair {
			p = "$rt.lo64(" + p + "), $rt.hi64()"
		}
		args = append(args, p)
	}
	if r := sig.Recv(); r != nil {
		param(r.Type(), s.recv)
	}
	for i := 0; i < sig.Params().Len(); i++ {
		param(sig.Params().At(i).Type(), s.params[i])
	}
	call := name + "$h(" + strings.Join(args, ", ") + ")"
	res := sig.Results()
	if s.onePair() || s.severalPairs() && s.results[0] {
		call = bigResult(call, res.At(0).Type())
	}
	w.ln("%sfunction %s(%s): %s {", pe.tab.mark(fd.Pos()), name, strings.Join(params, ", "), pe.resultTSType(sig, tpScope{}, false))
	switch {
	case res.Len() == 0:
		w.ln("  %s;", call)
	case !s.severalPairs():
		w.ln("  return %s;", call)
	default:
		w.ln("  const r = %s;", call)
		for i := 1; i < res.Len(); i++ {
			if s.results[i] {
				fn := "$rt.pairU64"
				if intKindSigned(res.At(i).Type()) {
					fn = "$rt.pairI64"
				}
				w.ln("  $rt.$R.r%d = %s($rt.hiR(%d), $rt.loR(%d));", i, fn, i, i)
			}
		}
		w.ln("  return r;")
	}
	w.ln("}")
}
