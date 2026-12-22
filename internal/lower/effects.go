package lower

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Package initialization without effects. Every package a program imports
// is initialized, so a bundle keeps every package variable initializer and
// every init function of every imported package, with everything they call,
// unless it can tell that they have no effect besides computing their
// variables: net/http's TLS defaults, crypto/tls's cipher suite tables,
// nistec's P-256 table and the Unicode normalization tables of x/text kept
// TLS, X.509 and elliptic curves in a Cloudflare Worker serving one Connect
// service, a quarter of its bundle.
//
// This analysis finds the code that has no effect other than writing memory
// it allocated itself, its local variables, and, for an init function, the
// package-level variables it assigns. A variable initializer without effects
// is declared as a pure expression (LazyVar), which bundlers drop with its
// variable when nothing uses it, and code reachable from the program's roots
// reaches it only when it uses the variable (reach.go); the module leaves
// out one that reachable code does not use (VarReached), which the
// TypeScript of a package run without a bundler would evaluate. An init
// function that only assigns package-level variables runs only if reachable
// code uses one of them (InitCalled). A panic is not an effect here: an
// initializer that would panic is left out with its unused variable, as
// bundlers leave out unused pure code, but an init function that assigns
// nothing and calls panic itself, to check its environment, runs. Effects
// are computed again once the blocking analysis knows what is reachable
// (refineBlocking), since an async function is an effect.
//
// GOESM_EFFDEBUG=1 (or the name of a variable or function, as "var
// net/http.DefaultTransport") prints why initializers have effects.
//
// Each function and function literal gets a summary: whether it may have an
// effect the analysis cannot attribute (impure: a channel operation, a
// goroutine, a call through an interface or a function value, a function
// without a Go body, an async function), the parameters whose memory it
// writes, the package-level variables whose memory it writes, and where the
// memory its results reach comes from. Memory is attributed by where the
// value reaching it comes from, its class: memory the code allocated itself
// (fresh), what a parameter reaches, what a package-level variable reaches,
// or anything else (unknown). A value's class is that of what it is loaded
// from (a field of a parameter's struct reaches what the parameter
// reaches), a composite literal's that of the values in it, a local
// variable's that of every value assigned to it or stored in what it
// reaches, a call's result that of the callee's results in terms of its
// arguments. A package-level variable reaches only its own memory if every
// value the program assigns to it is a new allocation; otherwise it is of
// the unknown class. Storing a value into memory of another class makes the
// memory reach the value's: the store counts as a write of the value's class
// too, since later writes through the memory are attributed to its own.
// Summaries of recursive functions are computed together, to a fixpoint.

type effClass int

const (
	effFresh   effClass = iota // memory the code allocated
	effParam                   // what a parameter reaches
	effGlobal                  // what a package-level variable reaches
	effUnknown                 // anything else
	effLocal                   // a local variable itself (a store target only)
	effFuncs                   // no memory: an argument that may be a function (callValue)
)

type effTarget struct {
	class effClass
	v     *types.Var // the parameter or package-level variable
}

var (
	effFreshT   = effTarget{effFresh, nil}
	effUnknownT = effTarget{effUnknown, nil}
	effFuncsT   = effTarget{effFuncs, nil}
)

// join is the class of a value that may come from a or from b.
func (a effTarget) join(b effTarget) effTarget {
	switch {
	case a.class == effFresh:
		return b
	case b.class == effFresh, a == b:
		return a
	}
	return effUnknownT
}

type effSummary struct {
	impure  bool
	writes  map[*types.Var]bool // parameters whose memory is written
	globals map[*types.Var]bool // package-level variables whose memory is written
	// Parameters whose function values it calls, with the classes of the
	// memory it passes to them.
	calls  map[*types.Var]map[effTarget]bool
	result effTarget // what the results reach
	why    string    // what makes it impure, for GOESM_EFFDEBUG
}

func (s *effSummary) equal(o *effSummary) bool {
	if s.impure != o.impure || s.result != o.result || len(s.writes) != len(o.writes) || len(s.globals) != len(o.globals) || len(s.calls) != len(o.calls) {
		return false
	}
	for v, passed := range s.calls {
		if q, ok := o.calls[v]; !ok || len(passed) != len(q) {
			return false
		}
		for t := range passed {
			if !o.calls[v][t] {
				return false
			}
		}
	}
	for v := range s.writes {
		if !o.writes[v] {
			return false
		}
	}
	for v := range s.globals {
		if !o.globals[v] {
			return false
		}
	}
	return true
}

// record adds a write of the memory of class t.
func (s *effSummary) record(t effTarget, why func() string) {
	switch t.class {
	case effParam:
		if s.writes == nil {
			s.writes = map[*types.Var]bool{}
		}
		s.writes[t.v] = true
	case effGlobal:
		if s.globals == nil {
			s.globals = map[*types.Var]bool{}
		}
		s.globals[t.v] = true
	case effUnknown:
		s.taint(why)
	}
}

// callsParam adds a call of the function value of parameter v, passing it
// values of the classes passed.
func (s *effSummary) callsParam(v *types.Var, passed []effTarget) {
	if s.calls == nil {
		s.calls = map[*types.Var]map[effTarget]bool{}
	}
	if s.calls[v] == nil {
		s.calls[v] = map[effTarget]bool{}
	}
	for _, t := range passed {
		if t.class != effFresh {
			s.calls[v][t] = true
		}
	}
}

func (s *effSummary) taint(why func() string) {
	if !s.impure {
		s.impure = true
		if effDebug != "" {
			s.why = why()
		}
	}
}

var effDebug = os.Getenv("GOESM_EFFDEBUG")

// effNode is a function, a function literal or a package-level
// initializer.
type effNode struct {
	node   ast.Node // the body, or the initializer expression
	info   *types.Info
	params []*types.Var // the receiver first
	top    *effTop
	name   string

	deps    []*effNode // the nodes whose summaries its own depends on
	scanned bool

	index, low int
	onStack    bool
	done       bool
	sum        effSummary
}

// effWrites are natives whose only effect is writing the memory of one
// parameter, by its index.
var effWrites = map[string]int{
	"slices.sortBuiltin":          0,
	"internal/strconv.ftoaDigits": 0,
}

// model returns a node for one of the natives of effWrites, or of
// sync/atomic's functions, which have no Go body: a Load returns what its
// argument reaches, a Store, Swap or CompareAndSwap writes it (and stores
// the new value in it), an Add or And or Or writes it.
func (a *effAnalysis) model(fn *types.Func) *effNode {
	if fn.Pkg() == nil || fn.Signature().Recv() != nil || a.decls[fn] != nil {
		return nil
	}
	if i, ok := effWrites[fn.FullName()]; ok {
		if a.models[fn] == nil {
			params := []*types.Var{}
			for v := range fn.Signature().Params().Variables() {
				params = append(params, v)
			}
			n := &effNode{params: params, name: fn.FullName(), scanned: true, done: true, index: -1}
			n.sum.writes = map[*types.Var]bool{params[i]: true}
			a.models[fn] = n
		}
		return a.models[fn]
	}
	if fn.Pkg().Path() != "sync/atomic" {
		return nil
	}
	if n := a.models[fn]; n != nil {
		return n
	}
	sig := fn.Signature()
	if sig.Params().Len() == 0 {
		return nil
	}
	var params []*types.Var
	for i := 0; i < sig.Params().Len(); i++ {
		params = append(params, sig.Params().At(i))
	}
	n := &effNode{params: params, name: fn.FullName(), scanned: true, done: true, index: -1}
	switch name := fn.Name(); {
	case strings.HasPrefix(name, "Load"):
		n.sum.result = effTarget{effParam, params[0]}
	case strings.HasPrefix(name, "Store"), strings.HasPrefix(name, "Swap"), strings.HasPrefix(name, "CompareAndSwap"),
		strings.HasPrefix(name, "Add"), strings.HasPrefix(name, "And"), strings.HasPrefix(name, "Or"):
		n.sum.writes = map[*types.Var]bool{}
		for _, v := range params {
			if hasPointers(v.Type()) {
				n.sum.writes[v] = true
			}
		}
		n.sum.result = effTarget{effParam, params[0]}
	default:
		return nil
	}
	a.models[fn] = n
	return n
}

// effTop is a declared function or package-level initializer with the
// function literals in it, which share its local variables.
type effTop struct {
	node      ast.Node
	params    map[*types.Var]bool
	assigned  map[*types.Var]bool // variables assigned to
	addressed map[*types.Var]bool // variables whose address is taken
	nodes     []*effNode
}

type effAnalysis struct {
	p      *Program
	decls  map[*types.Func]*ast.FuncDecl
	infos  map[*types.Func]*types.Info
	nodes  map[ast.Node]*effNode
	tops   map[ast.Node]*effTop
	shared map[*types.Var]bool // package-level variables assigned what may reach other memory
	// The initializer of each package-level variable that has one of its
	// own, and the variables that something else may assign.
	inits    map[*types.Var]effInit
	assigned map[*types.Var]bool
	models   map[*types.Func]*effNode
	index    int
	stack    []*effNode
}

type effInit struct {
	expr ast.Expr
	info *types.Info
}

// effFree are functions without a Go body, or whose natives replace it,
// and interface methods, that have no effect and return memory nobody
// writes.
var effFree = map[string]bool{
	"reflect.TypeOf":                   true,
	"internal/reflectlite.TypeOf":      true,
	"(internal/reflectlite.Type).Elem": true,
	"os.runtime_args":                  true,
	"time.runtimeNano":                 true,
	"errors.New":                       true,
	// The patch of encoding/json hands the runtime the makers of its
	// errors (goesmErrors), which only decoding reads: Unmarshal reads
	// goesmErrors, so the registration runs whenever Unmarshal can.
	"encoding/json.registerErrors": true,
	// unique.Make interns its value: a handle another Make returns compares
	// equal whichever call entered the value first, so leaving out a Make
	// nothing reads changes nothing (net/netip's z4 and z6noz, which kept
	// unique, sync and their types in every program importing net/url).
	"unique.Make": true,
	// internal/godebug's init hands the runtime its update function, which
	// fills the cache that only lookup reads; the patch of godebug.go calls
	// it again before the first lookup, so the init runs only if a variable
	// it assigns is used (it assigns none).
	"internal/godebug.setUpdate":           true,
	"internal/godebug.setNewIncNonDefault": true,
	// reflect hands the runtime TypeOf for the errors of its JSON decoder
	// (goesmTypeOf), which only matters once a program can look at a Type:
	// toType and Value.Type read goesmTypeOf.
	"reflect.registerTypeOf": true,
	// syscall's host objects and fs flags (the patch of fs_js.go), which
	// the runtime makes when asked, and its environment, a new slice.
	"syscall.hostValue":    true,
	"syscall.hostFlag":     true,
	"syscall.runtime_envs": true,
	// internal/bytealg's assembly functions, which natives.ts implements:
	// they only read their arguments.
	"internal/bytealg.Compare":         true,
	"internal/bytealg.Count":           true,
	"internal/bytealg.CountString":     true,
	"internal/bytealg.Equal":           true,
	"internal/bytealg.Index":           true,
	"internal/bytealg.IndexString":     true,
	"internal/bytealg.IndexByte":       true,
	"internal/bytealg.IndexByteString": true,
	"internal/stringslite.hasPrefix":   true,
	"internal/stringslite.hasSuffix":   true,
	"internal/stringslite.indexString": true,
	// goesm's natives for strings, strconv and unicode compute their
	// results from their arguments alone: a package variable joining
	// constants with strings.Join, or formatting a number, had an effect.
	"strings.byteString":       true,
	"strings.countString":      true,
	"strings.lastIndexString":  true,
	"strings.replaceString":    true,
	"strings.replaceFirst":     true,
	"strings.splitAll":         true,
	"strings.joinAll":          true,
	"strings.isASCII":          true,
	"strings.trimASCIISpace":   true,
	"strings.trimUnicodeSpace": true,
	"strings.explodeAll":       true,
	"strings.upperASCII":       true,
	"strings.lowerASCII":       true,
	"strings.replacerOf":       true,
	"strings.replaceAll":       true,
	"strings.indexAny":         true,
	"strings.lastIndexAny":     true,
	"strings.trimAny":          true,
	"strings.fieldsASCII":      true,
	"strings.repeatString":     true,
	"strings.equalFoldASCII":   true,
	"strconv.formatFloat64JS":  true,
	"strconv.parseFloat64JS":   true,
	"strconv.isPrint":          true,
	"strconv.isSpace":          true,
	"unicode/utf8.isASCII":     true,
	"unicode.upperRune":        true,
	"unicode.lowerRune":        true,
	"unicode.runeClass":        true,
	// strconv's and fmt's that format a number or search a string.
	"internal/strconv.itoa":          true,
	"internal/strconv.formatDecimal": true,
	"internal/strconv.pow10":         true,
	"fmt.indexPercent":               true,
	"fmt.fmtInt":                     true,
	"fmt.fmtUint":                    true,
	"fmt.fmtFixed":                   true,
	"fmt.fmtShortest":                true,
	// Unlocking a mutex wakes the goroutines waiting for it, of which there
	// are none in code without other effects: the write of the mutex itself
	// is what counts, and is recorded for its receiver.
	"(*sync.waitList).wake": true,
	// Time zones: FixedZone makes the unnamed whole-hour ones only once,
	// a lookup in Local reads the host's zone once and keeps the span of its
	// last answer, and LoadLocation reads files, sets tzsetHook, which only
	// the Locations it returns use. A package variable holding a time or a
	// Location kept package time in every program that imports its package.
	"time.FixedZone":              true,
	"(*time.Location).get":        true,
	"(*time.Location).lookup":     true,
	"time.LoadLocation":           true,
	"time.LoadLocationFromTZData": true,
	// Parsers whose errors quote those of others by calling Error through
	// the interface.
	"net/url.Parse":               true,
	"net/url.ParseRequestURI":     true,
	"net/netip.ParseAddr":         true,
	"net/netip.ParseAddrPort":     true,
	"net/netip.ParsePrefix":       true,
	"net/netip.MustParseAddr":     true,
	"net/netip.MustParseAddrPort": true,
	"net/netip.MustParsePrefix":   true,
	// syscall/js's natives that read JavaScript values or make new ones:
	// Global, Value.Get, Type, Truthy, String and the like, as the
	// initializers of the wasm port's net/http feature checks call them
	// (jsFetchMissing, uint8Array). The analysis takes reading a property
	// as having no effect, as reading a field of a Go struct has none;
	// writes (valueSet, valueSetIndex, valueDelete), calls and new stay
	// effects.
	"syscall/js.nullRef":         true,
	"syscall/js.globalRef":       true,
	"syscall/js.boolVal":         true,
	"syscall/js.floatVal":        true,
	"syscall/js.stringVal":       true,
	"syscall/js.valueEqual":      true,
	"syscall/js.valueIsNaN":      true,
	"syscall/js.valueType":       true,
	"syscall/js.valueGet":        true,
	"syscall/js.valueGetJS":      true,
	"syscall/js.valueIndex":      true,
	"syscall/js.valueLength":     true,
	"syscall/js.valueFloat":      true,
	"syscall/js.valueTruthy":     true,
	"syscall/js.valueString":     true,
	"syscall/js.valueInstanceOf": true,
	// js.FuncOf makes a JavaScript function, which does nothing until
	// JavaScript calls it.
	"syscall/js.makeFunc": true,
	// The patch of net/http's server hands the runtime hostServeJS in the
	// initializer of hostServing, which ListenAndServe reads, and which
	// runs in a program whose entry package returns a Handler (serving in
	// findEffects). A program that uses net/http's client, or only its
	// constants, leaves the server out.
	"net/http.hostSetServer": true,
	// Reading the environment: os.Getenv and syscall.Getenv copy it once
	// (under a sync.Once), and a GODEBUG setting is looked up once and
	// cached. Its only output, the stack GODEBUG's bisect patterns print,
	// is a debugging tool, and IncNonDefault counts for runtime/metrics.
	// The initializers that read a setting or a variable
	// (http2.DebugGoroutines, crypto/fips140's enabled, net/http's
	// httpmuxgo121 in init) kept godebug's table and bisect in every
	// program importing net/http.
	"os.Getenv":                                 true,
	"syscall.Getenv":                            true,
	"(*internal/godebug.Setting).Value":         true,
	"(*internal/godebug.Setting).IncNonDefault": true,
}

// constPattern reports whether call compiles a regular expression that is
// a valid constant, which has no effect besides allocating the Regexp:
// regexp.MustCompile of a pattern known at compile time. The analysis cannot
// tell by itself, as Go's parser keeps its state in memory it cannot
// attribute and the program may match with RegExps (regexpjs.go), so a
// package variable holding such a Regexp kept its package in every bundle
// that imported it.
func constPattern(info *types.Info, fn *types.Func, call *ast.CallExpr) bool {
	if fn.Pkg() == nil || fn.Pkg().Path() != "regexp" || len(call.Args) != 1 {
		return false
	}
	compile := regexp.Compile
	switch fn.Name() {
	case "Compile", "MustCompile":
	case "CompilePOSIX", "MustCompilePOSIX":
		compile = regexp.CompilePOSIX
	default:
		return false
	}
	tv, ok := info.Types[call.Args[0]]
	if !ok || tv.Value == nil || tv.Value.Kind() != constant.String {
		return false
	}
	_, err := compile(constant.StringVal(tv.Value))
	return err == nil
}

// plainFormat reports whether call formats with package fmt values that
// have no methods of their own: of basic types, or errors that are
// variables declared with errors.New or such a call of fmt.Errorf. Printing
// other values may call their methods, and the analysis cannot follow fmt's
// pool of printers.
func (a *effAnalysis) plainFormat(info *types.Info, fn *types.Func, call *ast.CallExpr) bool {
	args := call.Args
	switch fn.FullName() {
	case "fmt.Sprint", "fmt.Sprintln":
	case "fmt.Sprintf", "fmt.Errorf":
		if len(args) == 0 {
			return false
		}
		args = args[1:]
	default:
		return false
	}
	if call.Ellipsis.IsValid() {
		return false
	}
	for _, e := range args {
		t := info.TypeOf(e)
		if t == nil || !isPlain(t) && !a.plainError(info, e) {
			return false
		}
	}
	return true
}

// isPlain reports whether t is a basic type without methods.
func isPlain(t types.Type) bool {
	if _, ok := types.Unalias(t).(*types.TypeParam); ok {
		return false
	}
	_, basic := under(t).(*types.Basic)
	return basic && types.NewMethodSet(types.NewPointer(t)).Len() == 0
}

// plainError reports whether e is a package-level variable declared with
// errors.New or fmt.Errorf (plainFormat), and never assigned again.
func (a *effAnalysis) plainError(info *types.Info, e ast.Expr) bool {
	var id *ast.Ident
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		id = e
	case *ast.SelectorExpr:
		id = e.Sel
	default:
		return false
	}
	v, ok := info.Uses[id].(*types.Var)
	if !ok || !isPkgVar(v) || a.assigned[v] {
		return false
	}
	in := a.inits[v]
	call, ok := ast.Unparen(in.expr).(*ast.CallExpr)
	if !ok {
		return false
	}
	fn := calledFunc(in.info, call)
	return fn != nil && (fn.FullName() == "errors.New" || a.plainFormat(in.info, fn, call))
}

// effFreeArgs reports whether call, of fn, has no effect, and returns the
// expressions whose memory its results may reach: log.New stores its writer
// in a Logger of its own, slices.Concat, slices.Clone and maps.Clone copy
// what they are given, and slices.Collect, slices.Sorted and maps.Collect
// run an iterator, here one that slices or maps makes of a value. The
// analysis cannot tell by itself: it does not distinguish the memory of a
// value (the Logger, the new slice) from what is stored in it, nor does it
// follow function values that calls return.
func effFreeArgs(info *types.Info, fn *types.Func, call *ast.CallExpr) ([]ast.Expr, bool) {
	// Elements without pointers are copied and reach nothing.
	elems := func(args []ast.Expr) []ast.Expr {
		var from []ast.Expr
		for _, e := range args {
			t := info.TypeOf(e)
			if m, ok := under(t).(*types.Map); ok {
				if !hasPointers(m.Key()) && !hasPointers(m.Elem()) {
					continue
				}
			} else if !hasPointers(elemType(t)) {
				continue
			}
			from = append(from, e)
		}
		return from
	}
	switch fn.FullName() {
	case "log.New":
		return call.Args, true
	case "slices.Concat", "slices.Clone", "maps.Clone":
		return elems(call.Args), true
	case "slices.Collect", "slices.Sorted", "maps.Collect":
		if len(call.Args) != 1 {
			return nil, false
		}
		it, ok := ast.Unparen(call.Args[0]).(*ast.CallExpr)
		if !ok {
			return nil, false
		}
		f := calledFunc(info, it)
		if f == nil {
			return nil, false
		}
		switch f.FullName() {
		case "maps.All", "maps.Keys", "maps.Values", "slices.All", "slices.Values", "slices.Backward":
			return elems(it.Args), true
		}
	}
	return nil, false
}

// effShared are the functions of effFree that may return a pointer to memory
// others hold too: time.UTC and time.Local, and the unnamed zones that
// FixedZone makes once.
var effShared = map[string]bool{
	"time.FixedZone":       true,
	"(*time.Location).get": true,
	"time.LoadLocation":    true,
}

// effFreeIface are the interfaces whose methods (but those listed) have no
// effect: reflect.Type's only read the type.
var effFreeIface = map[string]map[string]bool{
	"reflect.Type": {"FieldByNameFunc": true},
}

// findEffects computes lazyVars and lazyInits.
func (p *Program) findEffects() {
	a := &effAnalysis{p: p, decls: map[*types.Func]*ast.FuncDecl{}, infos: map[*types.Func]*types.Info{}, nodes: map[ast.Node]*effNode{}, tops: map[ast.Node]*effTop{}, shared: map[*types.Var]bool{}, inits: map[*types.Var]effInit{}, assigned: map[*types.Var]bool{}, models: map[*types.Func]*effNode{}}
	p.lazyVars = map[*types.Var]bool{}
	p.lazyInits = map[*types.Func][]*types.Var{}
	p.eff = a
	p.shareArgs = shareArgs{}
	for _, pkg := range p.Pkgs {
		for _, f := range pkg.Syntax {
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
					if fn, ok := pkg.TypesInfo.Defs[fd.Name].(*types.Func); ok {
						a.decls[fn] = fd
						a.infos[fn] = pkg.TypesInfo
					}
				}
			}
			a.findShared(pkg.TypesInfo, f)
		}
		for _, in := range pkg.TypesInfo.InitOrder {
			if len(in.Lhs) == 1 {
				a.inits[in.Lhs[0]] = effInit{in.Rhs, pkg.TypesInfo}
			}
		}
	}
	// net/http's hostServing hands the runtime the function that serves
	// requests, which the fetch handlers of the export wrappers call
	// without referring to the variable: its initializer runs in a program
	// whose entry package returns a Handler.
	serving := p.hostServing()
	for _, pkg := range p.Pkgs {
		info := pkg.TypesInfo
		embeds := embedDirectives(pkg.Syntax, info)
		for _, in := range info.InitOrder {
			v := initVar(in)
			if v == nil || embeds[v] != nil || v == serving {
				continue
			}
			n := a.nodeOf(in.Rhs, info, nil, in.Rhs, "var "+v.Pkg().Path()+"."+v.Name())
			a.solve(n)
			if !n.sum.impure && len(n.sum.globals) == 0 && len(n.sum.writes) == 0 {
				p.lazyVars[v] = true
			}
			a.debug(n)
		}
		for _, f := range pkg.Syntax {
			for _, d := range f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok || fd.Recv != nil || fd.Name.Name != "init" || fd.Body == nil {
					continue
				}
				fn := info.Defs[fd.Name].(*types.Func)
				if p.async[fn] {
					continue
				}
				n := a.funcNode(fn)
				a.solve(n)
				a.debug(n)
				if n.sum.impure || len(n.sum.writes) > 0 || len(n.sum.globals) == 0 && panics(info, fd.Body) {
					continue
				}
				vars := []*types.Var{}
				for v := range n.sum.globals {
					vars = append(vars, v)
				}
				sort.Slice(vars, func(i, j int) bool { return vars[i].Pos() < vars[j].Pos() })
				p.lazyInits[fn] = vars
			}
		}
	}
	p.keepJSONErrors()
}

// panics reports whether body calls panic itself, as an init function
// that only checks its environment does (crypto/internal/fips140/check's):
// such a function runs. One that also assigns package variables panics
// only if computing them goes wrong.
func panics(info *types.Info, body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			if b := builtinOf(info, ast.Unparen(n.Fun)); b != nil && b.Name() == "panic" {
				found = true
			}
		}
		return !found
	})
	return found
}

// debug prints why n has effects, following the calls that have them, when
// GOESM_EFFDEBUG is set (to "1", or to the name of the node).
func (a *effAnalysis) debug(n *effNode) {
	if effDebug == "" || effDebug != "1" && effDebug != n.name {
		return
	}
	var gs []string
	for v := range n.sum.globals {
		gs = append(gs, v.Name())
	}
	sort.Strings(gs)
	fmt.Fprintf(os.Stderr, "effects %s: impure=%v globals=%v\n", n.name, n.sum.impure, gs)
	for i, x := 0, n; x != nil && x.sum.impure && i < 30; i++ {
		fmt.Fprintf(os.Stderr, "\t%s: %s\n", x.name, x.sum.why)
		var next *effNode
		for _, d := range x.deps {
			if d.sum.impure && d.done && d != x {
				if next == nil || x.sum.why == "call of "+d.name {
					next = d
				}
			}
		}
		if next == nil || x.sum.why[:min(len(x.sum.why), 8)] != "call of " {
			break
		}
		x = next
	}
}

// initVar returns the variable initializer in assigns, if it assigns only
// one (var v, _ = f() included), or nil.
func initVar(in *types.Initializer) *types.Var {
	if len(in.Lhs) == 1 {
		return in.Lhs[0]
	}
	var v *types.Var
	for _, l := range in.Lhs {
		if l.Name() != "_" {
			if v != nil {
				return nil
			}
			v = l
		}
	}
	return v
}

// LazyVar reports whether the initializer of package-level variable v has
// no effect besides computing its value (effects.go), so that it is
// declared as a pure expression.
func (p *Program) LazyVar(v *types.Var) bool {
	p.effectsOnce.Do(p.findEffects)
	return p.lazyVars[v]
}

// VarReached reports whether the initializer of package-level variable v
// may run: one without effects runs only if reachable code uses v
// (reach.go); the module leaves the others out.
func (p *Program) VarReached(v *types.Var, init ast.Expr) bool {
	if !p.LazyVar(v) {
		return true
	}
	p.reachOnce.Do(p.reach)
	return p.reachedVarInits[init]
}

// InitCalled reports whether the module calls init function fn: one that
// only assigns package-level variables runs only if reachable code uses one
// of them.
func (p *Program) InitCalled(fn *types.Func) bool {
	p.effectsOnce.Do(p.findEffects)
	if _, ok := p.lazyInits[fn]; !ok {
		return true
	}
	p.reachOnce.Do(p.reach)
	return p.reachedInits[fn]
}

// findShared marks the package-level variables that some code assigns a
// value that may reach memory other than a new allocation, and those that
// code other than their declaration may assign (assigned).
func (a *effAnalysis) findShared(info *types.Info, f *ast.File) {
	pkgVar := func(e ast.Expr) *types.Var {
		var id *ast.Ident
		switch e := ast.Unparen(e).(type) {
		case *ast.Ident:
			id = e
		case *ast.SelectorExpr:
			if info.Selections[e] == nil {
				id = e.Sel
			}
		}
		if id == nil {
			return nil
		}
		obj := info.Uses[id]
		if obj == nil {
			obj = info.Defs[id]
		}
		if v, ok := obj.(*types.Var); ok && isPkgVar(v) {
			return v
		}
		return nil
	}
	assign := func(lhs []ast.Expr, rhs []ast.Expr, decl bool) {
		for i, l := range lhs {
			v := pkgVar(l)
			if v == nil {
				continue
			}
			if !decl {
				a.assigned[v] = true
			}
			if !hasPointers(v.Type()) {
				continue
			}
			if len(rhs) != len(lhs) || !allocExpr(info, rhs[i], v) {
				a.shared[v] = true
			}
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			assign(n.Lhs, n.Rhs, false)
		case *ast.ValueSpec:
			lhs := make([]ast.Expr, len(n.Names))
			for i, id := range n.Names {
				lhs[i] = id
			}
			if len(n.Values) > 0 {
				assign(lhs, n.Values, true)
			}
		case *ast.RangeStmt:
			for _, e := range []ast.Expr{n.Key, n.Value} {
				if v := pkgVar(e); v != nil {
					a.assigned[v] = true
					if hasPointers(v.Type()) {
						a.shared[v] = true
					}
				}
			}
		case *ast.UnaryExpr:
			if v := pkgVar(n.X); n.Op == token.AND && v != nil {
				a.assigned[v] = true
			}
		case *ast.SelectorExpr:
			if v := pkgVar(n.X); v != nil && takesAddress(info, n) {
				a.assigned[v] = true
			}
		}
		return true
	})
}

// allocExpr reports whether e, assigned to package-level variable v, is a
// new allocation that reaches nothing else (or nil, or v grown or
// resliced).
func allocExpr(info *types.Info, e ast.Expr, v *types.Var) bool {
	if !hasPointers(info.TypeOf(e)) {
		return true
	}
	switch e := ast.Unparen(e).(type) {
	case *ast.CompositeLit:
		for _, el := range e.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				if _, field := under(info.TypeOf(e)).(*types.Struct); !field && !allocExpr(info, kv.Key, v) {
					return false
				}
				el = kv.Value
			}
			if _, ok := el.(*ast.FuncLit); !ok && !allocExpr(info, el, v) {
				return false
			}
		}
		return true
	case *ast.UnaryExpr:
		lit, ok := ast.Unparen(e.X).(*ast.CompositeLit)
		return e.Op == token.AND && ok && allocExpr(info, lit, v)
	case *ast.Ident:
		return info.Types[e].IsNil() || info.Uses[e] == v
	case *ast.SelectorExpr:
		return info.Uses[e.Sel] == v
	case *ast.SliceExpr:
		return allocExpr(info, e.X, v)
	case *ast.FuncLit:
		return true
	case *ast.CallExpr:
		if tv := info.Types[e.Fun]; tv.IsType() {
			if len(e.Args) != 1 {
				return false
			}
			if b, ok := under(info.TypeOf(e.Args[0])).(*types.Basic); ok && b.Info()&types.IsString != 0 {
				return true // []byte(s), []rune(s)
			}
			return allocExpr(info, e.Args[0], v)
		}
		if b := builtinOf(info, ast.Unparen(e.Fun)); b != nil {
			switch b.Name() {
			case "make", "new":
				return true
			case "append":
				for _, a := range e.Args {
					if !allocExpr(info, a, v) {
						return false
					}
				}
				return true
			}
		}
	}
	return false
}

func isPkgVar(v *types.Var) bool {
	return v.Pkg() != nil && v.Parent() == v.Pkg().Scope()
}

// isTime reports whether t is time.Time, whose values count as having no
// pointers: a Time points to its Location, but no code writes the Location
// through it. class does not track the pointer a Time returns.
func isTime(t types.Type) bool {
	n, ok := types.Unalias(t).(*types.Named)
	return ok && n.Obj().Name() == "Time" && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == "time"
}

// timeField reports whether e is a field of a time.Time.
func timeField(info *types.Info, e ast.Expr) bool {
	sel, ok := ast.Unparen(e).(*ast.SelectorExpr)
	if !ok || info.Selections[sel] == nil {
		return false
	}
	t := info.TypeOf(sel.X)
	if p, ok := under(t).(*types.Pointer); ok {
		t = p.Elem()
	}
	return isTime(t)
}

// elemType returns the type of the elements of a slice, or t for another
// type.
func elemType(t types.Type) types.Type {
	if s, ok := under(t).(*types.Slice); ok {
		return s.Elem()
	}
	return t
}

// hasPointers reports whether a value of type t may reach memory that code
// holding it can change: through pointers, slices, maps and channels, also
// in fields and elements and behind interfaces.
func hasPointers(t types.Type) bool {
	return hasPointersSeen(t, nil)
}

func hasPointersSeen(t types.Type, seen map[types.Type]bool) bool {
	if t == nil {
		return true
	}
	if isTime(t) {
		return false
	}
	switch u := under(t).(type) {
	case *types.Basic:
		return u.Kind() == types.UnsafePointer
	case *types.Signature:
		return false // calling a function value is accounted for on its own
	case *types.Struct:
		if seen[t] {
			return false
		}
		if seen == nil {
			seen = map[types.Type]bool{}
		}
		seen[t] = true
		for i := 0; i < u.NumFields(); i++ {
			if hasPointersSeen(u.Field(i).Type(), seen) {
				return true
			}
		}
		return false
	case *types.Array:
		return hasPointersSeen(u.Elem(), seen)
	case *types.Tuple:
		for i := 0; i < u.Len(); i++ {
			if hasPointersSeen(u.At(i).Type(), seen) {
				return true
			}
		}
		return false
	}
	return true
}

func (a *effAnalysis) funcNode(fn *types.Func) *effNode {
	fd := a.decls[fn]
	if fd == nil {
		return nil
	}
	if n := a.nodes[fd.Body]; n != nil {
		return n
	}
	sig := fn.Signature()
	var params []*types.Var
	if sig.Recv() != nil {
		params = append(params, sig.Recv())
	}
	for i := 0; i < sig.Params().Len(); i++ {
		params = append(params, sig.Params().At(i))
	}
	return a.nodeOf(fd.Body, a.infos[fn], params, fd, fn.FullName())
}

// nodeOf returns the node of body (with parameters params) in top.
func (a *effAnalysis) nodeOf(body ast.Node, info *types.Info, params []*types.Var, top ast.Node, name string) *effNode {
	if n := a.nodes[body]; n != nil {
		return n
	}
	t := a.tops[top]
	if t == nil {
		t = &effTop{node: top, params: map[*types.Var]bool{}, assigned: map[*types.Var]bool{}, addressed: map[*types.Var]bool{}}
		a.tops[top] = t
		mark := func(m map[*types.Var]bool, e ast.Expr) {
			if id, ok := ast.Unparen(e).(*ast.Ident); ok {
				if v, ok := info.Uses[id].(*types.Var); ok {
					m[v] = true
				}
			}
		}
		ast.Inspect(top, func(n ast.Node) bool {
			var fl []*ast.FieldList
			switch n := n.(type) {
			case *ast.FuncDecl:
				fl = []*ast.FieldList{n.Recv, n.Type.Params}
			case *ast.FuncLit:
				fl = []*ast.FieldList{n.Type.Params}
			case *ast.AssignStmt:
				for _, l := range n.Lhs {
					mark(t.assigned, l)
				}
			case *ast.RangeStmt:
				for _, l := range []ast.Expr{n.Key, n.Value} {
					if l != nil {
						mark(t.assigned, l)
					}
				}
			case *ast.UnaryExpr:
				if n.Op == token.AND {
					mark(t.addressed, n.X)
				}
			case *ast.SelectorExpr:
				if takesAddress(info, n) {
					mark(t.addressed, n.X)
				}
			}
			for _, l := range fl {
				if l == nil {
					continue
				}
				for _, f := range l.List {
					for _, id := range f.Names {
						if v, ok := info.Defs[id].(*types.Var); ok {
							t.params[v] = true
						}
					}
				}
			}
			return true
		})
	}
	n := &effNode{node: body, info: info, params: params, top: t, name: name, index: -1}
	a.nodes[body] = n
	t.nodes = append(t.nodes, n)
	return n
}

func (a *effAnalysis) litNode(lit *ast.FuncLit, info *types.Info, top *effTop) *effNode {
	if n := a.nodes[lit.Body]; n != nil {
		return n
	}
	var params []*types.Var
	if sig, ok := info.TypeOf(lit).(*types.Signature); ok {
		for i := 0; i < sig.Params().Len(); i++ {
			params = append(params, sig.Params().At(i))
		}
	}
	pos := a.p.Fset.Position(lit.Pos())
	return a.nodeOf(lit.Body, info, params, top.node, fmt.Sprintf("func literal at %s:%d", pos.Filename, pos.Line))
}

// effFunc is what a call calls: a node, or a function without effects
// (effFree), or nothing the analysis knows.
type effFunc struct {
	node  *effNode
	free  bool
	from  []ast.Expr  // what the results of a free call may reach
	param *types.Var  // the parameter whose function value it is
	fn    *types.Func // a declared function or method
	recv  ast.Expr    // the receiver expression of a method value
	sel   *types.Selection
}

// callee finds what call calls.
func (a *effAnalysis) callee(info *types.Info, top *effTop, locals map[*types.Var][]ast.Expr, call *ast.CallExpr) effFunc {
	return a.funcOf(info, top, locals, call.Fun, call)
}

// funcValue finds the function that the function value e is: a function
// literal, a declared function, a local variable only ever assigned one
// function literal, or a parameter.
func (a *effAnalysis) funcValue(info *types.Info, top *effTop, locals map[*types.Var][]ast.Expr, e ast.Expr) effFunc {
	e = ast.Unparen(e)
	if info.Types[e].IsNil() {
		return effFunc{free: true} // calling it panics
	}
	if call, ok := e.(*ast.CallExpr); ok {
		if tv := info.Types[call.Fun]; tv.IsType() && len(call.Args) == 1 {
			return a.funcValue(info, top, locals, call.Args[0])
		}
		return effFunc{}
	}
	return a.funcOf(info, top, locals, e, nil)
}

// funcOf finds the function that fun is, which call calls, if call is not
// nil.
func (a *effAnalysis) funcOf(info *types.Info, top *effTop, locals map[*types.Var][]ast.Expr, fun ast.Expr, call *ast.CallExpr) effFunc {
	fun = ast.Unparen(fun)
	index := false
	switch f := fun.(type) {
	case *ast.IndexExpr:
		fun, index = ast.Unparen(f.X), true
	case *ast.IndexListExpr:
		fun = ast.Unparen(f.X)
	}
	var c effFunc
	switch f := fun.(type) {
	case *ast.FuncLit:
		c.node = a.litNode(f, info, top)
		return c
	case *ast.Ident:
		switch obj := info.Uses[f].(type) {
		case *types.Func:
			c.fn = obj
		case *types.Var:
			if top.addressed[obj] || index {
				return c // changed through its address, maybe, or an element
			}
			// A local variable only ever assigned one function literal.
			if rhs := locals[obj]; len(rhs) == 1 && rhs[0] != nil {
				if lit, ok := ast.Unparen(rhs[0]).(*ast.FuncLit); ok {
					c.node = a.litNode(lit, info, top)
				}
			}
			if top.params[obj] && !top.assigned[obj] {
				c.param = obj
			}
			return c
		}
	case *ast.SelectorExpr:
		c.sel = info.Selections[f]
		switch {
		case c.sel == nil:
			c.fn, _ = info.Uses[f.Sel].(*types.Func)
		case c.sel.Kind() == types.MethodVal:
			if call == nil {
				return effFunc{} // a method value
			}
			c.fn, _ = c.sel.Obj().(*types.Func)
			c.recv = f.X
		case c.sel.Kind() == types.MethodExpr:
			c.fn, _ = c.sel.Obj().(*types.Func)
		}
	}
	if c.fn == nil {
		return c
	}
	c.fn = c.fn.Origin()
	// A function of effFree that is async in this program (os.Getenv,
	// whose sync.Once may wait) is an effect, as the lowering awaits it.
	if !a.p.async[c.fn] {
		if effFree[c.fn.FullName()] || call != nil && (constPattern(info, c.fn, call) || a.plainFormat(info, c.fn, call)) {
			c.free = true
			return c
		}
		if call != nil {
			if from, ok := effFreeArgs(info, c.fn, call); ok {
				c.free, c.from = true, from
				return c
			}
		}
	}
	if abstractMethod(c.fn) {
		if c.recv != nil {
			if n, ok := types.Unalias(info.TypeOf(c.recv)).(*types.Named); ok && n.Obj().Pkg() != nil {
				if except, ok := effFreeIface[n.Obj().Pkg().Path()+"."+n.Obj().Name()]; ok && !except[c.fn.Name()] {
					c.free = true
				}
			}
		}
		return c
	}
	if a.p.async[c.fn] {
		return c
	}
	if n := a.model(c.fn); n != nil {
		c.node = n
		return c
	}
	// A function the runtime's natives replace (for speed) behaves as its
	// Go body, if it has one.
	c.node = a.funcNode(c.fn)
	return c
}

// effBody is the state of the analysis of one node.
type effBody struct {
	a      *effAnalysis
	n      *effNode
	info   *types.Info
	top    *effTop
	locals map[*types.Var][]ast.Expr // the values assigned to each local; nil for one not known
	stores map[*types.Var][]ast.Expr // the values stored in what each local reaches
	calls  map[*ast.CallExpr]effFunc // the callees
	// Locals that may reach the same memory (one assigned a value derived
	// from another, such as its address) share a group and a class.
	group  map[*types.Var]*types.Var
	cls    map[*types.Var]effTarget // by group
	rets   []ast.Expr               // return values
	ranged []ast.Expr               // the functions ranged over
	sum    effSummary
}

// scan collects the locals of n's top and the callees of n, which are n's
// dependencies with the callees anywhere in its top (whose results the
// locals may hold).
func (a *effAnalysis) scan(n *effNode) *effBody {
	b := &effBody{a: a, n: n, info: n.info, top: n.top, locals: map[*types.Var][]ast.Expr{}, stores: map[*types.Var][]ast.Expr{}, calls: map[*ast.CallExpr]effFunc{}, group: map[*types.Var]*types.Var{}, cls: map[*types.Var]effTarget{}}
	info := n.info
	local := func(e ast.Expr) *types.Var {
		id, ok := ast.Unparen(e).(*ast.Ident)
		if !ok {
			return nil
		}
		obj := info.Defs[id]
		if obj == nil {
			obj = info.Uses[id]
		}
		v, ok := obj.(*types.Var)
		if !ok || isPkgVar(v) || b.top.params[v] || v.IsField() {
			return nil
		}
		return v
	}
	// base finds the local variable whose memory a store target is in.
	var base func(e ast.Expr) *types.Var
	base = func(e ast.Expr) *types.Var {
		switch e := ast.Unparen(e).(type) {
		case *ast.SelectorExpr:
			if info.Selections[e] != nil {
				if v := local(e.X); v != nil {
					return v
				}
				return base(e.X)
			}
		case *ast.IndexExpr:
			if v := local(e.X); v != nil {
				return v
			}
			return base(e.X)
		case *ast.StarExpr:
			if v := local(e.X); v != nil {
				return v
			}
			return base(e.X)
		}
		return nil
	}
	// mentions joins v's group with those of the locals e mentions.
	mentions := func(v *types.Var, e ast.Expr) {
		if e == nil || !hasPointers(v.Type()) {
			return
		}
		ast.Inspect(e, func(x ast.Node) bool {
			switch x := x.(type) {
			case *ast.Ident:
				if u := local(x); u != nil && u != v && hasPointers(u.Type()) {
					b.union(v, u)
				}
			case *ast.CallExpr:
				if bi := builtinOf(info, ast.Unparen(x.Fun)); bi != nil && bi.Name() == "append" && x.Ellipsis.IsValid() && !hasPointers(elemType(info.TypeOf(x.Args[1]))) {
					// Only the elements of the second slice are copied.
					ast.Inspect(x.Args[0], func(y ast.Node) bool {
						if id, ok := y.(*ast.Ident); ok {
							if u := local(id); u != nil && u != v && hasPointers(u.Type()) {
								b.union(v, u)
							}
						}
						return true
					})
					return false
				}
			}
			return true
		})
	}
	assign := func(lhs []ast.Expr, rhs []ast.Expr) {
		for i, l := range lhs {
			var r ast.Expr
			if len(rhs) == len(lhs) {
				r = rhs[i]
			} else if len(rhs) == 1 {
				if call, ok := ast.Unparen(rhs[0]).(*ast.CallExpr); ok {
					r = call // one of several results
				}
			}
			if v := local(l); v != nil {
				b.locals[v] = append(b.locals[v], r)
				mentions(v, r)
				continue
			}
			if v := base(l); v != nil {
				b.stores[v] = append(b.stores[v], r)
				mentions(v, r)
			}
		}
	}
	ast.Inspect(n.top.node, func(x ast.Node) bool {
		switch x := x.(type) {
		case *ast.AssignStmt:
			assign(x.Lhs, x.Rhs)
		case *ast.ValueSpec:
			lhs := make([]ast.Expr, len(x.Names))
			for i, id := range x.Names {
				lhs[i] = id
			}
			if len(x.Values) == 0 {
				for _, l := range lhs {
					if v := local(l); v != nil {
						b.locals[v] = append(b.locals[v], ast.NewIdent("nil"))
					}
				}
			} else {
				assign(lhs, x.Values)
			}
		case *ast.RangeStmt:
			src := x.X
			if isFuncType(info.TypeOf(x.X)) {
				b.ranged = append(b.ranged, x.X)
				src = nil // whatever the function yields
			}
			for _, e := range []ast.Expr{x.Key, x.Value} {
				if e == nil {
					continue
				}
				if v := local(e); v != nil {
					// An element of what is ranged over.
					b.locals[v] = append(b.locals[v], src)
					mentions(v, src)
				}
			}
		case *ast.TypeSwitchStmt:
			var src ast.Expr
			if as, ok := x.Assign.(*ast.AssignStmt); ok && len(as.Rhs) == 1 {
				if ta, ok := as.Rhs[0].(*ast.TypeAssertExpr); ok {
					src = ta.X
				}
			}
			for _, c := range x.Body.List {
				if v, ok := info.Implicits[c].(*types.Var); ok {
					b.locals[v] = append(b.locals[v], src)
					mentions(v, src)
				}
			}
		case *ast.CallExpr:
			c := a.callee(info, n.top, b.locals, x)
			b.calls[x] = c
		}
		return true
	})
	// The callees whose function literal locals were assigned after the
	// calls were seen.
	for call := range b.calls {
		b.calls[call] = a.callee(info, n.top, b.locals, call)
	}
	if !n.scanned {
		n.scanned = true
		seen := map[*effNode]bool{}
		dep := func(c effFunc) {
			if c.node != nil && c.node.node != nil && !seen[c.node] { // not a model
				seen[c.node] = true
				n.deps = append(n.deps, c.node)
			}
		}
		for call, c := range b.calls {
			dep(c)
			for _, e := range call.Args {
				if isFuncType(info.TypeOf(e)) {
					dep(a.funcValue(info, n.top, b.locals, e))
				}
			}
		}
		for _, e := range b.ranged {
			dep(a.funcValue(info, n.top, b.locals, e))
		}
		sort.Slice(n.deps, func(i, j int) bool { return n.deps[i].node.Pos() < n.deps[j].node.Pos() })
	}
	return b
}

func (b *effBody) find(v *types.Var) *types.Var {
	for {
		g, ok := b.group[v]
		if !ok || g == v {
			return v
		}
		v = g
	}
}

func (b *effBody) union(u, v *types.Var) {
	gu, gv := b.find(u), b.find(v)
	if gu != gv {
		b.group[gu] = gv
	}
}

// classes computes the class of each group of locals, to a fixpoint.
func (b *effBody) classes() {
	vals := func(v *types.Var, es []ast.Expr, assigned bool) {
		g := b.find(v)
		c := b.cls[g]
		for _, e := range es {
			if e == nil {
				c = effUnknownT
				break
			}
			if id, ok := e.(*ast.Ident); ok && id.Name == "nil" && id.Pos() == token.NoPos {
				continue // var v T
			}
			if assigned || hasPointers(b.info.TypeOf(e)) {
				c = c.join(b.class(e))
			}
		}
		b.cls[g] = c
	}
	for {
		old := len(b.cls)
		before := map[*types.Var]effTarget{}
		for g, c := range b.cls {
			before[g] = c
		}
		for v, rhs := range b.locals {
			if hasPointers(v.Type()) {
				vals(v, rhs, true)
			}
		}
		for v, rhs := range b.stores {
			if hasPointers(v.Type()) {
				vals(v, rhs, false)
			}
		}
		same := len(b.cls) == old
		for g, c := range b.cls {
			if before[g] != c {
				same = false
			}
		}
		if same {
			return
		}
	}
}

// class is the class of what the value of e reaches.
func (b *effBody) class(e ast.Expr) effTarget {
	info := b.info
	if tv, ok := info.Types[e]; ok && (tv.Value != nil || tv.IsNil()) {
		return effFreshT
	}
	if t := info.TypeOf(e); t != nil && !hasPointers(t) {
		if _, ok := t.(*types.Tuple); !ok {
			return effFreshT
		}
	}
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		switch obj := info.Uses[e].(type) {
		case *types.Var:
			switch {
			case isPkgVar(obj):
				if b.a.shared[obj] {
					return effUnknownT
				}
				return effTarget{effGlobal, obj}
			case b.top.params[obj]:
				return effTarget{effParam, obj}
			}
			return b.cls[b.find(obj)]
		case *types.Func, *types.Nil:
			return effFreshT
		}
	case *ast.SelectorExpr:
		if sel := info.Selections[e]; sel != nil {
			if timeField(info, e) {
				return effUnknownT // the Location of a Time
			}
			if sel.Kind() == types.FieldVal {
				return b.class(e.X)
			}
			return effFreshT // a method value: calling it is impure
		}
		switch obj := info.Uses[e.Sel].(type) {
		case *types.Var:
			if isPkgVar(obj) && !b.a.shared[obj] {
				return effTarget{effGlobal, obj}
			}
		case *types.Func:
			return effFreshT
		}
	case *ast.IndexExpr:
		if tv := info.Types[e.X]; tv.IsValue() {
			return b.class(e.X)
		}
		return effFreshT // an instantiated function
	case *ast.IndexListExpr:
		return effFreshT
	case *ast.StarExpr:
		return b.class(e.X)
	case *ast.UnaryExpr:
		if e.Op == token.AND {
			return b.addrClass(e.X)
		}
	case *ast.SliceExpr:
		if _, ok := under(info.TypeOf(e.X)).(*types.Array); ok {
			return b.addrClass(e.X) // the slice shares the array
		}
		return b.class(e.X)
	case *ast.TypeAssertExpr:
		return b.class(e.X)
	case *ast.CompositeLit:
		c := effFreshT
		for _, el := range e.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				if _, field := under(info.TypeOf(e)).(*types.Struct); !field {
					c = c.join(b.class(kv.Key))
				}
				el = kv.Value
			}
			c = c.join(b.class(el))
		}
		return c
	case *ast.FuncLit:
		return effFreshT
	case *ast.BinaryExpr:
		return effFreshT
	case *ast.CallExpr:
		if tv := info.Types[e.Fun]; tv.IsType() {
			if len(e.Args) != 1 {
				return effUnknownT
			}
			if bt, ok := under(info.TypeOf(e.Args[0])).(*types.Basic); ok && bt.Info()&types.IsString != 0 {
				return effFreshT // []byte(s), []rune(s)
			}
			return b.class(e.Args[0])
		}
		if bi := builtinOf(info, ast.Unparen(e.Fun)); bi != nil {
			switch bi.Name() {
			case "make", "new":
				return effFreshT
			case "append":
				c := b.class(e.Args[0])
				for _, a := range e.Args[1:] {
					if e.Ellipsis.IsValid() && !hasPointers(elemType(info.TypeOf(a))) {
						continue // the elements are copied
					}
					c = c.join(b.class(a))
				}
				return c
			}
			return effUnknownT
		}
		return b.resultClass(e)
	}
	return effUnknownT
}

// addrClass is the class of what &x reaches: the variable x is in, which a
// write through the pointer writes, and what x's value reaches.
func (b *effBody) addrClass(x ast.Expr) effTarget {
	l := b.loc(x)
	if l.class == effLocal {
		l = effFreshT
	}
	return l.join(b.class(x))
}

// resultClass is the class of what the results of call reach.
func (b *effBody) resultClass(call *ast.CallExpr) effTarget {
	c, ok := b.calls[call]
	switch {
	case !ok:
		return effUnknownT
	case c.free:
		if c.fn != nil && effShared[c.fn.FullName()] {
			return effUnknownT
		}
		t := effFreshT
		for _, e := range c.from {
			t = t.join(b.class(e))
		}
		return t
	case c.node == nil:
		return effUnknownT
	}
	s := &c.node.sum
	if s.impure {
		return effUnknownT
	}
	r := s.result
	if r.class == effParam {
		args := b.args(call, c)
		for i, p := range c.node.params {
			if p == r.v {
				if i < len(args) {
					return args[i]
				}
				return effUnknownT
			}
		}
		// A parameter of an enclosing function that a function literal
		// returns what it reaches.
		return r
	}
	return r
}

// loc is the class of the storage that the store target e denotes.
func (b *effBody) loc(e ast.Expr) effTarget {
	info := b.info
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		obj := info.Uses[e]
		if obj == nil {
			obj = info.Defs[e]
		}
		v, ok := obj.(*types.Var)
		if !ok {
			return effUnknownT
		}
		if isPkgVar(v) {
			return effTarget{effGlobal, v}
		}
		return effTarget{effLocal, v}
	case *ast.SelectorExpr:
		sel := info.Selections[e]
		if sel == nil {
			if v, ok := info.Uses[e.Sel].(*types.Var); ok && isPkgVar(v) {
				return effTarget{effGlobal, v}
			}
			return effUnknownT
		}
		if sel.Kind() != types.FieldVal {
			return effUnknownT
		}
		if _, ok := under(info.TypeOf(e.X)).(*types.Pointer); ok || len(sel.Index()) > 1 && embeddedPointer(info.TypeOf(e.X), sel.Index()) {
			return b.class(e.X)
		}
		return b.loc(e.X)
	case *ast.IndexExpr:
		switch under(info.TypeOf(e.X)).(type) {
		case *types.Array:
			return b.loc(e.X)
		case *types.Pointer, *types.Slice, *types.Map:
			return b.class(e.X)
		}
	case *ast.StarExpr:
		return b.class(e.X)
	case *ast.CompositeLit:
		return effFreshT
	}
	return effUnknownT
}

// store accounts for assigning the value e (nil if not known) to the store
// target lhs.
func (b *effBody) store(lhs ast.Expr, e ast.Expr) {
	if id, ok := lhs.(*ast.Ident); ok && id.Name == "_" {
		return
	}
	t := b.loc(lhs)
	pos := lhs.Pos()
	if t.class != effLocal {
		b.sum.record(t, func() string { return "write at " + b.where(pos) })
	}
	if e != nil && !hasPointers(b.info.TypeOf(e)) || timeField(b.info, lhs) {
		return
	}
	var c effTarget
	if e == nil {
		c = effUnknownT
	} else {
		c = b.class(e)
	}
	if t.class == effLocal || c.class == effFresh || c == t {
		return
	}
	// The memory written now reaches what e reaches: later writes through
	// it count as writes of its own class.
	if t.class == effFresh {
		return // a local's memory, whose class the stores join (classes)
	}
	b.sum.record(c, func() string { return "store of untracked memory at " + b.where(pos) })
}

func (b *effBody) where(pos token.Pos) string {
	p := b.a.p.Fset.Position(pos)
	return fmt.Sprintf("%s:%d", p.Filename, p.Line)
}

// args returns the classes of what the arguments of call reach, by callee
// parameter, the receiver first.
func (b *effBody) args(call *ast.CallExpr, c effFunc) []effTarget {
	info := b.info
	var args []effTarget
	exprs := call.Args
	var sig *types.Signature
	if c.fn != nil {
		sig = c.fn.Signature()
		if sig.Recv() != nil {
			switch {
			case c.recv != nil:
				args = append(args, b.recvClass(c.recv, c.sel, c.fn))
			case len(exprs) > 0:
				args = append(args, b.class(exprs[0]))
				exprs = exprs[1:]
			default:
				args = append(args, effUnknownT)
			}
		}
	} else {
		sig, _ = under(info.TypeOf(call.Fun)).(*types.Signature)
		if lit, ok := ast.Unparen(call.Fun).(*ast.FuncLit); ok {
			sig, _ = info.TypeOf(lit).(*types.Signature)
		}
	}
	if sig == nil {
		return nil
	}
	params := sig.Params()
	if len(exprs) == 1 && params.Len() > 1 {
		// f(g()): each argument reaches what g's results reach.
		r := b.class(exprs[0])
		for i := 0; i < params.Len(); i++ {
			args = append(args, r)
		}
		return args
	}
	for i := 0; i < params.Len(); i++ {
		switch {
		case sig.Variadic() && i == params.Len()-1:
			if call.Ellipsis.IsValid() && i < len(exprs) {
				args = append(args, b.class(exprs[i]))
				break
			}
			c := effFreshT // a new slice of the arguments
			for _, e := range exprs[min(i, len(exprs)):] {
				c = c.join(b.class(e))
			}
			args = append(args, c)
		case i < len(exprs):
			args = append(args, b.class(exprs[i]))
		default:
			args = append(args, effUnknownT)
		}
	}
	return args
}

// recvClass is the class of what the receiver of a method call x.M()
// reaches.
func (b *effBody) recvClass(x ast.Expr, sel *types.Selection, fn *types.Func) effTarget {
	if _, ptrRecv := types.Unalias(fn.Signature().Recv().Type()).(*types.Pointer); ptrRecv {
		if _, ptrX := under(b.info.TypeOf(x)).(*types.Pointer); !ptrX && (len(sel.Index()) == 1 || !embeddedPointer(b.info.TypeOf(x), sel.Index())) {
			return b.addrClass(x)
		}
	}
	return b.class(x)
}

// analyze computes n's summary from its statements and the current
// summaries of its callees.
func (a *effAnalysis) analyze(n *effNode) effSummary {
	b := a.scan(n)
	b.classes()
	info := n.info
	s := &b.sum
	inspectRuns(info, n.node, func(x ast.Node) bool {
		if s.impure {
			return false
		}
		switch x := x.(type) {
		case *ast.FuncLit:
			return false // a separate node, analyzed where it is called
		case *ast.AssignStmt:
			for i, l := range x.Lhs {
				if id, ok := l.(*ast.Ident); ok && x.Tok == token.DEFINE && info.Defs[id] != nil {
					continue // a new local
				}
				var r ast.Expr
				if len(x.Rhs) == len(x.Lhs) {
					r = x.Rhs[i]
				} else if call, ok := ast.Unparen(x.Rhs[0]).(*ast.CallExpr); ok {
					r = call
				}
				if x.Tok != token.ASSIGN && x.Tok != token.DEFINE {
					r = nil
					if !hasPointers(info.TypeOf(l)) {
						r = l
					}
				}
				b.store(l, r)
			}
		case *ast.IncDecStmt:
			b.store(x.X, x.X)
		case *ast.RangeStmt:
			src := x.X
			switch under(info.TypeOf(x.X)).(type) {
			case *types.Chan:
				pos := x.Pos()
				s.taint(func() string { return "range over a channel at " + b.where(pos) })
			case *types.Signature:
				// It calls the function with the loop's body, whose effects
				// are among this function's own.
				b.callValue(x.X, nil, x.Pos())
				src = nil // whatever the function yields
			}
			if x.Tok == token.ASSIGN {
				for _, l := range []ast.Expr{x.Key, x.Value} {
					if l != nil {
						b.store(l, src)
					}
				}
			}
		case *ast.SendStmt, *ast.GoStmt, *ast.SelectStmt:
			pos := x.Pos()
			s.taint(func() string { return "channel operation or goroutine at " + b.where(pos) })
		case *ast.UnaryExpr:
			if x.Op == token.ARROW {
				pos := x.Pos()
				s.taint(func() string { return "channel receive at " + b.where(pos) })
			}
		case *ast.ReturnStmt:
			b.rets = append(b.rets, x.Results...)
		case *ast.CallExpr:
			b.call(x)
		}
		return true
	})
	if !s.impure {
		r := effFreshT
		for _, e := range b.rets {
			if len(b.rets) > 0 && hasPointers(info.TypeOf(e)) {
				r = r.join(b.class(e))
			}
		}
		if fd, ok := n.top.node.(*ast.FuncDecl); ok && fd.Body == n.node && fd.Type.Results != nil {
			for _, f := range fd.Type.Results.List {
				for _, id := range f.Names {
					if v, ok := info.Defs[id].(*types.Var); ok && hasPointers(v.Type()) {
						r = r.join(b.cls[b.find(v)])
					}
				}
			}
		}
		if _, ok := n.node.(ast.Expr); ok {
			r = b.class(n.node.(ast.Expr))
		}
		s.result = r
	}
	return *s
}

func (b *effBody) call(call *ast.CallExpr) {
	info := b.info
	s := &b.sum
	fun := ast.Unparen(call.Fun)
	if tv, ok := info.Types[fun]; ok && tv.IsType() {
		return // a conversion
	}
	pos := call.Pos()
	if bi := builtinOf(info, fun); bi != nil {
		switch bi.Name() {
		case "append":
			// Writes the elements after the length of the first argument,
			// unless it has no spare capacity.
			if !b.full(call.Args[0]) {
				b.storeElems(call.Args[0], call.Args[1:], call.Ellipsis.IsValid(), pos)
			}
		case "copy":
			b.storeElems(call.Args[0], call.Args[1:], true, pos)
		case "clear", "delete":
			b.sum.record(b.class(call.Args[0]), func() string { return "clear or delete at " + b.where(pos) })
		case "close":
			// Closing a channel writes the channel: context's init closes
			// closedchan, which it made itself.
			b.sum.record(b.class(call.Args[0]), func() string { return "close at " + b.where(pos) })
		case "print", "println":
			s.taint(func() string { return bi.Name() + " at " + b.where(pos) })
		}
		return
	}
	c := b.calls[call]
	if c.free {
		return
	}
	if c.param != nil {
		// What it does with its arguments depends on the function the
		// caller passes: it may write the memory they reach, and call the
		// function values among them. A value of a type parameter may be
		// one, which only the caller knows.
		var passed []effTarget
		for _, e := range call.Args {
			t := info.TypeOf(e)
			if isFuncType(t) {
				b.callValue(e, []effTarget{effUnknownT}, pos)
				continue
			}
			if r, ok := t.(*types.Tuple); ok { // f(g())
				for v := range r.Variables() {
					if isFuncType(v.Type()) {
						s.taint(func() string { return "call of a function value a call returned at " + b.where(pos) })
					}
					if isTypeParam(v.Type()) {
						passed = append(passed, effFuncsT)
					}
				}
			} else if isTypeParam(t) {
				passed = append(passed, effFuncsT)
			}
			if hasPointers(t) {
				passed = append(passed, b.class(e))
			}
		}
		s.callsParam(c.param, passed)
		return
	}
	if c.node == nil {
		s.taint(func() string {
			if c.fn != nil {
				return "call of " + c.fn.FullName() + " (no Go body, async or through an interface) at " + b.where(pos)
			}
			return "call through a function value at " + b.where(pos)
		})
		return
	}
	cs := &c.node.sum
	if cs.impure {
		s.taint(func() string { return "call of " + c.node.name })
		return
	}
	for v := range cs.globals {
		s.record(effTarget{effGlobal, v}, nil)
	}
	if len(cs.writes) == 0 && len(cs.calls) == 0 {
		return
	}
	args := b.args(call, c)
	for v, passed := range cs.calls {
		// The classes of what it passes to the function value, in terms of
		// this function.
		var ts []effTarget
		for t := range passed {
			if t.class == effParam {
				if i := slices.Index(c.node.params, t.v); i >= 0 {
					if i >= len(args) {
						t = effUnknownT
					} else {
						t = args[i]
					}
				}
			}
			ts = append(ts, t)
		}
		if i := slices.Index(c.node.params, v); i < 0 {
			s.callsParam(v, ts) // of an enclosing function
		} else if e := argOf(call, c, i); e != nil {
			b.callValue(e, ts, pos)
		} else {
			s.taint(func() string { return "call of a function value by " + c.node.name + " at " + b.where(pos) })
		}
	}
	for v := range cs.writes {
		i := -1
		for j, p := range c.node.params {
			if p == v {
				i = j
				break
			}
		}
		switch {
		case i < 0:
			// What a parameter of an enclosing function reaches, which a
			// function literal writes.
			s.record(effTarget{effParam, v}, nil)
		case i < len(args):
			s.record(args[i], func() string { return "call of " + c.node.name + " writing untracked memory at " + b.where(pos) })
		default:
			s.taint(func() string { return "call of " + c.node.name + " at " + b.where(pos) })
		}
	}
}

// full reports whether e is a package-level variable that holds a slice as
// long as its capacity, so that append copies it: one declared with a
// composite literal and never assigned again.
func (b *effBody) full(e ast.Expr) bool {
	var id *ast.Ident
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		id = e
	case *ast.SelectorExpr:
		if b.info.Selections[e] != nil {
			return false
		}
		id = e.Sel
	default:
		return false
	}
	v, ok := b.info.Uses[id].(*types.Var)
	if !ok || b.a.assigned[v] {
		return false
	}
	_, lit := ast.Unparen(b.a.inits[v].expr).(*ast.CompositeLit)
	return lit
}

// callValue accounts for calling the function value e with arguments of the
// classes passed.
func (b *effBody) callValue(e ast.Expr, passed []effTarget, pos token.Pos) {
	s := &b.sum
	c := b.a.funcValue(b.info, b.top, b.locals, e)
	switch {
	case c.free:
		return
	case c.param != nil:
		s.callsParam(c.param, passed)
		return
	case c.node == nil:
		s.taint(func() string { return "call of a function value at " + b.where(pos) })
		return
	}
	cs := &c.node.sum
	if cs.impure {
		s.taint(func() string { return "call of " + c.node.name })
		return
	}
	for v := range cs.globals {
		s.record(effTarget{effGlobal, v}, nil)
	}
	for v := range cs.writes {
		if !slices.Contains(c.node.params, v) {
			s.record(effTarget{effParam, v}, nil) // of an enclosing function
			continue
		}
		for _, t := range passed {
			s.record(t, func() string { return "call of " + c.node.name + " writing what it is passed at " + b.where(pos) })
		}
	}
	for v, ps := range cs.calls {
		switch {
		case !slices.Contains(c.node.params, v):
			s.callsParam(v, slices.Collect(maps.Keys(ps)))
		case ps[effFuncsT] || slices.Contains(passed, effFuncsT):
			// It calls a function value it is passed. The code that passes
			// one accounts for that (call) where its type there is a
			// function type, not where it is a type parameter.
			s.taint(func() string { return "call of a value of a type parameter at " + b.where(pos) })
		}
	}
}

// argOf returns the argument that call passes for parameter i of c, the
// receiver first, or nil if it is not one expression of the call.
func argOf(call *ast.CallExpr, c effFunc, i int) ast.Expr {
	args := call.Args
	params := len(c.node.params)
	variadic := false
	if c.fn != nil {
		variadic = c.fn.Signature().Variadic()
		if c.recv != nil {
			i--
			params--
		}
	}
	if i < 0 || i >= len(args) || variadic && i == params-1 || len(args) == 1 && params > 1 {
		return nil
	}
	return args[i]
}

// storeElems accounts for append or copy writing the elements elems (one
// slice if spread) into the memory of dst.
func (b *effBody) storeElems(dst ast.Expr, elems []ast.Expr, spread bool, pos token.Pos) {
	t := b.class(dst)
	b.sum.record(t, func() string { return "append or copy at " + b.where(pos) })
	for _, e := range elems {
		et := b.info.TypeOf(e)
		if spread {
			if s, ok := under(et).(*types.Slice); ok {
				et = s.Elem()
			} else {
				continue // copy from a string
			}
		}
		if !hasPointers(et) {
			continue
		}
		c := b.class(e)
		if c.class != effFresh && c != t && t.class != effFresh {
			b.sum.record(c, func() string { return "store of untracked memory at " + b.where(pos) })
		}
	}
}

// embeddedPointer reports whether the path of embedded fields to a
// promoted field or method goes through a pointer after its start.
func embeddedPointer(t types.Type, index []int) bool {
	if p, ok := under(t).(*types.Pointer); ok {
		t = p.Elem()
	}
	for _, i := range index[:len(index)-1] {
		s, ok := under(t).(*types.Struct)
		if !ok {
			return true
		}
		t = s.Field(i).Type()
		if _, ok := under(t).(*types.Pointer); ok {
			return true
		}
	}
	return false
}

// takesAddress reports whether the method value or call e, x.M, takes x's
// address: M has a pointer receiver and x is not a pointer.
func takesAddress(info *types.Info, e *ast.SelectorExpr) bool {
	sel := info.Selections[e]
	return sel != nil && sel.Kind() == types.MethodVal && !isPtr(sel.Recv()) && isPtr(sel.Obj().(*types.Func).Signature().Recv().Type())
}

func isPtr(t types.Type) bool {
	_, ok := under(t).(*types.Pointer)
	return ok
}

func isFuncType(t types.Type) bool {
	if t == nil {
		return false
	}
	_, ok := under(t).(*types.Signature)
	return ok
}

func builtinOf(info *types.Info, e ast.Expr) *types.Builtin {
	switch e := e.(type) {
	case *ast.Ident:
		b, _ := info.Uses[e].(*types.Builtin)
		return b
	case *ast.SelectorExpr:
		b, _ := info.Uses[e.Sel].(*types.Builtin)
		return b
	}
	return nil
}

// solve computes the summary of n and of every node it depends on
// (Tarjan's strongly connected components, each solved to a fixpoint).
func (a *effAnalysis) solve(n *effNode) {
	if !n.done {
		a.connect(n)
	}
}

func (a *effAnalysis) connect(n *effNode) {
	if !n.scanned {
		a.scan(n)
	}
	n.index, n.low = a.index, a.index
	a.index++
	a.stack = append(a.stack, n)
	n.onStack = true
	for _, w := range n.deps {
		switch {
		case w.done:
		case w.index < 0:
			a.connect(w)
			n.low = min(n.low, w.low)
		case w.onStack:
			n.low = min(n.low, w.index)
		}
	}
	if n.low != n.index {
		return
	}
	var scc []*effNode
	for {
		w := a.stack[len(a.stack)-1]
		a.stack = a.stack[:len(a.stack)-1]
		w.onStack = false
		scc = append(scc, w)
		if w == n {
			break
		}
	}
	for changed := true; changed; {
		changed = false
		for _, w := range scc {
			s := a.analyze(w)
			s.join(&w.sum)
			if !s.equal(&w.sum) {
				w.sum = s
				changed = true
			}
		}
	}
	for _, w := range scc {
		w.done = true
	}
}

// join adds o's effects to s, so that summaries only grow while an SCC is
// solved.
func (s *effSummary) join(o *effSummary) {
	if o.impure && !s.impure {
		s.impure, s.why = true, o.why
	}
	for v := range o.writes {
		s.record(effTarget{effParam, v}, nil)
	}
	for v := range o.globals {
		s.record(effTarget{effGlobal, v}, nil)
	}
	for v, passed := range o.calls {
		s.callsParam(v, slices.Collect(maps.Keys(passed)))
	}
	s.result = s.result.join(o.result)
}

// onlyPanics reports whether a list of statements is one call of panic.
// Computing its value happens only on the way to a panic, which is not an
// effect here (an initializer that would panic is left out with its unused
// variable): crypto/x509's anyPolicyOID formats an error with fmt.Sprintf
// if OIDs could not be made of constants, which kept fmt in every program
// importing net/http.
func onlyPanics(info *types.Info, list []ast.Stmt) bool {
	if len(list) != 1 {
		return false
	}
	es, ok := list[0].(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := ast.Unparen(es.X).(*ast.CallExpr)
	if !ok {
		return false
	}
	bi := builtinOf(info, ast.Unparen(call.Fun))
	return bi != nil && bi.Name() == "panic"
}

// inspectRuns is inspectLive, without the blocks that only panic
// (onlyPanics), and without the clauses of a switch statement on a
// constant that never run: those whose cases are constants
// other than the tag, and the default clause when a case is the tag. Go
// compiles no code for them either. os.NewFile, which os.Stdin's initializer
// calls, checks the file's type only in a case of runtime.GOOS for the BSDs,
// through a function value the analysis cannot follow. The lowering still
// emits these clauses, which never run.
func inspectRuns(info *types.Info, root ast.Node, f func(ast.Node) bool) {
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BlockStmt:
			if onlyPanics(info, n.List) {
				return false
			}
		case *ast.CaseClause:
			if onlyPanics(info, n.Body) {
				return false
			}
		case *ast.CommClause:
			if onlyPanics(info, n.Body) {
				return false
			}
		}
		sw, ok := n.(*ast.SwitchStmt)
		if !ok {
			return f(n)
		}
		dead := deadClauses(info, sw)
		if dead == nil {
			return f(n)
		}
		if !f(n) {
			return false
		}
		if sw.Init != nil {
			inspectLive(info, sw.Init, visit)
		}
		inspectLive(info, sw.Tag, visit)
		for _, cl := range sw.Body.List {
			if !dead[cl] {
				inspectLive(info, cl, visit)
			}
		}
		f(nil)
		return false
	}
	inspectLive(info, root, visit)
}

// deadClauses returns the clauses of s that never run, if s switches on a
// constant: a clause whose cases are all constants that differ from it, or
// the default clause when a case equals it, unless the clause before it
// falls through. It returns nil if all of them may run.
func deadClauses(info *types.Info, s *ast.SwitchStmt) map[ast.Stmt]bool {
	if s.Tag == nil {
		return nil
	}
	tag, ok := info.Types[s.Tag]
	if !ok || tag.Value == nil {
		return nil
	}
	var dead map[ast.Stmt]bool
	matched := false
	var def ast.Stmt
	for i, cl := range s.Body.List {
		cc := cl.(*ast.CaseClause)
		if i > 0 && fallsThrough(s.Body.List[i-1].(*ast.CaseClause)) {
			continue
		}
		if cc.List == nil {
			def = cl
			continue
		}
		never := true
		for _, e := range cc.List {
			tv, ok := info.Types[e]
			if !ok || tv.Value == nil || constant.Compare(tv.Value, token.EQL, tag.Value) {
				never = false
				matched = matched || ok && tv.Value != nil
			}
		}
		if never {
			if dead == nil {
				dead = map[ast.Stmt]bool{}
			}
			dead[cl] = true
		}
	}
	if matched && def != nil {
		if dead == nil {
			dead = map[ast.Stmt]bool{}
		}
		dead[def] = true
	}
	return dead
}

// fallsThrough reports whether a case clause ends with a fallthrough
// statement.
func fallsThrough(cc *ast.CaseClause) bool {
	if len(cc.Body) == 0 {
		return false
	}
	br, ok := cc.Body[len(cc.Body)-1].(*ast.BranchStmt)
	return ok && br.Tok == token.FALLTHROUGH
}
