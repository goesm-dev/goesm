package lower

import (
	"go/ast"
	"go/token"
	"go/types"
)

// Which 64-bit values of a function to compute on halves.
//
// int64 and uint64 values are BigInts, and BigInt arithmetic is slow: a
// hash or random number loop over uint64 runs 4 times slower than Go under
// V8 and 50 times slower under JavaScriptCore. split64.go lowers it to
// operations on two int32 halves instead, which run at about native speed,
// but where a value comes as a BigInt or is needed as one (a field, an
// element, a call, an interface value) it has to be converted, which costs
// as much as an operation on BigInts.
//
// So each 64-bit variable and each operator of a function is either a
// BigInt or a pair of halves, and pairFlow chooses the cheapest
// combination: a graph has a node for each of them, whose edges to the two
// terminals are the costs of having it as a BigInt and as a pair, and whose
// edges to the nodes using its value are the costs of the conversions. A
// minimum cut of the graph is a cheapest choice. Costs are weighted by loop
// depth.

// The costs, in about nanoseconds: between those of JavaScriptCore, where
// an operator on BigInts takes 20 or more, and of V8, which computes on
// machine integers as long as the BigInts stay in local variables.
const (
	costBigOp   = 12 // an operator on BigInts, with the truncation to 64 bits
	costBigShl  = 18 // a shift by a variable count, a call
	costBigDiv  = 25
	costBigCmp  = 5
	costBigNum  = 10 // between a BigInt and a number
	costBigCall = 30 // a function of math or math/bits
	costOp      = 2  // an operator on halves
	costMul     = 5
	costDiv     = 10
	costSplit   = 8  // from a BigInt to halves
	costJoin    = 14 // from halves to a BigInt
	costEnter   = 36 // costSplit or costJoin of a parameter: V8 may inline the call
	costLeave   = 50 // costJoin of an argument or result, likewise
	costPass    = 3  // the high half of a result on halves
	costSize    = 12 // the longer code of an operator on halves, wherever it is

	loopWeight = 8 // how much more often a loop's body runs
	maxWeight  = loopWeight * loopWeight * loopWeight * loopWeight * loopWeight
)

// pairFlow finds the variables and expressions of a function to hold as
// halves.
type pairFlow struct {
	info  *types.Info
	cands map[*types.Var]bool
	vars  map[*types.Var]int // nodes
	exprs map[ast.Expr]int
	order []pairNode
	cut   *minCut
	// conv returns how call passes its arguments and results, or nil if
	// all as BigInts. calls are the calls with one result that may be a
	// pair.
	conv  func(call *ast.CallExpr) *convention
	calls []*ast.CallExpr
	// used holds the expressions whose use the statement or expression
	// around them has added to the graph.
	used map[ast.Expr]bool
	// w is the weight of the loop being visited, at most max.
	w, max int
	// results holds the named results of the function being visited, or nil
	// for the others and unnamed ones, and to the nodes of its results.
	results []*types.Var
	to      []int
}

// pairNode is the node of a *types.Var or ast.Expr x.
type pairNode struct {
	n int
	x any
}

// convention has the nodes of the parameters and results of a function that
// may take and return halves: noPair for those that are BigInts, and for
// those of other types.
type convention struct {
	recv            int
	params, results []int
}

// The terminals: a node on noPair's side of the cut is a BigInt.
const (
	asPair = 0
	noPair = 1
)

// free is the node of a constant, whose halves and BigInt cost nothing.
const free = -1

// newPairFlow returns the graph of the functions flow.decl adds, with the
// cut's nodes shared by those of the same cut.
func newPairFlow(info *types.Info, cut *minCut, conv func(*ast.CallExpr) *convention) *pairFlow {
	return &pairFlow{info: info, cands: map[*types.Var]bool{}, vars: map[*types.Var]int{}, exprs: map[ast.Expr]int{}, used: map[ast.Expr]bool{}, w: 1, max: maxWeight, cut: cut, conv: conv}
}

func newMinCut() *minCut {
	c := &minCut{}
	c.addNode() // asPair
	c.addNode() // noPair
	return c
}

// split64Vars returns the int64 and uint64 variables of fd to hold as
// halves, and the operators and conversions to compute on halves. hot says
// that the function may run many times (hot.go), own how it is called, and
// mode is $GOESM_SPLIT64.
func split64Vars(info *types.Info, fd *ast.FuncDecl, boxed map[*types.Var]bool, hot bool, own *convention, conv func(*ast.CallExpr) *convention, mode string) (map[*types.Var]bool, map[ast.Expr]bool) {
	if fd.Body == nil || mode == "off" || containsGoto(fd.Body) {
		return nil, nil
	}
	f := newPairFlow(info, newMinCut(), conv)
	if hot {
		f.w = loopWeight
	}
	f.decl(fd, boxed, own)
	if len(f.order) == 0 && len(f.calls) == 0 {
		return nil, nil
	}
	pairs := f.cut.solve(asPair, noPair)
	var vars map[*types.Var]bool
	var exprs map[ast.Expr]bool
	add := func(e ast.Expr) {
		if exprs == nil {
			exprs = map[ast.Expr]bool{}
		}
		exprs[e] = true
	}
	for _, o := range f.order {
		if !pairs[o.n] && mode != "all" {
			continue
		}
		switch x := o.x.(type) {
		case *types.Var:
			if vars == nil {
				vars = map[*types.Var]bool{}
			}
			vars[x] = true
		case ast.Expr:
			add(x)
		}
	}
	for _, c := range f.calls {
		add(c)
	}
	return vars, exprs
}

// decl adds the function fd declares to the graph.
func (f *pairFlow) decl(fd *ast.FuncDecl, boxed map[*types.Var]bool, own *convention) {
	for _, l := range []*ast.FieldList{fd.Recv, fd.Type.Params, fd.Type.Results} {
		f.declareFields(l, boxed)
	}
	f.declare(fd.Body, boxed)
	if own == nil {
		own = &convention{recv: noPair}
	}
	f.params(fd.Recv, []int{own.recv})
	f.function(fd.Type.Params, fd.Type.Results, fd.Body, own)
}

// params adds the parameters of l, which arrive as the nodes in from say, or
// as BigInts.
func (f *pairFlow) params(l *ast.FieldList, from []int) {
	i := 0
	f.eachName(l, func(v *types.Var) {
		if v != nil && f.cands[v] {
			f.pass(nth(from, i), f.varNode(v), costEnter, costEnter)
		}
		i++
	})
}

// nth returns the node ns[i], or noPair if there is none.
func nth(ns []int, i int) int {
	if i < len(ns) {
		return ns[i]
	}
	return noPair
}

// function adds a function to the graph.
func (f *pairFlow) function(params, results *ast.FieldList, body *ast.BlockStmt, own *convention) {
	outer, to := f.results, f.to
	f.results, f.to = nil, nil
	if own != nil {
		f.to = own.results
		f.params(params, own.params)
	} else {
		f.params(params, nil)
	}
	f.eachName(results, func(v *types.Var) {
		if v != nil && !f.cands[v] {
			v = nil
		}
		f.results = append(f.results, v)
	})
	f.returned() // at the end, by a deferred function
	f.walk(body)
	f.results, f.to = outer, to
}

// returned adds the return of the named results.
func (f *pairFlow) returned() {
	for i, v := range f.results {
		if v != nil {
			f.pass(f.varNode(v), nth(f.to, i), costLeave, costSplit)
		}
	}
}

// pass says that the value of from becomes to's in another function.
func (f *pairFlow) pass(from, to, join, split int) {
	if from == free || to == free || from == to {
		return
	}
	f.cut.addEdge(from, to, join*f.w)
	f.cut.addEdge(to, from, split*f.w)
}

// leave adds the use of e as the argument or result to.
func (f *pairFlow) leave(e ast.Expr, to int) {
	if f.is64(e) && !f.used[e] {
		f.pass(f.node(e), to, costLeave, costSplit)
	}
}

// eachName calls do with the variables l declares, nil for each blank or
// unnamed one.
func (f *pairFlow) eachName(l *ast.FieldList, do func(*types.Var)) {
	if l == nil {
		return
	}
	for _, fld := range l.List {
		if len(fld.Names) == 0 {
			do(nil)
		}
		for _, id := range fld.Names {
			v, _ := f.info.Defs[id].(*types.Var)
			if id.Name == "_" {
				v = nil
			}
			do(v)
		}
	}
}

func (f *pairFlow) declareFields(l *ast.FieldList, boxed map[*types.Var]bool) {
	f.eachName(l, func(v *types.Var) {
		if v != nil && isSplitType(v.Type()) && !boxed[v] {
			f.cands[v] = true
		}
	})
}

// declare finds the variables that can be split: those the lowering
// declares itself with a name of their own (defineVar, paramList and
// forStmt). The variable of a type switch is not one.
func (f *pairFlow) declare(body *ast.BlockStmt, boxed map[*types.Var]bool) {
	add := func(e ast.Expr) {
		id, ok := e.(*ast.Ident)
		if !ok || id.Name == "_" {
			return
		}
		if v, ok := f.info.Defs[id].(*types.Var); ok && isSplitType(v.Type()) && !boxed[v] {
			f.cands[v] = true
		}
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			if n.Tok == token.DEFINE {
				for _, l := range n.Lhs {
					add(l)
				}
			}
		case *ast.ValueSpec:
			for _, id := range n.Names {
				add(id)
			}
		case *ast.RangeStmt:
			if n.Tok == token.DEFINE {
				if n.Key != nil {
					add(n.Key)
				}
				if n.Value != nil {
					add(n.Value)
				}
			}
		case *ast.FuncLit:
			f.declareFields(n.Type.Params, boxed)
			f.declareFields(n.Type.Results, boxed)
		}
		return true
	})
}

func (f *pairFlow) varNode(v *types.Var) int {
	n, ok := f.vars[v]
	if !ok {
		n = f.cut.addNode()
		f.order = append(f.order, pairNode{n, v})
		f.vars[v] = n
	}
	return n
}

// cost adds the costs of having n as a BigInt and as a pair.
func (f *pairFlow) cost(n, big, pair int) {
	f.cut.addEdge(asPair, n, big*f.w)
	f.cut.addEdge(n, noPair, pair*f.w)
}

// flow says that the value of from is used as the value or operand to.
func (f *pairFlow) flow(from, to int) {
	if from == free || to == free || from == to {
		return
	}
	f.cut.addEdge(from, to, costJoin*f.w)
	f.cut.addEdge(to, from, costSplit*f.w)
}

// op adds the node of e, an operator with operands xs that costs big on
// BigInts and pair on halves.
func (f *pairFlow) op(e ast.Expr, big, pair int, xs ...ast.Expr) int {
	n := f.cut.addNode()
	f.order = append(f.order, pairNode{n, e})
	f.exprs[e] = n
	f.cost(n, big, pair)
	f.cut.addEdge(n, noPair, costSize)
	for _, x := range xs {
		f.flow(f.node(x), n)
	}
	return n
}

// node returns the node of e, an expression of type int64 or uint64, and
// adds it, and those of its operands, to the graph.
func (f *pairFlow) node(e ast.Expr) int {
	f.used[e] = true
	if tv := f.info.Types[e]; tv.Value != nil {
		return free
	}
	if n, ok := f.exprs[e]; ok {
		return n
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return f.node(x.X)
	case *ast.Ident:
		if v := f.varOf(x); v != nil && f.cands[v] {
			return f.varNode(v)
		}
	case *ast.UnaryExpr:
		switch x.Op {
		case token.SUB, token.XOR:
			return f.op(e, costBigOp, costOp, x.X)
		case token.ADD:
			return f.node(x.X)
		}
	case *ast.BinaryExpr:
		switch x.Op {
		case token.ADD, token.SUB, token.AND, token.OR, token.XOR, token.AND_NOT:
			return f.op(e, costBigOp, costOp, x.X, x.Y)
		case token.MUL:
			return f.op(e, costBigOp, costMul, x.X, x.Y)
		case token.QUO, token.REM:
			return f.op(e, costBigDiv, costDiv, x.X, x.Y)
		case token.SHL, token.SHR:
			big, pair := f.shiftCost(x.Y)
			return f.op(e, big, pair, x.X)
		}
	case *ast.CallExpr:
		switch pairCall(f.info, x) {
		case pairConv:
			if isSplitType(f.info.TypeOf(x.Args[0])) {
				if intKindSigned(f.info.TypeOf(x)) == intKindSigned(f.info.TypeOf(x.Args[0])) {
					return f.op(e, 0, 0, x.Args[0])
				}
				return f.op(e, costBigOp/2, 0, x.Args[0])
			}
			return f.op(e, costBigNum, costOp)
		case pairBits:
			var xs []ast.Expr
			for _, a := range x.Args {
				if isSplitType(f.info.TypeOf(a)) {
					xs = append(xs, a)
				}
			}
			return f.op(e, costBigCall, costOp, xs...)
		case pairMinMax:
			return f.op(e, costBigOp, 2*costOp*len(x.Args), x.Args...)
		case pairNone:
			if c := f.callConv(x); c != nil && len(c.results) == 1 && c.results[0] != noPair {
				n := c.results[0]
				f.exprs[e] = n
				f.calls = append(f.calls, x)
				f.cost(n, 0, costPass)
				return n
			}
		}
	}
	return noPair // computed as a BigInt
}

func intKindSigned(t types.Type) bool {
	ii, _ := intKind(t)
	return ii.signed
}

// callConv returns how call passes its arguments and results.
func (f *pairFlow) callConv(call *ast.CallExpr) *convention {
	if f.conv == nil {
		return nil
	}
	return f.conv(call)
}

// callResults returns the nodes of the results of e, a call with several, or
// nil if they are BigInts.
func (f *pairFlow) callResults(e ast.Expr) []int {
	if call, ok := unparen(e).(*ast.CallExpr); ok {
		if c := f.callConv(call); c != nil {
			for _, n := range c.results {
				if n != noPair {
					f.cost(n, 0, costPass)
				}
			}
			return c.results
		}
	}
	return nil
}

// shiftCost returns the costs of a shift by count on a BigInt and on
// halves.
func (f *pairFlow) shiftCost(count ast.Expr) (big, pair int) {
	if f.info.Types[count].Value != nil {
		return costBigOp, costOp
	}
	return costBigShl, 2 * costOp
}

func (f *pairFlow) varOf(id *ast.Ident) *types.Var {
	if v, ok := f.info.Uses[id].(*types.Var); ok {
		return v
	}
	v, _ := f.info.Defs[id].(*types.Var)
	return v
}

// is64 reports whether e is a value of type int64 or uint64.
func (f *pairFlow) is64(e ast.Expr) bool {
	tv, ok := f.info.Types[e]
	return ok && tv.IsValue() && isSplitType(tv.Type)
}

// number says that e, an int64 or uint64, is used as a JS number, which the
// lowering computes from the halves if e has them.
func (f *pairFlow) number(e ast.Expr) {
	if n := f.node(e); n != free && n != noPair {
		f.cost(n, costBigNum, costOp)
	}
}

// assign adds the assignment of the value of rhs to lhs.
func (f *pairFlow) assign(lhs, rhs ast.Expr) {
	if f.target(lhs) != nil {
		f.assignFrom(lhs, f.node(rhs))
	}
}

// assignFrom adds the assignment of the value of a node to lhs.
func (f *pairFlow) assignFrom(lhs ast.Expr, from int) {
	if v := f.target(lhs); v != nil {
		f.used[unparen(lhs)] = true
		f.used[lhs] = true
		f.flow(from, f.varNode(v))
	} else if !isBlank(lhs) {
		f.flow(from, noPair)
	}
}

// target returns the variable that lhs assigns, if it can be split.
func (f *pairFlow) target(lhs ast.Expr) *types.Var {
	if id, ok := unparen(lhs).(*ast.Ident); ok {
		if v := f.varOf(id); v != nil && f.cands[v] {
			return v
		}
	}
	return nil
}

// walk adds the uses of 64-bit values in n to the graph.
func (f *pairFlow) walk(n ast.Node) {
	if n == nil || isNilNode(n) {
		return
	}
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ForStmt:
			// The init statement runs once, outside the loop.
			f.walk(n.Init)
			f.loop(func() {
				f.walk(n.Cond)
				f.walk(n.Post)
				f.walk(n.Body)
			})
			return false
		case *ast.RangeStmt:
			if f.is64(n.X) { // for i := range n
				x := f.node(n.X)
				if v := f.rangeInt(n); v != nil {
					// The loop counts on halves if v has them.
					f.flow(x, f.varNode(v))
					f.loop(func() { f.cost(f.varNode(v), costBigOp+costBigCmp, 2*costOp) })
				} else {
					f.flow(x, noPair)
				}
			}
			f.walk(n.X)
			f.loop(func() {
				for _, x := range []ast.Expr{n.Key, n.Value} {
					if x != nil && !(f.is64(n.X) && f.rangeInt(n) != nil) {
						f.assignFrom(x, noPair)
						f.walk(x)
					}
				}
				f.walk(n.Body)
			})
			return false
		case *ast.AssignStmt:
			switch {
			case n.Tok != token.ASSIGN && n.Tok != token.DEFINE:
				f.opAssign(n)
			case len(n.Lhs) == len(n.Rhs):
				for i, l := range n.Lhs {
					f.assign(l, n.Rhs[i])
				}
			default:
				if call, ok := unparen(n.Rhs[0]).(*ast.CallExpr); ok && pairCall(f.info, call) == pairTwo {
					from := f.op(call, 3*costBigCall, 2*costMul, call.Args...)
					for _, l := range n.Lhs {
						f.assignFrom(l, from)
					}
					break
				}
				from := f.callResults(n.Rhs[0])
				for i, l := range n.Lhs {
					f.assignFrom(l, nth(from, i))
				}
			}
		case *ast.ValueSpec:
			var from []int
			if len(n.Values) == 1 && len(n.Names) > 1 {
				from = f.callResults(n.Values[0])
			}
			for i, id := range n.Names {
				if len(n.Values) == len(n.Names) {
					f.assign(id, n.Values[i])
				} else if len(n.Values) > 0 {
					f.assignFrom(id, nth(from, i))
				}
			}
		case *ast.IncDecStmt:
			if id, ok := unparen(n.X).(*ast.Ident); ok {
				if v := f.varOf(id); v != nil && f.cands[v] {
					f.used[n.X], f.used[id] = true, true
					f.cost(f.varNode(v), costBigOp, costOp)
				}
			}
		case *ast.ReturnStmt:
			if len(n.Results) == 0 {
				f.returned()
			}
			if len(n.Results) == 1 && len(f.to) > 1 {
				from := f.callResults(n.Results[0])
				for i, to := range f.to {
					f.pass(nth(from, i), to, costLeave, costSplit)
				}
				break
			}
			for i, r := range n.Results {
				f.leave(r, nth(f.to, i))
			}
		case *ast.FuncLit:
			if f.used[n] { // called here
				f.function(n.Type.Params, n.Type.Results, n.Body, nil)
			} else {
				f.loop(func() { f.function(n.Type.Params, n.Type.Results, n.Body, nil) })
			}
			return false
		case *ast.Field, *ast.SelectorExpr:
			// Names are not values; a selector's X is no 64-bit integer
			// (but for a method of a named type, a BigInt).
			if s, ok := n.(*ast.SelectorExpr); ok {
				f.walk(s.X)
			}
			if fld, ok := n.(*ast.Field); ok {
				f.walk(fld.Type)
			}
			return false
		case *ast.KeyValueExpr:
			if _, ok := n.Key.(*ast.Ident); ok && !f.is64(n.Key) {
				f.walk(n.Value)
				return false
			}
		case ast.Expr:
			f.expr(n)
		}
		return true
	})
}

// rangeInt returns the variable that a range loop over an int64 or uint64
// declares, if it can be split.
func (f *pairFlow) rangeInt(n *ast.RangeStmt) *types.Var {
	return rangeIntVar(f.info, n, f.cands)
}

func rangeIntVar(info *types.Info, n *ast.RangeStmt, split map[*types.Var]bool) *types.Var {
	if n.Tok != token.DEFINE || n.Key == nil {
		return nil
	}
	id, ok := n.Key.(*ast.Ident)
	if !ok {
		return nil
	}
	if v, ok := info.Defs[id].(*types.Var); ok && split[v] && isSplitType(info.TypeOf(n.X)) {
		return v
	}
	return nil
}

func (f *pairFlow) loop(body func()) {
	w := f.w
	f.w = min(w*loopWeight, f.max)
	body()
	f.w = w
}

// opAssign adds the assignment x op= y.
func (f *pairFlow) opAssign(n *ast.AssignStmt) {
	lhs, y, op := n.Lhs[0], n.Rhs[0], opAssign[n.Tok]
	if !f.is64(lhs) {
		return
	}
	var x int
	if v := f.target(lhs); v != nil {
		x = f.varNode(v)
		f.used[unparen(lhs)] = true
	} else {
		// An operator on a BigInt from memory, whose result goes there.
		x = f.op(lhs, 0, 0)
		f.flow(noPair, x)
		f.flow(x, noPair)
	}
	f.used[lhs] = true
	switch op {
	case token.SHL, token.SHR:
		big, pair := f.shiftCost(y)
		f.cost(x, big, pair)
		return
	case token.MUL:
		f.cost(x, costBigOp, costMul)
	case token.QUO, token.REM:
		f.cost(x, costBigDiv, costDiv)
	default:
		f.cost(x, costBigOp, costOp)
	}
	f.flow(f.node(y), x)
}

// expr adds the uses of 64-bit values by e, and e itself if it is one that
// nothing around it has used: its user needs a BigInt.
func (f *pairFlow) expr(e ast.Expr) {
	if f.is64(e) && !f.used[e] {
		f.flow(f.node(e), noPair)
	}
	switch e := e.(type) {
	case *ast.ParenExpr:
		if f.used[e] {
			f.used[e.X] = true
		}
	case *ast.BinaryExpr:
		switch e.Op {
		case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
			if f.is64(e.X) && f.is64(e.Y) && f.info.Types[e].Value == nil {
				f.op(e, costBigCmp, costOp, e.X, e.Y)
			}
		case token.SHL, token.SHR:
			if f.is64(e.Y) {
				f.number(e.Y)
			}
		}
	case *ast.IndexExpr:
		if f.is64(e.Index) {
			if _, ok := under(f.info.TypeOf(e.X)).(*types.Map); !ok {
				f.number(e.Index)
			}
		}
	case *ast.SliceExpr:
		for _, i := range []ast.Expr{e.Low, e.High, e.Max} {
			if i != nil && f.is64(i) {
				f.number(i)
			}
		}
	case *ast.CallExpr:
		if lit, ok := unparen(e.Fun).(*ast.FuncLit); ok {
			f.used[lit] = true
		}
		if tv, ok := f.info.Types[e.Fun]; ok && tv.IsType() && len(e.Args) == 1 && f.is64(e.Args[0]) && numberConversion(tv.Type) {
			f.number(e.Args[0])
			return
		}
		if pairCall(f.info, e) == pairCount { // bits.Len64(x), an int
			f.op(e, costBigCall, 2*costOp, e.Args[0])
		}
		if tv := f.info.Types[e.Fun]; !tv.IsType() && !tv.IsBuiltin() {
			c := f.callConv(e)
			if c == nil {
				c = &convention{recv: noPair}
			}
			if sel, ok := unparen(e.Fun).(*ast.SelectorExpr); ok && c.recv != noPair {
				f.leave(sel.X, c.recv)
			}
			for i, a := range e.Args {
				f.leave(a, nth(c.params, i))
			}
		}
	}
}

// Calls that the lowering computes on halves.
const (
	pairNone   = iota
	pairConv   // a conversion to int64 or uint64 from an integer type
	pairBits   // a function of math or math/bits whose result is a uint64
	pairCount  // one of a uint64 whose result is an int or float64
	pairTwo    // bits.Mul64, Add64 or Sub64
	pairMinMax // min or max of int64s or uint64s
)

func pairCall(info *types.Info, call *ast.CallExpr) int {
	if tv, ok := info.Types[call.Fun]; ok && tv.IsType() {
		if len(call.Args) != 1 || !isSplitType(tv.Type) {
			return pairNone
		}
		at := info.TypeOf(call.Args[0])
		if b, ok := under(at).(*types.Basic); ok && b.Info()&types.IsInteger != 0 && !isTypeParam(at) {
			return pairConv
		}
		return pairNone
	}
	if id, ok := unparen(call.Fun).(*ast.Ident); ok {
		if b, ok := info.Uses[id].(*types.Builtin); ok {
			if (b.Name() == "min" || b.Name() == "max") && isSplitType(info.TypeOf(call)) {
				return pairMinMax
			}
			return pairNone
		}
	}
	fn := calledFunc(info, call)
	if fn == nil || fn.Pkg() == nil || fn.Signature().Recv() != nil || len(call.Args) != fn.Signature().Params().Len() {
		return pairNone
	}
	switch fn.Pkg().Path() {
	case "math/bits":
		switch fn.Name() {
		case "RotateLeft64", "ReverseBytes64":
			return pairBits
		case "Len64", "LeadingZeros64", "TrailingZeros64", "OnesCount64":
			return pairCount
		case "Mul64", "Add64", "Sub64":
			return pairTwo
		}
	case "math":
		switch fn.Name() {
		case "Float64bits":
			return pairBits
		case "Float64frombits":
			return pairCount
		}
	}
	return pairNone
}

// minCut finds a minimum cut by Dinic's algorithm.
type minCut struct {
	head []int // the first edge of each node, or -1
	next []int
	to   []int
	cap  []int
}

func (c *minCut) addNode() int {
	c.head = append(c.head, -1)
	return len(c.head) - 1
}

func (c *minCut) addEdge(u, v, capacity int) {
	if capacity == 0 || u == v {
		return
	}
	c.half(u, v, capacity)
	c.half(v, u, 0)
}

func (c *minCut) half(u, v, capacity int) {
	c.next = append(c.next, c.head[u])
	c.head[u] = len(c.to)
	c.to = append(c.to, v)
	c.cap = append(c.cap, capacity)
}

// solve returns, for each node, whether it is on s's side of the minimum
// cut between s and t with the fewest nodes on that side.
func (c *minCut) solve(s, t int) []bool {
	n := len(c.head)
	level, it := make([]int, n), make([]int, n)
	queue := make([]int, 0, n)
	bfs := func() bool {
		for i := range level {
			level[i] = -1
		}
		level[s] = 0
		queue = append(queue[:0], s)
		for i := 0; i < len(queue); i++ {
			u := queue[i]
			for e := c.head[u]; e >= 0; e = c.next[e] {
				if v := c.to[e]; c.cap[e] > 0 && level[v] < 0 {
					level[v] = level[u] + 1
					queue = append(queue, v)
				}
			}
		}
		return level[t] >= 0
	}
	var dfs func(u, flow int) int
	dfs = func(u, flow int) int {
		if u == t {
			return flow
		}
		for ; it[u] >= 0; it[u] = c.next[it[u]] {
			e := it[u]
			v := c.to[e]
			if c.cap[e] <= 0 || level[v] != level[u]+1 {
				continue
			}
			if d := dfs(v, min(flow, c.cap[e])); d > 0 {
				c.cap[e] -= d
				c.cap[e^1] += d
				return d
			}
		}
		return 0
	}
	for bfs() {
		copy(it, c.head)
		for dfs(s, 1<<62) > 0 {
		}
	}
	side := make([]bool, n)
	for i := range side {
		side[i] = level[i] >= 0
	}
	return side
}
