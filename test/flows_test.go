package test

import (
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestRandomFlows compares random programs with native Go. Each function of
// such a program moves a function or an interface value that waits for a
// channel through a random chain of variables, fields, parameters, results,
// containers, conversions and reflection, most of which also hold a value
// that does not wait, and calls it at the end. The blocking analysis
// (internal/lower/valueflow.go) must see, or assume, that the call waits: a
// call without await gives a Promise where native Go gives the string.
//
// Every function has a signature and an interface of its own, so that its
// values only meet in the variables of its chain, and every program uses a
// part of the steps only, as reflection anywhere in a program makes more
// variables unknown. GOESM_FLOWS=n runs n programs of new seeds.
func TestRandomFlows(t *testing.T) {
	requireNode(t)
	seeds := []uint64{1, 2, 3}
	if n, err := strconv.Atoi(os.Getenv("GOESM_FLOWS")); err == nil {
		seeds = nil
		for range n {
			seeds = append(seeds, rand.Uint64())
		}
	}
	for _, seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			dir := t.TempDir()
			prog := newFlowProgram(seed, 60)
			for name, text := range map[string]string{"go.mod": "module flows\n\ngo 1.27\n", "main.go": prog.source()} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			bin := filepath.Join(dir, "flows.exe")
			cmd := exec.Command("go", "build", "-o", bin, ".")
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("go build: %v\n%s\n%s", err, out, prog.source())
			}
			want := strings.Split(runProgram(t, bin).stdout, "\n")
			res := runProgram(t, "node", buildPkg(t, dir, "."))
			got := strings.Split(res.stdout, "\n")
			for i, c := range prog.cases {
				if i >= len(want) || i >= len(got) {
					t.Fatalf("%d lines, native Go %d; stderr: %s\ncase %d (steps %v):\n%s", len(got), len(want), res.stderr, i, c.steps, c.text())
				}
				if got[i] != want[i] {
					t.Errorf("got %q, native Go %q (steps %v):\n%s", got[i], want[i], c.steps, c.text())
				}
			}
		})
	}
}

// A flowStep moves the value of the expression $e to that of the
// expression to. $f is a value of the same type that does not wait; $V is
// the type; $k is a number no other step has; $F and $I are the function and
// interface type of the case, $M the interface's method and $T the type of
// its argument.
type flowStep struct {
	from, into string // "F" or "I" if the step is for one of the types only
	decl       string // package-level declarations
	body       string // statements
	to         string
}

var flowSteps = map[string]flowStep{
	// Local and package variables.
	"local":           {body: "var v$k $V = $f\nv$k = $e", to: "v$k"},
	"closure":         {body: "v$k := $f\nfunc() { v$k = $e }()", to: "v$k"},
	"pointer":         {body: "v$k := $f\np$k := &v$k\n*p$k = $e", to: "v$k"},
	"new":             {body: "p$k := new($V)\n*p$k = $e", to: "(*p$k)"},
	"newOf":           {body: "p$k := new($e)", to: "(*p$k)"},
	"pkgVar":          {decl: "var g$k $V = $f", body: "g$k = $e", to: "g$k"},
	"setter":          {decl: "var g$k $V = $f\nfunc set$k(x $V) { g$k = x }", body: "set$k($e)", to: "g$k"},
	"setterVar":       {decl: "var g$k $V = $f\nfunc set$k(x $V) { g$k = x }", body: "h$k := set$k\nh$k($e)", to: "g$k"},
	"getter":          {decl: "var g$k $V = $f\nfunc get$k() $V { return g$k }", body: "g$k = $e", to: "get$k()"},
	"getterVar":       {decl: "var g$k $V = $f\nfunc get$k() $V { return g$k }", body: "g$k = $e\nh$k := get$k", to: "h$k()"},
	"assignCallParam": {decl: "func q$k(x, y $V) $V { x = y; return x }", to: "q$k($f, $e)"},

	// Fields.
	"field":         {decl: "type s$k struct { n int; f $V }", body: "x$k := &s$k{f: $f}\nx$k.f = $e", to: "x$k.f"},
	"keyed":         {decl: "type s$k struct { n int; f $V }\nvar _ = s$k{f: $f}", body: "x$k := s$k{f: $e}", to: "x$k.f"},
	"unkeyed":       {decl: "type s$k struct { n int; f $V }\nvar _ = s$k{f: $f}", body: "x$k := []*s$k{{1, $e}}", to: "x$k[0].f"},
	"exportedField": {decl: "type S$k struct { N int; F $V }\nvar _ = S$k{F: $f}", body: "x$k := S$k{F: $e}", to: "x$k.F"},
	"unnamed":       {body: "x$k := struct{ f $V }{$e}", to: "x$k.f"},
	"embedded":      {decl: "type in$k struct{ f $V }\ntype out$k struct{ n int; in$k }\nvar _ = in$k{$f}", body: "x$k := out$k{1, in$k{$e}}", to: "x$k.f"},
	"embeddedPtr":   {decl: "type in$k struct{ f $V }\ntype out$k struct{ *in$k }", body: "x$k := out$k{&in$k{$f}}\nx$k.f = $e", to: "x$k.in$k.f"},
	"arrayField":    {decl: "type s$k struct{ f $V }", body: "x$k := [2]s$k{{$f}}\nx$k[1].f = $e", to: "x$k[1].f"},
	"fieldPointer":  {decl: "type s$k struct{ f $V }", body: "x$k := s$k{$f}\np$k := &x$k.f\n*p$k = $e", to: "x$k.f"},

	// Methods that set and get a field, by every kind of call.
	"method":       {decl: flowSetter, body: "x$k := &m$k{f: $f}\nx$k.set$k($e)", to: "x$k.f"},
	"methodValue":  {decl: flowSetter, body: "x$k := &m$k{f: $f}\nh$k := x$k.set$k\nh$k($e)", to: "x$k.f"},
	"methodExpr":   {decl: flowSetter, body: "x$k := &m$k{f: $f}\n(*m$k).set$k(x$k, $e)", to: "x$k.f"},
	"exprVar":      {decl: flowSetter, body: "x$k := &m$k{f: $f}\nh$k := (*m$k).set$k\nh$k(x$k, $e)", to: "x$k.f"},
	"ifaceSetter":  {decl: flowSetter, body: "x$k := &m$k{f: $f}\nvar i$k_ i$k = x$k\ni$k_.set$k($e)", to: "x$k.f"},
	"ifaceExpr":    {decl: flowSetter, body: "x$k := &m$k{f: $f}\ni$k.set$k(x$k, $e)", to: "x$k.f"},
	"constraint":   {decl: flowSetter + "\nfunc c$k[T i$k](t T, x $V) { t.set$k(x) }", body: "x$k := &m$k{f: $f}\nc$k(x$k, $e)", to: "x$k.f"},
	"promoted":     {decl: flowSetter + "\ntype w$k struct{ i$k }", body: "x$k := &m$k{f: $f}\nw$k{x$k}.set$k($e)", to: "x$k.f"},
	"promotedPtr":  {decl: flowSetter + "\ntype w$k struct{ n int; *m$k }", body: "x$k := w$k{1, &m$k{f: $f}}\nx$k.set$k($e)", to: "x$k.f"},
	"methodGetter": {decl: flowSetter, body: "x$k := &m$k{f: $e}", to: "x$k.get$k()"},
	"getterValue":  {decl: flowSetter, body: "x$k := &m$k{f: $e}\nh$k := x$k.get$k", to: "h$k()"},
	"ifaceGetter":  {decl: flowSetter, body: "var x$k interface{ get$k() $V } = &m$k{f: $e}", to: "x$k.get$k()"},

	// Struct types converted into each other.
	"convert":         {decl: flowStructs, body: "x$k := a$k(b$k{$e})", to: "x$k.f"},
	"convertTags":     {decl: "type a$k struct{ f $V }\ntype b$k struct{ f $V `tag:\"b\"` }", body: "x$k := &a$k{$f}\n(*b$k)(x$k).f = $e", to: "a$k(b$k(*x$k)).f"},
	"convertNested":   {decl: "type a$k struct{ x struct{ f $V } }\ntype b$k struct{ x struct{ f $V `tag:\"b\"` } }", body: "var y$k b$k\ny$k.x.f = $e\nx$k := a$k(y$k)", to: "x$k.x.f"},
	"convertPtr":      {decl: flowStructs, body: "x$k := &a$k{$f}\n(*b$k)(x$k).f = $e", to: "x$k.f"},
	"toNamed":         {decl: flowStructs, body: "var x$k a$k = struct{ f $V }{$e}", to: "x$k.f"},
	"toUnnamed":       {decl: flowStructs, body: "var x$k struct{ f $V } = a$k{$e}", to: "x$k.f"},
	"returnUnnamed":   {decl: flowStructs + "\nfunc r$k(x $V) a$k { return struct{ f $V }{x} }", body: "x$k := r$k($e)", to: "x$k.f"},
	"sendUnnamed":     {decl: flowStructs, body: "c$k := make(chan a$k, 1)\nc$k <- struct{ f $V }{$e}\nx$k := <-c$k", to: "x$k.f"},
	"appendUnnamed":   {decl: flowStructs, body: "x$k := append([]a$k{{$f}}, struct{ f $V }{$e})", to: "x$k[1].f"},
	"rangeUnnamed":    {decl: flowStructs, body: "x$k := a$k{$f}\nfor _, x$k = range []struct{ f $V }{{$e}} {\n}", to: "x$k.f"},
	"convertGeneric":  {decl: flowStructs + "\nfunc gc$k[T, S interface{ ~struct{ f $V } }](x S) T { return T(x) }", body: "x$k := gc$k[a$k](b$k{$e})", to: "x$k.f"},
	"literalGeneric":  {decl: flowStructs + "\nfunc gl$k[T interface{ ~struct{ f $V } }](x $V) T { return T{f: x} }", body: "x$k := gl$k[a$k]($e)", to: "x$k.f"},
	"implicitGeneric": {decl: flowStructs + "\nfunc gi$k[T interface{ ~struct{ f $V } }](x struct{ f $V }) T { return x }", body: "x$k := gi$k[a$k](struct{ f $V }{$e})", to: "x$k.f"},
	"unsafe":          {decl: flowStructs, body: "x$k := &a$k{$f}\n(*b$k)(unsafe.Pointer(x$k)).f = $e", to: "x$k.f"},

	// Parameters and results.
	"param":         {decl: "func p$k(x $V) $V { return x }\nvar _ = p$k($f)", to: "p$k($e)"},
	"paramVar":      {decl: "func p$k(x $V) $V { return x }\nvar _ = p$k($f)", body: "h$k := p$k", to: "h$k($e)"},
	"generic":       {decl: "func id$k[T any](x T) T { return x }\nvar _ = id$k($f)", to: "id$k($e)"},
	"genericVar":    {decl: "func id$k[T any](x T) T { return x }\nvar _ = id$k($f)", body: "h$k := id$k[$V]", to: "h$k($e)"},
	"literalParam":  {to: "func(x $V) $V { return x }($e)"},
	"results":       {body: "r$k := func() (int, $V) { return 1, $e }\n_, v$k := r$k()", to: "v$k"},
	"resultsPassed": {decl: "func two$k(x $V) (int, $V) { return 1, x }\nfunc take$k(n int, x $V) $V { return x }", to: "take$k(two$k($e))"},
	"namedResult":   {decl: "func nr$k(x $V) (r $V) { defer func() { r = x }(); return $f }", to: "nr$k($e)"},
	"variadic":      {decl: "func va$k(xs ...$V) $V { return xs[len(xs)-1] }", to: "va$k($f, $e)"},
	"spread":        {decl: "func va$k(xs ...$V) $V { return xs[len(xs)-1] }", to: "va$k([]$V{$e}...)"},
	"callback":      {decl: "func cb$k(x $V, f func($V)) { f(x) }", body: "v$k := $f\ncb$k($e, func(x $V) { v$k = x })", to: "v$k"},
	"recursive":     {decl: "func rec$k(n int, x $V) $V {\n\tif n == 0 {\n\t\treturn x\n\t}\n\treturn rec$k(n-1, x)\n}", to: "rec$k(2, $e)"},
	"go":            {body: "v$k := $f\nd$k := make(chan bool)\ngo func(x $V) { v$k = x; d$k <- true }($e)\n<-d$k", to: "v$k"},
	"goDeclared":    {decl: "func send$k(c chan $V, x $V) { c <- x }", body: "c$k := make(chan $V)\ngo send$k(c$k, $e)\nv$k := <-c$k", to: "v$k"},
	"deferred":      {body: "v$k := $f\nfunc() { defer func(x $V) { v$k = x }($e) }()", to: "v$k"},
	"factory":       {body: "mk$k := func(x $V) func() $V { return func() $V { return x } }", to: "mk$k($e)()"},

	// Containers.
	"channel":     {body: "c$k := make(chan $V, 1)\nc$k <- $e\nv$k := <-c$k", to: "v$k"},
	"select":      {body: "c$k := make(chan $V, 1)\nc$k <- $e\nv$k := $f\nselect {\ncase v$k = <-c$k:\n}", to: "v$k"},
	"map":         {body: "m$k := map[string]$V{\"a\": $f}\nm$k[\"a\"] = $e\nv$k, _ := m$k[\"a\"]", to: "v$k"},
	"slice":       {body: "x$k := []$V{$f, $f}\nx$k[1] = $e", to: "x$k[1]"},
	"append":      {body: "x$k := append([]$V{$f}, $e)\nv$k := x$k[1]", to: "v$k"},
	"copy":        {body: "x$k := []$V{$f}\ncopy(x$k, []$V{$e})\nv$k := x$k[0]", to: "v$k"},
	"range":       {body: "v$k := $f\nfor _, x := range []$V{$f, $e} {\n\tv$k = x\n}", to: "v$k"},
	"rangeAssign": {body: "v$k := $f\nfor _, v$k = range [2]$V{$f, $e} {\n}", to: "v$k"},
	"rangeFunc":   {body: "v$k := $f\nfor x := range func(yield func($V) bool) { yield($e) } {\n\tv$k = x\n}", to: "v$k"},
	"pull":        {body: "n$k, s$k := iter.Pull(func(yield func($V) bool) { yield($e) })\nv$k, _ := n$k()\ns$k()", to: "v$k"},
	"box":         {decl: "type box$k[T any] struct{ f T }\nfunc (b *box$k[T]) set(x T) { b.f = x }", body: "x$k := box$k[$V]{$f}\nx$k.set($e)", to: "x$k.f"},

	// Values of type any.
	"assert":     {body: "var a$k any = $e\nv$k := a$k.($V)", to: "v$k"},
	"assertOK":   {body: "var a$k any = $e\nv$k, _ := a$k.($V)", to: "v$k"},
	"typeSwitch": {body: "var a$k any = $e\nv$k := $f\nswitch x := a$k.(type) {\ncase $V:\n\tv$k = x\n}", to: "v$k"},
	"syncMap":    {body: "var m$k sync.Map\nm$k.Store(1, $e)\na$k, _ := m$k.Load(1)", to: "a$k.($V)"},
	"pool":       {body: "o$k := sync.Pool{New: func() any { return $e }}", to: "o$k.Get().($V)"},
	"atomicPtr":  {body: "v$k := $f\nvar p$k atomic.Pointer[$V]\np$k.Store(&v$k)\n*p$k.Load() = $e", to: "v$k"},
	"atomicVal":  {body: "var o$k atomic.Value\no$k.Store($e)", to: "o$k.Load().($V)"},
	"list":       {body: "l$k := list.New()\nl$k.PushBack($e)", to: "l$k.Front().Value.($V)"},
	"context":    {body: "x$k := context.WithValue(context.Background(), $k, $e)", to: "x$k.Value($k).($V)"},
	"onceValue":  {body: "o$k := sync.OnceValue(func() $V { return $e })", to: "o$k()"},

	// Reflection.
	"reflectVar":     {body: "v$k := $f\nreflect.ValueOf(&v$k).Elem().Set(reflect.ValueOf($e))", to: "v$k"},
	"reflectField":   {decl: "type S$k struct { F $V }", body: "x$k := &S$k{$f}\nreflect.ValueOf(x$k).Elem().Field(0).Set(reflect.ValueOf($e))", to: "x$k.F"},
	"reflectNew":     {decl: "type S$k struct { F $V }\nvar _ any = S$k{$f}", body: "y$k := reflect.New(reflect.TypeFor[S$k]()).Elem()\ny$k.Field(0).Set(reflect.ValueOf($e))\nx$k := y$k.Interface().(S$k)", to: "x$k.F"},
	"reflectStruct":  {decl: "type S$k struct { F $V }", body: "x$k := S$k{$f}\nreflect.ValueOf(&x$k).Elem().Set(reflect.ValueOf(struct{ F $V }{$e}))", to: "x$k.F"},
	"reflectConvert": {decl: flowStructs, body: "x$k := reflect.ValueOf(b$k{$e}).Convert(reflect.TypeFor[a$k]()).Interface().(a$k)", to: "x$k.f"},
	"reflectAppend":  {decl: flowStructs, body: "x$k := reflect.Append(reflect.ValueOf([]a$k{{$f}}), reflect.ValueOf(struct{ f $V }{$e})).Interface().([]a$k)", to: "x$k[1].f"},
	"reflectCall":    {decl: "var g$k $V = $f\nfunc set$k(x $V) { g$k = x }", body: "reflect.ValueOf(set$k).Call([]reflect.Value{reflect.ValueOf($e)})", to: "g$k"},
	"reflectMethod":  {decl: flowSetter + "\nfunc (m *m$k) Set(x $V) { m.f = x }", body: "x$k := &m$k{f: $f}\nreflect.ValueOf(x$k).MethodByName(\"Set\").Call([]reflect.Value{reflect.ValueOf($e)})", to: "x$k.f"},
	"reflectMake":    {body: "v$k := $f\nreflect.MakeFunc(reflect.TypeFor[func($V)](), func(a []reflect.Value) []reflect.Value {\n\tv$k = a[0].Interface().($V)\n\treturn nil\n}).Interface().(func($V))($e)", to: "v$k"},
	"reflectMap":     {body: "m$k := map[string]$V{}\nreflect.ValueOf(m$k).SetMapIndex(reflect.ValueOf(\"a\"), reflect.ValueOf($e))", to: "m$k[\"a\"]"},

	// From one of the types to the other, and new values that call the old
	// one.
	"wrap":             {from: "F", body: "y$k := $e", to: "$F(func(x $T) string { return y$k(x) })"},
	"wrapLit":          {from: "F", decl: flowWrap, to: "w$k($e)"},
	"wrapLitVar":       {from: "F", decl: flowWrap, body: "h$k := w$k($f)\nh$k = w$k(h$k)\nh$k = w$k($e)", to: "h$k"},
	"wrapNested":       {from: "F", decl: flowWrap + "\nfunc ww$k(f $F) $F { g := w$k(f); return w$k(g) }\nvar _ = ww$k($f)", to: "ww$k($e)"},
	"wrapKept":         {from: "F", decl: flowWrap + "\nvar kept$k []$F\nfunc wk$k(f $F) $F { kept$k = append(kept$k, w$k(f)); return w$k($f) }\nvar _ = wk$k($f)", body: "wk$k($e)", to: "kept$k[1]"},
	"wrapLast":         {from: "F", decl: "var last$k $F\nfunc wl$k(f $F) $F { r := last$k; last$k = func(x $T) string { return f(x) }; return r }\nvar _ = wl$k($f)", body: "wl$k($e)", to: "wl$k($f)"},
	"wrapOnce":         {from: "F", decl: "func wo$k(f $F) $F { return func(x $T) string { s := f(x); f = nil; return s } }\nvar _ = wo$k($f)", to: "wo$k($e)"},
	"wrapLater":        {from: "F", decl: "func wf$k(f $F) func() $F { return func() $F { return func(x $T) string { return f(x) } } }\nvar _ = wf$k($f)", to: "wf$k($e)()"},
	"wrapMethod":       {from: "F", decl: "type wm$k[T any] struct{ n int }\nfunc (w *wm$k[T]) wrap(f func(T) string) func(T) string { return func(x T) string { w.n++; return f(x) } }\nvar _ = new(wm$k[$T]).wrap($f)", body: "x$k := new(wm$k[$T])", to: "$F(x$k.wrap($e))"},
	"wrapCallback":     {from: "F", decl: flowWrap + "\nfunc cb$k(get func() $F) $F { return func(x $T) string { return get()(x) } }", to: "cb$k(func() $F { return w$k($e) })"},
	"wrapGo":           {from: "F", decl: flowWrap, body: "c$k := make(chan $F, 1)\ngo func(f $F) { c$k <- f }(w$k($e))\nv$k := <-c$k", to: "v$k"},
	"wrapIface":        {from: "I", into: "F", decl: "func wi$k(i $I) $F { return func(x $T) string { return i.$M(x) } }\nvar _ = wi$k($f)", to: "wi$k($e)"},
	"wrapGeneric":      {from: "F", decl: "func wg$k[T any](f func(T) string) func(T) string { return func(x T) string { return f(x) } }\nvar _ = wg$k[$T]($f)", to: "$F(wg$k($e))"},
	"genericField":     {from: "F", decl: "type gf$k[T any] struct{ f func(T) string }\nfunc (g *gf$k[T]) set(f func(T) string) { g.f = f }", body: "x$k := gf$k[$T]{$f}\nx$k.set($e)", to: "$F(x$k.f)"},
	"pointerMethod":    {from: "F", decl: "type pf$k func($T) string\nfunc (p *pf$k) set(f pf$k) { *p = f }", body: "v$k := pf$k($f)\nv$k.set(pf$k($e))", to: "$F(v$k)"},
	"adapter":          {from: "F", into: "I", decl: "type ad$k func($T) string\nfunc (f ad$k) $M(x $T) string { return f(x) }", to: "$I(ad$k($e))"},
	"holder":           {from: "F", into: "I", decl: "type st$k struct{ F $F }\nfunc (s st$k) $M(x $T) string { return s.F(x) }\nvar _ any = st$k{$f}", to: "$I(st$k{$e})"},
	"holderReflect":    {from: "F", into: "I", decl: "type st$k struct{ F $F }\nfunc (s st$k) $M(x $T) string { return s.F(x) }\nvar _ any = st$k{$f}", body: "y$k := reflect.New(reflect.TypeFor[st$k]()).Elem()\ny$k.Field(0).Set(reflect.ValueOf($e))", to: "y$k.Interface().($I)"},
	"embedFunc":        {from: "F", into: "I", decl: "type ef$k func($T) string\nfunc (f *ef$k) $M(x $T) string { return (*f)(x) }\ntype es$k struct{ ef$k }", body: "x$k := &es$k{ef$k($f)}\nx$k.ef$k = ef$k($e)", to: "$I(x$k)"},
	"embedIface":       {from: "I", decl: "type em$k struct{ $I }\nvar _ $I = em$k{$f}", to: "$I(em$k{$e})"},
	"embedUnnamed":     {from: "I", to: "$I(struct{ $I }{$e})"},
	"delegate":         {from: "I", decl: "type dl$k struct{ in $I }\nfunc (d *dl$k) $M(x $T) string { return d.in.$M(x) }\nvar _ = dl$k{$f}", to: "$I(&dl$k{$e})"},
	"assertIface":      {from: "I", decl: "type as$k interface{ $M($T) string }", body: "v$k := $e.(as$k)", to: "$I(v$k)"},
	"toMethodValue":    {from: "I", into: "F", body: "h$k := $e.$M", to: "$F(h$k)"},
	"toMethodExpr":     {from: "I", into: "F", body: "y$k := $e\nh$k := $I.$M", to: "$F(func(x $T) string { return h$k(y$k, x) })"},
	"toReflectMethod":  {from: "I", into: "F", body: "h$k := reflect.ValueOf($e).MethodByName(\"$M\").Interface().(func($T) string)", to: "$F(h$k)"},
	"toReflectByIndex": {from: "I", into: "F", decl: "type S$k struct { F func($T) string }", body: "x$k := &S$k{$f_}\nreflect.ValueOf(x$k).Elem().Field(0).Set(reflect.ValueOf($e).Method(0))", to: "$F(x$k.F)"},
}

const (
	flowSetter  = "type i$k interface{ set$k($V) }\ntype m$k struct{ n int; f $V }\nfunc (m *m$k) set$k(x $V) { m.f = x }\nfunc (m *m$k) get$k() $V { return m.f }"
	flowWrap    = "func w$k(f $F) $F { return func(x $T) string { return f(x) } }\nvar _ = w$k($f)"
	flowStructs = "type a$k struct{ f $V }\ntype b$k struct{ f $V }\nvar _ = a$k{$f}"
)

// flowSources are the values that wait, and flowCalls the calls at the end
// of a chain.
var (
	flowSources = map[string][]string{
		"F": {"$F(slow$n)", "$F(func($T) string { return wait(\"$n\") })", "$F(slowT$n{\"$n\"}.$M)", "$F((&slowP$n{\"$n\"}).$M)",
			"$F(func(x $T) string { return (*slowP$n).$M(&slowP$n{\"$n\"}, x) })",
			"$F(func(x $T) string {\n\tm, _ := reflect.TypeFor[slowT$n]().MethodByName(\"$M\")\n\treturn m.Func.Interface().(func(slowT$n, $T) string)(slowT$n{\"$n\"}, x)\n})"},
		"I": {"$I(slowT$n{\"$n\"})", "$I(&slowT$n{\"$n\"})", "$I(&slowP$n{\"$n\"})"},
	}
	flowCalls = map[string][]flowStep{
		"F": {
			{to: "$e($T{})"},
			{decl: "func call$k(f $F) string { return f($T{}) }\nvar _ = call$k($f)", to: "call$k($e)"},
			{decl: "func call$k(f $F) string { return f($T{}) }", body: "h$k := call$k", to: "h$k($e)"},
			{body: "s$k := \"\"\nfunc() { y$k := $e; defer func() { s$k = y$k($T{}) }() }()", to: "s$k"},
			{body: "c$k := make(chan string)\ngo func(f $F) { c$k <- f($T{}) }($e)", to: "<-c$k"},
			{body: "c$k := make(chan string)\ny$k := $e\ntime.AfterFunc(0, func() { c$k <- y$k($T{}) })", to: "<-c$k"},
			{decl: "func same$k(f $F) $F { return f }\nvar _ = same$k($f)", to: "same$k($e)($T{})"},
			{decl: "func pair$k(f $F) (_, _ $F) { return $f, f }", body: "_, h$k := pair$k($e)", to: "h$k($T{})"},
			{decl: "func call$k(f $F) string { return f($T{}) }\nvar _ = []func($F) string{call$k}", to: "call$k($e)"},
		},
		"I": {
			{to: "$e.$M($T{})"},
			{decl: "func call$k(i $I) string { return i.$M($T{}) }\nvar _ = call$k($f)", to: "call$k($e)"},
			{decl: "func call$k[T $I](i T) string { return i.$M($T{}) }\nvar _ = call$k($f)", to: "call$k($e)"},
			{decl: "func call$k(i any) string { return i.(interface{ $M($T) string }).$M($T{}) }", to: "call$k($e)"},
			{body: "h$k := $e.$M", to: "h$k($T{})"},
		},
	}
)

const flowHeader = `package main

import (
	"container/list"
	"context"
	"fmt"
	"iter"
	"reflect"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

var (
	_ = list.New
	_ = context.Background
	_ = iter.Pull[int]
	_ = reflect.TypeOf
	_ sync.Mutex
	_ atomic.Bool
	_ time.Duration
	_ unsafe.Pointer
)

func wait(s string) string {
	c := make(chan string, 1)
	c <- s
	return <-c
}
`

// flowTypes are the types and functions of case $n.
const flowTypes = `
type $T struct{}
type $F func($T) string
type $I interface{ $M($T) string }
type slowT$n struct{ s string }
type slowP$n struct{ s string }
type fastT$n struct{ s string }
func (t slowT$n) $M($T) string { return wait(t.s) }
func (t *slowP$n) $M($T) string { return wait(t.s) }
func (t fastT$n) $M($T) string { return "fast " + t.s }
func slow$n($T) string { return wait("$n") }
func fast$n($T) string { return "fast $n" }
`

type flowProgram struct{ cases []*flowCase }

type flowCase struct {
	n     int
	steps []string
	decls []string
	body  []string
	call  string
}

// newFlowProgram returns a random program with n cases.
func newFlowProgram(seed uint64, n int) *flowProgram {
	r := rand.New(rand.NewPCG(seed, 0))
	names := make([]string, 0, len(flowSteps))
	for name := range flowSteps {
		names = append(names, name)
	}
	slices.Sort(names)
	r.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
	names = names[:len(names)/6+r.IntN(len(names)/3)]
	sources := map[string][]string{}
	for _, kind := range []string{"F", "I"} {
		for _, i := range r.Perm(len(flowSources[kind]))[:2] {
			sources[kind] = append(sources[kind], flowSources[kind][i])
		}
	}
	p := &flowProgram{}
	k := 0
	for i := range n {
		c := &flowCase{n: i}
		kind := []string{"F", "I"}[r.IntN(2)]
		apply := func(s flowStep, e string) string {
			k++
			id := strconv.Itoa(i)
			v := map[string]string{"F": "fn" + id, "I": "if" + id}
			fast := map[string]string{"F": "fn" + id + "(fast" + id + ")", "I": "if" + id + "(fastT" + id + "{\"" + id + "\"})"}
			re := strings.NewReplacer("$f_", "fast"+id, "$V", v[kind], "$F", v["F"], "$I", v["I"], "$T", "t"+id, "$M", "M"+id, "$f", fast[kind], "$e", e, "$k", strconv.Itoa(k), "$n", id)
			if s.decl != "" {
				c.decls = append(c.decls, re.Replace(s.decl))
			}
			if s.body != "" {
				c.body = append(c.body, re.Replace(s.body))
			}
			if s.into != "" {
				kind = s.into
			}
			return re.Replace(s.to)
		}
		apply(flowStep{decl: flowTypes}, "")
		e := apply(flowStep{to: sources[kind][r.IntN(len(sources[kind]))]}, "")
		for range 1 + r.IntN(4) {
			name := names[r.IntN(len(names))]
			s := flowSteps[name]
			if s.from != "" && s.from != kind {
				continue
			}
			c.steps = append(c.steps, name)
			e = apply(s, e)
		}
		calls := flowCalls[kind]
		c.call = apply(calls[r.IntN(len(calls))], e)
		p.cases = append(p.cases, c)
	}
	return p
}

func (c *flowCase) text() string {
	return fmt.Sprintf("%s\nfunc case%d() string {\n%s\nreturn %s\n}\n", strings.Join(c.decls, "\n"), c.n, strings.Join(c.body, "\n"), c.call)
}

func (p *flowProgram) source() string {
	var b strings.Builder
	b.WriteString(flowHeader)
	for _, c := range p.cases {
		b.WriteString(c.text())
	}
	b.WriteString("\nfunc main() {\n")
	for _, c := range p.cases {
		fmt.Fprintf(&b, "\tfmt.Println(%d, case%d()+\"!\")\n", c.n, c.n)
	}
	b.WriteString("}\n")
	return b.String()
}
