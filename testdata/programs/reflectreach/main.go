// The ways a value gets to reflection. Each case has a type whose String
// method only fmt calls, when it comes across the field V of the value that
// it prints, and interface types that no other case uses. The compiler
// leaves out the methods of types that reach neither an interface call nor
// reflection, and a method left out by mistake panics.
package main

import (
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"unsafe"
)

// held is the value printed: fmt prints the field with its String method.
type held[T any] struct{ V T }

func (held[T]) mark()   {}
func (*held[T]) reset() {}

// By way of interface types.

type direct int

func (direct) String() string { return "direct" }

type viaInterface int

func (viaInterface) String() string { return "viaInterface" }

type viaAssert int

func (viaAssert) String() string { return "viaAssert" }

type viaSwitch int

func (viaSwitch) String() string { return "viaSwitch" }

type viaNamed int

func (viaNamed) String() string { return "viaNamed" }

type viaUnsafe int

func (viaUnsafe) String() string { return "viaUnsafe" }

type viaFunc int

func (viaFunc) String() string { return "viaFunc" }

type viaChan int

func (viaChan) String() string { return "viaChan" }

type viaResults int

func (viaResults) String() string { return "viaResults" }

type viaRange int

func (viaRange) String() string { return "viaRange" }

type viaYield int

func (viaYield) String() string { return "viaYield" }

type viaPanic int

func (viaPanic) String() string { return "viaPanic" }

func results() (held[viaResults], error) { return held[viaResults]{1}, nil }

func interfaces() {
	fmt.Println(held[direct]{1})
	{
		type first interface{ mark() }
		type second interface{ mark() }
		var a first = held[viaInterface]{1}
		var b second = a
		b.mark()
		fmt.Println(b)
	}
	{
		type from interface{ reset() }
		type to interface{ mark() }
		var a from = &held[viaAssert]{1}
		a.reset()
		if b, ok := a.(to); ok {
			fmt.Println(b)
		}
	}
	{
		type from interface{ reset() }
		type to interface{ mark() }
		var a from = &held[viaSwitch]{1}
		switch b := a.(type) {
		case to:
			fmt.Println(b)
		}
	}
	{
		type value any
		var a value = held[viaNamed]{1}
		fmt.Println(a)
	}
	{
		type first interface{ mark() }
		type second interface{ mark() }
		a := struct{ V first }{held[viaUnsafe]{1}}
		b := (*struct{ V second })(unsafe.Pointer(&a))
		fmt.Println(b.V)
	}
	{
		type first interface{ mark() }
		type second interface{ mark() }
		f := func(v first) { fmt.Println(v) }
		g := (*func(second))(unsafe.Pointer(&f))
		(*g)(held[viaFunc]{1})
	}
	{
		type elem interface{ mark() }
		c := make(chan elem, 1)
		c <- held[viaChan]{1}
		var a any
		select {
		case a = <-c:
			fmt.Println(a)
		}
	}
	{
		var a any
		a, err := results()
		fmt.Println(a, err)
	}
	{
		var a any
		for _, a = range []held[viaRange]{{1}} {
			fmt.Println(a)
		}
	}
	{
		var a any
		for a = range seq(held[viaYield]{1}) {
			fmt.Println(a)
		}
	}
	defer func() { fmt.Println(recover()) }()
	panic(held[viaPanic]{1})
}

// Inside other values.

type inField int

func (inField) String() string { return "inField" }

type inSlice int

func (inSlice) String() string { return "inSlice" }

type inMap int

func (inMap) String() string { return "inMap" }

type inPointer int

func (inPointer) String() string { return "inPointer" }

type inEmbedded int

func (inEmbedded) String() string { return "inEmbedded" }

type inResult int

func (inResult) String() string { return "inResult" }

type inJSON int

func (inJSON) MarshalText() ([]byte, error) { return []byte("inJSON"), nil }

type made interface{ mark() }

type maker struct{}

func (maker) Make() made { return held[inResult]{1} }

func inside() {
	{
		type field interface{ mark() }
		fmt.Println(struct{ F field }{held[inField]{1}})
	}
	{
		type elem interface{ mark() }
		fmt.Println([]elem{held[inSlice]{1}})
	}
	{
		type elem interface{ mark() }
		fmt.Println(map[string]elem{"k": held[inMap]{1}})
	}
	{
		type Embedded interface{ mark() }
		fmt.Println(struct{ Embedded }{held[inEmbedded]{1}})
	}
	{
		type field interface{ mark() }
		b, err := json.Marshal(struct{ F field }{held[inJSON]{1}})
		fmt.Println(string(b), err)
	}
	fmt.Println(*&struct{ P []*held[inPointer] }{[]*held[inPointer]{{1}}}.P[0])
	fmt.Println(reflect.ValueOf(maker{}).MethodByName("Make").Call(nil)[0])
}

// Through generic code.

func show[T any](v T)          { fmt.Println(v) }
func showAll[T any](v ...T)    { fmt.Println(v) }
func outer[T any](v T)         { showAll(held[T]{v}) }
func call[T fmt.Stringer](v T) { fmt.Println("called " + v.String()) }

// The compiler gets to one caller of between before its body, and to the
// other after it.
func before()            { between(held[genBefore]{1}) }
func between[T any](v T) { fmt.Println(v) }
func after()             { between(held[genAfter]{1}) }

func local[T any](v T) {
	type pair struct{ A, B held[T] }
	fmt.Println(pair{held[T]{v}, held[T]{v}})
}

func ranged[S ~[]E, E any](s S) {
	var a any
	for _, a = range s {
		fmt.Println(a)
	}
}

func as[T any](v any) {
	if t, ok := v.(T); ok {
		fmt.Println(t)
	}
}

func seq[T any](v T) iter.Seq[T] { return func(yield func(T) bool) { yield(v) } }

type box[T any] struct{ v T }

func (b box[T]) Show()            { fmt.Println(b.v) }
func (b *box[T]) ShowPtr()        { show(b.v) }
func (b box[T]) With[U any](u U)  { fmt.Println(held[T]{b.v}, held[U]{u}) }
func (b box[T]) each(f func(any)) { f(b.v) }
func (b box[T]) result() result   { return any(b.v).(result) }

type result interface{ mark() }

type shower interface{ Show() }

type outerBox struct{ box[held[genPromoted]] }

type genFunc int

func (genFunc) String() string { return "genFunc" }

type genSlice int

func (genSlice) String() string { return "genSlice" }

type genNested int

func (genNested) String() string { return "genNested" }

type genBefore int

func (genBefore) String() string { return "genBefore" }

type genAfter int

func (genAfter) String() string { return "genAfter" }

type genCall int

func (genCall) String() string { return "genCall" }

type genLocal int

func (genLocal) String() string { return "genLocal" }

type genRanged int

func (genRanged) String() string { return "genRanged" }

type genIface int

func (genIface) String() string { return "genIface" }

type genAssert int

func (genAssert) String() string { return "genAssert" }

type genSeq int

func (genSeq) String() string { return "genSeq" }

type genMethod int

func (genMethod) String() string { return "genMethod" }

type genPtrMethod int

func (genPtrMethod) String() string { return "genPtrMethod" }

type genDispatch int

func (genDispatch) String() string { return "genDispatch" }

type genPromoted int

func (genPromoted) String() string { return "genPromoted" }

type genValue int

func (genValue) String() string { return "genValue" }

type genExpr int

func (genExpr) String() string { return "genExpr" }

type genOwn int

func (genOwn) String() string { return "genOwn" }

type genOwn2 int

func (genOwn2) String() string { return "genOwn2" }

type genFuncValue int

func (genFuncValue) String() string { return "genFuncValue" }

type genClosure int

func (genClosure) String() string { return "genClosure" }

type genResult int

func (genResult) String() string { return "genResult" }

type genTypeFor int

func (genTypeFor) String() string { return "genTypeFor" }

func generics() {
	show(held[genFunc]{1})
	showAll(held[genSlice]{1}, held[genSlice]{2})
	outer(genNested(1))
	before()
	after()
	call(genCall(1))
	local(genLocal(1))
	ranged([]held[genRanged]{{1}})
	{
		type arg interface{ mark() }
		show[arg](held[genIface]{1})
	}
	{
		type from interface{ reset() }
		type to interface{ mark() }
		as[to](from(&held[genAssert]{1}))
	}
	for v := range seq(held[genSeq]{1}) {
		show(v)
	}
	box[held[genMethod]]{}.Show()
	(&box[held[genPtrMethod]]{}).ShowPtr()
	var s shower = box[held[genDispatch]]{}
	s.Show()
	s = outerBox{}
	s.Show()
	f := box[held[genValue]]{}.Show
	f()
	box[held[genExpr]].Show(box[held[genExpr]]{})
	box[genOwn]{1}.With(genOwn2(1))
	g := show[held[genFuncValue]]
	g(held[genFuncValue]{1})
	box[held[genClosure]]{}.each(func(v any) { fmt.Println(v) })
	fmt.Println(box[held[genResult]]{}.result())
	fmt.Println(reflect.New(reflect.TypeFor[held[genTypeFor]]()).Elem())
}

// Through containers of any, and errors.

type inPool int

func (inPool) String() string { return "inPool" }

type inAtomic int

func (inAtomic) String() string { return "inAtomic" }

type inSyncMap int

func (inSyncMap) String() string { return "inSyncMap" }

type inContext int

func (inContext) String() string { return "inContext" }

type inList int

func (inList) String() string { return "inList" }

type inError int

func (inError) String() string { return "inError" }

type key struct{}

type failure struct{ Held held[inError] }

func (failure) Error() string { return "failure" }

type temporary interface{ Temporary() bool }

func (failure) Temporary() bool { return true }

func containers() {
	p := sync.Pool{New: func() any { return held[inPool]{1} }}
	fmt.Println(p.Get())
	var a atomic.Value
	a.Store(held[inAtomic]{1})
	fmt.Println(a.Load())
	var m sync.Map
	m.Store(1, held[inSyncMap]{1})
	m.Range(func(_, v any) bool { fmt.Println(v); return true })
	fmt.Println(context.WithValue(context.Background(), key{}, held[inContext]{1}).Value(key{}))
	l := list.New()
	l.PushBack(held[inList]{1})
	fmt.Println(l.Front().Value)
	var t temporary
	if err := fmt.Errorf("wrapped: %w", failure{}); errors.As(err, &t) {
		fmt.Printf("%+v %+v\n", t, reflect.ValueOf(t).Field(0))
	}
}

// Where fmt prints the type of a value, and the value too.

type typeAndValue int

func (typeAndValue) String() string { return "typeAndValue" }

type typeIndexed int

func (typeIndexed) String() string { return "typeIndexed" }

type typeExtra int

func (typeExtra) String() string { return "typeExtra" }

type typeWidth int

func (typeWidth) String() string { return "typeWidth" }

type typeOnly int

func (typeOnly) String() string { return "typeOnly" }

func typeNames() {
	fmt.Printf("%T %v\n", held[typeAndValue]{1}, held[typeAndValue]{1})
	fmt.Printf("%[2]v %T\n", 1, held[typeIndexed]{1}, 1)
	fmt.Println(fmt.Sprintf("%T%%", 1, held[typeExtra]{1}))
	fmt.Printf("%*T %v\n", 40, 1, held[typeWidth]{1})
	fmt.Printf("%T %s\n", held[typeOnly]{1}, reflect.TypeOf(result(held[typeOnly]{1})).String())
}

func main() {
	interfaces()
	inside()
	generics()
	containers()
	typeNames()
	fmt.Println(slices.Sorted(slices.Values([]int{2, 1})))
}
