package lower

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"math"
	"math/bits"
	"os"
	"strconv"
)

// Arithmetic on integers of at most 32 bits.
//
// A uint32 is a JS number from 0 to 2^32-1, but JS computes &, |, ^, << and
// Math.imul on int32 values, and a number of 2^31 or more is not one:
// engines keep it as a float64, JavaScriptCore above all. A hash function
// written as `x >>> 0` after each operation therefore converts between the
// two at every step, 5 to 25 times slower than on int32 values alone.
//
// Two things avoid the conversions:
//
//   - An expression is computed modulo 2^32: the operands of + - * & | ^ &^
//     and of shifts by a count need only be congruent to their Go values
//     (see low), so only the result of the whole expression is brought into
//     the range of its type, and only if it can be outside it. The operands
//     of narrower types are computed modulo 2^8 and 2^16 the same way.
//   - A local uint32 variable or parameter that is mostly used in such
//     expressions is held as the int32 with the same bits, x | 0 instead of
//     x >>> 0 (int32Vars). Where the value itself is needed (an index, a
//     comparison, a call argument, a store into memory, a return value), it
//     is x >>> 0.
//
// GOESM_INT32=off holds no variable as an int32 and GOESM_INT32=all holds
// every candidate, whatever it pays, which tests use to exercise the
// lowering on all code.
var (
	int32Off = os.Getenv("GOESM_INT32") == "off"
	int32All = os.Getenv("GOESM_INT32") == "all"
)

// span is a range of integers, inclusive.
type span struct{ lo, hi float64 }

var (
	int32Span  = span{math.MinInt32, math.MaxInt32}
	uint32Span = span{0, math.MaxUint32}
	anySpan    = span{math.Inf(-1), math.Inf(1)}
)

func (r span) in(s span) bool { return r.lo >= s.lo && r.hi <= s.hi }

// intSpan returns the values of the integer type ii describes. An int, uint
// or uintptr is any JS integer, since they do not wrap.
func intSpan(ii intInfo) span {
	switch {
	case ii.bits > 32:
		return anySpan
	case ii.signed:
		return span{-math.Ldexp(1, ii.bits-1), math.Ldexp(1, ii.bits-1) - 1}
	}
	return span{0, math.Ldexp(1, ii.bits) - 1}
}

// low is a JS number that is congruent to a Go integer of at most 32 bits
// modulo 2 to the number of its bits, with the range the number is in. It is
// the Go integer itself if that range lies in the type's.
type low struct {
	s string
	span
}

// smallInt reports whether t is an integer type of at most 32 bits.
func smallInt(t types.Type) (intInfo, bool) {
	if t == nil || isTypeParam(t) {
		return intInfo{}, false
	}
	ii, ok := intKind(t)
	return ii, ok && ii.bits <= 32
}

// exact returns the Go integer of type ii that x is congruent to.
func (x low) exact(ii intInfo) string {
	if x.in(intSpan(ii)) {
		return x.s
	}
	return wrap(x.s, ii)
}

// int32 returns the int32 value congruent to x modulo 2^32.
func (x low) int32() string {
	if x.in(int32Span) {
		return x.s
	}
	return "(" + x.s + " | 0)"
}

// addend returns x as an operand of + or -, whose result must stay exact.
func (x low) addend() low {
	if x.lo < -1<<51 || x.hi > 1<<51 {
		return low{x.int32(), int32Span}
	}
	return x
}

// lowConst is the constant v of a type of at most 32 bits: 2^31 and more as
// the negative int32 with the same bits.
func lowConst(v constant.Value) (low, bool) {
	i, ok := constant.Int64Val(constant.ToInt(v))
	if !ok {
		return low{}, false
	}
	if i > math.MaxInt32 {
		i -= 1 << 32
	}
	s := strconv.FormatInt(i, 10)
	if i < 0 {
		s = "(" + s + ")"
	}
	return low{s, span{float64(i), float64(i)}}, true
}

// low lowers e, of an integer type of at most 32 bits, to a number congruent
// to it.
func (fe *funcEmitter) low(e ast.Expr) low {
	ii, _ := smallInt(fe.info.TypeOf(e))
	if _, ok := fe.override[e]; ok {
		return low{fe.expr(e), intSpan(ii)}
	}
	if tv, ok := fe.info.Types[e]; ok && tv.Value != nil {
		if l, ok := lowConst(tv.Value); ok {
			return l
		}
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return fe.low(x.X)
	case *ast.Ident:
		if v, ok := fe.info.Uses[x].(*types.Var); ok && fe.isInt32(v) {
			return low{fe.nameOf(v), int32Span}
		}
	case *ast.UnaryExpr:
		if l, ok := fe.lowUnary(x); ok {
			return l
		}
	case *ast.BinaryExpr:
		if l, ok := fe.lowBinary(x); ok {
			return l
		}
	case *ast.CallExpr:
		if tv, ok := fe.info.Types[x.Fun]; ok && tv.IsType() {
			if l, ok := fe.lowConversion(x); ok {
				return l
			}
		} else if l, ok := fe.lowRotate(x); ok {
			return l
		}
	}
	return low{fe.expr(e), intSpan(ii)}
}

// lowUnary lowers -x and ^x of integers of at most 32 bits.
func (fe *funcEmitter) lowUnary(e *ast.UnaryExpr) (low, bool) {
	if _, ok := smallInt(fe.info.TypeOf(e)); !ok {
		return low{}, false
	}
	switch e.Op {
	case token.ADD:
		return fe.low(e.X), true
	case token.SUB:
		x := fe.low(e.X).addend()
		return low{"(0 - " + x.s + ")", span{-x.hi, -x.lo}}, true // not -x, which can be -0
	case token.XOR:
		x := fe.low(e.X)
		return low{"(~" + x.s + ")", notSpan(x.span)}, true
	}
	return low{}, false
}

func notSpan(r span) span {
	if r.in(int32Span) {
		return span{-r.hi - 1, -r.lo - 1}
	}
	return int32Span
}

// lowBinary lowers the operators on integers of at most 32 bits whose
// result modulo 2^32 depends only on the operands modulo 2^32.
func (fe *funcEmitter) lowBinary(e *ast.BinaryExpr) (low, bool) {
	ii, ok := smallInt(fe.info.TypeOf(e))
	if !ok {
		return low{}, false
	}
	switch e.Op {
	case token.ADD, token.SUB, token.MUL, token.AND, token.OR, token.XOR, token.AND_NOT:
		x := fe.low(e.X)
		return lowOp(e.Op, x, fe.low(e.Y)), true
	case token.SHL, token.SHR:
		return fe.lowShift(e.Op, fe.low(e.X), e.Y, ii), true
	}
	return low{}, false
}

// lowOp is x op y for an operator lowBinary lowers, other than a shift.
func lowOp(op token.Token, x, y low) low {
	r := opSpan(op, x.span, y.span)
	switch op {
	case token.ADD, token.SUB:
		x, y = x.addend(), y.addend()
		return low{"(" + x.s + " " + op.String() + " " + y.s + ")", r}
	case token.MUL:
		return low{"Math.imul(" + x.s + ", " + y.s + ")", r}
	case token.AND_NOT:
		return low{"(" + x.s + " & ~" + y.s + ")", r}
	}
	return low{"(" + x.s + " " + op.String() + " " + y.s + ")", r}
}

// opSpan is the range of lowOp's result for operands in the ranges x and y.
func opSpan(op token.Token, x, y span) span {
	small := span{0, math.MaxInt32} // the operands JS reads as they are, with no sign bit
	switch op {
	case token.ADD, token.SUB:
		x, y = low{span: x}.addend().span, low{span: y}.addend().span
		if op == token.SUB {
			y = span{-y.hi, -y.lo}
		}
		return span{x.lo + y.lo, x.hi + y.hi}
	case token.AND:
		switch {
		case x.in(small) && y.in(small):
			return span{0, min(x.hi, y.hi)}
		case x.in(small):
			return span{0, x.hi}
		case y.in(small):
			return span{0, y.hi}
		}
	case token.OR, token.XOR:
		if x.in(small) && y.in(small) {
			return span{0, math.Ldexp(1, bits.Len32(uint32(max(x.hi, y.hi)))) - 1}
		}
	case token.AND_NOT:
		if x.in(small) {
			return span{0, x.hi}
		}
	}
	return int32Span
}

// lowShift is x op count for a shift of a value of type ii.
func (fe *funcEmitter) lowShift(op token.Token, x low, count ast.Expr, ii intInfo) low {
	if op == token.SHR && ii.bits < 32 {
		x.s = x.exact(ii) // the bits above the type's come down
		if !x.in(intSpan(ii)) {
			x.span = intSpan(ii)
		}
	}
	n, below := fe.countSpan(count)
	c := fe.shiftCount(count)
	if !below {
		// The count can be 32 or more, or negative.
		if op == token.SHL {
			return low{"$rt.shl32(" + x.s + ", " + c + ")", int32Span}
		}
		return low{fmt.Sprintf("$rt.shr32(%s, %s, %v)", x.s, c, ii.signed), intSpan(ii)}
	}
	r := shiftSpan(op, x.span, n, ii.signed)
	js := op.String()
	if op == token.SHR && !ii.signed {
		js = ">>>"
	}
	return low{"(" + x.s + " " + js + " " + c + ")", r}
}

// shiftSpan is the range of a shift of a value in the range x by a count in
// the range n, from 0 to 31.
func shiftSpan(op token.Token, x, n span, signed bool) span {
	if op == token.SHL {
		if x.lo >= 0 && x.hi*math.Ldexp(1, int(n.hi)) <= math.MaxInt32 {
			return span{x.lo, x.hi * math.Ldexp(1, int(n.hi))}
		}
		return int32Span
	}
	down := func(v, n float64) float64 { return math.Floor(math.Ldexp(v, -int(n))) }
	if signed {
		if !x.in(int32Span) {
			x = int32Span
		}
		return span{min(down(x.lo, n.lo), down(x.lo, n.hi)), max(down(x.hi, n.lo), down(x.hi, n.hi))}
	}
	if !x.in(uint32Span) {
		x = uint32Span
	}
	return span{down(x.lo, n.hi), down(x.hi, n.lo)}
}

// countSpan returns the range of a shift count, and whether it is known to
// lie between 0 and 31, the counts of JS's operators.
func (fe *funcEmitter) countSpan(count ast.Expr) (span, bool) {
	r := intRange(fe.info, count)
	return r, r.in(span{0, 31})
}

// intRange returns the range of the integer expression e that its type, a
// constant mask or a constant modulus gives.
func intRange(info *types.Info, e ast.Expr) span {
	if tv, ok := info.Types[e]; ok && tv.Value != nil {
		v, _ := constant.Float64Val(constant.ToFloat(tv.Value))
		return span{v, v}
	}
	t := info.TypeOf(e)
	if isTypeParam(t) {
		return anySpan
	}
	ii, ok := intKind(t)
	if !ok {
		return anySpan
	}
	r := intSpan(ii)
	switch x := e.(type) {
	case *ast.ParenExpr:
		return intRange(info, x.X)
	case *ast.CallExpr:
		if tv, ok := info.Types[x.Fun]; ok && tv.IsType() && len(x.Args) == 1 {
			if a := intRange(info, x.Args[0]); a.in(r) && !math.IsInf(a.lo, 0) && !math.IsInf(a.hi, 0) {
				return a
			}
		}
	case *ast.BinaryExpr:
		switch x.Op {
		case token.AND:
			for _, m := range []ast.Expr{x.X, x.Y} {
				if tv, ok := info.Types[m]; ok && tv.Value != nil {
					if c := intRange(info, m); c.in(span{0, math.MaxInt32}) {
						return span{0, c.hi}
					}
				}
			}
		case token.REM:
			// Not of a uint, which does not wrap and can be negative.
			if tv, ok := info.Types[x.Y]; ok && tv.Value != nil && !ii.signed && ii.bits <= 32 {
				if c := intRange(info, x.Y); c.in(span{1, math.MaxInt32}) {
					return span{0, c.hi - 1}
				}
			}
		}
	}
	return r
}

// lowConversion lowers T(x) of integers to a type of at most 32 bits.
func (fe *funcEmitter) lowConversion(e *ast.CallExpr) (low, bool) {
	arg := e.Args[0]
	from := fe.info.TypeOf(arg)
	ii, ok := smallInt(fe.info.TypeOf(e))
	if !ok || isTypeParam(from) {
		return low{}, false
	}
	fi, ok := intKind(from)
	if !ok {
		return low{}, false
	}
	if tv := fe.info.Types[arg]; tv.Value != nil {
		return low{}, false // an untyped constant has no representation of its own
	}
	if fi.big {
		if !fe.isPair(arg) {
			return low{}, false
		}
		g := &pairGen{fe: fe}
		_, lo := g.expr(arg)
		return low{wrapPre2(g, lo), int32Span}, true
	}
	if fi.bits > 32 {
		// ToInt32, which every use of a low that is no addend makes, takes
		// the low 32 bits of any JS integer.
		return low{fe.expr(arg), intRange(fe.info, arg)}, true
	}
	x := fe.low(arg)
	if fi.bits < ii.bits && !x.in(intSpan(fi)) {
		// The bits above the narrower type's are its sign's or 0.
		return low{x.exact(fi), intSpan(fi)}, true
	}
	return x, true
}

// lowRotate lowers bits.RotateLeft32(x, k) to JS's shifts, which take the
// count modulo 32, a negative one too.
func (fe *funcEmitter) lowRotate(e *ast.CallExpr) (low, bool) {
	if !fe.inBody || !isRotateLeft32(fe.info, e) || len(e.Args) != 2 {
		return low{}, false
	}
	pre := ""
	reuse := func(s string) string {
		if s := stripMarks(s); reusable(s) {
			return s
		}
		t := fe.declareName("$v")
		fe.temps = append(fe.temps, t)
		pre += t + " = " + s + ", "
		return t
	}
	x := fe.low(e.Args[0])
	xs := reuse(x.s)
	var s string
	if tv := fe.info.Types[e.Args[1]]; tv.Value != nil {
		k, ok := constant.Int64Val(constant.ToInt(tv.Value))
		if !ok {
			k = 0
		}
		if k &= 31; k == 0 {
			return low{wrapPre(pre0(pre), xs), x.span}, true
		}
		s = fmt.Sprintf("(%s << %d | %s >>> %d)", xs, k, xs, 32-k)
	} else {
		k := reuse(fe.intNumber(e.Args[1]))
		s = fmt.Sprintf("(%s << %s | %s >>> -%s)", xs, k, xs, k)
	}
	return low{wrapPre(pre0(pre), s), int32Span}, true
}

// pre0 is the prefix of assignments pre without its last comma.
func pre0(pre string) string {
	if pre == "" {
		return ""
	}
	return pre[:len(pre)-2]
}

func isRotateLeft32(info *types.Info, e *ast.CallExpr) bool {
	fn := staticCallee(info, e)
	return fn != nil && fn.Pkg() != nil && fn.Pkg().Path() == "math/bits" && fn.Name() == "RotateLeft32"
}

// lowEqual lowers x == y of 32-bit integers, comparing the int32 values
// with their bits where one of them is not at hand as it is.
func (fe *funcEmitter) lowEqual(ex, ey ast.Expr) (string, bool) {
	ii, ok := smallInt(fe.info.TypeOf(ex))
	jj, ok2 := smallInt(fe.info.TypeOf(ey))
	if !ok || !ok2 || ii.bits != 32 || jj != ii {
		return "", false
	}
	x, y := fe.low(ex), fe.low(ey)
	cx, cy := fe.info.Types[ex].Value != nil, fe.info.Types[ey].Value != nil
	all := intSpan(ii)
	if (cx || x.in(all)) && (cy || y.in(all)) {
		if cx {
			x.s = fe.expr(ex)
		}
		if cy {
			y.s = fe.expr(ey)
		}
		return "(" + x.s + " === " + y.s + ")", true
	}
	return "(" + x.int32() + " === " + y.int32() + ")", true
}

// ---- variables held as int32 values ----

// isInt32 reports whether v is a uint32 variable held as an int32.
func (fe *funcEmitter) isInt32(v *types.Var) bool {
	return v != nil && fe.pe.int32s[v]
}

// asInt32 converts a lowered uint32 to the int32 that holds it.
func asInt32(s string) string {
	if v, err := strconv.ParseInt(s, 10, 64); err == nil && v >= 0 && v <= math.MaxInt32 {
		return s
	}
	return "(" + s + " | 0)"
}

// int32Target returns the variable held as an int32 that the assignment
// target l is, or nil.
func (fe *funcEmitter) int32Target(l ast.Expr) *types.Var {
	if len(fe.pe.int32s) == 0 {
		return nil
	}
	id, ok := unparen(l).(*ast.Ident)
	if !ok {
		return nil
	}
	v, ok := fe.info.Defs[id].(*types.Var)
	if !ok {
		v, ok = fe.info.Uses[id].(*types.Var)
	}
	if !ok || !fe.isInt32(v) {
		return nil
	}
	return v
}

// int32Assign lowers l = r, or l := r, where l is a variable held as an
// int32, reporting whether it is one.
func (fe *funcEmitter) int32Assign(tok token.Token, l, r ast.Expr, m string) bool {
	v := fe.int32Target(l)
	if v == nil {
		return false
	}
	val := fe.low(r).int32()
	if tok == token.DEFINE && fe.info.Defs[unparen(l).(*ast.Ident)] == v {
		fe.defineRaw(m, v, val)
		return true
	}
	fe.w.ln("%s%s = %s;", m, fe.nameOf(v), val)
	return true
}

// smallOpAssign lowers x op= y (or x++ and x-- for a nil y) of integers of
// at most 32 bits, for the operators low computes.
func (fe *funcEmitter) smallOpAssign(op token.Token, x, y ast.Expr, m string) bool {
	ii, ok := smallInt(fe.info.TypeOf(x))
	if !ok || op == token.QUO || op == token.REM {
		return false
	}
	v := fe.int32Target(x)
	var cur low
	var lv lvalue
	if v != nil {
		cur = low{fe.nameOf(v), int32Span}
	} else {
		lv = fe.opLvalue(x, y)
		cur = low{lv.get, intSpan(ii)}
	}
	var val low
	switch {
	case y == nil:
		val = lowOp(op, cur, low{"1", span{1, 1}})
	case op == token.SHL || op == token.SHR:
		val = fe.lowShift(op, cur, y, ii)
	default:
		val = lowOp(op, cur, fe.low(y))
	}
	if v != nil {
		fe.w.ln("%s%s = %s;", m, fe.nameOf(v), val.int32())
	} else {
		fe.w.ln("%s%s;", m, lv.set(val.exact(ii)))
	}
	return true
}

// int32Params converts the parameters held as int32 values, at the start of
// the function.
func (fe *funcEmitter) int32Params(fields *ast.FieldList) {
	if len(fe.pe.int32s) == 0 || fields == nil {
		return
	}
	for _, f := range fields.List {
		for _, id := range f.Names {
			if v, ok := fe.info.Defs[id].(*types.Var); ok && fe.isInt32(v) {
				n := fe.nameOf(v)
				fe.w.ln("%s = %s | 0;", n, n)
			}
		}
	}
}

// int32Vars returns the uint32 variables of the function fd to hold as
// int32 values: those declared by its body or its parameter list, and used
// only in the same function or function literal, whose uses as an operand
// modulo 2^32 and assignments of results that may have the top bit set
// outweigh the uses of their values, each counted 8 times per enclosing
// loop.
//
// pairs are the expressions computed on halves (split64.go), which take the
// int32 of a uint32 they convert.
func int32Vars(info *types.Info, fd *ast.FuncDecl, boxed map[*types.Var]bool, pairs map[ast.Expr]bool) map[*types.Var]bool {
	if int32Off || fd.Body == nil {
		return nil
	}
	a := &int32Analysis{info: info, pairs: pairs, cands: map[*types.Var]*int32Cand{}}
	for _, f := range fd.Type.Params.List {
		for _, id := range f.Names {
			a.declare(id, fd, boxed)
			if v, ok := info.Defs[id].(*types.Var); ok && a.cands[v] != nil {
				a.cands[v].wide = true
			}
		}
	}
	a.walk(fd, boxed)
	held := map[*types.Var]bool{}
	for v, c := range a.cands {
		if !c.bad && (int32All || c.wide) {
			held[v] = true
		}
	}
	// A copy between two held variables is free, one to any other needs the
	// value.
	for changed := !int32All; changed; {
		changed = false
		for v := range held {
			c := a.cands[v]
			gain := c.gain
			for u, w := range c.copies {
				if !held[u] {
					gain -= w
				}
			}
			if gain <= 0 {
				delete(held, v)
				changed = true
			}
		}
	}
	if len(held) == 0 {
		return nil
	}
	return held
}

type int32Analysis struct {
	info  *types.Info
	pairs map[ast.Expr]bool
	cands map[*types.Var]*int32Cand
}

type int32Cand struct {
	owner  ast.Node // the function or function literal declaring it
	bad    bool
	wide   bool // some value may be 2^31 or more
	gain   int
	copies map[*types.Var]int // the weight of the assignments of it to other candidates
}

// declare makes the variable id declares, in the function owner, a
// candidate if its type is uint32.
func (a *int32Analysis) declare(id *ast.Ident, owner ast.Node, boxed map[*types.Var]bool) {
	v, ok := a.info.Defs[id].(*types.Var)
	if !ok || v.Name() == "_" || boxed[v] {
		return
	}
	if ii, ok := smallInt(v.Type()); !ok || ii.bits != 32 || ii.signed {
		return
	}
	a.cands[v] = &int32Cand{owner: owner, copies: map[*types.Var]int{}}
}

func (a *int32Analysis) cand(e ast.Expr) *int32Cand {
	if id, ok := ast.Unparen(e).(*ast.Ident); ok {
		if v, ok := a.info.ObjectOf(id).(*types.Var); ok {
			return a.cands[v]
		}
	}
	return nil
}

// walk records the uses of the candidates in fd's body.
func (a *int32Analysis) walk(fd *ast.FuncDecl, boxed map[*types.Var]bool) {
	var stack []ast.Node
	depth := 0
	owner := func() ast.Node {
		for i := len(stack) - 1; i >= 0; i-- {
			if l, ok := stack[i].(*ast.FuncLit); ok {
				return l
			}
		}
		return fd
	}
	weight := func() int { return 1 << (3 * min(depth, 6)) }
	// assigned records that a candidate gets a value in the range r, which
	// is computed if op is set.
	assigned := func(c *int32Cand, r span, op bool) {
		if c == nil {
			return
		}
		if !r.in(span{0, math.MaxInt32}) {
			c.wide = true
			if op {
				c.gain += weight()
			}
		}
	}
	value := func(l, r ast.Expr) {
		if c := a.cand(l); c != nil {
			assigned(c, a.span(r), a.computes(r))
		}
	}
	var visit func(n ast.Node)
	inspect := func(n ast.Node) {
		ast.Inspect(n, func(c ast.Node) bool {
			if c == nil {
				return false
			}
			if c == n {
				return true
			}
			visit(c)
			return false
		})
	}
	visit = func(n ast.Node) {
		stack = append(stack, n)
		defer func() { stack = stack[:len(stack)-1] }()
		switch n := n.(type) {
		case *ast.FuncLit:
			d := depth
			depth = 0
			inspect(n)
			depth = d
			return
		case *ast.ForStmt:
			if n.Init != nil {
				visit(n.Init) // runs once, outside the loop
			}
			depth++
			if n.Cond != nil {
				visit(n.Cond)
			}
			if n.Post != nil {
				visit(n.Post)
			}
			visit(n.Body)
			depth--
			return
		case *ast.RangeStmt:
			visit(n.X)
			depth++
			for _, x := range []ast.Expr{n.Key, n.Value} {
				if x == nil {
					continue
				}
				if id, ok := x.(*ast.Ident); ok && n.Tok == token.DEFINE {
					a.declare(id, owner(), boxed)
				}
				if c := a.cand(x); c != nil {
					assigned(c, uint32Span, false)
				} else {
					visit(x)
				}
			}
			visit(n.Body)
			depth--
			return
		case *ast.ValueSpec:
			for i, id := range n.Names {
				a.declare(id, owner(), boxed)
				if len(n.Values) == len(n.Names) {
					value(id, n.Values[i])
				} else if len(n.Values) > 0 {
					assigned(a.cand(id), uint32Span, false)
				}
			}
			for _, x := range n.Values {
				visit(x)
			}
			return
		case *ast.AssignStmt:
			for i, l := range n.Lhs {
				if id, ok := l.(*ast.Ident); ok && n.Tok == token.DEFINE {
					a.declare(id, owner(), boxed)
				}
				c := a.cand(l)
				switch {
				case c == nil:
					visit(l)
				case n.Tok != token.ASSIGN && n.Tok != token.DEFINE:
					op := opAssign[n.Tok]
					switch op {
					case token.QUO, token.REM:
						assigned(c, uint32Span, false)
						c.gain -= weight()
					case token.SHL, token.SHR:
						if k := intRange(a.info, n.Rhs[0]); k.in(span{0, 31}) {
							assigned(c, shiftSpan(op, uint32Span, k, false), true)
						} else {
							assigned(c, uint32Span, true)
						}
						c.gain += weight()
					default:
						assigned(c, opSpan(op, uint32Span, a.span(n.Rhs[0])), true)
						c.gain += weight()
					}
				case len(n.Lhs) == len(n.Rhs):
					value(l, n.Rhs[i])
				default:
					assigned(c, uint32Span, false)
				}
				if c != nil && c.owner != owner() {
					c.bad = true
				}
			}
			for _, x := range n.Rhs {
				visit(x)
			}
			return
		case *ast.IncDecStmt:
			if c := a.cand(n.X); c != nil {
				assigned(c, uint32Span, true)
				if c.owner != owner() {
					c.bad = true
				}
				return
			}
		case *ast.Ident:
			v, ok := a.info.Uses[n].(*types.Var)
			if !ok || a.cands[v] == nil {
				return
			}
			c := a.cands[v]
			if c.owner != owner() {
				c.bad = true
				return
			}
			use, to := a.use(stack)
			switch {
			case to != nil:
				c.copies[to] += weight()
			case use:
				c.gain += weight()
			default:
				c.gain -= weight()
			}
			return
		}
		inspect(n)
	}
	visit(fd.Body)
}

// use classifies the use of a candidate at the top of stack, below its
// ancestors: as an operand low computes with (mod), as the value of an
// assignment to another candidate, or, with neither set, as one that needs
// the variable's value.
func (a *int32Analysis) use(stack []ast.Node) (mod bool, to *types.Var) {
	for i := len(stack) - 1; i > 0; i-- {
		n := stack[i]
		switch p := stack[i-1].(type) {
		case *ast.ParenExpr:
			continue
		case *ast.UnaryExpr:
			return p.Op == token.SUB || p.Op == token.XOR, nil
		case *ast.BinaryExpr:
			switch p.Op {
			case token.ADD, token.SUB, token.MUL, token.AND, token.OR, token.XOR, token.AND_NOT, token.EQL, token.NEQ:
				return true, nil
			case token.SHL, token.SHR:
				return p.X == n, nil
			}
			return false, nil
		case *ast.CallExpr:
			if tv, ok := a.info.Types[p.Fun]; ok && tv.IsType() {
				if _, ok := smallInt(tv.Type); ok {
					if ii, _ := smallInt(tv.Type); ii.bits < 32 || ii.signed {
						return true, nil
					}
					continue // uint32(x) of a type with underlying type uint32
				}
				return a.pairs[p], nil // uint64(x)
			}
			return isRotateLeft32(a.info, p) && p.Args[0] == n, nil
		case *ast.AssignStmt:
			if p.Tok != token.ASSIGN && p.Tok != token.DEFINE {
				_, ok := smallInt(a.info.TypeOf(p.Lhs[0]))
				return ok && opAssign[p.Tok] != token.QUO && opAssign[p.Tok] != token.REM && opAssign[p.Tok] != token.SHL && opAssign[p.Tok] != token.SHR, nil
			}
			if len(p.Lhs) == len(p.Rhs) {
				for j, r := range p.Rhs {
					if r == n {
						return false, a.copyTo(p.Lhs[j])
					}
				}
			}
			return false, nil
		case *ast.ValueSpec:
			if len(p.Names) == len(p.Values) {
				for j, r := range p.Values {
					if r == n {
						return false, a.copyTo(p.Names[j])
					}
				}
			}
			return false, nil
		default:
			return false, nil
		}
	}
	return false, nil
}

func (a *int32Analysis) copyTo(l ast.Expr) *types.Var {
	if a.cand(l) == nil {
		return nil
	}
	return a.info.ObjectOf(ast.Unparen(l).(*ast.Ident)).(*types.Var)
}

// computes reports whether e is computed by an operator of low, whose
// result is brought into the range of uint32 by >>> 0.
func (a *int32Analysis) computes(e ast.Expr) bool {
	if tv, ok := a.info.Types[e]; ok && tv.Value != nil {
		return false
	}
	switch x := ast.Unparen(e).(type) {
	case *ast.UnaryExpr:
		return x.Op == token.SUB || x.Op == token.XOR
	case *ast.BinaryExpr:
		return x.Op != token.QUO && x.Op != token.REM
	case *ast.CallExpr:
		if tv, ok := a.info.Types[x.Fun]; ok && tv.IsType() {
			return a.computes(x.Args[0])
		}
		return isRotateLeft32(a.info, x)
	}
	return false
}

// span is the range of the number low gives for e.
func (a *int32Analysis) span(e ast.Expr) span {
	if tv, ok := a.info.Types[e]; ok && tv.Value != nil {
		return intRange(a.info, e)
	}
	ii, ok := smallInt(a.info.TypeOf(e))
	if !ok {
		return anySpan
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return a.span(x.X)
	case *ast.UnaryExpr:
		switch x.Op {
		case token.ADD:
			return a.span(x.X)
		case token.SUB:
			r := a.span(x.X)
			return span{-r.hi, -r.lo}
		case token.XOR:
			return notSpan(a.span(x.X))
		}
	case *ast.BinaryExpr:
		switch x.Op {
		case token.ADD, token.SUB, token.MUL, token.AND, token.OR, token.XOR, token.AND_NOT:
			return opSpan(x.Op, a.span(x.X), a.span(x.Y))
		case token.SHL, token.SHR:
			if n := intRange(a.info, x.Y); n.in(span{0, 31}) {
				r := a.span(x.X)
				if x.Op == token.SHR && ii.bits < 32 && !r.in(intSpan(ii)) {
					r = intSpan(ii)
				}
				return shiftSpan(x.Op, r, n, ii.signed)
			}
			return int32Span
		}
	case *ast.CallExpr:
		if tv, ok := a.info.Types[x.Fun]; ok && tv.IsType() && len(x.Args) == 1 {
			fi, ok := intKind(a.info.TypeOf(x.Args[0]))
			if !ok || isTypeParam(a.info.TypeOf(x.Args[0])) || fi.big {
				return intSpan(ii)
			}
			if fi.bits > 32 {
				return intRange(a.info, x.Args[0])
			}
			r := a.span(x.Args[0])
			if fi.bits < ii.bits && !r.in(intSpan(fi)) {
				return intSpan(fi)
			}
			return r
		}
	}
	return intSpan(ii)
}
