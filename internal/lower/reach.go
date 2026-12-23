package lower

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"

	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/types/typeutil"
)

// Which interface methods the program calls. A method table entry keeps
// its method's function alive in a bundle, and with it everything that
// function calls, so a table holds the functions only of the methods that
// can be called through it: those implementing an interface method that
// reachable code calls (CalledMethod). Go's linker prunes method tables the
// same way.
//
// Reachable code starts from the roots: every function of the entry
// packages (of every package of the program's own module, neither standard
// library nor third-party, when no entries are given), package
// initialization, the functions provided to //go:linkname pulls, and the
// methods JavaScript calls on handles (jsexport.go). Other packages of the
// module are reached through the entries' imports: the generated
// connect-go package of a service a Worker serves also holds the
// service's client, which pulls in net/http's client and TLS. A reference to a function or a concrete
// method makes it reachable; a call, method value or method expression of
// an interface method or a type parameter's method (also one promoted
// through an embedded interface) marks that method called, which makes
// every method implementing it reachable. The runtime calls Error and
// String itself, but only on the values it prints or hands to JavaScript:
// a panic value (any type's methods if it has an interface type, as in
// panic(err), only its own type's otherwise, as syscall/js's
// panic(&ValueError{...})), and an error or other interface value crossing
// the JavaScript boundary (an export's or an import's, see
// jsBoundaryIfaces). A program that does neither, such as one that calls
// strconv.Atoi and only compares the error with nil, leaves out
// NumError's Error and the quoting and Unicode tables it needs. A program
// that enumerates methods by reflection may call any exported method of the
// types whose values reflection may get (storedflow.go).

// Reachable code also decides whether regexp/syntax needs the tables of
// package unicode's categories and scripts, which take a third of a
// bundle that parses Markdown: only to parse \p and \P (UnicodeClasses).

// patternFuncs are the functions that parse a regular expression given as
// their first argument.
var patternFuncs = map[string]bool{
	"regexp.Compile": true, "regexp.CompilePOSIX": true, "regexp.MustCompile": true, "regexp.MustCompilePOSIX": true,
	"regexp.Match": true, "regexp.MatchString": true, "regexp.MatchReader": true,
	"regexp/syntax.Parse": true,
}

// regexpJSFuncs are the functions that compile their first argument as
// regexp.Compile does: with a pattern known at compile time that
// translateRegexp translates, the program can match with a RegExp
// (regexpjs.go).
var regexpJSFuncs = map[string]bool{
	"regexp.Compile": true, "regexp.MustCompile": true, "regexp.Match": true, "regexp.MatchString": true,
}

// regexpGoFuncs need Go's engine: leftmost-longest matching, a RuneReader
// read as far as the match needs, or a pattern given at run time. A Regexp
// that matches with a RegExp matches with Go's engine for them (goEngine
// in the patch of regexp.go).
var regexpGoFuncs = map[string]bool{
	"regexp.CompilePOSIX": true, "regexp.MustCompilePOSIX": true, "regexp.MatchReader": true,
	"(*regexp.Regexp).Longest": true, "(*regexp.Regexp).MatchReader": true,
	"(*regexp.Regexp).FindReaderIndex": true, "(*regexp.Regexp).FindReaderSubmatchIndex": true,
	"(*regexp.Regexp).UnmarshalText": true,
}

// RegexpJS returns the jsPattern entries of the patterns known at compile
// time that the program compiles and that translateRegexp translates
// (regexpjs.go), or nil if there are none. Those patterns match with a
// RegExp, and the others with Go's engine.
func (p *Program) RegexpJS() map[string]string {
	p.reachOnce.Do(p.reach)
	var pats map[string]string
	for expr, e := range p.regexpPatterns {
		if e == "" {
			continue
		}
		if pats == nil {
			pats = map[string]string{}
		}
		pats[expr] = e
	}
	return pats
}

// RegexpOnlyJS reports whether the program matches every regular
// expression with a RegExp, so that it leaves out Go's parser and engines
// (regexpLeftOut).
func (p *Program) RegexpOnlyJS() bool {
	p.reachOnce.Do(p.reach)
	return !p.regexpGo && len(p.regexpPatterns) > 0
}

// RegexpLate reports whether the program may compile a pattern that is not
// known at compile time, which it translates to a RegExp itself.
func (p *Program) RegexpLate() bool {
	p.reachOnce.Do(p.reach)
	return p.regexpLate
}

// UnicodeClasses reports whether the program may parse a regular expression
// with a Unicode class (\p or \P): whether reachable code outside regexp
// passes a pattern that is not a constant to one of patternFuncs, or one
// with \p or \P, refers to one without calling it, or reaches
// (*regexp.Regexp).UnmarshalText. regexp/syntax's unicodeTable is not
// lowered otherwise.
func (p *Program) UnicodeClasses() bool {
	p.reachOnce.Do(p.reach)
	return p.unicodeClasses
}

// regexpLeftOut are the functions of package regexp that a program
// matching with RegExps never calls: Go's parser and engines, the methods
// that use them, and the quoting of a pattern that failed to compile
// (leftOut in emit.go).
var regexpLeftOut = map[string]bool{
	"regexp.compileGo":                              true,
	"regexp.quote":                                  true,
	"regexp.compileError":                           true,
	"(*regexp.Regexp).findText":                     true,
	"(*regexp.Regexp).doMatch":                      true,
	"(*regexp.Regexp).findStringSubmatchGo":         true,
	"(*regexp.Regexp).findAllStringGo":              true,
	"(*regexp.Regexp).findAllStringIndexGo":         true,
	"(*regexp.Regexp).findAllStringSubmatchGo":      true,
	"(*regexp.Regexp).findAllStringSubmatchIndexGo": true,
	"(*regexp.Regexp).replaceAllStringGo":           true,
	"(*regexp.Regexp).replaceAllLiteralStringGo":    true,
	"(*regexp.Regexp).replaceAllStringFuncGo":       true,
	"(*regexp.Regexp).replaceAllGo":                 true,
	"(*regexp.Regexp).replaceAllLiteralGo":          true,
}

// regexpTranslate translates a pattern to a RegExp at run time: it is left
// out unless RegexpLate.
const regexpTranslate = "regexp.translate"

// FieldLeftOut reports whether reachable code only stores fn in function
// fields it never calls (fieldLeftOut).
func (p *Program) FieldLeftOut(fn *types.Func) bool {
	p.reachOnce.Do(p.reach)
	return p.fieldLeftOut[fn]
}

// reach computes calledMethods, unicodeClasses, regexpPatterns,
// regexpGo, leftOutFuncs and fieldLeftOut. If the program can match with
// RegExps, it does so again without what that leaves out, whose panics,
// for one, would make the runtime call Error methods.
func (p *Program) reach() {
	left := p.jsonLeftOut()
	if !p.HTTPDialers() {
		for name := range transportDials {
			left[name] = true
		}
	}
	maps.Copy(left, p.protoLeftOut())
	p.reachFrom(left)
	again := false
	if !p.regexpGo && len(p.regexpPatterns) > 0 {
		for name := range regexpLeftOut {
			left[name] = true
		}
		again = true
	}
	if !p.regexpLate && p.reachedFuncs[regexpTranslate] {
		left[regexpTranslate] = true
		again = true
	}
	if again {
		p.reachFrom(left)
	}
	p.leftOutFuncs = map[*types.Func]bool{}
	for _, u := range p.units {
		if fn, ok := u.key.(*types.Func); ok && (left[fn.FullName()] || p.fieldLeftOut[fn]) {
			p.leftOutFuncs[fn] = true
		}
	}
}

func (p *Program) reachFrom(leftOut map[string]bool) {
	p.findStoredMethods()
	p.calledMethods = map[string][]ifaceMethod{}
	p.liveReflects = &reflectUses{}
	p.reachedInits = map[*types.Func]bool{}
	p.effectsOnce.Do(p.findEffects)
	p.printedMethods = map[*types.Func]bool{}
	p.reflectedMethods = map[*types.Func]bool{}
	p.unicodeClasses, p.regexpGo, p.regexpLate = false, false, false
	p.reachedFuncs = map[string]bool{}
	p.reachedBodies = map[*types.Func]bool{}
	p.reachedVarInits = map[ast.Node]bool{}
	type body struct {
		node ast.Node
		info *types.Info
		pkg  *packages.Package
		sig  *types.Signature // of a function's body
		lhs  []*types.Var     // of a package variable initializer
		fn   *types.Func      // whose body it is
	}
	decls := map[*types.Func]body{}
	byName := map[string][]*types.Func{} // concrete methods with bodies
	var queue []body
	var use func(fn *types.Func)
	// The types stored in interface values by reachable code, and what
	// reflection reaches from them: an interface call reaches only the
	// methods of the first, and reflection those of the second.
	stored := func(fn *types.Func) {
		fn = fn.Origin()
		if p.storedMethods[fn] {
			return
		}
		p.storedMethods[fn] = true
		if _, ok := decls[fn]; ok && matchMethod(p.calledMethods[fn.Name()], fn) {
			use(fn)
		}
	}
	flow := p.newStoredFlow(stored, func(fn *types.Func) {
		stored(fn)
		fn = fn.Origin()
		if p.reflectedMethods[fn] {
			return
		}
		p.reflectedMethods[fn] = true
		if _, ok := decls[fn]; ok && p.reflected(fn) {
			use(fn)
		}
	})
	// Package variables whose initializers have no effect are reached when
	// reachable code uses them, init functions that only assign package
	// variables when it uses one of those (effects.go). The initializers of
	// the others are left out (VarReached): the TypeScript of a package run
	// without a bundler would evaluate them, calling methods compiled as
	// never called or reading variables of init functions that do not run.
	lazyVars := map[*types.Var]body{}
	initsOf := map[*types.Var][]*types.Func{}
	initBodies := map[*types.Func]body{}
	for _, pkg := range p.Pkgs {
		root := p.Entries[pkg.PkgPath] || len(p.Entries) == 0 && !p.std[pkg] && !p.Deps[pkg]
		for _, in := range pkg.TypesInfo.InitOrder {
			b := body{in.Rhs, pkg.TypesInfo, pkg, nil, in.Lhs, nil}
			if v := initVar(in); v != nil && p.lazyVars[v] {
				lazyVars[v] = b
			} else {
				queue = append(queue, b)
			}
		}
		for _, f := range pkg.Syntax {
			for _, d := range f.Decls {
				switch d := d.(type) {
				case *ast.FuncDecl:
					fn, _ := pkg.TypesInfo.Defs[d.Name].(*types.Func)
					if fn != nil {
						flow.declare(fn, d.Body == nil)
					}
					if d.Body == nil {
						continue
					}
					b := body{d.Body, pkg.TypesInfo, pkg, nil, nil, fn}
					if fn != nil {
						b.sig = fn.Signature()
					}
					if d.Recv == nil && d.Name.Name == "init" && fn != nil {
						if vars, ok := p.lazyInits[fn]; ok {
							initBodies[fn] = b
							for _, v := range vars {
								initsOf[v] = append(initsOf[v], fn)
							}
							continue
						}
						p.reachedInits[fn] = true
					}
					if root || fn == nil || d.Recv == nil && d.Name.Name == "init" {
						queue = append(queue, b)
						continue
					}
					decls[fn] = b
					if d.Recv != nil {
						byName[fn.Name()] = append(byName[fn.Name()], fn)
					}
				}
			}
		}
	}

	seenVars := map[*types.Var]bool{}
	useVar := func(v *types.Var) {
		if seenVars[v] {
			return
		}
		seenVars[v] = true
		if b, ok := lazyVars[v]; ok {
			queue = append(queue, b)
		}
		for _, fn := range initsOf[v] {
			if !p.reachedInits[fn] {
				p.reachedInits[fn] = true
				queue = append(queue, initBodies[fn])
			}
		}
	}
	seen := map[*types.Func]bool{}
	callsValue := func(t types.Type) {} // set below
	p.linkProvides = map[*types.Func]string{}
	use = func(fn *types.Func) {
		fn = fn.Origin()
		if target := p.linkTargets[fn]; target != nil {
			if _, ok := p.linkProvides[target]; !ok {
				p.linkProvides[target] = p.linkProvidesAll[target]
				use(target)
			}
			if a, b := fn.Signature(), target.Signature(); !types.Identical(stripRecv(a), stripRecv(b)) {
				for _, t := range []*types.Tuple{a.Params(), a.Results(), b.Params(), b.Results()} {
					flow.retype(t)
				}
			}
		}
		if !leftOut[fn.FullName()] {
			p.reachedFuncs[fn.FullName()] = true
		}
		if fn.FullName() == "(*regexp.Regexp).UnmarshalText" {
			p.unicodeClasses, p.regexpLate = true, true
		}
		if regexpGoFuncs[fn.FullName()] {
			p.regexpGo = true
		}
		if b, ok := decls[fn]; ok && !seen[fn] && !leftOut[fn.FullName()] {
			seen[fn] = true
			queue = append(queue, b)
		} else if !ok && !seen[fn] {
			// JavaScript calls the functions that a function without a
			// body gets.
			seen[fn] = true
			for i := 0; i < fn.Signature().Params().Len(); i++ {
				callsValue(fn.Signature().Params().At(i).Type())
			}
		}
	}
	called := func(m *types.Func) {
		m = m.Origin()
		im := ifaceMethod{m, stripRecv(m.Signature()), hasTypeParam(m.Signature())}
		for _, c := range p.calledMethods[m.Name()] {
			if c.fn == m {
				return
			}
		}
		p.calledMethods[m.Name()] = append(p.calledMethods[m.Name()], im)
		for _, fn := range byName[m.Name()] {
			if p.storedMethods[fn] && matchMethod([]ifaceMethod{im}, fn) {
				use(fn)
			}
		}
	}

	runtimeCalls := false
	runtimeCall := func() {
		if runtimeCalls {
			return
		}
		runtimeCalls = true
		errorIface := types.Universe.Lookup("error").Type().Underlying().(*types.Interface)
		called(errorIface.Method(0))
		for _, m := range p.ifaceMethods["String"] {
			if m.fn.Pkg() == nil { // the runtime's String() string (findDynMethods)
				called(m.fn)
			}
		}
	}
	if p.jsBoundaryIfaces() {
		runtimeCall()
	}
	recheckFields := func() {} // set below
	flow.walk.structs = func(t *types.Struct) {
		if !p.liveReflects.methods && funcValueField(t) {
			p.liveReflects.methods = true
			recheckFields()
		}
	}
	for _, pkg := range p.Pkgs {
		if p.Entries[pkg.PkgPath] {
			for _, n := range handleTypes(pkg.Types) {
				for _, fn := range handleMethods(n) {
					use(fn)
				}
			}
		}
	}
	for fn := range p.anyHandleMethods() {
		use(fn)
	}
	// JavaScript passes the handles, and the interface values that Go gave
	// it, wherever Go takes an interface value.
	for _, t := range p.abi.boxes {
		flow.store(t, flow.any)
	}
	for _, t := range p.abi.ifaces {
		flow.conv(t, types.Universe.Lookup("any").Type())
	}

	// A declared function stored in a function field of a standard
	// library struct whose values are known (funcvars.go) is reached once
	// reachable code calls or reads the field: DefaultTransport's
	// Proxy: ProxyFromEnvironment, which only dialing calls.
	pendingField := map[*types.Var][]*types.Func{}
	fieldLive := map[*types.Var]bool{}
	liveField := func(f *types.Var) {
		if fieldLive[f] {
			return
		}
		fieldLive[f] = true
		for _, fn := range pendingField[f] {
			use(fn)
		}
		delete(pendingField, f)
	}
	// Reflection reads a field without a selector, unless it is unexported.
	// The function it finds there runs if reflection calls it, or if
	// reachable code calls a function value of its signature: reflection may
	// have converted the function to another type, stored it in a variable
	// or passed it to a type assertion. Once reachable code does either, the
	// fields that reflection can read are live.
	var valueCalls []*types.Signature // the function values that reachable code calls
	var seenCalls typeutil.Map
	callable := func(f *types.Var) bool {
		r := p.liveReflects
		if !r.used || !f.Exported() && !r.newAt {
			return false
		}
		return r.callsValues() || r.usedOutside && p.abi.givesAny || slices.ContainsFunc(valueCalls, func(sig *types.Signature) bool {
			return mayUnify(f.Type().Underlying(), sig, nil, nil)
		})
	}
	recheckFields = func() {
		for f := range pendingField {
			if callable(f) {
				liveField(f)
			}
		}
	}
	callsValue = func(t types.Type) {
		if sig, ok := under(t).(*types.Signature); ok && seenCalls.Set(sig, true) == nil {
			valueCalls = append(valueCalls, sig)
			recheckFields()
		}
	}
	for _, sig := range p.abi.gives {
		callsValue(sig)
	}
	// Reflection calls methods by name (MethodByName with a name known at
	// compile time) or any exported method (Method, MethodByName with
	// another name) of the types whose values it may get. Go's linker
	// assumes so for all types stored in interface values.
	refer := func(b body, obj types.Object, name string, known, method bool) {
		if b.pkg.PkgPath == "reflect" || !p.reflectRef(p.liveReflects, b.pkg, obj, name, known, method) {
			return
		}
		if p.liveReflects.used {
			flow.reflect(flow.any)
		}
		if r := p.liveReflects; r.newAt || r.unsafePtrs || r.uintPtrs {
			flow.flow(flow.other, flow.any)
			flow.flow(flow.any, flow.other)
		}
		flow.walk.recheck()
		for n, fns := range byName {
			if !p.liveReflects.lookups.has(n) {
				continue
			}
			for _, fn := range fns {
				if p.reflected(fn) {
					use(fn)
				}
			}
		}
		recheckFields()
	}
	strs := &knownStrings{byTypes: p.byTypes}
	constPattern := map[*ast.Ident]bool{} // a patternFuncs callee with a pattern known at compile time, without \p
	knownPattern := map[*ast.Ident]string{}
	methodCalls := map[*ast.Ident]bool{} // the Call of a callsMethod call
	p.regexpPatterns = map[string]string{}
	for len(queue) > 0 {
		b := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if b.fn != nil {
			p.reachedBodies[b.fn] = true
		} else if b.lhs != nil {
			p.reachedVarInits[b.node] = true
		}
		p.findConversions(b.info, b.node, b.sig, flow.conv)
		if e, ok := b.node.(ast.Expr); ok && b.lhs != nil {
			// The initializer's value is assigned to the variables.
			if t, ok := b.info.TypeOf(e).(*types.Tuple); ok {
				for i := 0; i < t.Len() && i < len(b.lhs); i++ {
					flow.conv(t.At(i).Type(), b.lhs[i].Type())
				}
			} else if len(b.lhs) == 1 {
				flow.conv(b.info.TypeOf(e), b.lhs[0].Type())
			}
		}
		assigned := map[ast.Expr]bool{} // the fields assigned, which are not read
		inspectLive(b.info, b.node, func(n ast.Node) bool {
			if !p.liveReflects.callsVals && b.pkg.PkgPath != "reflect" && setsMethodFunc(b.info, n) {
				p.liveReflects.callsVals = true
				recheckFields()
			}
			switch n := n.(type) {
			case *ast.AssignStmt:
				for _, l := range n.Lhs {
					assigned[ast.Unparen(l)] = true
				}
			case *ast.SelectorExpr:
				sel, ok := b.info.Selections[n]
				if ok && sel.Kind() == types.FieldVal && !assigned[n] {
					liveField(p.fieldVar(sel.Obj().(*types.Var)))
				}
				if ok && isTypeParam(sel.Recv()) {
					flow.call(sel.Recv())
				}
			case *ast.TypeAssertExpr:
				if n.Type != nil { // not x.(type)
					flow.conv(b.info.TypeOf(n.X), b.info.TypeOf(n.Type))
				}
			case *ast.TypeSwitchStmt:
				var x ast.Expr
				switch s := n.Assign.(type) {
				case *ast.ExprStmt:
					x = s.X
				case *ast.AssignStmt:
					x = s.Rhs[0]
				}
				x = ast.Unparen(x).(*ast.TypeAssertExpr).X
				for _, c := range n.Body.List {
					for _, e := range c.(*ast.CaseClause).List {
						if b.info.Types[e].IsType() { // not nil
							flow.conv(b.info.TypeOf(x), b.info.TypeOf(e))
						}
					}
				}
			case *ast.CallExpr:
				if tv := b.info.Types[ast.Unparen(n.Fun)]; tv.IsType() {
					if src := b.info.TypeOf(n.Args[0]); !typedPointers[b.pkg.PkgPath] && isUnsafePointer(under(tv.Type)) != isUnsafePointer(under(src)) {
						flow.retype(src)
						flow.retype(tv.Type)
					}
				} else if _, static := typeutil.Callee(b.info, n).(*types.Func); !static && tv.IsValue() {
					callsValue(tv.Type)
				}
			case *ast.RangeStmt:
				callsValue(b.info.TypeOf(n.X))
			case *ast.Ident:
				if f := p.funcFieldStores[n]; f != nil && !fieldLive[f] && p.stdField(f) && !callable(f) {
					if fn, ok := b.info.Uses[n].(*types.Func); ok {
						pendingField[f] = append(pendingField[f], fn.Origin())
						return true
					}
				}
			}
			if call, ok := n.(*ast.CallExpr); ok && len(call.Args) == 1 && !runtimeCalls {
				// The runtime prints a panic value with its Error or
				// String method (formatPanicValue), as soon as it panics:
				// those of any type for a value of interface type, else
				// those of its type.
				if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok {
					if bi, ok := b.info.Uses[id].(*types.Builtin); ok && bi.Name() == "panic" {
						switch t := b.info.TypeOf(call.Args[0]); t.Underlying().(type) {
						case *types.Interface:
							if !recovered(b.info, b.node, call.Args[0]) {
								runtimeCall()
							}
						default:
							ms := types.NewMethodSet(t)
							for _, name := range []string{"Error", "String"} {
								if sel := ms.Lookup(nil, name); sel != nil {
									fn := sel.Obj().(*types.Func)
									if sig := fn.Signature(); sig.Params().Len() == 0 && sig.Results().Len() == 1 && types.Identical(sig.Results().At(0).Type(), types.Typ[types.String]) {
										p.printedMethods[fn.Origin()] = true
										use(fn)
									}
								}
							}
						}
					}
				}
			}
			if call, ok := n.(*ast.CallExpr); ok && len(call.Args) > 0 {
				var id *ast.Ident
				switch f := ast.Unparen(call.Fun).(type) {
				case *ast.Ident:
					id = f
				case *ast.SelectorExpr:
					id = f.Sel
				}
				if s, ok := strs.known(b.info, call.Args[0]); id != nil && ok {
					constPattern[id] = !strings.Contains(s, `\p`) && !strings.Contains(s, `\P`)
					knownPattern[id] = s
				}
				if id != nil && callsMethod(b.info, b.node, call) {
					methodCalls[id] = true
				}
				return true
			}
			id, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			name, known := knownPattern[id]
			refer(b, b.info.Uses[id], name, known, methodCalls[id])
			if v, ok := b.info.Uses[id].(*types.Var); ok && isPkgVar(v) {
				useVar(v)
				return true
			}
			fn, ok := b.info.Uses[id].(*types.Func)
			if !ok {
				return true
			}
			flow.instance(fn, append(recvTypeArgs(fn), typeList(b.info.Instances[id].TypeArgs)...))
			// regexp's own calls pass on its callers' patterns.
			if patternFuncs[fn.FullName()] && !constPattern[id] && b.pkg.PkgPath != "regexp" && b.pkg.PkgPath != "regexp/syntax" {
				p.unicodeClasses = true
			}
			if regexpJSFuncs[fn.FullName()] && b.pkg.PkgPath != "regexp" {
				s, known := knownPattern[id]
				ok := known
				if ok {
					if _, done := p.regexpPatterns[s]; !done {
						p.regexpPatterns[s], _ = translateRegexp(s)
					}
					ok = p.regexpPatterns[s] != ""
				}
				if !ok {
					p.regexpGo = true
				}
				if !known {
					p.regexpLate = true
				}
			}
			if abstractMethod(fn) {
				called(fn)
				return true
			}
			use(fn)
			if fn.FullName() == "strconv.ParseFloat" {
				// The lowering may call the patch's parseFloat64 instead
				// (strconvcall.go).
				if h, ok := fn.Pkg().Scope().Lookup("parseFloat64").(*types.Func); ok {
					use(h)
				}
			}
			if pkg := fn.Pkg(); pkg != nil && pkg.Path() == "fmt" {
				// The lowering of these calls calls fmt's helpers
				// (sprintf.go, printcall.go).
				var helpers []string
				switch name := fn.Name(); name {
				case "Sprintf", "Errorf":
					helpers = []string{"newError", "panicText"}
				case "Print", "Println", "Printf", "Fprint", "Fprintln", "Fprintf":
					helpers = []string{"panicText", "printStd", "Sp" + strings.TrimPrefix(name, "F")[1:]}
				}
				for _, name := range helpers {
					if h, ok := pkg.Scope().Lookup(name).(*types.Func); ok {
						use(h)
					}
				}
			}
			return true
		})
	}
	p.fieldLeftOut = map[*types.Func]bool{}
	for _, fns := range pendingField {
		for _, fn := range fns {
			if !seen[fn] && !p.reachedFuncs[fn.FullName()] {
				p.fieldLeftOut[fn] = true
			}
		}
	}
}

// findStoredMethods starts storedMethods with the methods of js.Error, the
// error the runtime makes of a JavaScript exception (jsabi.ts), and of the
// handles that reach JavaScript, which converts them to the interface type
// of a parameter it passes them for; reachFrom adds those of the types that
// reachable code converts to an interface type, and of those that reflection
// reaches from there (storedflow.go). An interface call
// cannot reach the method of any other type, as Go's linker prunes the
// methods of types never converted: a program that calls some String method
// keeps time.Time's only if it puts a Time in an interface value.
func (p *Program) findStoredMethods() {
	p.storedMethods = map[*types.Func]bool{}
	for _, pkg := range p.Pkgs {
		if p.Entries[pkg.PkgPath] {
			for _, n := range handleTypes(pkg.Types) {
				for _, fn := range handleMethods(n) {
					p.storedMethods[fn.Origin()] = true
				}
			}
		}
	}
	for fn := range p.anyHandleMethods() {
		p.storedMethods[fn] = true
	}
	for _, pkg := range p.Pkgs {
		if pkg.PkgPath != "syscall/js" {
			continue
		}
		if obj, ok := pkg.Types.Scope().Lookup("Error").(*types.TypeName); ok {
			for _, t := range []types.Type{obj.Type(), types.NewPointer(obj.Type())} {
				ms := p.msets.MethodSet(t)
				for i := 0; i < ms.Len(); i++ {
					p.storedMethods[ms.At(i).Obj().(*types.Func).Origin()] = true
				}
			}
		}
	}
}

// abstractMethod reports whether fn is a method of an interface, or of a
// type parameter's constraint.
func abstractMethod(fn *types.Func) bool {
	recv := fn.Signature().Recv()
	if recv == nil {
		return false
	}
	t := types.Unalias(recv.Type())
	if _, ok := t.(*types.TypeParam); ok {
		return true
	}
	_, ok := t.Underlying().(*types.Interface)
	return ok
}

// knownStrings evaluates string expressions known at compile time: string
// constants, concatenations of known strings, and the unexported
// package-level variables of string type initialized with a known string
// that their package never assigns again, such as the parts goldmark puts
// its HTML patterns together from.
type knownStrings struct {
	byTypes map[*types.Package]*packages.Package
	vars    map[*types.Var]*knownVar
	pkgs    map[*types.Package]bool // packages whose variables are in vars
}

type knownVar struct {
	init    ast.Expr
	info    *types.Info
	written bool
	state   int // 0 not evaluated, 1 evaluating, 2 done
	val     string
	ok      bool
}

func (k *knownStrings) known(info *types.Info, e ast.Expr) (string, bool) {
	if v := info.Types[e].Value; v != nil {
		if v.Kind() != constant.String {
			return "", false
		}
		return constant.StringVal(v), true
	}
	switch e := ast.Unparen(e).(type) {
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		x, ok := k.known(info, e.X)
		if !ok {
			return "", false
		}
		y, ok := k.known(info, e.Y)
		return x + y, ok
	case *ast.Ident:
		return k.knownVar(info.Uses[e])
	case *ast.SelectorExpr:
		return k.knownVar(info.Uses[e.Sel])
	}
	return "", false
}

func (k *knownStrings) knownVar(obj types.Object) (string, bool) {
	v, ok := obj.(*types.Var)
	if !ok || v.Exported() || v.Pkg() == nil || v.Parent() != v.Pkg().Scope() {
		return "", false
	}
	k.load(v.Pkg())
	kv := k.vars[v]
	if kv == nil || kv.written || kv.state == 1 {
		return "", false
	}
	if kv.state == 0 {
		kv.state = 1
		kv.val, kv.ok = k.known(kv.info, kv.init)
		kv.state = 2
	}
	return kv.val, kv.ok
}

// load finds the initializers of the package-level variables of tp and the
// variables its code assigns or takes the address of.
func (k *knownStrings) load(tp *types.Package) {
	if k.pkgs[tp] {
		return
	}
	if k.pkgs == nil {
		k.pkgs, k.vars = map[*types.Package]bool{}, map[*types.Var]*knownVar{}
	}
	k.pkgs[tp] = true
	pkg := k.byTypes[tp]
	if pkg == nil {
		return
	}
	info := pkg.TypesInfo
	get := func(id *ast.Ident) *knownVar {
		obj := info.Uses[id]
		if obj == nil {
			obj = info.Defs[id]
		}
		v, ok := obj.(*types.Var)
		if !ok || v.Pkg() != tp || v.Parent() != tp.Scope() {
			return nil
		}
		if k.vars[v] == nil {
			k.vars[v] = &knownVar{info: info}
		}
		return k.vars[v]
	}
	written := func(e ast.Expr) {
		switch e := ast.Unparen(e).(type) {
		case *ast.Ident:
			if kv := get(e); kv != nil {
				kv.written = true
			}
		case *ast.SelectorExpr:
			if kv := get(e.Sel); kv != nil {
				kv.written = true
			}
		}
	}
	for _, f := range pkg.Syntax {
		for _, d := range f.Decls {
			if gd, ok := d.(*ast.GenDecl); ok && gd.Tok == token.VAR {
				for _, spec := range gd.Specs {
					vs := spec.(*ast.ValueSpec)
					for i, name := range vs.Names {
						kv := get(name)
						if kv == nil {
							continue
						}
						if len(vs.Values) == len(vs.Names) {
							kv.init = vs.Values[i]
						} else {
							kv.written = true // a multi-value initializer
						}
					}
				}
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.AssignStmt:
				if n.Tok != token.DEFINE {
					for _, l := range n.Lhs {
						written(l)
					}
				}
			case *ast.IncDecStmt:
				written(n.X)
			case *ast.UnaryExpr:
				if n.Op == token.AND {
					written(n.X)
				}
			case *ast.RangeStmt:
				if n.Tok == token.ASSIGN {
					written(n.Key)
					if n.Value != nil {
						written(n.Value)
					}
				}
			}
			return true
		})
	}
	for _, kv := range k.vars {
		if kv.init == nil {
			kv.written = true // declared without a value, or in another way
		}
	}
}

// jsBoundaryIfaces reports whether interface values, errors among them, may
// cross the JavaScript boundary, where the runtime calls their Error method
// (GoError, goToJS): whether a package has a //goesm:import, or an exported
// function or method of an entry package has a parameter or result whose
// type holds an interface.
func (p *Program) jsBoundaryIfaces() bool {
	for _, pkg := range p.Pkgs {
		for _, f := range pkg.Syntax {
			for _, d := range f.Decls {
				var docs []*ast.CommentGroup
				switch d := d.(type) {
				case *ast.FuncDecl:
					docs = append(docs, d.Doc)
				case *ast.GenDecl:
					docs = append(docs, d.Doc)
					for _, s := range d.Specs {
						if vs, ok := s.(*ast.ValueSpec); ok {
							docs = append(docs, vs.Doc)
						}
					}
				}
				for _, doc := range docs {
					if d, _, err := jsImportDirective(doc); d != nil || err != nil {
						return true
					}
				}
			}
		}
	}
	var entries []*packages.Package
	for _, pkg := range p.Pkgs {
		if p.Entries[pkg.PkgPath] {
			entries = append(entries, pkg)
		}
	}
	if entries == nil {
		return true
	}
	seen := map[types.Type]bool{}
	var holds func(t types.Type) bool
	holds = func(t types.Type) bool {
		t = types.Unalias(t)
		if seen[t] {
			return false
		}
		seen[t] = true
		switch u := t.Underlying().(type) {
		case *types.Interface:
			return !isJSValue(t)
		case *types.Pointer:
			return holds(u.Elem())
		case *types.Slice:
			return holds(u.Elem())
		case *types.Array:
			return holds(u.Elem())
		case *types.Chan:
			return holds(u.Elem())
		case *types.Map:
			return holds(u.Key()) || holds(u.Elem())
		case *types.Struct:
			for i := 0; i < u.NumFields(); i++ {
				if holds(u.Field(i).Type()) {
					return true
				}
			}
		case *types.Signature:
			return holdsSig(u, holds)
		}
		return false
	}
	for _, entry := range entries {
		scope := entry.Types.Scope()
		for _, name := range scope.Names() {
			obj := scope.Lookup(name)
			if !obj.Exported() {
				continue
			}
			switch obj := obj.(type) {
			case *types.Func:
				if holdsSig(obj.Signature(), holds) {
					return true
				}
			case *types.TypeName:
				ms := types.NewMethodSet(types.NewPointer(obj.Type()))
				for i := 0; i < ms.Len(); i++ {
					if fn := ms.At(i).Obj(); fn.Exported() && holdsSig(fn.Type().(*types.Signature), holds) {
						return true
					}
				}
			}
		}
	}
	return false
}

func holdsSig(sig *types.Signature, holds func(types.Type) bool) bool {
	for _, tup := range []*types.Tuple{sig.Params(), sig.Results()} {
		for i := 0; i < tup.Len(); i++ {
			if holds(tup.At(i).Type()) {
				return true
			}
		}
	}
	return false
}

// recovered reports whether the panic value e, in body, is what recover
// returned: a call of recover, or a local variable that only such calls
// assign.
// Panicking with it again needs no other methods than the first panic.
func recovered(info *types.Info, body ast.Node, e ast.Expr) bool {
	return comesFrom(info, body, e, func(e ast.Expr) bool {
		call, ok := ast.Unparen(e).(*ast.CallExpr)
		if !ok {
			return false
		}
		id, ok := ast.Unparen(call.Fun).(*ast.Ident)
		if !ok {
			return false
		}
		bi, ok := info.Uses[id].(*types.Builtin)
		return ok && bi.Name() == "recover"
	})
}

// comesFrom reports whether e, in body, is an expression that from accepts,
// or a local variable that only such expressions assign.
func comesFrom(info *types.Info, body ast.Node, e ast.Expr, from func(ast.Expr) bool) bool {
	if from(e) {
		return true
	}
	id, ok := ast.Unparen(e).(*ast.Ident)
	if !ok {
		return false
	}
	v, ok := info.Uses[id].(*types.Var)
	if !ok || v.Parent() == nil || v.Pkg() != nil && v.Parent() == v.Pkg().Scope() {
		return false
	}
	is := func(e ast.Expr) bool {
		id, ok := ast.Unparen(e).(*ast.Ident)
		return ok && (info.Uses[id] == v || info.Defs[id] == v)
	}
	// The variable must be declared in body by a var or := statement (not
	// a parameter, a named result or a variable of an enclosing function,
	// which a caller assigns), and assigned by from's expressions at least
	// once.
	only, declared, assigned := true, false, false
	assign := func(l, r ast.Expr) {
		if !is(l) {
			return
		}
		if id := ast.Unparen(l).(*ast.Ident); info.Defs[id] == v {
			declared = true
		}
		if r == nil || !from(r) {
			only = false
		} else {
			assigned = true
		}
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			for i, l := range n.Lhs {
				var r ast.Expr
				if len(n.Rhs) == len(n.Lhs) {
					r = n.Rhs[i]
				}
				assign(l, r)
			}
		case *ast.ValueSpec:
			for i, name := range n.Names {
				var r ast.Expr
				if len(n.Values) == len(n.Names) {
					r = n.Values[i]
				}
				if len(n.Values) == 0 && is(name) {
					declared = true // the zero value
					continue
				}
				assign(name, r)
			}
		case *ast.UnaryExpr:
			if n.Op == token.AND && is(n.X) {
				only = false
			}
		case *ast.RangeStmt:
			if is(n.Key) || n.Value != nil && is(n.Value) {
				only = false
			}
		}
		return only
	})
	return only && declared && assigned
}

func isSignature(t types.Type) bool {
	_, ok := t.Underlying().(*types.Signature)
	return ok
}

// hostServing returns net/http's hostServing if an exported function or
// method of an entry package returns a Handler, which JavaScript receives as
// a fetch handler (exportOut in jsexport.go), or nil. The initializer of
// the variable is then an effect (findEffects), which runs.
func (p *Program) hostServing() *types.Var {
	var v *types.Var
	for _, pkg := range p.Pkgs {
		if pkg.PkgPath == "net/http" {
			v, _ = pkg.Types.Scope().Lookup("hostServing").(*types.Var)
		}
	}
	if v == nil {
		return nil
	}
	returnsHandler := func(sig *types.Signature) bool {
		for i := 0; i < sig.Results().Len(); i++ {
			if isHTTPHandler(sig.Results().At(i).Type()) {
				return true
			}
		}
		return false
	}
	for _, pkg := range p.Pkgs {
		if !p.Entries[pkg.PkgPath] && (len(p.Entries) > 0 || p.std[pkg] || p.Deps[pkg]) {
			continue
		}
		scope := pkg.Types.Scope()
		for _, name := range scope.Names() {
			switch obj := scope.Lookup(name).(type) {
			case *types.Func:
				if obj.Exported() && returnsHandler(obj.Signature()) {
					return v
				}
			case *types.TypeName:
				if named, ok := obj.Type().(*types.Named); ok {
					for i := 0; i < named.NumMethods(); i++ {
						if m := named.Method(i); m.Exported() && returnsHandler(m.Signature()) {
							return v
						}
					}
				}
			}
		}
	}
	return nil
}
