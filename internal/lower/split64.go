package lower

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"math/big"
	"math/bits"
	"slices"
	"strconv"
	"strings"
)

// 64-bit arithmetic on halves.
//
// int64 and uint64 are BigInts, and BigInt arithmetic is slow. An int64 or
// uint64 variable of a function is therefore held as two JS numbers where
// that is cheaper (see pairflow.go), the high and low 32 bits as int32
// values (name$hi, name$lo), and operators are computed on the halves of
// their operands with 32-bit operations. A value becomes a BigInt again
// (pairU64 / pairI64) only where a BigInt is needed: a call argument, a
// return value, a store into memory.
//
// Closures may use a split variable: they capture name$hi and name$lo as
// they would capture the variable.
//
// GOESM_SPLIT64=off computes everything on BigInts and GOESM_SPLIT64=all
// everything on halves that can be, regardless of what it pays, which tests
// use to exercise the lowering on all code.

// isSplitType reports whether t is int64 or uint64, possibly named.
func isSplitType(t types.Type) bool {
	return t != nil && !isTypeParam(t) && isBig(t)
}

func isNilNode(n ast.Node) bool {
	switch n := n.(type) {
	case ast.Expr:
		return n == nil
	case ast.Stmt:
		return n == nil
	}
	return false
}

// numberConversion reports whether a conversion to t from a 64-bit
// integer yields a JS number that the halves give directly.
func numberConversion(t types.Type) bool {
	if isTypeParam(t) {
		return false
	}
	b, ok := under(t).(*types.Basic)
	if !ok {
		return false
	}
	if b.Info()&types.IsInteger != 0 {
		return !isBigKind(b)
	}
	return b.Kind() == types.Float64
}

// ---- lowering ----

func (fe *funcEmitter) isSplit(v *types.Var) bool {
	return v != nil && fe.pe.split[v]
}

func (fe *funcEmitter) splitNames(v *types.Var) (string, string) {
	n := fe.nameOf(v)
	return n + "$hi", n + "$lo"
}

// splitVar returns the split variable that e names, if it does.
func (fe *funcEmitter) splitVar(e ast.Expr) *types.Var {
	id, ok := unparen(e).(*ast.Ident)
	if !ok {
		return nil
	}
	v, ok := fe.info.Uses[id].(*types.Var)
	if !ok {
		v, _ = fe.info.Defs[id].(*types.Var)
	}
	if !fe.isSplit(v) {
		return nil
	}
	return v
}

// isPair reports whether e, an int64 or uint64, is computed on halves.
func (fe *funcEmitter) isPair(e ast.Expr) bool {
	if fe.pe.split == nil && fe.pe.pairs == nil {
		return false
	}
	for {
		if _, ok := fe.override[e]; ok || fe.info.Types[e].Value != nil {
			return false
		}
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
			continue
		case *ast.UnaryExpr:
			if x.Op == token.ADD {
				e = x.X
				continue
			}
		case *ast.Ident:
			return fe.splitVar(x) != nil
		}
		// Of a comparison or bits.Len64, only the operands are.
		return fe.pe.pairs[e] && isSplitType(fe.info.TypeOf(e))
	}
}

// splitRead returns a split variable as a BigInt.
func (fe *funcEmitter) splitRead(v *types.Var) string {
	hi, lo := fe.splitNames(v)
	return fe.materialize(hi, lo, v.Type())
}

func (fe *funcEmitter) materialize(hi, lo string, t types.Type) string {
	if u, ok := literalHalves(hi, lo); ok {
		if x := int64(u); intKindSigned(t) && x < 0 {
			return "(" + strconv.FormatInt(x, 10) + "n)"
		}
		return strconv.FormatUint(u, 10) + "n"
	}
	if intKindSigned(t) {
		return "$rt.pairI64(" + hi + ", " + lo + ")"
	}
	return "$rt.pairU64(" + hi + ", " + lo + ")"
}

// splitSetter returns the statement or expression that assigns the BigInt
// val to a split variable.
func (fe *funcEmitter) splitSetter(v *types.Var, val string) string {
	hi, lo := fe.splitNames(v)
	return lo + " = $rt.lo64(" + val + "), " + hi + " = $rt.hi64()"
}

// splitDecl returns the declarators of a split variable with the BigInt
// val.
func (fe *funcEmitter) splitDecl(v *types.Var, val string) string {
	hi, lo := fe.splitNames(v)
	if val == "0n" {
		return hi + ": number = 0, " + lo + ": number = 0"
	}
	return lo + ": number = $rt.lo64(" + val + "), " + hi + ": number = $rt.hi64()"
}

// splitParams declares the halves of the split parameters of l.
//
// pairs says which arrive as halves.
func (fe *funcEmitter) splitParams(l *ast.FieldList, pairs []bool) {
	if fe.pe.split == nil {
		return
	}
	i := 0
	eachParam(l, func(id *ast.Ident) {
		if id != nil && !(i < len(pairs) && pairs[i]) {
			if v, ok := fe.info.Defs[id].(*types.Var); ok && fe.isSplit(v) {
				fe.w.ln("let %s;", fe.splitDecl(v, fe.nameOf(v)))
			}
		}
		i++
	})
}

// splitStmt lowers a statement assigning a split variable, reporting
// whether s was one.
func (fe *funcEmitter) splitStmt(s ast.Stmt, m string) bool {
	if fe.pe.split == nil && fe.pe.pairs == nil {
		return false
	}
	switch s := s.(type) {
	case *ast.AssignStmt:
		if len(s.Lhs) == 2 && len(s.Rhs) == 1 && fe.pairAssign2(s, m) {
			return true
		}
		if len(s.Rhs) == 1 && fe.assignPairs(s.Tok, s.Lhs, s.Rhs[0], m) {
			return true
		}
		if len(s.Lhs) != len(s.Rhs) {
			return false
		}
		if len(s.Lhs) > 1 {
			return fe.splitParallel(s, m)
		}
		v := fe.splitVar(s.Lhs[0])
		if v == nil {
			return false
		}
		g := &pairGen{fe: fe}
		var hi, lo string
		switch s.Tok {
		case token.DEFINE, token.ASSIGN:
			hi, lo = g.value(s.Rhs[0], v.Type())
		default:
			vh, vl := fe.splitNames(v)
			hi, lo = g.operate(s.Tok, vh, vl, s.Rhs[0], v.Type(), m)
		}
		fe.splitSet(m, v, hi, lo, g, s.Tok == token.DEFINE && fe.info.Defs[unparen(s.Lhs[0]).(*ast.Ident)] != nil)
		return true
	case *ast.IncDecStmt:
		v := fe.splitVar(s.X)
		if v == nil {
			return false
		}
		g := &pairGen{fe: fe}
		vh, vl := fe.splitNames(v)
		bh, bl := "0", "1"
		if s.Tok == token.DEC {
			bh, bl = "-1", "-1"
		}
		hi, lo := g.binary(token.ADD, vh, vl, bh, bl)
		fe.splitSet(m, v, hi, lo, g, false)
		return true
	case *ast.DeclStmt:
		gd, ok := s.Decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.VAR || len(gd.Specs) != 1 {
			return false
		}
		vs := gd.Specs[0].(*ast.ValueSpec)
		if len(vs.Names) != 1 {
			var lhs []ast.Expr
			for _, id := range vs.Names {
				lhs = append(lhs, id)
			}
			return len(vs.Values) == 1 && fe.assignPairs(token.DEFINE, lhs, vs.Values[0], fe.mark(vs))
		}
		v := fe.splitVar(vs.Names[0])
		if v == nil {
			return false
		}
		g := &pairGen{fe: fe}
		hi, lo := "0", "0"
		if len(vs.Values) == 1 {
			hi, lo = g.value(vs.Values[0], v.Type())
		}
		fe.splitSet(fe.mark(vs), v, hi, lo, g, true)
		return true
	}
	return false
}

// operate returns the halves of x op= y for the assignment operator tok.
func (g *pairGen) operate(tok token.Token, xh, xl string, y ast.Expr, t types.Type, m string) (string, string) {
	op := opAssign[tok]
	switch op {
	case token.SHL, token.SHR:
		return g.shiftBy(op, xh, xl, y, t)
	case token.QUO, token.REM:
		yh, yl := g.value(y, t)
		return g.divide(op, xh, xl, yh, yl, t, m)
	}
	yh, yl := g.value(y, t)
	return g.binary(op, xh, xl, yh, yl)
}

// pairAssign2 lowers the assignment of the two results of bits.Mul64, Add64
// or Sub64, computed on halves, reporting whether s was one.
func (fe *funcEmitter) pairAssign2(s *ast.AssignStmt, m string) bool {
	call, ok := unparen(s.Rhs[0]).(*ast.CallExpr)
	if !ok || !fe.pe.pairs[call] || pairCall(fe.info, call) != pairTwo {
		return false
	}
	// The operands of the targets are evaluated before the call.
	var lvs [2]*lvalue
	for i, l := range s.Lhs {
		if _, ok := unparen(l).(*ast.Ident); !ok {
			lv := fe.lvalue(l, true)
			lvs[i] = &lv
		}
	}
	g := &pairGen{fe: fe}
	var args []string
	for i, a := range call.Args {
		h, l := g.expr(a)
		if i < 2 {
			args = append(args, h)
		}
		args = append(args, l) // of a carry, only the low half
	}
	name := strings.TrimSuffix(calledFunc(fe.info, call).Name(), "64")
	h1, l1 := g.result("$rt.pair" + name + "(" + strings.Join(args, ", ") + ")")
	var h2, l2 string
	if !isBlank(s.Lhs[1]) {
		h2, l2 = g.pure("$rt.hi2()"), g.pure("$rt.lo2()")
	}
	fe.w.ln("%s%s;", m, g.flush(h1, l1, h2, l2))
	for i, l := range s.Lhs {
		if isBlank(l) {
			continue
		}
		hi, lo := h1, l1
		if i == 1 {
			hi, lo = h2, l2
		}
		if v := fe.splitVar(l); v != nil {
			fe.splitSet("", v, hi, lo, &pairGen{fe: fe}, s.Tok == token.DEFINE && fe.info.Defs[unparen(l).(*ast.Ident)] != nil)
			continue
		}
		val := fe.convert(fe.materialize(hi, lo, types.Typ[types.Uint64]), types.Typ[types.Uint64], fe.lhsType(l, types.Typ[types.Uint64]))
		if lvs[i] != nil {
			fe.w.ln("%s;", lvs[i].set(val))
			continue
		}
		fe.assignOne(s.Tok, l, val, "")
	}
	return true
}

// splitParallel lowers a parallel assignment or definition of which some
// target is a split variable and every target a variable, reporting whether
// s was one.
func (fe *funcEmitter) splitParallel(s *ast.AssignStmt, m string) bool {
	some := false
	for _, l := range s.Lhs {
		if _, ok := unparen(l).(*ast.Ident); !ok {
			return false
		}
		some = some || !isBlank(l) && fe.splitVar(l) != nil
	}
	if !some {
		return false
	}
	type value struct{ hi, lo, big string }
	vals := make([]value, len(s.Lhs))
	for i, l := range s.Lhs {
		if v := fe.splitVar(l); v != nil && !isBlank(l) {
			g := &pairGen{fe: fe}
			hi, lo := g.value(s.Rhs[i], v.Type())
			// The value is computed before any target is assigned.
			hi, lo = g.held(hi), g.held(lo)
			if pre := g.flush(hi, lo); pre != "" {
				fe.w.ln("%s%s;", m, pre)
			}
			vals[i] = value{hi: hi, lo: lo}
			continue
		}
		vals[i] = value{big: fe.forceTmp(fe.valueOf(s.Rhs[i], fe.lhsType(l, fe.info.TypeOf(s.Rhs[i]))))}
	}
	for i, l := range s.Lhs {
		if vals[i].big != "" {
			fe.assignOne(s.Tok, l, vals[i].big, "")
			continue
		}
		v := fe.splitVar(l)
		define := s.Tok == token.DEFINE && fe.info.Defs[unparen(l).(*ast.Ident)] != nil
		fe.splitSet("", v, vals[i].hi, vals[i].lo, &pairGen{fe: fe}, define)
	}
	return true
}

// splitSet assigns (or with define, declares) a split variable. An
// assignment is one statement, which a for loop's post statement can be.
func (fe *funcEmitter) splitSet(m string, v *types.Var, hi, lo string, g *pairGen, define bool) {
	if define {
		fe.declare(v)
	}
	vh, vl := fe.splitNames(v)
	if define {
		// Declare the halves in place of the temporaries assigned last.
		var decls []string
		g.prune(hi, lo)
		for n := len(g.pre) - 1; n >= 0; n-- {
			t, to := g.pre[n], vh
			if t.name == lo {
				to = vl
			} else if t.name != hi {
				break
			}
			hi, lo = replaceIdent(hi, t.name, to), replaceIdent(lo, t.name, to)
			for i, d := range decls {
				decls[i] = replaceIdent(d, t.name, to)
			}
			decls = append([]string{to + ": number = " + t.val}, decls...)
			g.drop(t.name)
			g.pre = g.pre[:n]
		}
		if hi != vh {
			decls = append(decls, vh+": number = "+hi)
		}
		if lo != vl {
			decls = append(decls, vl+": number = "+lo)
		}
		decl := strings.Join(decls, ", ")
		if pre := g.flush(decl); pre != "" {
			fe.w.ln("%s%s;", m, pre)
			m = ""
		}
		fe.w.ln("%slet %s;", m, decl)
		return
	}
	hi, lo = g.forward(vl, hi, lo)
	lo, hi = g.forward(vh, lo, hi)
	var sets []string
	switch {
	case lo == vl && hi == vh: // x ^= 0
	case lo == vl:
		sets = []string{vh + " = " + hi}
	case hi == vh:
		sets = []string{vl + " = " + lo}
	case !mentions(hi, vl):
		// hi does not read the old low half: assign lo first.
		sets = []string{vl + " = " + lo, vh + " = " + hi}
	case !mentions(lo, vh):
		sets = []string{vh + " = " + hi, vl + " = " + lo}
	default:
		t := g.pure(lo)
		sets = []string{vh + " = " + hi, vl + " = " + t}
	}
	if pre := g.flush(append(sets, vh, vl)...); pre != "" {
		sets = append([]string{pre}, sets...)
	}
	fe.w.ln("%s%s;", m, strings.Join(sets, ", ")) // if empty, for the source position
}

// pairExpr lowers e, an expression that pairFlow chose to compute on
// halves, to its value: a BigInt, or the result of a comparison or a count.
func (fe *funcEmitter) pairExpr(e ast.Expr) string {
	g := &pairGen{fe: fe}
	switch x := e.(type) {
	case *ast.BinaryExpr:
		switch x.Op {
		case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
			return wrapPre2(g, g.compare(x))
		}
	case *ast.CallExpr:
		if pairCall(fe.info, x) == pairCount {
			return wrapPre2(g, g.count(x))
		}
	}
	hi, lo := g.expr(e)
	return wrapPre2(g, fe.materialize(hi, lo, fe.info.TypeOf(e)))
}

func wrapPre2(g *pairGen, s string) string { return wrapPre(g.flush(s), s) }

// pairNumber lowers T(x) for an x computed on halves and a T of more than 32
// bits whose values are JS numbers (see lowConversion for the others).
func (fe *funcEmitter) pairNumber(x ast.Expr, to types.Type) (string, bool) {
	if !fe.isPair(x) || !numberConversion(to) {
		return "", false
	}
	g := &pairGen{fe: fe}
	hi, lo := g.expr(x)
	if hi == "0" {
		return wrapPre2(g, "("+lo+" >>> 0)"), true
	}
	signed := intKindSigned(to)
	if under(to).(*types.Basic).Info()&types.IsFloat != 0 {
		signed = intKindSigned(fe.info.TypeOf(x))
	}
	// One rounding of an exact sum, as Number(BigInt) rounds.
	hi, lo = g.simple(hi), g.simple(lo)
	if !signed {
		hi = "(" + hi + " >>> 0)"
	}
	return wrapPre2(g, "("+hi+" * 4294967296 + ("+lo+" >>> 0))"), true
}

// pairGen lowers expressions to their halves: JS expressions of int32
// values. Intermediate values go into hoisted temporaries assigned by the
// comma expressions in pre, which must run before the halves are read.
type pairGen struct {
	fe  *funcEmitter
	pre []pairTemp
}

type pairTemp struct {
	name, val string // name is "" if only the effects of val are needed
	pure      bool   // evaluating val has no effect
	load      bool   // val is part of the code that uses it (see load)
}

// temp returns a temporary holding s, the value of an expression of the
// program.
func (g *pairGen) temp(s string) string {
	t := g.fe.declareName("$p")
	g.fe.temps = append(g.fe.temps, t)
	g.pre = append(g.pre, pairTemp{name: t, val: s})
	return t
}

// pure returns a temporary holding s, computed from halves.
func (g *pairGen) pure(s string) string {
	t := g.temp(s)
	g.pre[len(g.pre)-1].pure = true
	return t
}

// simple returns s, a half, or a temporary holding it, so that it can be
// repeated.
func (g *pairGen) simple(s string) string {
	if jsIdent.MatchString(s) || intLiteral(s) {
		return s
	}
	return g.pure(s)
}

// held is a literal or temporary with the value the half s has now.
func (g *pairGen) held(s string) string {
	if intLiteral(s) {
		return s
	}
	return g.pure(s)
}

// once returns s, the value of an expression of the program, or a
// temporary holding it, so that it can be repeated.
func (g *pairGen) once(s string) string {
	if jsIdent.MatchString(s) || intLiteral(s) {
		return s
	}
	return g.temp(s)
}

// load returns s, the value of the expression e of the program, to be used
// at most once. It may panic, so code that evaluates it conditionally takes
// it from always.
func (g *pairGen) load(e ast.Expr, s string) string {
	if jsIdent.MatchString(s) || intLiteral(s) {
		return s
	}
	calls := false
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			calls = calls || !g.fe.info.Types[n.Fun].IsType()
		case *ast.UnaryExpr:
			calls = calls || n.Op == token.ARROW
		}
		return !calls
	})
	if calls {
		return g.temp(s) // before the calls that follow
	}
	if !strings.HasPrefix(s, "(") || closesAt(s, 0) != len(s)-1 {
		s = "(" + s + ")"
	}
	g.pre = append(g.pre, pairTemp{val: s, load: true})
	return s
}

// always returns the half s, or a temporary if s has a load, so that it need
// not be evaluated.
func (g *pairGen) always(s string) string {
	for _, t := range g.pre {
		if t.load && strings.Contains(s, t.val) {
			return g.pure(s)
		}
	}
	return s
}

// prune drops the temporaries that neither the code in uses nor an effect
// needs.
func (g *pairGen) prune(uses ...string) {
	var pre []pairTemp
	for _, t := range slices.Backward(g.pre) {
		if t.load { // evaluated where it is used, or here
			if slices.ContainsFunc(uses, func(s string) bool { return strings.Contains(s, t.val) }) {
				continue
			}
		} else if t.name != "" && !slices.ContainsFunc(uses, func(s string) bool { return mentions(s, t.name) }) {
			g.drop(t.name)
			if t.pure {
				continue
			}
			t.name = ""
		}
		uses = append(uses, t.val)
		pre = append(pre, t)
	}
	slices.Reverse(pre)
	g.pre = pre
}

// flush returns the comma expression that assigns the temporaries, for the
// code in uses.
func (g *pairGen) flush(uses ...string) string {
	g.prune(uses...)
	out := make([]string, len(g.pre))
	for i, t := range g.pre {
		out[i] = t.val
		if t.name != "" {
			out[i] = t.name + " = " + t.val
		}
	}
	g.pre = nil
	return strings.Join(out, ", ")
}

// drop removes the declaration of a temporary.
func (g *pairGen) drop(name string) {
	if i := slices.Index(g.fe.temps, name); i >= 0 {
		g.fe.temps = slices.Delete(g.fe.temps, i, i+1)
	}
}

// forward assigns val, the new value of the half to, to it directly if val
// is a temporary, returning the other half's value and val.
func (g *pairGen) forward(to, other, val string) (string, string) {
	i := slices.IndexFunc(g.pre, func(t pairTemp) bool { return t.name == val })
	if i < 0 || mentions(other, to) {
		return other, val
	}
	for _, t := range g.pre[i+1:] {
		if !t.pure || t.name == to || mentions(t.val, to) {
			return other, val
		}
	}
	g.drop(val)
	g.pre[i].name = to
	for j := range g.pre[i+1:] {
		g.pre[i+1+j].val = replaceIdent(g.pre[i+1+j].val, val, to)
	}
	return replaceIdent(other, val, to), to
}

// replaceIdent replaces the identifier name in s, JS code.
func replaceIdent(s, name, by string) string {
	var b strings.Builder
	for i := 0; ; {
		j := strings.Index(s[i:], name)
		if j < 0 {
			b.WriteString(s[i:])
			return b.String()
		}
		j += i
		end := j + len(name)
		b.WriteString(s[i:j])
		if (j == 0 || !isIdentByte(s[j-1])) && (end == len(s) || !isIdentByte(s[end])) {
			b.WriteString(by)
		} else {
			b.WriteString(name)
		}
		i = end
	}
}

func intLiteral(s string) bool {
	_, err := strconv.ParseInt(s, 10, 64)
	return err == nil
}

// value lowers e for assignment to a split variable of type t.
func (g *pairGen) value(e ast.Expr, t types.Type) (string, string) {
	if g.fe.info.Types[e].Value != nil || g.fe.isPair(e) {
		return g.expr(e)
	}
	return g.fromBig(g.fe.valueOf(e, t))
}

func (g *pairGen) fromBig(s string) (string, string) {
	lo := g.temp("$rt.lo64(" + s + ")")
	return g.pure("$rt.hi64()"), lo
}

// result returns the halves of a runtime function that returns a pair.
func (g *pairGen) result(call string) (string, string) {
	lo := g.temp(call)
	return g.pure("$rt.hi64()"), lo
}

// constHalves returns the halves of an integer constant as int32 literals.
func constHalves(v constant.Value) (string, string) {
	x, _ := new(big.Int).SetString(constant.ToInt(v).ExactString(), 10)
	m := new(big.Int).Lsh(big.NewInt(1), 64)
	x.Mod(x, m) // two's complement of negative values
	return halvesOf(x.Uint64())
}

func halvesOf(u uint64) (string, string) {
	return strconv.Itoa(int(int32(uint32(u >> 32)))), strconv.Itoa(int(int32(uint32(u))))
}

// literalHalves returns the value of two halves that are literals.
func literalHalves(hi, lo string) (uint64, bool) {
	h, err1 := strconv.ParseInt(hi, 10, 32)
	l, err2 := strconv.ParseInt(lo, 10, 32)
	return uint64(uint32(h))<<32 | uint64(uint32(l)), err1 == nil && err2 == nil
}

func (g *pairGen) expr(e ast.Expr) (string, string) {
	info := g.fe.info
	if s, ok := g.fe.override[e]; ok {
		return g.fromBig(s)
	}
	if tv := info.Types[e]; tv.Value != nil {
		return constHalves(tv.Value)
	}
	if !g.fe.isPair(e) {
		return g.fromBig(g.fe.expr(e))
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return g.expr(x.X)
	case *ast.Ident:
		return g.fe.splitNames(g.fe.splitVar(x))
	case *ast.CallExpr:
		switch pairCall(info, x) {
		case pairConv:
			return g.convert(x.Args[0])
		case pairBits:
			return g.bits(x)
		case pairMinMax:
			return g.minMax(x)
		case pairNone:
			return g.result(g.call(x, g.fe.callSig(x)))
		}
	case *ast.UnaryExpr:
		h, l := g.expr(x.X)
		switch x.Op {
		case token.SUB:
			return g.binary(token.SUB, "0", "0", h, l)
		case token.XOR:
			return "(~" + h + ")", "(~" + l + ")"
		}
		return h, l
	case *ast.BinaryExpr:
		t := info.TypeOf(x)
		ah, al := g.expr(x.X)
		switch x.Op {
		case token.SHL, token.SHR:
			return g.shiftBy(x.Op, ah, al, x.Y, t)
		case token.QUO, token.REM:
			bh, bl := g.expr(x.Y)
			return g.divide(x.Op, ah, al, bh, bl, t, g.fe.mark(x))
		}
		bh, bl := g.expr(x.Y)
		return g.binary(x.Op, ah, al, bh, bl)
	}
	g.fe.errorf(e.Pos(), "internal: %s is not an expression on halves", types.ExprString(e))
	return "0", "0"
}

// convert lowers a conversion of arg, of an integer type, to int64 or
// uint64.
func (g *pairGen) convert(arg ast.Expr) (string, string) {
	at := g.fe.info.TypeOf(arg)
	if isSplitType(at) {
		return g.expr(arg)
	}
	fi, _ := intKind(at)
	if fi.bits == 32 && !fi.signed {
		return "0", g.load(arg, g.fe.low(arg).int32())
	}
	t := g.fe.expr(arg)
	switch {
	case fi.bits < 32 && !fi.signed:
		return "0", g.load(arg, t)
	case fi.bits <= 32 && fi.signed:
		t = g.once(t)
		return "(" + t + " >> 31)", t
	}
	// int, uint, uintptr: exact numbers below 2^53.
	t = g.once(t)
	return "$rt.intHi(" + t + ")", "(" + t + " | 0)"
}

// bits lowers a function of math or math/bits whose result is a uint64.
func (g *pairGen) bits(x *ast.CallExpr) (string, string) {
	name := calledFunc(g.fe.info, x).Name()
	if name == "Float64bits" {
		return g.result("$rt.float64Lo(" + g.fe.expr(x.Args[0]) + ")")
	}
	h, l := g.expr(x.Args[0])
	if name == "ReverseBytes64" {
		return "$rt.bswap32(" + l + ")", "$rt.bswap32(" + h + ")"
	}
	// RotateLeft64
	tv := g.fe.info.Types[x.Args[1]]
	if tv.Value == nil {
		return g.result("$rt.pairRotl(" + h + ", " + l + ", " + g.fe.expr(x.Args[1]) + ")")
	}
	k, _ := constant.Int64Val(constant.ToInt(tv.Value))
	return g.rotate(h, l, int(k&63))
}

func (g *pairGen) rotate(h, l string, k int) (string, string) {
	h, l = g.simple(h), g.simple(l)
	if k >= 32 {
		h, l, k = l, h, k-32
	}
	if k == 0 {
		return h, l
	}
	return orHalves(shiftHalf(h, "<<", k), shiftHalf(l, ">>>", 32-k)), orHalves(shiftHalf(l, "<<", k), shiftHalf(h, ">>>", 32-k))
}

// count lowers a function of math or math/bits of a uint64 whose result is
// an int or float64.
func (g *pairGen) count(x *ast.CallExpr) string {
	h, l := g.expr(x.Args[0])
	switch name := calledFunc(g.fe.info, x).Name(); name {
	case "Float64frombits":
		return "$rt.float64Of(" + h + ", " + l + ")"
	case "TrailingZeros64":
		return "$rt.pairCtz(" + h + ", " + l + ")"
	case "OnesCount64":
		return "$rt.pairOnes(" + h + ", " + l + ")"
	default:
		h, l = g.simple(h), g.always(l)
		if name == "Len64" {
			return "(" + h + " !== 0 ? 64 - Math.clz32(" + h + ") : 32 - Math.clz32(" + l + "))"
		}
		return "(" + h + " !== 0 ? Math.clz32(" + h + ") : 32 + Math.clz32(" + l + "))" // LeadingZeros64
	}
}

// minMax lowers min and max of int64s or uint64s.
func (g *pairGen) minMax(x *ast.CallExpr) (string, string) {
	signed := intKindSigned(g.fe.info.TypeOf(x))
	op := token.LSS
	if unparen(x.Fun).(*ast.Ident).Name == "max" {
		op = token.GTR
	}
	h, l := g.expr(x.Args[0])
	for _, a := range x.Args[1:] {
		h, l = g.simple(h), g.simple(l)
		bh, bl := g.expr(a)
		bh, bl = g.simple(bh), g.simple(bl)
		c := g.pure(g.less(op, bh, bl, h, l, signed))
		h, l = "("+c+" ? "+bh+" : "+h+")", "("+c+" ? "+bl+" : "+l+")"
	}
	return h, l
}

// compare lowers a comparison of int64s or uint64s.
func (g *pairGen) compare(x *ast.BinaryExpr) string {
	ah, al := g.expr(x.X)
	bh, bl := g.expr(x.Y)
	switch x.Op {
	case token.EQL, token.NEQ:
		if ah == "0" && al == "0" {
			ah, al, bh, bl = bh, bl, ah, al
		}
		if bh == "0" && bl == "0" {
			if al == "0" {
				return "(" + ah + " " + x.Op.String() + "= 0)"
			}
			if ah == "0" {
				return "(" + al + " " + x.Op.String() + "= 0)"
			}
			return "((" + ah + " | " + al + ") " + x.Op.String() + "= 0)"
		}
		if ah == bh && intLiteral(ah) {
			return "(" + al + " " + x.Op.String() + "= " + bl + ")"
		}
		ah, bh = g.always(ah), g.always(bh)
		if x.Op == token.EQL {
			return "(" + al + " === " + bl + " && " + ah + " === " + bh + ")"
		}
		return "(" + al + " !== " + bl + " || " + ah + " !== " + bh + ")"
	}
	return g.less(x.Op, ah, al, bh, bl, intKindSigned(g.fe.info.TypeOf(x.X)))
}

// less lowers a op b for an ordering operator.
func (g *pairGen) less(op token.Token, ah, al, bh, bl string, signed bool) string {
	if signed && bh == "0" && bl == "0" && (op == token.LSS || op == token.GEQ) {
		return "(" + ah + " " + op.String() + " 0)" // the sign
	}
	unsigned := func(s string) string {
		if n, err := strconv.ParseInt(s, 10, 32); err == nil {
			return strconv.FormatUint(uint64(uint32(n)), 10)
		}
		return "(" + s + " >>> 0)"
	}
	if ah != bh || !intLiteral(ah) {
		al, bl = g.always(al), g.always(bl)
	}
	low := unsigned(al) + " " + op.String() + " " + unsigned(bl)
	if ah == bh && intLiteral(ah) {
		return "(" + low + ")"
	}
	ah, bh = g.simple(ah), g.simple(bh)
	strict := token.LSS
	if op == token.GTR || op == token.GEQ {
		strict = token.GTR
	}
	high := ah + " " + strict.String() + " " + bh
	if !signed {
		high = unsigned(ah) + " " + strict.String() + " " + unsigned(bh)
	}
	return "(" + high + " || " + ah + " === " + bh + " && " + low + ")"
}

// binary lowers a op b on halves for the operators + - * & | ^ &^.
func (g *pairGen) binary(op token.Token, ah, al, bh, bl string) (string, string) {
	half := func(a, b string) string {
		switch {
		case b == "0" && op != token.AND:
			return a // a | 0, a ^ 0, a &^ 0
		case b == "0" || a == "0":
			if op == token.AND || op == token.AND_NOT && a == "0" {
				return "0"
			}
			return b // 0 | b, 0 ^ b
		case b == "-1" && op == token.AND:
			return a
		case a == "-1" && op == token.AND:
			return b
		}
		if op == token.AND_NOT {
			return "(" + a + " & ~" + b + ")"
		}
		return "(" + a + " " + op.String() + " " + b + ")"
	}
	switch op {
	case token.AND, token.OR, token.XOR, token.AND_NOT:
		return half(ah, bh), half(al, bl)
	case token.SUB:
		if c, ok := literalHalves(bh, bl); ok {
			bh, bl = halvesOf(-c)
			return g.binary(token.ADD, ah, al, bh, bl)
		}
		if bl == "0" { // b << 32
			return "((" + ah + " - " + bh + ") | 0)", al
		}
		if ah == "0" && al == "0" { // -b
			bl = g.simple(bl)
			return "((~" + bh + " + (" + bl + " === 0 ? 1 : 0)) | 0)", "(-" + bl + " | 0)"
		}
		ah, bh, al, bl = g.simple(ah), g.simple(bh), g.simple(al), g.simple(bl)
		l := g.pure("(" + al + " - " + bl + ") | 0")
		// The borrow is the high bit of ~a & b | (~a | b) & (a - b).
		return "((" + ah + " - " + bh + " - ((~" + al + " & " + bl + " | (~" + al + " | " + bl + ") & " + l + ") >>> 31)) | 0)", l
	case token.ADD:
		if intLiteral(al) && !intLiteral(bl) {
			ah, al, bh, bl = bh, bl, ah, al
		}
		if al == "0" {
			ah, al, bh, bl = bh, bl, ah, al
		}
		if bl == "0" { // no carry
			switch {
			case bh == "0":
				return ah, al
			case ah == "0":
				return bh, al
			}
			return "((" + ah + " + " + bh + ") | 0)", al
		}
		ah, al, bh, bl = g.simple(ah), g.simple(al), g.simple(bh), g.simple(bl)
		l := g.pure("(" + al + " + " + bl + ") | 0")
		// The carry is the high bit of a & b | (a | b) & ~(a + b).
		carry := "(" + al + " & " + bl + " | (" + al + " | " + bl + ") & ~" + l + ")"
		if n, err := strconv.ParseInt(bl, 10, 32); err == nil {
			carry = "(" + al + " & ~" + l + ")"
			if n < 0 {
				carry = "(" + al + " | ~" + l + ")"
			}
		}
		h := ah + " + "
		if bh != "0" {
			h += bh + " + "
		}
		return "((" + h + "(" + carry + " >>> 31)) | 0)", l
	case token.MUL:
		return g.mul(ah, al, bh, bl)
	}
	g.fe.errorf(token.NoPos, "internal: operator %s on split halves", op)
	return "0", "0"
}

// mul lowers a * b mod 2^64: lo is the low 32 bits of al * bl; hi adds the
// high 32 bits of al * bl (from products of 16-bit halves, which are below
// 2^32) and the low 32 bits of ah * bl and al * bh.
func (g *pairGen) mul(ah, al, bh, bl string) (string, string) {
	if _, ok := literalHalves(ah, al); ok { // a constant factor on the left
		ah, al, bh, bl = bh, bl, ah, al
	}
	if al == "0" { // a << 32
		return "Math.imul(" + ah + ", " + bl + ")", "0"
	}
	if bl == "0" {
		return "Math.imul(" + al + ", " + bh + ")", "0"
	}
	al = g.simple(al)
	var mh string
	if c, ok := literalHalves(bh, bl); ok {
		if c&(c-1) == 0 && c != 0 {
			return g.shift(token.SHL, ah, al, bits.TrailingZeros64(c), false)
		}
		switch lu := uint32(c); {
		case lu < 1<<16:
			mh = fmt.Sprintf("((((%s >>> 16) * %d) + (((%s & 65535) * %d) >>> 16)) >>> 16)", al, lu, al, lu)
		default:
			b0, b1 := lu&0xffff, lu>>16
			t := g.pure(fmt.Sprintf("(Math.imul(%s >>> 16, %d) + (Math.imul(%s & 65535, %d) >>> 16)) | 0", al, b0, al, b0))
			w := g.pure(fmt.Sprintf("((%s & 65535) + Math.imul(%s & 65535, %d)) | 0", t, al, b1))
			mh = fmt.Sprintf("Math.imul(%s >>> 16, %d) + (%s >>> 16) + (%s >>> 16)", al, b1, t, w)
		}
	} else {
		bl = g.simple(bl)
		mh = "$rt.mulHi(" + al + ", " + bl + ")"
	}
	hi := mh
	if ah != "0" {
		hi += " + Math.imul(" + ah + ", " + bl + ")"
	}
	if bh != "0" {
		hi += " + Math.imul(" + al + ", " + bh + ")"
	}
	return "((" + hi + ") | 0)", "Math.imul(" + al + ", " + bl + ")"
}

// divide lowers a / b and a % b of type t. m marks the position a division
// by zero panics at.
func (g *pairGen) divide(op token.Token, ah, al, bh, bl string, t types.Type, m string) (string, string) {
	signed := intKindSigned(t)
	if c, ok := literalHalves(bh, bl); ok && !signed && c != 0 && c&(c-1) == 0 {
		if op == token.QUO {
			return g.shift(token.SHR, ah, al, bits.TrailingZeros64(c), false)
		}
		mh, ml := halvesOf(c - 1)
		return g.binary(token.AND, ah, al, mh, ml)
	}
	name := "Div"
	if op == token.REM {
		name = "Rem"
	}
	if signed {
		name += "S"
	} else {
		name += "U"
	}
	call := m + "$rt.pair" + name + "(" + ah + ", " + al + ", " + bh + ", " + bl + ")"
	if op == token.REM && bh == "0" && intLiteral(bl) {
		// The remainder fits in the low half.
		if !signed {
			return "0", g.temp(call)
		}
		if !strings.HasPrefix(bl, "-") {
			lo := g.temp(call)
			return "(" + lo + " >> 31)", lo
		}
	}
	return g.result(call)
}

// shiftBy lowers a << n and a >> n for an a of type t.
func (g *pairGen) shiftBy(op token.Token, ah, al string, n ast.Expr, t types.Type) (string, string) {
	if tv := g.fe.info.Types[n]; tv.Value != nil {
		return g.shift(op, ah, al, shiftConst(tv.Value), intKindSigned(t))
	}
	name := "Shl"
	if op == token.SHR {
		name = "Shr"
		if intKindSigned(t) {
			name = "Sar"
		}
	}
	return g.result("$rt.pair" + name + "(" + ah + ", " + al + ", " + g.fe.shiftCount(n) + ")")
}

func shiftConst(v constant.Value) int {
	n, ok := constant.Uint64Val(constant.ToInt(v))
	if !ok || n > 64 {
		return 64
	}
	return int(n)
}

// shift lowers a << k or a >> k for a constant k.
func (g *pairGen) shift(op token.Token, ah, al string, k int, signed bool) (string, string) {
	if k == 0 {
		return ah, al
	}
	if op == token.SHL {
		switch {
		case k >= 64:
			return "0", "0"
		case k < 32:
			al = g.simple(al)
			return orHalves(shiftHalf(ah, "<<", k), shiftHalf(al, ">>>", 32-k)), shiftHalf(al, "<<", k)
		}
		return shiftHalf(al, "<<", k-32), "0"
	}
	shr := ">>>"
	sign := "0" // the high half when k >= 32
	if signed {
		shr = ">>"
		ah = g.simple(ah)
		sign = shiftHalf(ah, ">>", 31)
	}
	switch {
	case k >= 64:
		return sign, sign
	case k < 32:
		ah = g.simple(ah)
		return shiftHalf(ah, shr, k), orHalves(shiftHalf(al, ">>>", k), shiftHalf(ah, "<<", 32-k))
	}
	return sign, shiftHalf(ah, shr, k-32)
}

// shiftHalf lowers a shift of a half by a constant below 32.
func shiftHalf(a, op string, k int) string {
	if k == 0 {
		return a
	}
	if n, err := strconv.ParseInt(a, 10, 32); err == nil {
		x := int32(n)
		switch op {
		case "<<":
			x <<= k
		case ">>":
			x >>= k
		default:
			x = int32(uint32(x) >> k)
		}
		return strconv.Itoa(int(x))
	}
	return "(" + a + " " + op + " " + strconv.Itoa(k) + ")"
}

func orHalves(a, b string) string {
	switch {
	case a == "0":
		return b
	case b == "0":
		return a
	}
	return "(" + a + " | " + b + ")"
}

// rangePair lowers a range loop over an int64 or uint64 whose variable v is
// split: the loop counts on halves.
func (fe *funcEmitter) rangePair(s *ast.RangeStmt, v *types.Var, start string) {
	g := &pairGen{fe: fe}
	nh, nl := g.value(s.X, v.Type())
	nh, nl = g.held(nh), g.held(nl)
	if pre := g.flush(nh, nl); pre != "" {
		fe.w.ln("%s%s;", fe.mark(s), pre)
	}
	// The counter is a temporary: the body may assign v.
	h, l := fe.tmp(), fe.tmp()
	g = &pairGen{fe: fe}
	less := g.less(token.LSS, h, l, nh, nl, intKindSigned(v.Type()))
	fe.w.ln("%sfor (let %s = 0, %s = 0; %s; %s = (%s + 1) | 0, %s = (%s + (%s === 0 ? 1 : 0)) | 0) {", start, h, l, less, l, l, h, h, l)
	fe.w.indent++
	fe.declare(v)
	vh, vl := fe.splitNames(v)
	fe.w.ln("let %s: number = %s, %s: number = %s;", vh, h, vl, l)
	fe.stmts(s.Body.List)
	fe.w.indent--
	fe.w.ln("}")
}
