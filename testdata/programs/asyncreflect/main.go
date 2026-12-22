// Command asyncreflect calls functions and methods that wait and that got
// where they are called from by reflection or through unsafe.Pointer, where
// no statement of the program stores them: each call must wait. Every case
// has signatures and interfaces of its own, so that no other case makes its
// calls wait.
package main

import (
	"fmt"
	"reflect"
	"unsafe"
)

func wait(s string) string {
	c := make(chan string, 1)
	c <- s
	return <-c
}

// A method of a type that is stored in interface values only by value reads
// a field reflection set in a value it made.
type runner struct{ F func(int8) string }

func (r runner) Run() string { return r.F(1) }

type byPointer struct{ F func(int16) string }

func (r *byPointer) RunPointer() string { return r.F(1) }

type inner struct{ F func(int32) string }

func (r inner) RunInner() string { return r.F(1) }

type outer struct {
	N int
	inner
}

func madeValues() {
	var x any = runner{func(int8) string { return "fast" }}
	fmt.Println(x.(interface{ Run() string }).Run())
	v := reflect.New(reflect.TypeOf(x)).Elem()
	v.Field(0).Set(reflect.ValueOf(func(int8) string { return wait("value receiver") }))
	fmt.Println(v.Interface().(interface{ Run() string }).Run())

	x = byPointer{func(int16) string { return "fast" }}
	v = reflect.New(reflect.TypeOf(x))
	v.Elem().Field(0).Set(reflect.ValueOf(func(int16) string { return wait("pointer receiver") }))
	fmt.Println(v.Interface().(interface{ RunPointer() string }).RunPointer())

	x = outer{1, inner{func(int32) string { return "fast" }}}
	v = reflect.New(reflect.TypeOf(x)).Elem()
	v.Field(1).Field(0).Set(reflect.ValueOf(func(int32) string { return wait("promoted method") }))
	fmt.Println(v.Interface().(interface{ RunInner() string }).RunInner())
}

// Function values reflection makes of methods.
type svc struct{ s string }

func (s svc) First(uint8) string   { return "fast" }
func (s svc) Second(uint16) string { return wait(s.s) }

type viaField struct{ F func(uint16) string }

func methodValues() {
	x := svc{"method"}
	h := viaField{func(uint16) string { return "fast" }}
	reflect.ValueOf(&h).Elem().Field(0).Set(reflect.ValueOf(x).MethodByName("Second"))
	fmt.Println(h.F(1))
	for m, v := range reflect.ValueOf(x).Methods() {
		if f, ok := v.Interface().(func(uint16) string); ok {
			fmt.Println(m.Name, f(1))
		}
	}
	for m := range reflect.TypeFor[svc]().Methods() {
		if f, ok := m.Func.Interface().(func(svc, uint16) string); ok {
			fmt.Println(m.Name, f(x, 1))
		}
	}
}

// Values reflection gets from the arguments of a function it made, and makes
// of the parameter and result types of a function.
type reader interface{ Read1() string }
type argument struct{ s string }

func (a *argument) Read1() string { return wait(a.s) }

type param struct{ S string }

func (p *param) Read2() string { return wait("param " + p.S) }

type result struct{ S string }

func (r *result) Read2() string { return wait("result " + r.S) }

func handle(*param) *result { return nil }

func functionTypes() {
	var got any
	var f func(*argument)
	reflect.ValueOf(&f).Elem().Set(reflect.MakeFunc(reflect.TypeOf(f), func(args []reflect.Value) []reflect.Value {
		got = args[0].Interface()
		return nil
	}))
	f(&argument{"argument"})
	fmt.Println(got.(reader).Read1())

	t := reflect.TypeOf(handle)
	for _, u := range []reflect.Type{t.In(0), t.Out(0)} {
		v := reflect.New(u.Elem())
		v.Elem().Field(0).SetString("type")
		fmt.Println(v.Interface().(interface{ Read2() string }).Read2())
	}
}

// The result of a function that only reflection calls.
type made struct{ s string }

func (m *made) Read3() string { return wait(m.s) }
func makeMade() *made         { return &made{"call result"} }

func callResult() {
	r := reflect.ValueOf(makeMade).Call(nil)[0].Interface().(interface{ Read3() string })
	fmt.Println(r.Read3())
}

// Struct values that reflection assigns to another type, with their
// unexported fields, one of which can hold any function.
type assigned struct{ f func(uint32) string }
type converted struct{ f func(uint32) string }

var last assigned

func take(a assigned) { last = a }

func structMoves() {
	p := &last.f
	*p = func(uint32) string { return "fast" }
	fmt.Println(last.f(1))
	x := reflect.ValueOf(struct{ f func(uint32) string }{func(uint32) string { return wait("moved") }})
	reflect.ValueOf(take).Call([]reflect.Value{x})
	fmt.Println(last.f(1))
	fmt.Println(x.Convert(reflect.TypeFor[converted]()).Interface().(converted).f(1))
}

// reflect.Value's Set called through an interface of the program's own.
type setter interface{ Set(reflect.Value) }
type target struct{ F func(uint64) string }

func ownInterface() {
	t := &target{func(uint64) string { return "fast" }}
	var s setter = reflect.ValueOf(t).Elem().Field(0)
	s.Set(reflect.ValueOf(func(uint64) string { return wait("own interface") }))
	fmt.Println(t.F(1))
}

// A field whose type has a type parameter where reflection sets it.
type holder[T any] struct{ F func(T, int8) string }

func (h *holder[T]) call(x T) string { return h.F(x, 1) }

func genericField[T any](x T, f any) string {
	h := &holder[T]{func(T, int8) string { return "fast" }}
	reflect.ValueOf(h).Elem().Field(0).Set(reflect.ValueOf(f))
	return h.call(x)
}

// Fields stored and read through pointers of other types.
type nestedA struct {
	in struct{ f func(float32) string }
}
type nestedB struct {
	in struct{ f func(float32) string }
}
type offset struct {
	n  int
	in struct {
		n int
		f func(float64) string
	}
}
type castA struct{ f func(complex64) string }
type castB struct{ f func(complex64) string }

func cast[A, B any](p *A) *B { return (*B)(unsafe.Pointer(p)) }

func unsafePointers() {
	a := &nestedA{}
	a.in.f = func(float32) string { return "fast" }
	(*nestedB)(unsafe.Pointer(a)).in.f = func(float32) string { return wait("nested") }
	fmt.Println(a.in.f(1))

	o := &offset{}
	o.in.f = func(float64) string { return "fast" }
	*(*func(float64) string)(unsafe.Add(unsafe.Pointer(o), unsafe.Offsetof(o.in)+unsafe.Offsetof(o.in.f))) =
		func(float64) string { return wait("offset") }
	fmt.Println(o.in.f(1))

	c := &castA{func(complex64) string { return "fast" }}
	cast[castA, castB](c).f = func(complex64) string { return wait("generic cast") }
	fmt.Println(c.f(1))
}

func main() {
	madeValues()
	methodValues()
	functionTypes()
	callResult()
	structMoves()
	ownInterface()
	fmt.Println(genericField("x", func(string, int8) string { return wait("generic field") }))
	unsafePointers()
}
