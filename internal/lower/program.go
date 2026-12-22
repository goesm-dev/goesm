// Package lower is goesm's semantic lowering: it walks the typed Go AST
// (syntax from go/parser, semantics from go/types, both run by the go
// toolchain via go/packages) and emits one TypeScript module per Go package.
// Go-specific semantics that JavaScript lacks are expressed as calls into
// @goesm/runtime. Go's type checker makes every typing decision; the
// TypeScript types only describe the result (CI checks them with tsc).
package lower

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"sort"
	"strings"
	"sync"

	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/types/typeutil"

	"github.com/goesm-dev/goesm/internal/natives"
)

// Diagnostic is a lowering diagnostic at an original .go position. These are
// goesm limitations ("not yet supported"), never Go compile errors: the
// frontend has already accepted the program.
type Diagnostic struct {
	Pos token.Position
	Msg string
	// Func is the full name of the function a warning is about.
	Func string `json:",omitempty"`
}

func (d Diagnostic) String() string {
	return fmt.Sprintf("%s: %s [goesm lowering]", d.Pos, d.Msg)
}

// Program holds whole-program facts needed while lowering any one package.
type Program struct {
	Fset *token.FileSet
	Pkgs []*packages.Package

	byTypes map[*types.Package]*packages.Package
	std     map[*packages.Package]bool

	// async is the set of functions (declarations by *types.Func, literals by
	// *ast.FuncLit) that may block and are therefore lowered to async
	// functions.
	async map[any]bool
	// tracked, paramCalls and paramUses are the tracked parameters of
	// declared functions, the calls through them and their uses; asyncA
	// the functions that block even when their parameter uses do not, with
	// the literals and range statements in these functions that do, and
	// cloned the functions that get a synchronous clone (paramsync.go);
	// hasBody are those whose Go body is lowered.
	tracked    map[*types.Func]map[*types.Var]trackedVar
	paramCalls map[*ast.CallExpr]paramCall
	paramUses  map[*types.Func][]map[string]paramUse
	asyncA     map[any]bool
	cloned     map[*types.Func]bool
	hasBody    map[*types.Func]bool
	// nonEsc are the tracked function parameters that are only called,
	// compared with nil or passed on as such parameters; argOnly the
	// function literals, functions and method values only passed as them,
	// which are not function values; sitesOf the static calls of each
	// function, and unsited the functions also called where no unit is
	// scanned; localLits the local variables holding a literal only passed
	// as them.
	nonEsc    map[*types.Func]map[int]bool
	argOnly   map[ast.Expr]bool
	localLits map[*types.Var]*ast.FuncLit
	sitesOf   map[*types.Func][]siteRef
	unsited   map[*types.Func]bool
	// syncOnly are blocking-looking functions lowered as synchronous
	// (natives.Sync, and the function literals inside them).
	syncOnly map[any]bool
	// boxed are variables that need a Cell because their address is taken
	// (or, for package variables, because another package assigns them).
	boxed map[*types.Var]bool
	// funcVars are the function variables that only hold the functions
	// listed (funcvars.go): *types.Func, *ast.FuncLit or *closure.
	funcVars map[*types.Var][]any
	// funcFieldStores are the declared functions stored in fields of
	// funcVars, by the identifier that stores them (reach.go).
	funcFieldStores map[*ast.Ident]*types.Var
	// heldFuncs are the containedFuncs that the other function variables
	// hold besides functions that are not known (funcvars.go).
	heldFuncs map[*types.Var][]any
	// containedFuncs are the function values that only function variables
	// hold whose uses are known: no call of another function value calls
	// them (funcvars.go), unless it is one of the escaped closures of a
	// function literal.
	containedFuncs map[any]bool
	escaped        map[*ast.FuncLit][]any
	// closures are the function literals known by the calls that made them
	// (closures.go).
	closures map[closureKey]*closure
	// newClosures are those that propagateClosures has not seen, and
	// returned those that a run of a function returns itself.
	newClosures []*closure
	returned    map[*types.Func][]*closure
	// ifaceVars are the interface variables that only hold values of the
	// types listed (ifacevars.go).
	ifaceVars map[*types.Var][]types.Type
	// fieldVars are the variables that funcVars and ifaceVars have for the
	// fields of struct types, by the field: the fields of types that
	// convert into each other share one (valueflow.go).
	fieldVars map[*types.Var]*types.Var
	// unseen are the declared functions that a call that does not name them
	// may call (valueflow.go).
	unseen map[*types.Func]bool
	// abi is what the JavaScript ABI can give Go (valueflow.go), reflects
	// are the uses of reflection of all code, and reflectWalk is what it
	// gets and gives that way (reflectflow.go).
	abi         *entryABI
	reflects    *reflectUses
	reflectWalk *reflectWalk

	units []*unit
	// initUnits are the initializers of package variables, which do not
	// block by themselves (their key is the expression).
	initUnits []*unit
	// funcValues are the functions that can be called through a function
	// value: function literals not called in place, and functions or
	// methods referenced other than as the callee of a call.
	funcValues map[any]bool
	// methodExprs are the function types of method expressions used as
	// values (T.M, (*T).M, I.M), by method name: calling such a value
	// passes the receiver as the first argument.
	methodExprs map[string][]*types.Signature
	// ifaceVals are the interface (and type parameter) methods used as
	// method values (x.M with x an interface): calling such a value calls
	// the method of x's dynamic type.
	ifaceVals []ifaceCall
	// ifaceImpls are the methods of the types stored in interface values,
	// by name (see findIfaceTypes).
	ifaceImpls map[string][]ifaceImpl
	implCache  map[[2]any]bool
	msets      typeutil.MethodSetCache
	// ifaceTypes are the types stored in interface values, with what
	// reflection reaches from them (findIfaceTypes).
	ifaceTypes *ifaceTypes
	boxes      sync.Map // boxKey -> *boxInfo (box.go)
	// lockCalls are the program's sync.Mutex, RWMutex and Locker Lock and
	// RLock calls; waitLocks those lowered to a waiting variant, and
	// escMutexes the mutexes whose address escapes (lockcheck.go).
	lockCalls  []mutexCall
	waitLocks  map[*ast.CallExpr]*types.Func
	escMutexes map[types.Object]bool
	// lockVals are the Lock and RLock method values and method expression
	// values; waitLockVals those bound to a waiting variant.
	lockVals     []lockVal
	waitLockVals map[*ast.SelectorExpr]*types.Func
	// goexits are the functions that may call runtime.Goexit.
	goexits map[any]bool
	// instArgs are the type arguments of the instantiations of each generic
	// function; encls the declared function each call, function literal and
	// range statement is in (see unit.encl).
	instArgs map[*types.Func][]*types.TypeList
	encls    map[ast.Node]*types.Func
	// pullCalls are the calls of the next and stop functions of iter.Pull
	// and Pull2 calls whose results are only called (see findPullCalls);
	// pullKept the coroutine functions some of whose results go elsewhere.
	pullCalls map[*ast.CallExpr]bool
	pullKept  map[string]bool
	// usesPull is set when the program calls iter.Pull or Pull2: function
	// literals that are sequences then have generators (seqgen.go).
	usesPull bool

	// stdWritten are the names of os.Stdout and os.Stderr if the program
	// changes them (printcall.go).
	stdWritten map[string]bool

	// //go:linkname pulls (bodyless functions) and the functions providing
	// their symbols (see linkname.go): linkProvidesAll for every pull,
	// linkProvides for the pulls reachable code calls (reach.go).
	linkPulls       map[*types.Func]string
	linkProvides    map[*types.Func]string
	linkProvidesAll map[*types.Func]string
	linkTargets     map[*types.Func]*types.Func

	// ifaceMethods are the methods of the program's interface types, by
	// name, and allMethods is set when reflection enumerates methods; they
	// decide which methods method tables list (see methods.go).
	ifaceMethods map[string][]ifaceMethod
	allMethods   bool
	// calledMethods are the interface methods that the code reachable
	// from the program's roots calls, by name: a table lists the other
	// methods of ifaceMethods without their functions (see reach.go).
	calledMethods map[string][]ifaceMethod
	// printedMethods are the Error and String methods of the types of
	// panic values, which the runtime calls to print them (reach.go).
	printedMethods map[*types.Func]bool
	// reachedFuncs are the full names of the functions of the standard
	// library and dependencies that the code reachable from the roots uses
	// (reach.go).
	reachedFuncs map[string]bool
	// reachedBodies are the declared functions whose bodies the code
	// reachable from the roots may run (reach.go).
	reachedBodies map[*types.Func]bool
	// reachedVarInits are the package variable initializers that run
	// (reach.go).
	reachedVarInits map[ast.Node]bool
	// live, once set (refineBlocking), reports whether the code of a unit
	// may run: the blocking analysis then ignores the rest.
	live func(key any) bool
	// storedMethods are the methods of the types stored in interface
	// values (ifaceImpls), the only ones an interface call can reach
	// (reach.go).
	storedMethods map[*types.Func]bool
	// reflectedMethods are those of the types whose values reflection may
	// get in reachable code (storedflow.go).
	reflectedMethods map[*types.Func]bool
	// liveReflects are the uses of reflection of reachable code (reach.go):
	// the methods it may call are those it looks up, any exported one, or
	// those of the names it passes to MethodByName if they are known at
	// compile time.
	liveReflects *reflectUses
	// reachedInits are the init functions that run: those with effects,
	// and those that only assign package variables reachable code uses
	// (reach.go).
	reachedInits map[*types.Func]bool
	reachOnce    sync.Once
	// leftOutFuncs are the functions reach leaves out as never called,
	// which are lowered as synchronous stubs (leftOut in emit.go).
	leftOutFuncs map[*types.Func]bool
	// fieldLeftOut are the standard library functions only stored in
	// function fields that reachable code never calls or reads (reach.go),
	// lowered as stubs (leftOut in emit.go).
	fieldLeftOut map[*types.Func]bool
	// lazyVars are the package variables whose initializers have no
	// effect, and lazyInits the init functions that only assign the
	// package variables listed (effects.go).
	lazyVars  map[*types.Var]bool
	lazyInits map[*types.Func][]*types.Var
	// eff is the last effect analysis, whose function summaries
	// sharearg.go asks; shareArgs holds what sharearg.go found.
	eff *effAnalysis
	shareArgs
	effectsOnce sync.Once
	// anyHandles are the exported methods of the handles that cross the
	// entry package's JS calling ABI inside interface values (see
	// anyHandleMethods); anyHandlesOnce computes them.
	anyHandles     map[*types.Func]bool
	anyHandlesOnce sync.Once
	// unicodeClasses is set when the program may parse \p or \P in a
	// regular expression (UnicodeClasses).
	unicodeClasses bool
	// regexpPatterns are the jsPattern entries of the patterns the program
	// compiles, and regexpGo is set when it may compile a pattern that is
	// not among them (RegexpJS).
	regexpPatterns map[string]string
	regexpGo       bool
	// jsonV2 is set when the program has methods of json v2's own
	// interfaces (JSONv2).
	jsonV2     bool
	jsonV2Once sync.Once
	// httpDialers is set when the program may give a net/http.Transport a
	// dialer of its own (HTTPDialers).
	httpDialers     bool
	httpDialersOnce sync.Once
	// protoUsed is what the program's messages use of the protobuf runtime
	// (protoUse).
	protoUsed    *protoUse
	protoUseOnce sync.Once
	// recovers are the declared functions that call recover (Recovers).
	recovers     map[*types.Func]bool
	recoversOnce sync.Once
	// initAfter are the import paths of the packages whose modules the
	// modules of packages import to be initialized after them (InitAfter).
	initAfter     map[*packages.Package]string
	initAfterOnce sync.Once

	// pureEmitters answer returnsPure for the functions of imported
	// packages (PureEmitter).
	pureEmitters map[*types.Package]*pkgEmitter

	// Entries are the paths of the packages a build starts from, whose
	// exported functions and methods JavaScript calls (Options.Entries);
	// see reach.go.
	Entries map[string]bool

	importedEntries     map[string]bool
	importedEntriesOnce sync.Once

	// why explains what blocks (Blocking).
	why     *explainer
	whyOnce sync.Once

	// TracksGoroutines is set when the program uses goroutine-local storage
	// (runtime.GetTraceContextFromGLS and friends): async functions then
	// restore the running goroutine after every await.
	TracksGoroutines bool

	// Deps are the packages of third-party modules (see loader.Program).
	// Like the standard library, their functions that goesm cannot lower
	// become stubs that panic when called.
	Deps map[*packages.Package]bool

	Diags []Diagnostic
	// Warns are standard library and dependency functions that were
	// replaced by stubs that panic when called.
	Warns []Diagnostic
}

func (p *Program) errorf(pos token.Pos, format string, args ...any) {
	p.Diags = append(p.Diags, Diagnostic{Pos: p.Fset.Position(pos), Msg: fmt.Sprintf(format, args...)})
}

// SetEntries sets the entry packages (Options.Entries), and runs the
// analyses that depend on them: JavaScript calls the exported functions and
// methods of an entry with values of its own and functions Go returned to
// it, and the code reachable from them is what runs.
func (p *Program) SetEntries(paths []string) {
	p.Entries = map[string]bool{}
	for _, e := range paths {
		p.Entries[e] = true
	}
	p.protoUse() // which changes the syntax the analyses go through
	p.analyzeBlocking()
	p.refineBlocking()
}

// ImportedEntry reports whether the entry package path is also imported by
// another package of the program, as a component's package imports a
// package that JavaScript imports too. JavaScript calls the exported
// functions of an entry under their Go names, through wrappers that convert
// its values (exportWrapper); such an entry also exports the functions
// themselves, for the Go code importing it, as Name$go, and its exported
// methods as Type$Method$go (goMethodSuffix).
func (p *Program) ImportedEntry(path string) bool {
	p.importedEntriesOnce.Do(func() {
		p.importedEntries = map[string]bool{}
		for _, pkg := range p.Pkgs {
			for _, ip := range pkg.Types.Imports() {
				if p.Entries[ip.Path()] {
					p.importedEntries[ip.Path()] = true
				}
			}
		}
	})
	return p.importedEntries[path]
}

// goName is the name Go code of other packages refers to the package-level
// object obj by: its Go name, or Name$go for an exported function of an
// imported entry (ImportedEntry).
func (p *Program) goName(obj types.Object) string {
	if fn, ok := obj.(*types.Func); ok && fn.Exported() && fn.Signature().TypeParams().Len() == 0 && fn.Signature().Recv() == nil && p.ImportedEntry(fn.Pkg().Path()) {
		return fn.Name() + "$go"
	}
	return obj.Name()
}

// goMethodSuffix is what the name Go code of other packages calls the
// method fn by adds to Type$Method: $go for an exported method of an
// imported entry (ImportedEntry), whose Type$Method is the wrapper
// JavaScript calls.
func (p *Program) goMethodSuffix(fn *types.Func) string {
	if fn.Exported() && fn.Signature().RecvTypeParams().Len() == 0 && p.ImportedEntry(fn.Pkg().Path()) {
		return "$go"
	}
	return ""
}

// NewProgram returns the program of the loaded packages (dependencies
// first). std is the set of standard library packages. SetEntries analyses
// it.
func NewProgram(fset *token.FileSet, pkgs []*packages.Package, std map[*packages.Package]bool) *Program {
	p := &Program{
		Fset:     fset,
		Pkgs:     pkgs,
		std:      std,
		byTypes:  map[*types.Package]*packages.Package{},
		async:    map[any]bool{},
		syncOnly: map[any]bool{},

		tracked:    map[*types.Func]map[*types.Var]trackedVar{},
		paramCalls: map[*ast.CallExpr]paramCall{},
		paramUses:  map[*types.Func][]map[string]paramUse{},
		asyncA:     map[any]bool{},
		boxed:      map[*types.Var]bool{},

		ifaceImpls:   map[string][]ifaceImpl{},
		implCache:    map[[2]any]bool{},
		waitLocks:    map[*ast.CallExpr]*types.Func{},
		waitLockVals: map[*ast.SelectorExpr]*types.Func{},
	}
	for _, pkg := range pkgs {
		p.byTypes[pkg.Types] = pkg
		if !std[pkg] {
			dropJSImportBodies(pkg)
		}
	}
	p.analyzeAddrs()
	p.analyzeLinknames()
	p.TracksGoroutines = usesGLS(pkgs)
	p.findDynMethods()
	return p
}

// usesGLS reports whether a package refers to goroutine-local storage.
func usesGLS(pkgs []*packages.Package) bool {
	for _, pkg := range pkgs {
		if pkg.PkgPath == "runtime" {
			continue
		}
		for _, obj := range pkg.TypesInfo.Uses {
			if fn, ok := obj.(*types.Func); ok && fn.Pkg() != nil && fn.Pkg().Path() == "runtime" && strings.HasSuffix(fn.Name(), "GLS") {
				return true
			}
		}
	}
	return false
}

func isAggregate(t types.Type) bool {
	switch t.Underlying().(type) {
	case *types.Struct, *types.Array:
		return true
	}
	return false
}

func unparen(e ast.Expr) ast.Expr { return ast.Unparen(e) }

// constCond reports the value of an if statement's condition that is a
// constant, like Go's `const debug = false; if debug { ... }`.
func constCond(info *types.Info, cond ast.Expr) (val, ok bool) {
	tv, found := info.Types[cond]
	if !found || tv.Value == nil || tv.Value.Kind() != constant.Bool {
		return false, false
	}
	return constant.BoolVal(tv.Value), true
}

// inspectLive is ast.Inspect, without the branches of if statements that a
// constant condition never runs. Go compiles no code for them, and neither
// does goesm (ifStmt), so the analyses of what the code calls leave them out.
func inspectLive(info *types.Info, root ast.Node, f func(ast.Node) bool) {
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		s, ok := n.(*ast.IfStmt)
		if !ok {
			return f(n)
		}
		val, ok := constCond(info, s.Cond)
		if !ok {
			return f(n)
		}
		if !f(n) {
			return false
		}
		if s.Init != nil {
			ast.Inspect(s.Init, visit)
		}
		ast.Inspect(s.Cond, visit)
		if val {
			ast.Inspect(s.Body, visit)
		} else if s.Else != nil {
			ast.Inspect(s.Else, visit)
		}
		f(nil)
		return false
	}
	ast.Inspect(root, visit)
}

// analyzeAddrs finds variables whose address is taken explicitly (&x) or
// implicitly (x.M() with a pointer receiver), and package variables assigned
// from other packages (ES module bindings are read-only for importers).
func (p *Program) analyzeAddrs() {
	for _, pkg := range p.Pkgs {
		info := pkg.TypesInfo
		varOf := func(e ast.Expr) *types.Var {
			switch e := unparen(e).(type) {
			case *ast.Ident:
				v, _ := info.Uses[e].(*types.Var)
				if v == nil {
					v, _ = info.Defs[e].(*types.Var)
				}
				return v
			case *ast.SelectorExpr:
				if _, ok := info.Selections[e]; !ok {
					v, _ := info.Uses[e.Sel].(*types.Var)
					return v
				}
			}
			return nil
		}
		box := func(v *types.Var) {
			if v != nil && !v.IsField() && !isAggregate(v.Type()) {
				p.boxed[v] = true
			}
		}
		for _, f := range pkg.Syntax {
			ast.Inspect(f, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.UnaryExpr:
					if n.Op == token.AND {
						box(varOf(n.X))
					}
				case *ast.SelectorExpr:
					sel, ok := info.Selections[n]
					if !ok || sel.Kind() != types.MethodVal || len(sel.Index()) != 1 {
						return true
					}
					fn := sel.Obj().(*types.Func)
					recv := fn.Signature().Recv()
					if recv == nil {
						return true
					}
					if _, isPtr := recv.Type().(*types.Pointer); isPtr {
						if _, xPtr := info.TypeOf(n.X).Underlying().(*types.Pointer); !xPtr {
							box(varOf(n.X))
						}
					}
				case *ast.AssignStmt:
					for _, l := range n.Lhs {
						if v := varOf(l); v != nil && v.Pkg() != pkg.Types && v.Parent() == v.Pkg().Scope() {
							box(v)
						}
					}
				case *ast.IncDecStmt:
					if v := varOf(n.X); v != nil && v.Pkg() != pkg.Types && v.Parent() == v.Pkg().Scope() {
						box(v)
					}
				}
				return true
			})
		}
	}
}

// Blocking analysis. A Go function is lowered to an async JS function iff it
// may block: it performs a channel operation or select, calls (or defers) a
// function that may block, or makes a dynamic call (function value or
// interface method) that may reach one. Function values are resolved
// conservatively by signature over the whole program, interface methods by
// the types stored in interface values (see findIfaceTypes).
type unit struct {
	key      any // *types.Func or *ast.FuncLit
	sig      *types.Signature
	isMethod bool
	name     string
	blocking bool
	callees  []any
	// varFns are the functions the function variables it calls hold
	// (funcvars.go); one that never runs is never stored either.
	varFns     []any
	dynSigs    []*types.Signature
	ifaceCalls []ifaceCall
	// sites are the static calls of declared functions, and paramDyn,
	// paramFns and paramIface the calls through tracked parameters
	// (paramsync.go); paramFns are the functions a tracked parameter of
	// known values (funcvars.go) holds. goSites are the static calls of go
	// statements.
	sites      []callSite
	goSites    []callSite
	paramDyn   []paramDyn
	paramFns   []any
	paramIface []ifaceCall
	lockCalls  []*ast.CallExpr // sync Lock and RLock calls (lockcheck.go)
	goexit     bool            // calls runtime.Goexit
	// encl is the declared function whose body the unit is or is in.
	encl *types.Func
}

// findEncls sets p.encls, p.syncOnly and p.hasBody, and finds the tracked
// parameters of the declared functions.
func (p *Program) findEncls() {
	p.encls, p.hasBody = map[ast.Node]*types.Func{}, map[*types.Func]bool{}
	for _, pkg := range p.Pkgs {
		info := pkg.TypesInfo
		for _, f := range pkg.Syntax {
			for _, d := range f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					continue
				}
				fn := info.Defs[fd.Name].(*types.Func)
				sync := natives.Sync(fn.FullName()) && p.std[pkg]
				if sync {
					p.syncOnly[fn] = true
				}
				ast.Inspect(fd.Body, func(n ast.Node) bool {
					switch n.(type) {
					case *ast.FuncLit, *ast.RangeStmt:
						if sync {
							p.syncOnly[n] = true
						}
						p.encls[n] = fn
					case *ast.CallExpr:
						p.encls[n] = fn
					}
					return true
				})
				p.hasBody[fn] = p.goBody(fn, fd)
				p.trackParams(info, fn, fd)
			}
		}
	}
}

func (p *Program) analyzeBlocking() {
	p.findPullCalls()
	p.usesPull = p.usesPullFuncs()
	p.stdWritten = findStdWrites(p.Pkgs)
	p.findEncls()
	p.reflects = p.findReflectUses()
	p.findABI()
	convs := p.findIfaceTypes()
	p.walkReflected()
	flow := p.findFlow(convs)
	p.findFuncVars(flow)
	p.findIfaceVars(flow)
	var units []*unit
	add := func(u *unit, encl *types.Func) {
		u.encl = encl
		units = append(units, u)
	}
	for _, pkg := range p.Pkgs {
		info := pkg.TypesInfo
		inspect := func(d ast.Decl) {
			var encl *types.Func
			ast.Inspect(d, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.FuncDecl:
					if n.Body == nil {
						// A JS function returning a Promise blocks
						// (jsimport.go).
						if d := funcJSImport(n); d != nil && d.await && !p.std[pkg] {
							fn := info.Defs[n.Name].(*types.Func)
							units = append(units, &unit{key: fn, sig: fn.Signature(), name: fn.Name(), blocking: true})
						}
						return false
					}
					fn := info.Defs[n.Name].(*types.Func)
					encl = fn
					add(p.scanUnit(pkg, fn, fn.Signature(), n.Recv != nil, fn.Name(), n.Body), encl)
				case *ast.FuncLit:
					sig, _ := info.TypeOf(n).(*types.Signature)
					add(p.scanUnit(pkg, n, sig, false, "", n.Body), encl)
				case *ast.RangeStmt:
					// A range-over-func body is the yield function passed
					// to the iterator: its own unit, and a function value.
					if sig, ok := under(info.TypeOf(n.X)).(*types.Signature); ok && sig.Params().Len() == 1 {
						if yield, ok := sig.Params().At(0).Type().Underlying().(*types.Signature); ok {
							add(p.scanUnit(pkg, n, yield, false, "", n.Body), encl)
						}
					}
				}
				return true
			})
		}
		for _, f := range pkg.Syntax {
			for _, d := range f.Decls {
				inspect(d)
				if gd, ok := d.(*ast.GenDecl); ok && gd.Tok == token.VAR {
					for _, spec := range gd.Specs {
						for _, x := range spec.(*ast.ValueSpec).Values {
							p.initUnits = append(p.initUnits, p.scanUnit(pkg, x, nil, false, "", x))
						}
					}
				}
			}
		}
	}
	p.units = units
	p.instArgs = map[*types.Func][]*types.TypeList{}
	for _, pkg := range p.Pkgs {
		for id, inst := range pkg.TypesInfo.Instances {
			if fn, ok := pkg.TypesInfo.Uses[id].(*types.Func); ok {
				p.instArgs[fn.Origin()] = append(p.instArgs[fn.Origin()], inst.TypeArgs)
			}
		}
	}
	p.findNonEscaping()
	p.funcValues, p.methodExprs = p.findFuncValues()
	for _, u := range units {
		if _, ok := u.key.(*ast.RangeStmt); ok {
			p.funcValues[u.key] = true
		}
	}
	p.findParamUses()
	p.propagateBlocking()
	for p.findWaitLocks() {
		p.propagateBlocking()
	}
	p.findClones()
}

// refineBlocking redoes the blocking analysis for the code reachable from
// the roots (reach.go), once the entries are known. The first analysis
// takes every function of every package into account: an io.Pipe that only
// net/http's client and connect-go's client streams use makes io.Reader's
// Read block, and with it io.ReadAll, everything that formats with fmt
// (through protobuf's Format methods) and every caller of those, in a
// Worker that serves requests and never runs that code. Code that cannot run
// cannot make other code wait: the second analysis lets a call through an
// interface block only for the methods of the types reachable code stores
// in interface values, a call of a function value only for the function
// values of reachable code, and a call through a tracked parameter only for
// the arguments of reachable calls. Unreachable code keeps what the first
// analysis decided. The second analysis finds a subset of the first's
// blocking functions, so what was decided from those (the package
// initializers without effects, effects.go, which reach depends on) stays
// sound.
func (p *Program) refineBlocking() {
	p.reachOnce.Do(p.reach)
	encl := map[any]*types.Func{}
	for _, u := range p.units {
		if u.encl != nil && u.key != any(u.encl) {
			encl[u.key] = u.encl
		}
	}
	// The function literals of package variable initializers.
	init := map[any]ast.Node{}
	for _, pkg := range p.Pkgs {
		for _, in := range pkg.TypesInfo.InitOrder {
			init[in.Rhs] = in.Rhs
			ast.Inspect(in.Rhs, func(n ast.Node) bool {
				switch n.(type) {
				case *ast.FuncLit, *ast.RangeStmt:
					init[n] = in.Rhs
				}
				return true
			})
		}
	}
	p.live = func(key any) bool {
		if fn, ok := key.(*types.Func); ok {
			// A function without a body (a JavaScript import or a
			// linkname pull) is reached where it is used.
			return p.reachedBodies[fn.Origin()] || p.reachedFuncs[fn.Origin().FullName()]
		}
		if fn := encl[key]; fn != nil {
			return p.reachedBodies[fn]
		}
		if e := init[key]; e != nil {
			return p.reachedVarInits[e]
		}
		return true
	}
	// Package initializers that call functions only the first analysis
	// found blocking may turn out to have no effect (effects.go), which
	// shrinks what is reachable: the analyses are redone until the
	// initializers without effects stay the same, at most ten times. Code
	// that is no longer reachable keeps what the round before found, so that
	// each round finds a subset of the previous round's blocking functions,
	// and the initializers found without effects by the round before, which
	// reach used, still have none: with what the first analysis found, an
	// initializer had effects again as soon as nothing else called the
	// functions it calls, and every other round kept it (log's std, whose
	// New locks a mutex that writing holds).
	for round := 0; ; round++ {
		if round > 0 {
			p.reach()
		}
		async, asyncA := p.async, p.asyncA
		p.async, p.asyncA = map[any]bool{}, map[any]bool{}
		for k, v := range async {
			if fn, ok := k.(*types.Func); ok && p.leftOutFuncs[fn] {
				continue // a stub
			}
			if v && !p.live(k) {
				p.async[k] = true
			}
		}
		for k, v := range asyncA {
			if v && !p.live(k) {
				p.asyncA[k] = true
			}
		}
		p.cloned = nil
		p.resetClosures()
		p.waitLocks, p.waitLockVals = map[*ast.CallExpr]*types.Func{}, map[*ast.SelectorExpr]*types.Func{}
		p.propagateBlocking()
		for p.findWaitLocks() {
			p.propagateBlocking()
		}
		p.findClones()
		if round == 9 {
			break
		}
		lazyVars, lazyInits := p.lazyVars, p.lazyInits
		p.findEffects()
		if sameKeys(lazyVars, p.lazyVars) && sameKeys(lazyInits, p.lazyInits) {
			break
		}
	}
}

// sameKeys reports whether a and b have the same keys.
func sameKeys[K comparable, V any](a, b map[K]V) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			return false
		}
	}
	return true
}

func (p *Program) propagateBlocking() {
	for changed := true; changed; {
		changed = p.propagateClosures()
		for _, u := range p.units {
			if !p.async[u.key] && p.unitBlocks(u, p.units) {
				p.async[u.key] = true
				changed = true
			}
			if p.async[u.key] && !p.asyncA[u.key] && p.paramUses[u.encl] != nil && p.unitBlocksIn(u, p.units, u.encl) {
				p.asyncA[u.key] = true
				changed = true
			}
		}
		for pull, target := range p.linkTargets {
			if !p.async[pull] && p.async[target] {
				p.async[pull] = true
				changed = true
			}
		}
	}
}

func (p *Program) findFuncValues() (map[any]bool, map[string][]*types.Signature) {
	vals := map[any]bool{}
	exprs := map[string][]*types.Signature{}
	for _, pkg := range p.Pkgs {
		info := pkg.TypesInfo
		for _, f := range pkg.Syntax {
			callees := map[ast.Expr]bool{}
			ast.Inspect(f, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					fun := unparen(n.Fun)
					switch g := fun.(type) {
					case *ast.IndexExpr:
						fun = unparen(g.X)
					case *ast.IndexListExpr:
						fun = unparen(g.X)
					}
					callees[fun] = true
					if sel, ok := fun.(*ast.SelectorExpr); ok {
						callees[sel.Sel] = true
					}
				case *ast.FuncLit:
					if !callees[n] && !p.argOnly[n] {
						vals[n] = true
					}
				case *ast.SelectorExpr:
					if !callees[n] && p.argOnly[n] {
						// Only the receiver's locking matters.
						if sel, ok := info.Selections[n]; ok && sel.Kind() == types.MethodVal {
							p.addLockVal(pkg, n, n.X)
						}
						callees[n.Sel] = true
					} else if !callees[n] {
						if sel, ok := info.Selections[n]; ok && sel.Kind() == types.MethodExpr {
							sig, _ := info.TypeOf(n).Underlying().(*types.Signature)
							if sig != nil {
								exprs[n.Sel.Name] = append(exprs[n.Sel.Name], sig)
							}
							p.addLockVal(pkg, n, nil)
						} else if fn, ok := info.Uses[n.Sel].(*types.Func); ok {
							vals[fn.Origin()] = true
							if sel != nil && sel.Kind() == types.MethodVal {
								p.addLockVal(pkg, n, n.X)
								if recv := fn.Signature().Recv().Type(); isIface(recv) {
									p.ifaceVals = append(p.ifaceVals, ifaceCall{recv: ifaceRecv(sel, recv), fn: fn})
								}
							}
						}
						callees[n.Sel] = true // the Sel ident is visited next
					}
				case *ast.Ident:
					if !callees[n] && !p.argOnly[n] {
						if fn, ok := info.Uses[n].(*types.Func); ok {
							vals[fn.Origin()] = true
						}
					}
				}
				return true
			})
		}
	}
	p.dropUnusedCoroutines(vals)
	return vals, exprs
}

// coroutineFuncs are standard library functions whose function literals
// block (iter.Pull's next, stop and yield switch coroutines). Function
// values are matched to dynamic calls by signature, so they would make
// every call of a func() or func(T) bool value async; they count as
// function values only in programs that use these functions.
var coroutineFuncs = map[string]bool{"iter.Pull": true, "iter.Pull2": true}

// coroutineHelpers are the functions that make the next and stop functions
// Pull and Pull2 return for a generator (internal/natives/patch/iter): their
// function literals are function values exactly when Pull's are.
var coroutineHelpers = map[string]string{"iter.pullGen": "iter.Pull", "iter.pull2Gen": "iter.Pull2"}

// findPullCalls finds the calls of iter.Pull and Pull2 whose results are
// assigned to local variables that are only called: those calls are then
// the only ones of the next and stop functions, which block, and the
// function values need not match every call of a func() or func() (V, bool)
// value. The functions of other calls stay function values (pullKept).
func (p *Program) findPullCalls() {
	p.pullCalls = map[*ast.CallExpr]bool{}
	p.pullKept = map[string]bool{}
	for _, pkg := range p.Pkgs {
		info := pkg.TypesInfo
		uses := map[types.Object][]*ast.Ident{}
		for id, obj := range info.Uses {
			uses[obj] = append(uses[obj], id)
		}
		callees := map[*ast.Ident]bool{} // of the calls of Pull and Pull2
		for _, f := range pkg.Syntax {
			funs := map[*ast.Ident]*ast.CallExpr{} // idents called directly
			var pulls []*ast.CallExpr
			lhs := map[*ast.CallExpr][]*ast.Ident{}
			ast.Inspect(f, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					if id, ok := unparen(n.Fun).(*ast.Ident); ok {
						funs[id] = n
					}
					if fn := calledFunc(info, n); fn != nil && fn.Pkg() != pkg.Types && coroutineFuncs[fn.Origin().FullName()] {
						pulls = append(pulls, n)
						callees[identOf(funcIdent(unparen(n.Fun)))] = true
					}
				case *ast.AssignStmt:
					if n.Tok == token.DEFINE && len(n.Lhs) == 2 && len(n.Rhs) == 1 {
						if c, ok := unparen(n.Rhs[0]).(*ast.CallExpr); ok {
							lhs[c] = identList(n.Lhs)
						}
					}
				case *ast.ValueSpec:
					if len(n.Names) == 2 && len(n.Values) == 1 {
						if c, ok := unparen(n.Values[0]).(*ast.CallExpr); ok {
							lhs[c] = n.Names
						}
					}
				}
				return true
			})
			for _, c := range pulls {
				name := calledFunc(info, c).Origin().FullName()
				ids := lhs[c]
				var calls []*ast.CallExpr
				ok := ids != nil
				for _, id := range ids {
					if !ok || id == nil {
						ok = false
						break
					}
					if id.Name == "_" {
						continue
					}
					v, isVar := info.Defs[id].(*types.Var)
					if !isVar || v.Parent() == nil || v.Parent() == pkg.Types.Scope() {
						ok = false
						break
					}
					for _, u := range uses[v] {
						call, called := funs[u]
						if !called {
							ok = false
							break
						}
						calls = append(calls, call)
					}
				}
				if !ok {
					p.pullKept[name] = true
					continue
				}
				for _, call := range calls {
					p.pullCalls[call] = true
				}
			}
		}
		// Pull as a function value: its results go anywhere.
		for id, obj := range info.Uses {
			if fn, ok := obj.(*types.Func); ok && fn.Pkg() != pkg.Types && coroutineFuncs[fn.Origin().FullName()] && !callees[id] {
				p.pullKept[fn.Origin().FullName()] = true
			}
		}
	}
}

// identList returns the identifiers of es, nil for one that is not.
func identList(es []ast.Expr) []*ast.Ident {
	ids := make([]*ast.Ident, len(es))
	for i, e := range es {
		ids[i], _ = e.(*ast.Ident)
	}
	return ids
}

// calledFunc returns the declared function call calls, if it calls one.
func calledFunc(info *types.Info, call *ast.CallExpr) *types.Func {
	fn, _ := info.Uses[identOf(funcIdent(unparen(call.Fun)))].(*types.Func)
	return fn
}

func (p *Program) dropUnusedCoroutines(vals map[any]bool) {
	used := map[string]bool{}
	decls := map[string]*ast.FuncDecl{}
	declPkgs := map[string]*packages.Package{}
	for _, pkg := range p.Pkgs {
		for _, obj := range pkg.TypesInfo.Uses {
			if fn, ok := obj.(*types.Func); ok && fn.Pkg() != pkg.Types && coroutineFuncs[fn.Origin().FullName()] {
				used[fn.Origin().FullName()] = true
			}
		}
		for _, f := range pkg.Syntax {
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil && fd.Name.Name == "_" {
					// A declaration a natives patch replaced (loader.patch):
					// nothing calls it, so its literals are no values.
					ast.Inspect(fd.Body, func(n ast.Node) bool {
						if lit, ok := n.(*ast.FuncLit); ok {
							delete(vals, lit)
						}
						return true
					})
					continue
				}
				if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
					if fn, ok := pkg.TypesInfo.Defs[fd.Name].(*types.Func); ok && (coroutineFuncs[fn.FullName()] || coroutineHelpers[fn.FullName()] != "") {
						decls[fn.FullName()] = fd
						declPkgs[fn.FullName()] = pkg
					}
				}
			}
		}
	}
	for name, fd := range decls {
		pull := name
		if h := coroutineHelpers[name]; h != "" {
			pull = h
		}
		if used[pull] {
			if !p.pullKept[pull] {
				// Only called where findPullCalls found: drop the
				// function literals assigned to the results, next and
				// stop. yield is passed to the sequence.
				for _, lit := range resultLits(declPkgs[name], fd) {
					delete(vals, lit)
				}
			}
			continue
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if lit, ok := n.(*ast.FuncLit); ok {
				delete(vals, lit)
			}
			return true
		})
	}
}

// resultLits returns the function literals assigned to the named results
// of fd.
func resultLits(pkg *packages.Package, fd *ast.FuncDecl) []*ast.FuncLit {
	info := pkg.TypesInfo
	sig := info.Defs[fd.Name].(*types.Func).Signature()
	results := map[types.Object]bool{}
	for i := 0; i < sig.Results().Len(); i++ {
		results[sig.Results().At(i)] = true
	}
	var lits []*ast.FuncLit
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		if as, ok := n.(*ast.AssignStmt); ok && len(as.Lhs) == len(as.Rhs) {
			for i, l := range as.Lhs {
				id, ok := l.(*ast.Ident)
				lit, isLit := unparen(as.Rhs[i]).(*ast.FuncLit)
				if ok && isLit && results[info.Uses[id]] {
					lits = append(lits, lit)
				}
			}
		}
		return true
	})
	return lits
}

// SyncOnly reports whether a function (*types.Func) or literal is lowered as
// synchronous although it contains channel operations (see natives.Sync).
func (p *Program) SyncOnly(key any) bool { return p.syncOnly[key] }

func (p *Program) unitBlocks(u *unit, units []*unit) bool {
	return p.unitBlocksIn(u, units, nil)
}

// unitBlocksIn is unitBlocks for the synchronous clone of assume
// (paramsync.go): the calls through assume's tracked parameters, and
// passing them on, do not block. A nil assume is unitBlocks.
func (p *Program) unitBlocksIn(u *unit, units []*unit, assume *types.Func) bool {
	if p.syncOnly[u.key] {
		return false
	}
	if fn, ok := u.key.(*types.Func); ok && p.leftOutFuncs[fn] {
		return false // a stub
	}
	if u.blocking {
		return true
	}
	for _, c := range u.callees {
		if p.blocksIn(c, assume) {
			return true
		}
	}
	for _, c := range u.varFns {
		if p.valueBlocks(c, assume) && p.valueLive(c) {
			return true
		}
	}
	for _, s := range u.sites {
		if p.siteBlocks(s, assume) {
			return true
		}
	}
	dynSigs, ifaceCalls := u.dynSigs, u.ifaceCalls
	if assume == nil {
		for _, c := range u.paramFns {
			if p.valueBlocks(c, nil) && p.valueLive(c) {
				return true
			}
		}
		for _, d := range u.paramDyn {
			if p.nonEsc[d.fn][d.idx] {
				if p.paramBlocks(d.fn, d.idx, d.sig, map[paramKey]bool{}) {
					return true
				}
			} else {
				dynSigs = append(dynSigs[:len(dynSigs):len(dynSigs)], d.sig)
			}
		}
		if len(u.paramIface) > 0 {
			ifaceCalls = append(append([]ifaceCall{}, ifaceCalls...), u.paramIface...)
		}
	}
	for _, s := range dynSigs {
		if p.dynSigBlocks(s, u, units) {
			return true
		}
	}
	for _, c := range u.lockCalls {
		if p.waitLocks[c] != nil {
			return true
		}
	}
	for _, c := range ifaceCalls {
		if c.known {
			if p.typesCallBlocks(c.types, c.fn, nil) {
				return true
			}
		} else if p.ifaceCallBlocks(c.recv, c.fn, map[types.Type]bool{}) {
			return true
		}
	}
	return false
}

// dynSigBlocks reports whether a call of a function value of signature s,
// in unit u, may block: whether some function value the program has may.
func (p *Program) dynSigBlocks(s *types.Signature, u *unit, units []*unit) bool {
	return p.dynSigBlocker(s, u, units) != nil
}

// dynSigBlocker returns a blocking function value that a call of a function
// value of signature s, in unit u, may call: the key of a unit (a
// *types.Func or a function literal) or a closure of one, the
// *ast.SelectorExpr of a Lock method value that waits, or the ifaceCall of a
// method value of an interface value; nil if there is none.
func (p *Program) dynSigBlocker(s *types.Signature, u *unit, units []*unit) any {
	for _, o := range units {
		if !p.async[o.key] || o.sig == nil || p.live != nil && !p.live(o.key) {
			continue
		}
		if p.funcValues[o.key] {
			if !p.containedFuncs[o.key] {
				if p.valueSigMatch(s, u, o) {
					return o.key
				}
			} else if lit, ok := o.key.(*ast.FuncLit); ok {
				for _, c := range p.escaped[lit] {
					if p.valueBlocks(c, nil) && p.valueSigMatch(s, u, o) {
						return c
					}
				}
			}
		}
		// A method reached through a method expression value: the
		// receiver is the first parameter (an interface for I.M).
		if o.isMethod {
			for _, e := range p.methodExprs[o.name] {
				if sigMatch(s, e) && sigMatch(dropFirstParam(e), o.sig) {
					return o.key
				}
			}
			if p.reflectBinds(o.key.(*types.Func), s) {
				return o.key
			}
		}
	}
	for _, lv := range p.lockVals {
		if p.waitLockVals[lv.sel] != nil && sigMatch(s, lv.sig) {
			return lv.sel
		}
	}
	for _, c := range p.ifaceVals {
		if sigMatch(s, c.fn.Signature()) && p.ifaceCallBlocks(c.recv, c.fn, map[types.Type]bool{}) {
			return c
		}
	}
	return nil
}

// scanUnit returns the unit key, whose code is body: the body of a function,
// or the initializer of a package variable.
func (p *Program) scanUnit(pkg *packages.Package, key any, sig *types.Signature, isMethod bool, name string, body ast.Node) *unit {
	info := pkg.TypesInfo
	u := &unit{key: key, sig: sig, isMethod: isMethod, name: name}
	var inGo map[*ast.CallExpr]bool
	// The channel operations of a select with a default case never wait.
	var nowait map[ast.Node]bool
	inspectLive(info, body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false // separate unit
		case *ast.GoStmt:
			if inGo == nil {
				inGo = map[*ast.CallExpr]bool{}
			}
			inGo[n.Call] = true
		case *ast.SendStmt:
			if !nowait[n] {
				u.blocking = true
			}
		case *ast.UnaryExpr:
			if n.Op == token.ARROW && !nowait[n] {
				u.blocking = true
			}
		case *ast.SelectStmt:
			hasDefault := false
			for _, c := range n.Body.List {
				if c.(*ast.CommClause).Comm == nil {
					hasDefault = true
				}
			}
			if !hasDefault {
				u.blocking = true
				break
			}
			if nowait == nil {
				nowait = map[ast.Node]bool{}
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
				u.blocking = true
			case *types.Signature: // range-over-func calls the iterator
				p.classifyFunc(info, n.X, u)
			}
		case *ast.CallExpr:
			// A `go` call's callee runs on its own goroutine; its arguments
			// are still evaluated here and are visited as children.
			p.classifyCall(info, n, u, inGo[n])
			if fn, ok := info.Uses[identOf(unparen(n.Fun))].(*types.Func); ok && isGoexit(fn) && !inGo[n] {
				u.goexit = true
			}
			if mc, ok := mutexMethod(info, n); ok && mc.slow != nil && !isSyncPkg(pkg) {
				p.lockCalls = append(p.lockCalls, mc)
				if !inGo[n] {
					u.lockCalls = append(u.lockCalls, n)
				}
			}
		}
		return true
	})
	return u
}

// isSyncPkg reports whether pkg is the sync package, whose own locking
// (rlocker, Cond.Wait, lockerSlow) is written for goesm's locks and left out
// of lockcheck.go's analysis.
func isSyncPkg(pkg *packages.Package) bool { return pkg.PkgPath == "sync" }

func (p *Program) classifyCall(info *types.Info, call *ast.CallExpr, u *unit, isGo bool) {
	if isGo {
		if fn := staticCallee(info, call); fn != nil {
			u.goSites = append(u.goSites, callSite{call, fn, info})
		}
		return
	}
	if p.waitLocks[call] != nil || p.pullCalls[call] {
		u.blocking = true
		return
	}
	if pc := p.paramCalls[call]; pc.fn != nil {
		c := &unit{}
		p.classifyFunc(info, call.Fun, c)
		u.paramFns = append(u.paramFns, c.varFns...)
		for _, sig := range c.dynSigs {
			u.paramDyn = append(u.paramDyn, paramDyn{pc.fn, pc.idx, sig})
		}
		u.paramIface = append(u.paramIface, c.ifaceCalls...)
		return
	}
	if fn := staticCallee(info, call); fn != nil {
		u.sites = append(u.sites, callSite{call, fn, info})
		return
	}
	p.classifyFunc(info, call.Fun, u)
}

// classifyFunc records a call of the function expression fun in u.
func (p *Program) classifyFunc(info *types.Info, fun ast.Expr, u *unit) {
	callee := fun
	fun = unparen(fun)
	if tv, ok := info.Types[fun]; ok && tv.IsType() {
		return // conversion
	}
	// Strip explicit instantiation.
	switch f := fun.(type) {
	case *ast.IndexExpr:
		if _, ok := info.Instances[identOf(f.X)]; ok {
			fun = f.X
		}
	case *ast.IndexListExpr:
		fun = f.X
	}
	switch f := unparen(fun).(type) {
	case *ast.FuncLit:
		u.callees = append(u.callees, f)
		return
	case *ast.Ident:
		switch obj := info.Uses[f].(type) {
		case *types.Builtin:
			return
		case *types.Func:
			u.callees = append(u.callees, obj.Origin())
			return
		case *types.Var:
			if p.classifyVar(obj, u) {
				return
			}
		}
	case *ast.CallExpr: // a call of the function a call returns
		fns, known := p.resultValues(info, f, 0, 1)
		u.varFns = append(u.varFns, fns...)
		if known {
			return
		}
	case *ast.SelectorExpr:
		if sel, ok := info.Selections[f]; ok {
			switch sel.Kind() {
			case types.MethodVal, types.MethodExpr:
				fn := sel.Obj().(*types.Func)
				if recv := fn.Signature().Recv().Type(); isIface(recv) {
					c := ifaceCall{recv: ifaceRecv(sel, recv), fn: fn}
					if sel.Kind() == types.MethodVal && isIface(sel.Recv()) {
						c.types, c.known = p.knownTypes(info, f.X)
					}
					u.ifaceCalls = append(u.ifaceCalls, c)
				} else {
					u.callees = append(u.callees, fn.Origin())
				}
				return
			case types.FieldVal:
				if p.classifyVar(p.fieldVar(sel.Obj().(*types.Var)), u) {
					return
				}
			}
		} else if obj, ok := info.Uses[f.Sel].(*types.Func); ok {
			u.callees = append(u.callees, obj.Origin())
			return
		} else if v, ok := info.Uses[f.Sel].(*types.Var); ok {
			if p.classifyVar(v, u) {
				return
			}
		}
	}
	if sig, ok := under(info.TypeOf(callee)).(*types.Signature); ok {
		u.dynSigs = append(u.dynSigs, sig)
	}
}

// classifyVar records a call of the functions known to be in the variable v,
// which may be nil, in u, and reports whether v holds no others.
func (p *Program) classifyVar(v *types.Var, u *unit) bool {
	if v == nil {
		return false
	}
	if fns, ok := p.funcVars[v]; ok {
		u.varFns = append(u.varFns, fns...)
		return true
	}
	u.varFns = append(u.varFns, p.heldFuncs[v]...)
	return false
}

// ifaceRecv returns the type a selected interface method, declared by the
// interface recv, is called through: the type parameter, or the interface
// that has it (hash.Hash for its Write, not io.Writer, which declares it).
// For a struct embedding the interface it is recv.
func ifaceRecv(sel *types.Selection, recv types.Type) types.Type {
	if tp, ok := types.Unalias(sel.Recv()).(*types.TypeParam); ok {
		return tp
	}
	if isIface(sel.Recv()) {
		return sel.Recv()
	}
	return recv
}

func identOf(e ast.Expr) *ast.Ident {
	switch e := unparen(e).(type) {
	case *ast.Ident:
		return e
	case *ast.SelectorExpr:
		return e.Sel
	}
	return nil
}

// dropFirstParam returns sig without its first parameter (the receiver of a
// method expression's function type).
func dropFirstParam(sig *types.Signature) *types.Signature {
	var params []*types.Var
	for i := 1; i < sig.Params().Len(); i++ {
		params = append(params, sig.Params().At(i))
	}
	return types.NewSignatureType(nil, nil, nil, types.NewTuple(params...), sig.Results(), sig.Variadic())
}

func sigMatch(a, b *types.Signature) bool {
	if a.Params().Len() != b.Params().Len() || a.Results().Len() != b.Results().Len() || a.Variadic() != b.Variadic() {
		return false
	}
	return sigMatchIn(a, b, nil, nil)
}

// sigMatchIn is sigMatch with a's and b's type parameters bound by ma and
// mb, where they have them.
func sigMatchIn(a, b *types.Signature, ma, mb map[*types.TypeParam]types.Type) bool {
	if a.Params().Len() != b.Params().Len() || a.Results().Len() != b.Results().Len() || a.Variadic() != b.Variadic() {
		return false
	}
	return mayUnify(a.Params(), b.Params(), ma, mb) && mayUnify(a.Results(), b.Results(), ma, mb)
}

// valueSigMatch reports whether a call of a function value of signature s,
// in unit u, may call the function of unit o. The signatures of functions
// that are or are in generic functions are matched for each of the
// instantiations of those functions in the program.
func (p *Program) valueSigMatch(s *types.Signature, u, o *unit) bool {
	if !sigMatch(s, o.sig) {
		return false
	}
	mas, mbs := p.bindings(u.encl, s), p.bindings(o.encl, o.sig)
	if mas == nil && mbs == nil {
		return true
	}
	if mas == nil {
		mas = []map[*types.TypeParam]types.Type{nil}
	}
	if mbs == nil {
		mbs = []map[*types.TypeParam]types.Type{nil}
	}
	for _, ma := range mas {
		for _, mb := range mbs {
			if sigMatchIn(s, o.sig, ma, mb) {
				return true
			}
		}
	}
	return false
}

// bindings returns the bindings of the type parameters of the generic
// function f for each of its instantiations in the program (none when the
// program never calls it), or nil when sig, a signature in f, has none of
// them.
func (p *Program) bindings(f *types.Func, sig *types.Signature) []map[*types.TypeParam]types.Type {
	if f == nil || f.Signature().TypeParams().Len() == 0 || !hasTypeParam(sig) {
		return nil
	}
	tps := f.Signature().TypeParams()
	ms := []map[*types.TypeParam]types.Type{}
	for _, targs := range p.instArgs[f] {
		m := map[*types.TypeParam]types.Type{}
		for i := 0; i < tps.Len() && i < targs.Len(); i++ {
			m[tps.At(i)] = targs.At(i)
		}
		ms = append(ms, m)
	}
	return ms
}

// mayUnify reports whether some instantiation of the type parameters in a
// and b may make them identical: a type parameter matches any type, but
// one that ma or mb binds matches what its binding may be, and the parts
// around type parameters must match. It is conservative for the local types
// of generic functions, structs and interfaces with type parameters, whose
// instances it does not compare.
func mayUnify(a, b types.Type, ma, mb map[*types.TypeParam]types.Type) bool {
	a, b = types.Unalias(a), types.Unalias(b)
	// A binding's type parameters are another function's.
	if tp, ok := a.(*types.TypeParam); ok {
		if t, ok := ma[tp]; ok {
			return mayUnify(t, b, nil, mb)
		}
		return true
	}
	if tp, ok := b.(*types.TypeParam); ok {
		if t, ok := mb[tp]; ok {
			return mayUnify(a, t, ma, nil)
		}
		return true
	}
	if at, ok := a.(*types.Tuple); ok {
		bt := b.(*types.Tuple)
		for i := 0; i < at.Len(); i++ {
			if !mayUnify(at.At(i).Type(), bt.At(i).Type(), ma, mb) {
				return false
			}
		}
		return true
	}
	if !hasTypeParam(a) && !hasTypeParam(b) {
		// Conversions ignore the tags of struct types.
		return types.IdenticalIgnoreTags(a, b)
	}
	switch a := a.(type) {
	case *types.Named:
		b, ok := b.(*types.Named)
		if !ok || a.Origin() != b.Origin() || a.TypeArgs().Len() != b.TypeArgs().Len() {
			return false
		}
		for i := 0; i < a.TypeArgs().Len(); i++ {
			if !mayUnify(a.TypeArgs().At(i), b.TypeArgs().At(i), ma, mb) {
				return false
			}
		}
		return true
	case *types.Pointer:
		b, ok := b.(*types.Pointer)
		return ok && mayUnify(a.Elem(), b.Elem(), ma, mb)
	case *types.Slice:
		b, ok := b.(*types.Slice)
		return ok && mayUnify(a.Elem(), b.Elem(), ma, mb)
	case *types.Array:
		b, ok := b.(*types.Array)
		return ok && a.Len() == b.Len() && mayUnify(a.Elem(), b.Elem(), ma, mb)
	case *types.Chan:
		b, ok := b.(*types.Chan)
		return ok && a.Dir() == b.Dir() && mayUnify(a.Elem(), b.Elem(), ma, mb)
	case *types.Map:
		b, ok := b.(*types.Map)
		return ok && mayUnify(a.Key(), b.Key(), ma, mb) && mayUnify(a.Elem(), b.Elem(), ma, mb)
	case *types.Signature:
		b, ok := b.(*types.Signature)
		return ok && sigMatchIn(a, b, ma, mb)
	case *types.Basic:
		return false // b has type parameters, which a basic type has not
	}
	return true
}

// outerTypeParams returns the type parameters of the generic function or
// method whose body declares the local type tn, in source order (receiver
// type parameters first). Go makes a local type distinct for each
// instantiation of its function, so they are implicit type parameters of
// it: its descriptor takes their arguments before its own.
func outerTypeParams(tn *types.TypeName) []*types.TypeParam {
	if tn.Pkg() == nil || tn.Parent() == nil || tn.Parent() == tn.Pkg().Scope() {
		return nil
	}
	if v, ok := outerTPs.Load(tn); ok {
		return v.([]*types.TypeParam)
	}
	var tps []*types.TypeParam
	for s := tn.Parent(); s != nil && s != tn.Pkg().Scope(); s = s.Parent() {
		for _, name := range s.Names() {
			if o, ok := s.Lookup(name).(*types.TypeName); ok {
				if p, ok := o.Type().(*types.TypeParam); ok && p.Obj() == o {
					tps = append(tps, p)
				}
			}
		}
	}
	sort.Slice(tps, func(i, j int) bool { return tps[i].Obj().Pos() < tps[j].Obj().Pos() })
	outerTPs.Store(tn, tps)
	return tps
}

var outerTPs sync.Map // *types.TypeName -> []*types.TypeParam

// hasTypeParam reports whether t mentions a type parameter (or is a local
// type of a generic function, see outerTypeParams).
func hasTypeParam(t types.Type) bool {
	seen := map[types.Type]bool{}
	var walk func(t types.Type) bool
	walk = func(t types.Type) bool {
		if t == nil || seen[t] {
			return false
		}
		seen[t] = true
		switch t := types.Unalias(t).(type) {
		case *types.TypeParam:
			return true
		case *types.Named:
			for i := 0; i < t.TypeArgs().Len(); i++ {
				if walk(t.TypeArgs().At(i)) {
					return true
				}
			}
			return len(outerTypeParams(t.Origin().Obj())) > 0
		case *types.Pointer:
			return walk(t.Elem())
		case *types.Slice:
			return walk(t.Elem())
		case *types.Array:
			return walk(t.Elem())
		case *types.Chan:
			return walk(t.Elem())
		case *types.Map:
			return walk(t.Key()) || walk(t.Elem())
		case *types.Tuple:
			for i := 0; i < t.Len(); i++ {
				if walk(t.At(i).Type()) {
					return true
				}
			}
		case *types.Signature:
			return walk(t.Params()) || walk(t.Results())
		case *types.Struct:
			for i := 0; i < t.NumFields(); i++ {
				if walk(t.Field(i).Type()) {
					return true
				}
			}
		case *types.Interface:
			for i := 0; i < t.NumMethods(); i++ {
				if walk(t.Method(i).Type()) {
					return true
				}
			}
		}
		return false
	}
	return walk(t)
}

// CallBlocks reports whether the call may block (and must be awaited).
func (p *Program) CallBlocks(info *types.Info, call *ast.CallExpr) bool {
	return p.CallBlocksIn(info, call, nil)
}

// CallBlocksIn is CallBlocks for a call in the synchronous clone of assume
// (paramsync.go), or, for a nil assume, anywhere else.
func (p *Program) CallBlocksIn(info *types.Info, call *ast.CallExpr, assume *types.Func) bool {
	u := &unit{encl: p.encls[call]}
	p.classifyCall(info, call, u, false)
	return p.unitBlocksIn(u, p.units, assume)
}

// CallAlwaysAsync reports whether a call that may block is always of an
// async function, which returns a Promise: a call of a declared function or
// method, or a waiting lock. A call of a function value or an interface
// method may be of a function that is not async. assume is as for
// CallBlocksIn.
func (p *Program) CallAlwaysAsync(info *types.Info, call *ast.CallExpr, assume *types.Func) bool {
	if p.pullCalls[call] {
		return false // Pull's next and stop do not switch for a generator
	}
	u := &unit{}
	p.classifyCall(info, call, u, false)
	if u.blocking {
		return true
	}
	for _, c := range u.callees {
		if p.blocksIn(c, assume) && !p.syncOnly[c] {
			return true
		}
	}
	for _, s := range u.sites {
		if p.siteBlocks(s, assume) {
			return true
		}
	}
	return false
}

// RangeBlocks reports whether a range-over-func statement's call of its
// iterator may block (and must be awaited). assume is as for CallBlocksIn.
func (p *Program) RangeBlocks(info *types.Info, s *ast.RangeStmt, assume *types.Func) bool {
	u := &unit{encl: p.encls[s]}
	p.classifyFunc(info, s.X, u)
	return p.unitBlocksIn(u, p.units, assume)
}

// Recovers reports whether the body of the declared function fn (an
// origin) calls recover itself, not in a function literal.
func (p *Program) Recovers(fn *types.Func) bool {
	p.recoversOnce.Do(func() {
		p.recovers = map[*types.Func]bool{}
		for _, pkg := range p.Pkgs {
			info := pkg.TypesInfo
			for _, f := range pkg.Syntax {
				for _, d := range f.Decls {
					fd, ok := d.(*ast.FuncDecl)
					if !ok || fd.Body == nil {
						continue
					}
					ast.Inspect(fd.Body, func(n ast.Node) bool {
						switch n := n.(type) {
						case *ast.FuncLit:
							return false
						case *ast.CallExpr:
							if id, ok := unparen(n.Fun).(*ast.Ident); ok {
								if b, ok := info.Uses[id].(*types.Builtin); ok && b.Name() == "recover" {
									if fn, ok := info.Defs[fd.Name].(*types.Func); ok {
										p.recovers[fn] = true
									}
									return false
								}
							}
						}
						return true
					})
				}
			}
		}
	})
	return p.recovers[fn]
}

// LitAsync reports whether a function literal may block. assume is as for
// CallBlocksIn.
func (p *Program) LitAsync(lit *ast.FuncLit, assume *types.Func) bool {
	return p.blocksIn(lit, assume)
}

// RangeBodyAsync reports whether the body of a range-over-func loop (its
// yield function) may block. assume is as for CallBlocksIn.
func (p *Program) RangeBodyAsync(s *ast.RangeStmt, assume *types.Func) bool {
	return p.blocksIn(s, assume)
}

// IsAsync reports whether the function declared by fn may block.
func (p *Program) IsAsync(fn *types.Func) bool { return p.async[fn.Origin()] }

// SortedDiags returns diagnostics in position order.
func (p *Program) SortedDiags() []Diagnostic { return sortDiags(p.Diags) }

// SortedWarns returns warnings in position order.
// SortedWarns returns the warnings about functions that code reachable from
// the program's roots may call: the others are never called, so a stub
// does no harm.
func (p *Program) SortedWarns() []Diagnostic {
	p.reachOnce.Do(p.reach)
	var ws []Diagnostic
	for _, w := range p.Warns {
		if w.Func == "" || p.reachedFuncs[w.Func] {
			ws = append(ws, w)
		}
	}
	return sortDiags(ws)
}

func sortDiags(diags []Diagnostic) []Diagnostic {
	d := append([]Diagnostic(nil), diags...)
	sort.SliceStable(d, func(i, j int) bool {
		a, b := d[i].Pos, d[j].Pos
		if a.Filename != b.Filename {
			return a.Filename < b.Filename
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Column < b.Column
	})
	return d
}

// PureEmitter returns an emitter of the package pkg that only answers
// whether its functions return pure expressions (returnsPure), for the
// lowering of an importer of pkg.
func (p *Program) PureEmitter(pkg *types.Package) *pkgEmitter {
	if pe, ok := p.pureEmitters[pkg]; ok {
		return pe
	}
	if p.pureEmitters == nil {
		p.pureEmitters = map[*types.Package]*pkgEmitter{}
	}
	var pe *pkgEmitter
	if lp := p.byTypes[pkg]; lp != nil {
		pe = newPkgEmitter(p, lp, false)
	}
	p.pureEmitters[pkg] = pe
	return pe
}
