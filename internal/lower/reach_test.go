package lower

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

// TestRecovered checks which panic values recovered treats as a value
// recover returned, whose methods the first panic already needed.
func TestRecovered(t *testing.T) {
	const src = `package p

func direct() { panic(recover()) }

func local() {
	p := recover()
	panic(p)
}

func captured() {
	var p any
	defer func() {
		p = recover()
	}()
	panic(p)
}

func param(v any) { panic(v) }

func zero() {
	var p any
	panic(p)
}

func reassigned() {
	p := recover()
	p = 1
	panic(p)
}

func addressed() {
	p := recover()
	set(&p)
	panic(p)
}

func set(p *any) {}

var global any

func pkgVar() {
	global = recover()
	panic(global)
}
`
	info, f := checkSource(t, src)
	want := map[string]bool{"direct": true, "local": true, "captured": true}
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Name.Name == "set" {
			continue
		}
		var arg ast.Expr
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "panic" {
					arg = call.Args[0]
				}
			}
			return true
		})
		if got := recovered(info, fd.Body, arg); got != want[fd.Name.Name] {
			t.Errorf("%s: recovered = %v, want %v", fd.Name.Name, got, want[fd.Name.Name])
		}
	}
}

// TestCallsMethod checks which calls of reflect.Value.Call can only call a
// method that reflection looked up, with arguments that hold no function only
// reflection reads.
func TestCallsMethod(t *testing.T) {
	const src = `package p

import "reflect"

func yesDirect(v reflect.Value) { v.MethodByName("M").Call(nil) }

func yesIndex(v reflect.Value) { v.Method(0).CallSlice([]reflect.Value{}) }

func yesLocal(v reflect.Value, n int) {
	m := v.MethodByName("M")
	m.Call([]reflect.Value{reflect.ValueOf(n), reflect.New(v.Type())})
}

func yesFunc(t reflect.Type) {
	if m, ok := t.MethodByName("M"); ok {
		m.Func.Call([]reflect.Value{reflect.Zero(t)})
	}
}

func noField(v reflect.Value) { v.Field(0).Call(nil) }

func noParam(v reflect.Value) { v.Call(nil) }

func noReassigned(v reflect.Value) {
	m := v.MethodByName("M")
	if !m.IsValid() {
		m = v.Field(0)
	}
	m.Call(nil)
}

func noRange(v reflect.Value) {
	for _, m := range v.Methods() {
		m.Call(nil)
	}
}

func noArgument(v reflect.Value) { v.MethodByName("M").Call([]reflect.Value{v.Field(0)}) }

func noArguments(v reflect.Value, args []reflect.Value) { v.MethodByName("M").Call(args) }

func noInterface(v reflect.Value) {
	v.MethodByName("M").Call([]reflect.Value{reflect.ValueOf(v.Field(0).Interface())})
}

func noValue(v reflect.Value) {
	v.MethodByName("Set").Call([]reflect.Value{reflect.ValueOf(v.Field(0))})
}

func noIter(v reflect.Value) {
	v.MethodByName("SetIterValue").Call([]reflect.Value{reflect.ValueOf(v.MapRange())})
}

type lookup interface{ MethodByName(string) reflect.Value }

func noLookup(l lookup) { l.MethodByName("M").Call(nil) }
`
	info, f := checkSource(t, src)
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		var got, found bool
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "Call" || sel.Sel.Name == "CallSlice") {
					got, found = callsMethod(info, fd.Body, call), true
				}
			}
			return true
		})
		if want := strings.HasPrefix(fd.Name.Name, "yes"); !found || got != want {
			t.Errorf("%s: callsMethod = %v, want %v", fd.Name.Name, got, want)
		}
	}
}

// TestSetsMethodFunc checks which statements and expressions may make a
// reflect.Method whose Func is not a method.
func TestSetsMethodFunc(t *testing.T) {
	const src = `package p

import "reflect"

func yesKeyed(v reflect.Value) { _ = reflect.Method{Func: v} }

func yesPointers(v reflect.Value) { _ = []*reflect.Method{{Func: v}} }

func yesAssigned(m reflect.Method, v reflect.Value) { m.Func = v }

func yesRange(m reflect.Method, vs []reflect.Value) {
	for _, m.Func = range vs {
	}
}

func yesAddress(m *reflect.Method) *reflect.Value { return &m.Func }

type own struct{ Func reflect.Value }

func yesConverted(v reflect.Value) { _ = own{v} }

func yesDefined(o own, v reflect.Value) { o.Func = v }

type other struct {
	Func  func()
	Value reflect.Value
}

func noOther(f func(), v reflect.Value) {
	o := other{f, v}
	o.Func, o.Value = f, v
}

func noRead(m reflect.Method) reflect.Value {
	var zero reflect.Method
	zero = reflect.Method{}
	f := zero.Func
	f = m.Func
	return f
}
`
	info, f := checkSource(t, src)
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		got := false
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			got = got || setsMethodFunc(info, n)
			return true
		})
		if want := strings.HasPrefix(fd.Name.Name, "yes"); got != want {
			t.Errorf("%s: setsMethodFunc = %v, want %v", fd.Name.Name, got, want)
		}
	}
}

// checkSource type-checks the package with the one file src.
func checkSource(t *testing.T, src string) (*types.Info, *ast.File) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types:      map[ast.Expr]types.TypeAndValue{},
		Uses:       map[*ast.Ident]types.Object{},
		Defs:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	if _, err := (&types.Config{Importer: importer.ForCompiler(fset, "source", nil)}).Check("p", fset, []*ast.File{f}, info); err != nil {
		t.Fatal(err)
	}
	return info, f
}
