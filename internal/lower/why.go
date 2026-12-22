package lower

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"sort"
)

// Why a function blocks (goesm emit-ts -blocking).
//
// A function that may block is lowered as an async function, and returns a
// Promise to JavaScript. A tool that cannot take a Promise somewhere (a
// framework that calls a function synchronously) has to tell its user why
// the function blocks, down to the operation that waits: through the calls
// of declared functions, but also through the calls of interface methods
// and of function values, whose callees only the blocking analysis knows.
// The explanation reads the analysis's results (async, waitLocks, ...) once
// they are final. Each step is an operation or call that makes the function
// block, the way the lowering decides to await it, and leads to the function
// the next step is in.
//
// Functions that call each other block because one of them reaches an
// operation that waits, and a call may reach many functions that block. To
// lead to that operation, whySteps finds the functions again in layers: the
// ones that wait themselves, the ones that block when only those do, and so
// on. A function's step is the first one, in source order, while only the
// layers before its own block, so each step is closer to the operation. A
// Lock that waits is explained by the critical section it may wait for, once
// the layers explain what blocks in that section.

// A BlockStep is one step of the reason a function blocks: a call of a
// function that blocks, in the function the step before leads to, or, as
// the last step, the operation that waits. After the call of a Lock that
// waits, the step is in the critical section that holds the mutex.
type BlockStep struct {
	Pos  token.Position
	What string
}

// A BlockingFunc is a function or function literal that blocks, and why.
type BlockingFunc struct {
	Name  string // the function's name (see blockFuncName); "" for a literal
	Pos   token.Position
	Steps []BlockStep
}

// Blocking returns the functions and function literals of the package
// pkgPath that block, in source order, each with the chain of calls that
// makes it block. The program must have its entries set (SetEntries).
func (p *Program) Blocking(pkgPath string) []BlockingFunc {
	p.whyOnce.Do(func() { p.why = p.explainBlocking() })
	x := p.why
	var out []BlockingFunc
	for _, k := range x.keys[pkgPath] {
		if !p.async[k] || p.syncOnly[k] {
			continue
		}
		f := BlockingFunc{Pos: p.Fset.Position(x.bodies[k].pos)}
		seen := map[any]bool{}
		for key := k; key != nil && !seen[key]; {
			seen[key] = true
			st, ok := x.steps[key]
			if !ok {
				break
			}
			f.Steps = append(f.Steps, st.BlockStep)
			key = st.next
		}
		if fn, ok := k.(*types.Func); ok {
			f.Name = blockFuncName(fn)
		}
		out = append(out, f)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].Pos, out[j].Pos
		if a.Filename != b.Filename {
			return a.Filename < b.Filename
		}
		return a.Offset < b.Offset
	})
	return out
}

// explainBlocking explains what blocks in the whole program.
func (p *Program) explainBlocking() *explainer {
	x := &explainer{bodies: map[any]funcBody{}, keys: map[string][]any{}}
	for _, pkg := range p.Pkgs {
		info := pkg.TypesInfo
		add := func(key any, b funcBody) {
			x.bodies[key] = b
			x.keys[pkg.PkgPath] = append(x.keys[pkg.PkgPath], key)
		}
		for _, f := range pkg.Syntax {
			ast.Inspect(f, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.FuncDecl:
					fn, _ := info.Defs[n.Name].(*types.Func)
					if fn == nil {
						return false
					}
					add(fn, funcBody{info, n.Body, n.Name.Pos(), funcJSImport(n)})
				case *ast.FuncLit:
					add(n, funcBody{info: info, body: n.Body, pos: n.Pos()})
				case *ast.RangeStmt:
					add(n, funcBody{info: info, body: n.Body, pos: n.Pos()})
				}
				return true
			})
		}
	}
	p.whySteps(x)
	return x
}

// An explainer holds what the explanations read besides the analysis.
type explainer struct {
	bodies map[any]funcBody // by unit key
	keys   map[string][]any // of the units of each package, by its path

	// steps has the units that block, by key, the functions that block
	// whatever their tracked parameters hold (paramsync.go), by ownReason,
	// and the critical sections that Lock calls wait for, by *heldSection.
	steps map[any]whyStep

	// locks has the section that a Lock call or method value waits for.
	locks map[ast.Node]*heldSection
}

// A whyStep is a step of explainer.steps, and the key of the step after it,
// nil after the operation that waits.
type whyStep struct {
	BlockStep
	next any
}

// An ownReason is the key of why the unit key, a declared function or a
// function literal or range statement in one, blocks when the tracked
// parameters of that function do not.
type ownReason struct{ key any }

// funcBody is the body of a declared function, a function literal or the
// yield function of a range-over-func statement.
type funcBody struct {
	info *types.Info
	body *ast.BlockStmt // nil for a function without a Go body
	pos  token.Pos      // of the function's name, the literal or the statement
	js   *jsImport      // of a JavaScript function a body-less function imports
}

// whySteps sets the steps of all units that block. For the time of the call,
// what blocks according to p is what the layers found so far.
func (p *Program) whySteps(x *explainer) {
	x.steps, x.locks = map[any]whyStep{}, map[ast.Node]*heldSection{}
	explain := func(key any) {
		st, ok := p.whyBlocks(x, key)
		if !ok {
			st = whyStep{BlockStep: BlockStep{p.Fset.Position(x.bodies[key].pos), "blocks"}}
		}
		x.steps[key] = st
	}
	lock := func(n ast.Node, s *heldSection) {
		x.locks[n] = s
		if _, ok := x.steps[s]; !ok {
			x.steps[s] = p.whyHeld(x, s)
		}
	}
	async, asyncA, cloned := p.async, p.asyncA, p.cloned
	waits, waitVals := p.waitLocks, p.waitLockVals
	p.async, p.asyncA, p.cloned = map[any]bool{}, map[any]bool{}, nil
	p.waitLocks, p.waitLockVals = map[*ast.CallExpr]*types.Func{}, map[*ast.SelectorExpr]*types.Func{}
	p.resetClosures()
	for {
		p.propagateClosures()
		var layer []any
		for _, u := range p.units {
			if async[u.key] && !p.async[u.key] && p.unitBlocks(u, p.units) {
				layer = append(layer, u.key)
			}
			if asyncA[u.key] && !p.asyncA[u.key] && p.paramUses[u.encl] != nil && p.unitBlocksIn(u, p.units, u.encl) {
				layer = append(layer, ownReason{u.key})
			}
		}
		for pull, target := range p.linkTargets {
			if async[pull] && !p.async[pull] && p.async[target] {
				layer = append(layer, pull)
			}
		}
		for _, k := range layer {
			explain(k)
		}
		for _, k := range layer {
			if own, ok := k.(ownReason); ok {
				p.asyncA[own.key] = true
			} else {
				p.async[k] = true
			}
		}
		if len(layer) > 0 || p.markWaitLocks(lock) {
			continue
		}
		if p.cloned != nil || cloned == nil {
			break
		}
		// A function without a synchronous clone blocks for every call.
		p.cloned = cloned
	}
	// Units that never run keep what the first analysis decided.
	p.async, p.asyncA, p.cloned = async, asyncA, cloned
	p.waitLocks, p.waitLockVals = waits, waitVals
	p.propagateClosures()
	for k, v := range async {
		if _, ok := x.steps[k]; v && !ok {
			explain(k)
		}
	}
}

// whyHeld returns what blocks in the critical section s.
func (p *Program) whyHeld(x *explainer, s *heldSection) whyStep {
	if s.stmt == nil {
		return whyStep{BlockStep: BlockStep{p.Fset.Position(s.at), "holds the lock after " + s.expr + "." + s.method + ", as no Unlock ends the critical section"}}
	}
	st, ok := p.whyIn(x, s.info, s.stmt, nil)
	if !ok {
		st = whyStep{BlockStep: BlockStep{p.Fset.Position(s.stmt.Pos()), "blocks"}}
	}
	st.What += " in the critical section of " + s.expr + "." + s.method + " (" + p.Fset.Position(s.at).String() + ")"
	return st
}

// whyBlocks returns the first operation or call, in source order, that makes
// the unit or function key (see explainer.steps) block, and false if there
// is none.
func (p *Program) whyBlocks(x *explainer, key any) (whyStep, bool) {
	var assume *types.Func
	if own, ok := key.(ownReason); ok {
		key = own.key
		if fn, ok := key.(*types.Func); ok {
			assume = fn
		} else {
			assume = p.litEncl(key)
		}
	}
	if fn, ok := key.(*types.Func); ok {
		if t := p.linkTargets[fn]; t != nil {
			return whyStep{BlockStep{p.Fset.Position(fn.Pos()), "is linked (go:linkname) to " + blockFuncName(t)}, t}, p.async[t]
		}
	}
	b, ok := x.bodies[key]
	if !ok {
		return whyStep{}, false
	}
	if b.body == nil {
		what := "has no Go body"
		if b.js != nil {
			what = fmt.Sprintf("awaits the Promise that the JavaScript function %s of %q returns (//goesm:import ... await)", b.js.name, b.js.spec)
		}
		return whyStep{BlockStep: BlockStep{p.Fset.Position(b.pos), what}}, true
	}
	return p.whyIn(x, b.info, b.body, assume)
}

// whyIn returns the first operation or call in n, in source order, that
// blocks, and false if there is none. The tracked parameters of assume do
// not (see unitBlocksIn).
func (p *Program) whyIn(x *explainer, info *types.Info, n ast.Node, assume *types.Func) (whyStep, bool) {
	var (
		found  whyStep
		done   bool
		inGo   = map[*ast.CallExpr]bool{}
		nowait = map[ast.Node]bool{}
	)
	consider := func(at token.Pos, what string, next any) {
		if !done {
			found, done = whyStep{BlockStep{p.Fset.Position(at), what}, next}, true
		}
	}
	inspectLive(info, n, func(n ast.Node) bool {
		if done {
			return false
		}
		switch n := n.(type) {
		case *ast.FuncLit:
			return false // its own unit
		case *ast.GoStmt:
			inGo[n.Call] = true
		case *ast.SendStmt:
			if !nowait[n] {
				consider(n.Arrow, "sends on a channel", nil)
			}
		case *ast.UnaryExpr:
			if n.Op == token.ARROW && !nowait[n] {
				consider(n.OpPos, "receives from a channel", nil)
			}
		case *ast.SelectStmt:
			hasDefault := false
			for _, c := range n.Body.List {
				if c.(*ast.CommClause).Comm == nil {
					hasDefault = true
				}
			}
			if !hasDefault {
				consider(n.Select, "waits in a select statement", nil)
				break
			}
			for _, c := range n.Body.List {
				switch comm := c.(*ast.CommClause).Comm.(type) {
				case *ast.SendStmt:
					nowait[comm] = true
				case *ast.ExprStmt:
					nowait[unparen(comm.X)] = true
				case *ast.AssignStmt:
					nowait[unparen(comm.Rhs[0])] = true
				}
			}
		case *ast.RangeStmt:
			switch under(info.TypeOf(n.X)).(type) {
			case *types.Chan:
				consider(n.For, "ranges over a channel", nil)
			case *types.Signature:
				u := &unit{encl: p.encls[n]}
				p.classifyFunc(info, n.X, u)
				if what, to, ok := p.whyBlocker(x, u, nil, assume); ok {
					consider(n.X.Pos(), "ranges over a function: "+what, to)
				}
			}
		case *ast.CallExpr:
			if inGo[n] || !p.CallBlocksIn(info, n, assume) {
				break
			}
			u := &unit{encl: p.encls[n]}
			p.classifyCall(info, n, u, false)
			if what, to, ok := p.whyBlocker(x, u, n, assume); ok {
				consider(n.Pos(), what, to)
			}
		}
		return true
	})
	return found, done
}

// whyBlocker returns why the calls classified in u (one call, call, or the
// iterator call of a range statement when call is nil) block, and the unit
// the call leads to, following unitBlocksIn.
func (p *Program) whyBlocker(x *explainer, u *unit, call *ast.CallExpr, assume *types.Func) (string, any, bool) {
	if u.blocking && call != nil {
		if p.waitLocks[call] != nil {
			return "calls " + types.ExprString(call.Fun) + ", which waits while another goroutine holds the lock", x.locks[call], true
		}
		if p.pullCalls[call] {
			return "calls a function of iter.Pull, which waits for the iterator", nil, true
		}
		return "blocks", nil, true
	}
	for _, c := range u.callees {
		if p.blocksIn(c, assume) {
			return "calls " + p.whyName(c), p.whyKey(c, assume), true
		}
	}
	for _, c := range u.varFns {
		if p.valueBlocks(c, assume) && p.valueLive(c) {
			return "calls a function variable that holds " + p.whyName(c), p.whyKey(c, assume), true
		}
	}
	for _, s := range u.sites {
		if !p.siteBlocks(s, assume) {
			continue
		}
		if p.asyncA[s.fn] {
			return "calls " + blockFuncName(s.fn), ownReason{s.fn}, true
		}
		// s.fn may block only through what it is passed: the chain goes
		// on in s.fn, at its call of what this call passes.
		return "calls " + blockFuncName(s.fn), s.fn, true
	}
	ifaceCalls := u.ifaceCalls
	if assume != nil {
		u = &unit{key: u.key, encl: u.encl, dynSigs: u.dynSigs}
	}
	param := "a function parameter"
	if call != nil {
		if pc := p.paramCalls[call]; pc.fn != nil {
			param = "its function parameter " + paramName(pc.fn, pc.idx)
		}
	}
	for _, c := range u.paramFns {
		if p.valueBlocks(c, nil) && p.valueLive(c) {
			return "calls " + param + ", which may be " + p.whyName(c), p.whyKey(c, nil), true
		}
	}
	for _, d := range u.paramDyn {
		if p.nonEsc[d.fn][d.idx] {
			if b := p.paramBlocker(d.fn, d.idx, d.sig, map[paramKey]bool{}); b != nil {
				return p.whyThrough(x, "calls its function parameter "+paramName(d.fn, d.idx)+", which may be ", b)
			}
		} else if b := p.dynSigBlocker(d.sig, u, p.units); b != nil {
			return p.whyThrough(x, "calls its function parameter "+paramName(d.fn, d.idx)+", which may be ", b)
		}
	}
	for _, s := range u.dynSigs {
		if b := p.dynSigBlocker(s, u, p.units); b != nil {
			return p.whyThrough(x, "calls a function value of type "+types.TypeString(s, qualifier)+", which may be ", b)
		}
	}
	for _, c := range append(ifaceCalls[:len(ifaceCalls):len(ifaceCalls)], u.paramIface...) {
		m := p.ifaceCallBlocker(c.recv, c.fn, map[types.Type]bool{})
		if c.known {
			m, _ = p.typesCallBlocker(c.types, c.fn, nil, map[*types.Var]bool{})
		}
		if m != nil {
			return "calls the method " + c.fn.Name() + " of " + types.TypeString(c.recv, qualifier) + ", which may be " + blockFuncName(m), m, true
		}
	}
	return "", nil, false
}

// whyThrough describes a call that leads to the blocker b (see
// funcArgBlocker and dynSigBlocker).
func (p *Program) whyThrough(x *explainer, what string, b any) (string, any, bool) {
	switch b := b.(type) {
	case *types.Func, *ast.FuncLit, *ast.RangeStmt, *closure:
		return what + p.whyName(b), p.whyKey(b, nil), true
	case ifaceCall:
		if m := p.ifaceCallBlocker(b.recv, b.fn, map[types.Type]bool{}); m != nil {
			return what + "the method value " + types.TypeString(b.recv, qualifier) + "." + b.fn.Name() + ", which may be " + blockFuncName(m), m, true
		}
	case *ast.SelectorExpr:
		if p.waitLockVals[b] != nil {
			return what + "the method value " + types.ExprString(b) + " (" + p.Fset.Position(b.Pos()).String() + "), which waits while another goroutine holds the lock", x.locks[b], true
		}
	case ast.Node:
		return what + "a function that is not known where it is called (" + p.Fset.Position(b.Pos()).String() + ")", nil, true
	}
	return what + "a function that blocks", nil, true
}

// whyName names a unit: a function by its name, a literal by its position.
func (p *Program) whyName(key any) string {
	switch k := key.(type) {
	case *types.Func:
		return blockFuncName(k)
	case *ast.FuncLit:
		return "the function literal at " + p.Fset.Position(k.Pos()).String()
	case *ast.RangeStmt:
		return "the body of the range statement at " + p.Fset.Position(k.Pos()).String()
	case *closure:
		if len(k.sites) == 0 {
			return p.whyName(k.lit)
		}
		s := k.sites[len(k.sites)-1]
		return p.whyName(k.lit) + ", which the call of " + blockFuncName(s.fn) + " at " + p.Fset.Position(s.call.Pos()).String() + " returns"
	}
	return fmt.Sprint(key)
}

// whyKey is the key of explainer.steps for why the function value f blocks,
// in the clone of assume if that is not nil.
func (p *Program) whyKey(f any, assume *types.Func) any {
	if c, ok := f.(*closure); ok {
		f, assume = c.lit, p.closureClone(c, assume)
	}
	if assume != nil && p.litEncl(f) == assume {
		return ownReason{f}
	}
	return f
}

// blockFuncName names a function as Go's error messages do: pkg.F, (*pkg.T).M,
// with the package's name, not its path.
func blockFuncName(fn *types.Func) string {
	fn = fn.Origin()
	sig := fn.Signature()
	if r := sig.Recv(); r != nil {
		return "(" + types.TypeString(r.Type(), qualifier) + ")." + fn.Name()
	}
	if fn.Pkg() == nil {
		return fn.Name()
	}
	return fn.Pkg().Name() + "." + fn.Name()
}

func qualifier(p *types.Package) string { return p.Name() }

// paramName is the name of the parameter idx of fn, or its index.
func paramName(fn *types.Func, idx int) string {
	ps := fn.Signature().Params()
	if idx < ps.Len() && ps.At(idx).Name() != "" && ps.At(idx).Name() != "_" {
		return ps.At(idx).Name()
	}
	return fmt.Sprintf("#%d", idx+1)
}
