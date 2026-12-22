package lower

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"sort"
	"strings"
)

// Closures of a call. sync.OnceFunc(f) returns a function literal that calls
// f: one f that waits made the literal wait, and with it every function that
// any call of OnceFunc returned. The function literals of a declared
// function with tracked parameters (paramsync.go) therefore have the same
// two versions as the function: those the function itself makes, and those
// its synchronous clone makes, in which the calls of the tracked parameters
// do not wait. A call whose arguments do not wait calls the clone, and a
// variable that holds its result holds the literal of the clone. The function
// variables (funcvars.go) hold such a literal as a closure, which knows the
// call that made it.

// A closure is a function literal made by a run of a declared function that
// is known by the call that started it.
type closure struct {
	lit *ast.FuncLit
	// sites are the calls that led to the function that lit is in, the
	// first of them outermost: OnceFunc(f) in lazy, and lazy's own call.
	sites []callSite
	// home is the declared function whose run made the closure, by lit
	// itself if there are no sites and by the call sites[0] in it
	// otherwise. Only the variables of that run have the closure as such;
	// for the others, home is nil: they have what any run made.
	home *types.Func
	// blocks is whether a call of the closure may block, anywhere and in
	// the clone of home. An argument of the sites may be the closure
	// itself, as in h = wrap(h), so this is found with what blocks
	// (propagateClosures).
	blocks, blocksHome bool
}

// maxClosureSites is how many calls a closure remembers.
const maxClosureSites = 3

type closureKey struct {
	lit   *ast.FuncLit
	sites string
	home  *types.Func
}

// closureOf returns the function value that is lit made by the calls sites
// in a run of home: lit itself if nothing is known of that run.
func (p *Program) closureOf(lit *ast.FuncLit, sites []callSite, home *types.Func) any {
	if len(sites) == 0 && home == nil || len(sites) > maxClosureSites {
		return lit
	}
	var b strings.Builder
	for _, s := range sites {
		fmt.Fprintf(&b, "%p ", s.call)
	}
	k := closureKey{lit, b.String(), home}
	c := p.closures[k]
	if c == nil {
		c = &closure{lit: lit, sites: sites, home: home}
		if p.closures == nil {
			p.closures = map[closureKey]*closure{}
		}
		p.closures[k] = c
		p.newClosures = append(p.newClosures, c)
	}
	return c
}

// litValue returns the function value that the literal lit is in the run of
// the function around it.
func (p *Program) litValue(lit *ast.FuncLit) any {
	if fn := p.encls[lit]; p.tracked[fn] != nil {
		return p.closureOf(lit, nil, fn)
	}
	return lit
}

// foreignValue returns the function value f as others than the run that made
// it have it.
func (p *Program) foreignValue(f any) any {
	if c, ok := f.(*closure); ok && c.home != nil {
		return p.closureOf(c.lit, c.sites, nil)
	}
	return f
}

// resultValue returns what the function value f, a result of the function
// that call calls, is for the function around call.
func (p *Program) resultValue(info *types.Info, call *ast.CallExpr, f any) any {
	c, ok := f.(*closure)
	if !ok || c.home == nil {
		return f
	}
	if fn := staticCallee(info, call); fn != c.home {
		return p.foreignValue(f)
	}
	home := p.encls[call]
	if p.tracked[home] == nil {
		home = nil
	}
	return p.closureOf(c.lit, append([]callSite{{call, c.home, info}}, c.sites...), home)
}

// resultValues returns the functions known to be result i of n of the call
// call, and whether it returns no others.
func (p *Program) resultValues(info *types.Info, call *ast.CallExpr, i, n int) ([]any, bool) {
	v := resultVar(info, call, i, n)
	if v == nil {
		return nil, false
	}
	fns, known := p.funcVars[v]
	if !known {
		fns = p.heldFuncs[v]
	}
	vals := make([]any, len(fns))
	for j, f := range fns {
		vals[j] = p.resultValue(info, call, f)
	}
	return vals, known
}

// valueBlocks reports whether calling the function value f may block, in the
// clone of assume, or anywhere else if assume is nil.
func (p *Program) valueBlocks(f any, assume *types.Func) bool {
	c, ok := f.(*closure)
	if !ok {
		return p.async[f]
	}
	if len(p.newClosures) > 0 {
		p.propagateClosures()
	}
	if assume != nil && c.home == assume {
		return c.blocksHome
	}
	return c.blocks
}

// propagateClosures finds which closures may block, given which functions
// may, and reports whether it found new ones.
func (p *Program) propagateClosures() bool {
	found := false
	for changed := true; changed; {
		changed = false
		p.newClosures = nil
		for _, c := range p.closures {
			if !c.blocks && p.blocksIn(c.lit, p.closureClone(c, nil)) {
				c.blocks, changed, found = true, true, true
			}
			if c.home != nil && !c.blocksHome && p.blocksIn(c.lit, p.closureClone(c, c.home)) {
				c.blocksHome, changed, found = true, true, true
			}
		}
		changed = changed || len(p.newClosures) > 0
	}
	return found
}

// resetClosures forgets what propagateClosures found.
func (p *Program) resetClosures() {
	for _, c := range p.closures {
		c.blocks, c.blocksHome = false, false
	}
}

// closureClone returns the function whose clone made c, or nil.
func (p *Program) closureClone(c *closure, assume *types.Func) *types.Func {
	in := assume
	if c.home != assume {
		in = nil
	}
	for _, s := range c.sites {
		if p.siteWaits(s, in) {
			in = nil
		} else {
			in = s.fn
		}
	}
	return in
}

// blocksIn reports whether the function or literal key may block, as the
// clone of assume has it if key is or is in assume.
func (p *Program) blocksIn(key any, assume *types.Func) bool {
	if assume != nil && p.litEncl(key) == assume {
		return p.asyncA[key]
	}
	return p.async[key]
}

// litEncl returns the declared function that the function literal or range
// statement key is in, or nil.
func (p *Program) litEncl(key any) *types.Func {
	switch n := key.(type) {
	case *ast.FuncLit:
		return p.encls[n]
	case *ast.RangeStmt:
		return p.encls[n]
	}
	return nil
}

// valueLive reports whether the function value f may exist.
func (p *Program) valueLive(f any) bool {
	return p.live == nil || p.live(valueFunc(f))
}

// valueFunc returns the declared function or function literal of the function
// value f.
func valueFunc(f any) any {
	if c, ok := f.(*closure); ok {
		return c.lit
	}
	return f
}

// knownValues returns the functions that the value of x may be, for the
// function around x, if they are all known.
func (p *Program) knownValues(info *types.Info, x ast.Expr) ([]any, bool) {
	x = funcExpr(info, x)
	switch x := x.(type) {
	case *ast.FuncLit:
		return []any{p.litValue(x)}, true
	case *ast.CallExpr:
		return p.resultValues(info, x, 0, 1)
	}
	id := identOf(x)
	if id == nil {
		return nil, false
	}
	switch obj := info.Uses[id].(type) {
	case *types.Nil:
		return nil, true
	case *types.Func:
		if p.funcKnown(info, x, id, obj) {
			return []any{obj.Origin()}, true
		}
	case *types.Var:
		if v := p.varOf(info, x); v != nil {
			fns, ok := p.funcVars[v]
			return fns, ok
		}
	}
	return nil, false
}

// makesClosures reports whether the calls of fn that call its synchronous
// clone get other functions than those of fn itself: some function literal
// it returns waits only for its tracked parameters.
func (p *Program) makesClosures(fn *types.Func) bool {
	for _, c := range p.returned[fn] {
		if p.valueBlocks(c, nil) && !p.valueBlocks(c, fn) {
			return true
		}
	}
	return false
}

// sortValues sorts function values by their position, and closures of one
// literal by their calls.
func sortValues(fns []any) {
	sort.Slice(fns, func(i, j int) bool {
		a, b := valuePos(fns[i]), valuePos(fns[j])
		for k := 0; k < len(a) && k < len(b); k++ {
			if a[k] != b[k] {
				return a[k] < b[k]
			}
		}
		return len(a) < len(b)
	})
}

// valuePos returns the position of the function value f and of the calls that
// made it.
func valuePos(f any) []token.Pos {
	switch f := f.(type) {
	case *types.Func:
		return []token.Pos{f.Pos()}
	case *closure:
		pos := []token.Pos{f.lit.Pos()}
		for _, s := range f.sites {
			pos = append(pos, s.call.Pos())
		}
		if f.home != nil {
			pos = append(pos, f.home.Pos())
		}
		return pos
	}
	return []token.Pos{f.(ast.Node).Pos()}
}
