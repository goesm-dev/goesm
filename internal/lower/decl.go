package lower

import (
	"fmt"
	"go/ast"
	"go/types"
	"path"
	"strings"

	"github.com/goesm-dev/goesm/internal/natives"
	goesmruntime "github.com/goesm-dev/goesm/runtime"
)

// emitNamedType emits the runtime descriptor (and class, for structs) of a
// defined type, plus its method tables. Named type identity, the method set
// and field metadata are kept at run time: interface dispatch, type
// assertions and (later) reflect depend on them.
func (pe *pkgEmitter) emitNamedType(tn *types.TypeName) {
	named := tn.Type().(*types.Named)
	name := pe.namedTypeName(tn)
	st, isStruct := named.Underlying().(*types.Struct)
	outer := outerTypeParams(tn)
	generic := named.TypeParams().Len() > 0 || len(outer) > 0
	if isStruct {
		pe.emitStructClass(name, st, named, generic)
		pe.export(name, name)
	}
	pe.export(name+"$type", name+"$type")
	pkgPath := jsString(goPkgPath(pe.pkg.Types))
	// Type strings use the package name (yaml.Node for gopkg.in/yaml.v3),
	// which the runtime takes from the path unless told otherwise.
	genericExtra := ""
	if n := pe.pkg.Types.Name(); n != path.Base(goPkgPath(pe.pkg.Types)) {
		genericExtra = ", " + jsString(n)
	}
	ctor := "undefined"
	if isStruct {
		ctor = name
	}

	if !generic {
		// The underlying type and the methods are set up when something
		// looks into the type ($rt.defined), through a pure expression, so
		// that bundlers drop the type with all its methods if nothing refers
		// to it.
		tp := tpScope{lazy: true}
		var under string
		if isStruct {
			under = pe.structDesc(st, name, tp)
		} else {
			under = pe.typeDesc(named.Underlying(), tp)
		}
		w := pe.phase1
		w.ln("%sconst %s$type: $rt.Type = /* @__PURE__ */ $rt.defined(%s, %s, () => %s,", pe.tab.mark(tn.Pos()), name, pkgPath, jsString(tn.Name()), under)
		args := []string{"undefined", ctor, "undefined", "undefined", "undefined"}
		if n := pe.pkg.Types.Name(); n != path.Base(goPkgPath(pe.pkg.Types)) {
			args[0] = jsString(n)
		}
		pe.methodTables(named, tp, func(ptr bool, entries []string) {
			i := 2
			if ptr {
				i = 3
			}
			if len(entries) == 0 {
				args[i] = "() => ({})"
			} else {
				args[i] = "() => ({\n    " + strings.Join(entries, ",\n    ") + ",\n  })"
			}
		})
		box, ptrBox := pe.emitBoxes(name, named)
		if keys := pe.calledKeys(named); keys != "" || box != "undefined" || ptrBox != "undefined" {
			args[4] = "/* @__PURE__ */ $rt.boxed(" + optionalArgs(jsString(keys), box, ptrBox) + ")"
		}
		if a := optionalArgs(args...); a != "" {
			w.ln("  %s", a)
		}
		w.ln(");")
		return
	}

	tp := tpScope{inline: true, names: map[*types.TypeParam]string{}}
	var params []string
	for _, p := range outer {
		// Named apart from the type's own parameters, which may shadow them.
		n := "$F_" + p.Obj().Name()
		tp.names[p] = n
		params = append(params, n+": $rt.Type")
	}
	if g := pe.localGen[tn]; g > 0 {
		if genericExtra == "" {
			genericExtra = ", undefined"
		}
		genericExtra += fmt.Sprintf(", %d, %d", len(outer), g)
	}
	for i := 0; i < named.TypeParams().Len(); i++ {
		p := named.TypeParams().At(i)
		n := "$T_" + p.Obj().Name()
		tp.names[p] = n
		params = append(params, n+": $rt.Type")
	}
	w := pe.phase1
	w.ln("%sconst %s$type = /* @__PURE__ */ $rt.generic(%s, %s, (t: $rt.Type, %s) => {", pe.tab.mark(tn.Pos()), name, pkgPath, jsString(tn.Name()), strings.Join(params, ", "))
	w.indent++
	var under string
	if isStruct {
		under = pe.structDesc(st, name, tp)
	} else {
		under = pe.typeDesc(named.Underlying(), tp)
	}
	w.ln("$rt.setUnderlying(t, %s, %s);", under, ctor)
	pe.methodTables(named, tp, func(ptr bool, entries []string) {
		target := "t"
		if ptr {
			target = "$rt.ptrTo(t)"
		}
		if len(entries) == 0 {
			w.ln("$rt.addMethods(%s, {});", target)
			return
		}
		w.ln("$rt.addMethods(%s, {", target)
		w.indent++
		for _, e := range entries {
			w.ln("%s,", e)
		}
		w.indent--
		w.ln("});")
	})
	w.indent--
	w.ln("}%s);", genericExtra)
}

// optionalArgs lists args without those at the end that are undefined.
func optionalArgs(args ...string) string {
	for len(args) > 0 && args[len(args)-1] == "undefined" {
		args = args[:len(args)-1]
	}
	return strings.Join(args, ", ")
}

// methodTables calls table with the methodEntries of named and of *named,
// for those of the two that have methods: without entries, the type still
// has methods ($rt.hasMethods).
func (pe *pkgEmitter) methodTables(named *types.Named, tp tpScope, table func(ptr bool, entries []string)) {
	if isIface(named) {
		return
	}
	for _, ptr := range []bool{false, true} {
		var T types.Type = named
		if ptr {
			T = types.NewPointer(named)
		}
		if types.NewMethodSet(T).Len() == 0 {
			continue
		}
		var entries []string
		if pe.prog.StoredType(T) {
			entries = pe.methodEntries(T, named, tp)
		}
		table(ptr, entries)
	}
}

// calledKeys returns the keys of the methods in the tables of named and
// *named that may be called through interfaces, separated by spaces.
func (pe *pkgEmitter) calledKeys(named *types.Named) string {
	var keys []string
	seen := map[string]bool{}
	for _, T := range []types.Type{named, types.NewPointer(named)} {
		if isIface(named) || !pe.prog.StoredType(T) {
			continue
		}
		ms := types.NewMethodSet(T)
		for i := 0; i < ms.Len(); i++ {
			fn := ms.At(i).Obj().(*types.Func)
			if fn.Signature().TypeParams().Len() > 0 || !pe.prog.DynMethod(fn) || !pe.prog.CalledMethod(fn) {
				continue
			}
			if k := methodKey(fn); !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
	}
	return strings.Join(keys, " ")
}

// methodEntries returns the addMethods entries for the method set of T.
// named is T's defined type (nil for unnamed struct types, whose methods
// are promoted from embedded fields).
func (pe *pkgEmitter) methodEntries(T types.Type, named *types.Named, tp tpScope) []string {
	ms := types.NewMethodSet(T)
	var entries []string
	for i := 0; i < ms.Len(); i++ {
		sel := ms.At(i)
		fn := sel.Obj().(*types.Func)
		if fn.Signature().TypeParams().Len() > 0 {
			continue // generic methods cannot satisfy interfaces
		}
		if !pe.prog.DynMethod(fn) {
			continue // never called dynamically (methods.go)
		}
		mtp := tp
		if rtp := fn.Origin().Signature().RecvTypeParams(); rtp != nil && named != nil {
			for j := 0; j < rtp.Len() && j < named.TypeParams().Len(); j++ {
				mtp = mtp.with(rtp.At(j), tp.names[named.TypeParams().At(j)])
			}
		}
		s := fn.Signature()
		sig := types.NewSignatureType(nil, nil, nil, s.Params(), s.Results(), s.Variadic())
		impl := "$rt.uncalled"
		if pe.prog.CalledMethod(fn) {
			impl = pe.methodEntry(T, sel, tp)
		}
		entries = append(entries, fmt.Sprintf("%s: [%s, %s]", jsString(methodKey(fn)), impl, pe.sigDesc(sig, mtp)))
	}
	return entries
}

// methodEntry is the function of method sel in the table of T: the method's
// own function where it takes a receiver of type T as it is, so that a call
// through the table (icall) reaches it directly, and a methodWrapper
// otherwise.
func (pe *pkgEmitter) methodEntry(T types.Type, sel *types.Selection, tp tpScope) string {
	fn := sel.Obj().(*types.Func)
	if len(sel.Index()) == 1 && types.Identical(fn.Signature().Recv().Type(), T) && pe.recvTypeArgs(fn.Signature().Recv().Type(), tp) == "" {
		if named, ok := types.Unalias(T).(*types.Named); !ok || named.TypeParams().Len() == 0 {
			return pe.methodFuncName(fn)
		}
	}
	return pe.methodWrapper(T, sel, tp, "")
}

// promotedMethods reports whether t is an unnamed struct type, or a pointer
// to one, whose method set (promoted from embedded fields) is not empty.
func promotedMethods(t types.Type) bool {
	base := t
	if p, ok := t.(*types.Pointer); ok {
		base = types.Unalias(p.Elem())
	}
	if _, ok := base.(*types.Struct); !ok {
		return false
	}
	return types.NewMethodSet(t).Len() > 0
}

func derefType(t types.Type) (types.Type, bool) {
	if p, ok := t.Underlying().(*types.Pointer); ok {
		return p.Elem(), true
	}
	return t, false
}

// methodWrapper returns a JS function (recv, ...args) invoking method sel
// on a receiver of type T, following embedded fields and adjusting the
// receiver between value and pointer forms.
// methodTargs are the dictionaries of a generic method's own type arguments
// ("d1, d2, "), for a method expression that instantiates it.
func (pe *pkgEmitter) methodWrapper(T types.Type, sel *types.Selection, tp tpScope, methodTargs string) string {
	fn := sel.Obj().(*types.Func)
	path := sel.Index()
	recv := "r"
	parent := ""
	parentProp := ""
	cur := T
	for _, idx := range path[:len(path)-1] {
		base, _ := derefType(cur)
		st := base.Underlying().(*types.Struct)
		parent, parentProp = recv, fieldProp(st, idx)
		recv = recv + "." + parentProp
		cur = st.Field(idx).Type()
	}
	// The wrapper takes the method's parameters one by one: a rest parameter
	// and spread would cost every call through an interface.
	n := fn.Signature().Params().Len()
	var ps, as []string
	for i := 0; i < n; i++ {
		ps = append(ps, fmt.Sprintf(", a%d: any", i))
		as = append(as, fmt.Sprintf("a%d", i))
	}
	params, argList := strings.Join(ps, ""), strings.Join(as, ", ")
	recvT := fn.Signature().Recv().Type()
	if isIface(recvT) {
		return "(r: any" + params + ") => " + icallExpr(recv, jsString(methodKey(fn)), argList, n)
	}
	_, wantPtr := recvT.(*types.Pointer)
	base, havePtr := derefType(cur)
	switch {
	case wantPtr && !havePtr:
		if !isAggregate(base) {
			recv = fmt.Sprintf("$rt.fieldPtr(%s, %s)", parent, jsString(parentProp))
		}
	case !wantPtr && havePtr:
		if len(path) == 1 {
			recv = fmt.Sprintf("$rt.derefMethod(%s, %s)", recv, jsString(panicwrapMsg(fn, base)))
		} else {
			recv = "$rt.deref(" + recv + ")"
		}
		if !isAggregate(base) {
			recv += ".v" // otherwise the object is the pointer
		}
	}
	args := pe.recvTypeArgs(base, tp) + methodTargs
	if argList != "" {
		argList = ", " + argList
	}
	return fmt.Sprintf("(r: any%s) => (%s as any)(%s%s%s)", params, pe.methodFuncName(fn), args, recv, argList)
}

// recvTypeArgs returns "d1, d2, " for the type arguments of a generic
// receiver type (empty otherwise).
func (pe *pkgEmitter) recvTypeArgs(recvBase types.Type, tp tpScope) string {
	named, ok := types.Unalias(recvBase).(*types.Named)
	if !ok {
		return ""
	}
	var b strings.Builder
	if named.TypeArgs().Len() == 0 {
		// The origin of a generic type (its own method tables): the
		// dictionaries are the type's parameters in scope.
		for i := 0; i < named.TypeParams().Len(); i++ {
			b.WriteString(tp.names[named.TypeParams().At(i)])
			b.WriteString(", ")
		}
		return b.String()
	}
	for i := 0; i < named.TypeArgs().Len(); i++ {
		b.WriteString(pe.typeDesc(named.TypeArgs().At(i), tp))
		b.WriteString(", ")
	}
	return b.String()
}

// methodFuncName is the JS function implementing a concrete method.
func (pe *pkgEmitter) methodFuncName(fn *types.Func) string {
	fn = fn.Origin()
	recv := fn.Signature().Recv().Type()
	base, _ := derefType(recv)
	named := types.Unalias(base).(*types.Named).Origin()
	obj := named.Obj()
	if obj.Pkg() == pe.pkg.Types {
		return pe.namedTypeName(obj) + "$" + fn.Name()
	}
	return pe.qualify(obj.Pkg(), jsName(obj.Name())+"$"+fn.Name()+pe.prog.goMethodSuffix(fn))
}

// emitStructClass emits the JS class for struct values. Struct values are
// mutable objects with Go copy semantics provided by $clone/$set; the object
// identity doubles as the struct's address.
func (pe *pkgEmitter) emitStructClass(name string, s *types.Struct, named *types.Named, generic bool) {
	w := newWriter(pe.tab)
	tp := tpScope{}
	tparams := ""
	self := name // the class type
	if generic {
		var ps, names []string
		for i := 0; i < named.TypeParams().Len(); i++ {
			p := named.TypeParams().At(i)
			ps = append(ps, jsName(p.Obj().Name()))
			names = append(names, jsName(p.Obj().Name()))
			if tp.ts == nil {
				tp.ts = map[*types.TypeParam]bool{}
			}
			tp.ts[p] = true
		}
		if len(ps) > 0 {
			tparams = "<" + strings.Join(ps, ", ") + ">"
			self = name + "<" + strings.Join(names, ", ") + ">"
		}
	}
	w.ln("class %s%s {", name, tparams)
	w.indent++
	var params, assigns, clones, sets []string
	for i := 0; i < s.NumFields(); i++ {
		f := s.Field(i)
		prop := fieldProp(s, i)
		ft := pe.tsType(f.Type(), tp)
		// declare: a type only. A class field (prop: T;) would be defined as
		// undefined before the constructor runs, which makes V8 keep every field
		// as a tagged value, boxing each float64 store.
		w.ln("declare %s: %s;", prop, ft)
		params = append(params, fmt.Sprintf("%s: %s", "$"+prop, ft))
		assigns = append(assigns, fmt.Sprintf("this.%s = $%s;", prop, prop))
		src, dst := "this."+prop, "o."+prop
		switch {
		case zeroLenArray(f.Type()):
			clones = append(clones, src) // nothing to copy ($rt.noElems)
		case hasTypeParam(f.Type()):
			ftDesc := fmt.Sprintf("$t!.fields[%d].type", i)
			clones = append(clones, fmt.Sprintf("$rt.copy(%s, %s)", ftDesc, src))
			sets = append(sets, fmt.Sprintf("this.%s = $rt.copy(%s, %s);", prop, ftDesc, dst))
		case isAggregate(f.Type()):
			clones = append(clones, pe.copyExpr(src, f.Type(), tp))
			if _, ok := f.Type().Underlying().(*types.Struct); ok {
				arg := ""
				if isGenericType(f.Type()) {
					arg = ", " + pe.typeDesc(f.Type(), tp)
				}
				sets = append(sets, fmt.Sprintf("this.%s.$set(%s%s);", prop, dst, arg))
			} else {
				sets = append(sets, fmt.Sprintf("$rt.assign(%s, this.%s, %s);", pe.typeDesc(f.Type(), tp), prop, dst))
			}
		case named != nil && pe.ownedField(s, i):
			// A copy gets a header of its own (owned.go).
			assigns = append(assigns, fmt.Sprintf("this.%s$own = %s;", prop, pe.notOwned(f.Type())))
			if pe.ownsArray(f.Type()) { // the copy has the array too
				w.ln("declare %s$own: number;", prop)
				clones = append(clones, fmt.Sprintf("(%s$own &= 1, $rt.sliceHeader(%s))", src, src))
				sets = append(sets, fmt.Sprintf("%s$own &= 1; %s$own &= 1; %s = $rt.sliceHeader(%s);", src, dst, src, dst))
				continue
			}
			w.ln("declare %s$own: boolean;", prop)
			clones = append(clones, "$rt.sliceHeader("+src+")")
			sets = append(sets, fmt.Sprintf("this.%s = $rt.sliceHeader(%s);", prop, dst))
		default:
			clones = append(clones, src)
			sets = append(sets, fmt.Sprintf("this.%s = %s;", prop, dst))
		}
	}
	w.ln("constructor(%s) { %s }", strings.Join(params, ", "), strings.Join(assigns, " "))
	if named == nil || !pe.uncopied()[named.Origin().Obj()] {
		w.ln("$clone($t?: $rt.Type): %s { return new %s(%s); }", self, name, strings.Join(clones, ", "))
		w.ln("$set(o: %s, $t?: $rt.Type): void { %s }", self, strings.Join(sets, " "))
	}
	// The exported methods of the entry package's types are JS methods,
	// through the export wrappers (jsexport.go). Other packages' types have
	// none: their methods are called through their functions, so that
	// bundlers drop the unused ones.
	if named != nil && !generic && pe.isEntry {
		ms := types.NewMethodSet(types.NewPointer(named))
		for i := 0; i < ms.Len(); i++ {
			sel := ms.At(i)
			fn := sel.Obj().(*types.Func)
			if !fn.Exported() || len(sel.Index()) != 1 || fn.Signature().TypeParams().Len() > 0 || isFieldName(s, fn.Name()) {
				continue
			}
			sig := fn.Signature()
			if pe.isEntry && pe.withBody[fn] {
				var params, args []string
				for j := 0; j < sig.Params().Len(); j++ {
					a := fmt.Sprintf("a%d", j)
					if sig.Variadic() && j == sig.Params().Len()-1 {
						params = append(params, "..."+a+": "+pe.jsTS(sig.Params().At(j).Type().(*types.Slice).Elem(), true, nil)+"[]")
						args = append(args, "..."+a)
						continue
					}
					params = append(params, a+": "+pe.jsTS(sig.Params().At(j).Type(), true, nil))
					args = append(args, a)
				}
				ret := pe.exportResultTS(sig, pe.prog.IsAsync(fn))
				// A property for TypeScript; the method is set in $jsm
				// (emitJSMethods).
				w.ln("declare %s: (%s) => %s;", jsPropName(fn.Name()), strings.Join(params, ", "), ret)
				pe.jsMethods = append(pe.jsMethods, fmt.Sprintf("(%s.prototype as any)[%s] = function (%s) { return %s(%s); };", name, jsString(fn.Name()),
					strings.Join(append([]string{"this: any"}, params...), ", "), pe.wrapperName(pe.methodFuncName(fn)), strings.Join(append([]string{"this"}, args...), ", ")))
				continue
			}
			var params, args []string
			for j := 0; j < sig.Params().Len(); j++ {
				a := fmt.Sprintf("a%d", j)
				params = append(params, a+": "+pe.tsType(sig.Params().At(j).Type(), tp))
				args = append(args, a)
			}
			ret := pe.resultTSType(sig, tp, pe.prog.IsAsync(fn))
			w.ln("%s(%s): %s { return %s(%s); }", jsPropName(fn.Name()), strings.Join(params, ", "), ret, pe.methodFuncName(fn), strings.Join(append([]string{"this"}, args...), ", "))
		}
	}
	w.indent--
	w.ln("}")
	if named != nil && !generic {
		if b := pe.boxOf(named); b != nil && b.flat {
			// The flat box (box.go): $rt.defined makes it a subclass of the
			// struct class, with t and v on its prototype.
			w.ln("class %s {", b.name)
			w.indent++
			w.ln("declare t: $rt.Type;")
			w.ln("declare v: any;")
			for _, p := range params {
				w.ln("declare %s;", strings.TrimPrefix(p, "$"))
			}
			w.ln("constructor(%s) { %s }", strings.Join(params, ", "), strings.Join(assigns, " "))
			var moves []string
			for i := 0; i < s.NumFields(); i++ {
				moves = append(moves, "o."+fieldProp(s, i))
			}
			w.ln("static $of(o: %s): %s { return new %s(%s); }", name, b.name, b.name, strings.Join(moves, ", "))
			// The type's initializer, which registers the box, is kept with
			// the box by bundlers through this reference.
			w.ln("static $t(): $rt.Type { return %s$type; }", name)
			w.indent--
			w.ln("}")
		}
	}
	pe.classes.append(w)
}

func isFieldName(s *types.Struct, name string) bool {
	for i := 0; i < s.NumFields(); i++ {
		if s.Field(i).Name() == name {
			return true
		}
	}
	return false
}

// funcDeclName is the JS name of a function or method declaration (not init).
func (pe *pkgEmitter) funcDeclName(fd *ast.FuncDecl, fn *types.Func) string {
	if fd.Recv != nil {
		base, _ := derefType(fn.Signature().Recv().Type())
		return pe.namedTypeName(types.Unalias(base).(*types.Named).Origin().Obj()) + "$" + fn.Name()
	}
	return jsName(fn.Name())
}

// emitFuncDecl emits a function or method declaration.
func (pe *pkgEmitter) emitFuncDecl(file *ast.File, fd *ast.FuncDecl) {
	fn := pe.info.Defs[fd.Name].(*types.Func)
	sig := fn.Signature()
	if fd.Name.Name == "_" {
		return
	}
	if fd.Recv == nil && fd.Name.Name == "init" && fd.Body != nil && len(fd.Body.List) == 0 {
		return // an init that does nothing (one a patch replaced) is not called
	}
	var name string
	// JS calls the exported functions and methods of the entry package
	// through a wrapper (see exportWrapper).
	wrap := pe.isEntry && fn.Exported() && fd.Body != nil && fd.Name.Name != "init" &&
		sig.TypeParams().Len() == 0 && sig.RecvTypeParams().Len() == 0
	switch {
	case fd.Recv != nil:
		name = pe.funcDeclName(fd, fn)
		if g := pe.prog.goMethodSuffix(fn); g != "" || !wrap {
			pe.export(name, name+g)
		}
	case fd.Name.Name == "init":
		name = pe.fresh("init")
		pe.inits = append(pe.inits, name)
		pe.initObjs = append(pe.initObjs, fn)
	default:
		name = pe.funcDeclName(fd, fn)
		if (fn.Exported() || isLoweringHelper(fn)) && !wrap {
			pe.export(name, fn.Name())
		}
		if g := pe.prog.goName(fn); g != fn.Name() {
			pe.export(name, g)
		}
	}
	w := pe.funcs
	defer func() {
		// A lowering bug must surface as a diagnostic at the Go position,
		// not crash the compiler.
		if r := recover(); r != nil {
			pe.errorf(fd.Pos(), "internal error lowering %s: %v", fn.FullName(), r)
		}
	}()
	if !pe.std {
		d, pos, err := jsImportDirective(fd.Doc)
		switch {
		case err != nil:
			pe.errorf(pos, "%v", err)
			return
		case d != nil && fd.Recv != nil:
			pe.errorf(pos, "//goesm:import must precede a function declaration, not a method")
			return
		case d != nil:
			pe.emitJSImportFunc(fd, fn, d, name)
			return
		}
	}
	if sym, ok := pe.prog.linkPulls[fn]; ok && fd.Body == nil {
		// A //go:linkname pull: call the function providing sym.
		deferrable := sig.Results().Len() == 0
		w.ln("%sfunction %s(...a: any[]): any { return $rt.linkCall(%s, a, %v); }", pe.tab.mark(fd.Pos()), name, jsString(sym), deferrable)
		return
	}
	if fd.Body == nil || pe.std && natives.Override(fn.FullName()) {
		// Standard library functions without a Go body (assembly,
		// linkname, goesm replacements) and those of goesm's patches are
		// implemented by the runtime's natives.
		switch {
		case !pe.std && !natives.PatchFile(pe.prog.Fset.Position(fd.Pos()).Filename):
			pe.errorf(fd.Pos(), "function %s has no Go body (assembly or linkname); goesm implements such functions only for the standard library", fn.FullName())
		case !goesmruntime.HasNative(fn.FullName()):
			pe.errorf(fd.Pos(), "function %s has no Go body and no native implementation", fn.FullName())
		}
		pe.usesNatives = true
		// Type parameters are declared (unused) so calls may pass TS
		// type arguments like any other generic function.
		generics := ""
		if tps := fn.Signature().TypeParams(); tps.Len() > 0 {
			var ns []string
			for i := 0; i < tps.Len(); i++ {
				ns = append(ns, "_"+jsName(tps.At(i).Obj().Name()))
			}
			generics = "<" + strings.Join(ns, ", ") + ">"
		}
		native := goesmruntime.NativeName(fn.FullName())
		// A native returns several results in an array (see multiResult).
		open, close := "", ""
		if fn.Signature().Results().Len() > 1 && !pe.prog.IsAsync(fn) {
			open, close = "$rt.untuple(", ")"
		}
		if generics != "" || fn.Signature().Recv() != nil {
			// Callers also pass type dictionaries (and a receiver).
			w.ln("%sfunction %s%s(...a: any[]): any { return %s($natives.%s as any)(...a)%s; }", pe.tab.mark(fd.Pos()), name, generics, open, native, close)
			return
		}
		// A plain function forwards its parameters one by one, which V8
		// inlines (math.Sqrt is Math.sqrt), unlike a rest parameter and spread.
		var ps, as []string
		for i := 0; i < fn.Signature().Params().Len(); i++ {
			ps = append(ps, fmt.Sprintf("a%d: any", i))
			as = append(as, fmt.Sprintf("a%d", i))
		}
		w.ln("%sfunction %s(%s): any { return %s($natives.%s as any)(%s)%s; }", pe.tab.mark(fd.Pos()), name, strings.Join(ps, ", "), open, native, strings.Join(as, ", "), close)
		return
	}
	if s := pe.prog.pairSigs[fn]; s != nil {
		// The function on halves, and the function with BigInts for those
		// that do not call it by its name (pairsig.go).
		switch {
		case fd.Recv != nil:
			pe.export(name+"$h", name+pe.prog.goMethodSuffix(fn)+"$h")
		case fn.Exported():
			pe.export(name+"$h", pe.prog.goName(fn)+"$h")
		}
		pe.emitFuncBody(w, file, fd, fn, name+"$h", nil)
		pe.emitPairWrapper(w, fd, fn, name, s)
	} else {
		pe.emitFuncBody(w, file, fd, fn, name, nil)
	}
	if pe.prog.HasClone(fn) {
		// The synchronous clone, for the calls whose arguments do not
		// block (paramsync.go).
		pe.emitFuncBody(w, file, fd, fn, name+"$sync", fn)
		switch {
		case fd.Recv != nil:
			pe.export(name+"$sync", name+pe.prog.goMethodSuffix(fn)+"$sync")
		case fn.Exported():
			// Under the name other packages call the function by (goName).
			pe.export(name+"$sync", pe.prog.goName(fn)+"$sync")
		}
	}
	if wrap {
		exported := fn.Name()
		if fd.Recv != nil {
			exported = name
		}
		pe.exportWrapper(fn, name, exported, pe.prog.IsAsync(fn))
	}
}

// emitFuncBody emits the function fd declares as name: the function
// itself, on halves if it takes or returns them, or, with assume set to it,
// its synchronous clone.
func (pe *pkgEmitter) emitFuncBody(w *writer, file *ast.File, fd *ast.FuncDecl, fn *types.Func, name string, assume *types.Func) {
	sig := fn.Signature()
	fe := pe.newFuncEmitter(w, sig)
	fe.file = file
	fe.recoverTok = fn.Origin().FullName()
	fe.async = assume == nil && pe.prog.IsAsync(fn)
	fe.assume = assume
	fe.own = pe.prog.pairSigs[fn]
	fe.syncOnly = pe.prog.SyncOnly(fn)

	var params []string
	var tsParams []string
	addTP := func(list *types.TypeParamList) {
		for i := 0; list != nil && i < list.Len(); i++ {
			p := list.At(i)
			n := fe.declareName("$T_" + p.Obj().Name())
			fe.tp = fe.tp.with(p, n)
			params = append(params, n+": $rt.Type")
			tsParams = append(tsParams, jsName(p.Obj().Name()))
		}
	}
	addTP(sig.RecvTypeParams())
	addTP(sig.TypeParams())
	var recvField *ast.FieldList
	if fd.Recv != nil {
		recvField = fd.Recv
	}
	var recvPair, paramPairs []bool
	if fe.own != nil {
		recvPair, paramPairs = []bool{fe.own.recv}, fe.own.params
	}
	params = append(params, fe.paramList(recvField, sig.Recv(), recvPair)...)
	params = append(params, fe.paramList(fd.Type.Params, nil, paramPairs)...)
	ret := fe.resultTSType(sig, fe.async)
	if fe.own != nil && len(fe.own.results) > 0 && fe.own.results[0] {
		ret = "number"
	}
	asyncKw := ""
	if fe.async {
		asyncKw = "async "
	}
	generics := ""
	if len(tsParams) > 0 {
		generics = "<" + strings.Join(tsParams, ", ") + ">"
	}
	w.ln("%s%sfunction %s%s(%s): %s {", pe.tab.mark(fd.Pos()), asyncKw, name, generics, strings.Join(params, ", "), ret)
	w.indent++
	pe.byteBools, pe.byteBoolMakes = byteBools(pe.info, fd.Body)
	pe.inBounds, pe.hdrLoops = inBoundsIndices(pe.info, fd.Body)
	pe.scalar = pe.scalarRangeVars(fd.Body)
	pe.moved = pe.movedVars(fd)
	pe.split, pe.pairs = split64Vars(pe.info, fd, pe.prog.boxed, pe.prog.hot[fn], fe.own.conv(), func(call *ast.CallExpr) *convention {
		return pe.prog.callSig(pe.info, call).conv()
	}, pe.prog.split64)
	pe.int32s = int32Vars(pe.info, fd, pe.prog.boxed, pe.pairs)
	pe.strBytes, pe.strMarshal = stringBytesVars(pe.info, fd.Body, pe.prog.boxed, fe.callBlocks)
	pe.freshIfaces = freshIfaceVars(pe.info, fd.Body)
	pe.owned = pe.findOwnedSlices(fd)
	fe.funcBody(fd.Recv, fd.Type, fd.Body, sig)
	pe.byteBools, pe.byteBoolMakes, pe.inBounds, pe.hdrLoops, pe.split, pe.pairs, pe.scalar = nil, nil, nil, nil, nil, nil, nil
	pe.owned, pe.moved, pe.int32s = nil, nil, nil
	pe.strBytes, pe.strMarshal, pe.freshIfaces = nil, nil, nil
	w.indent--
	w.ln("}")
}

// panicwrapMsg is Go's panic message for a value method called through a nil
// pointer by a method expression or interface method table.
func panicwrapMsg(fn *types.Func, recvBase types.Type) string {
	name := types.TypeString(recvBase, func(*types.Package) string { return "" })
	if n, ok := types.Unalias(recvBase).(*types.Named); ok {
		name = n.Obj().Name()
	}
	pkg := ""
	if fn.Pkg() != nil {
		pkg = goPkgPath(fn.Pkg()) + "."
	}
	return fmt.Sprintf("value method %s%s.%s called using nil *%s pointer", pkg, name, fn.Name(), name)
}
