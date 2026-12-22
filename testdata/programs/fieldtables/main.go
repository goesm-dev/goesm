// The ways a program comes to read the fields of a struct type at run time.
// Each case has struct types that no other case uses, with fields that are
// structs of their own. The compiler leaves the fields out of the
// descriptors of the types that nothing reads that way, and code that looks
// at fields left out by mistake panics. This program does not call
// reflection's functions that give the fields (fieldwalk does), so that
// the types reached only through these are not reached here.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"text/template"
	"unsafe"
)

// Printed: fmt follows the fields of a value, exported or not, and a pointer
// only at the top.

type inPrint struct{ n int }
type printed struct {
	a inPrint
	b [2]struct{ s string }
	c []inPrintSlice
	d map[inPrintKey]inPrintElem
	e *inPrintPtr
	F any
}
type inPrintSlice struct{ n int }
type inPrintKey struct{ n int }
type inPrintElem struct{ n int }
type inPrintPtr struct{ in inPrintPtrField }
type inPrintPtrField struct{ n int }
type inPrintAny struct{ x inPrintAnyField }
type inPrintAnyField struct{ n int }
type printedPtr struct{ in printedPtrField }
type printedPtrField struct{ n int }

func prints() {
	v := printed{a: inPrint{1}, c: []inPrintSlice{{2}}, d: map[inPrintKey]inPrintElem{{3}: {4}}, F: inPrintAny{inPrintAnyField{5}}}
	v.b[1].s = "b"
	fmt.Printf("%v %+v\n", v, v)
	fmt.Printf("%+v %#v\n", &printedPtr{printedPtrField{6}}, printedPtr{})
	v.e = &inPrintPtr{inPrintPtrField{7}}
	fmt.Println(strings.Contains(fmt.Sprint(v), " 0x"), v.e.in.n)
}

// Compared and hashed in interface values.

type shape interface{ area() int }
type square struct{ side length }
type length struct{ n, unit int }
type circle struct{ r []int }

func (s square) area() int { return s.side.n * s.side.n }
func (c circle) area() int { return len(c.r) }

type color interface{ rgb() int }
type named struct{ in namedField }
type namedField struct{ s string }

func (n named) rgb() int { return len(n.in.s) }

type direct struct{ in directField }
type directField struct{ f float64 }

func compares() {
	var a, b shape = square{length{2, 1}}, square{length{2, 1}}
	fmt.Println(a == b, a != shape(square{length{2, 2}}), a.area())
	func() {
		defer func() { fmt.Println(recover()) }()
		var c, d shape = circle{}, circle{}
		fmt.Println(c == d)
	}()
	m := map[color]int{named{namedField{"red"}}: 1}
	m[named{namedField{"red"}}]++
	m[named{namedField{"blue"}}]++
	fmt.Println(len(m), m[named{namedField{"red"}}])
	d := map[direct]string{{directField{1.5}}: "x"}
	d[direct{directField{1.5}}] += "y"
	fmt.Println(len(d), d[direct{directField{1.5}}])
}

// Type arguments: zero values, comparisons and copies.

type zeroed struct{ in zeroedField }
type zeroedField struct {
	n int
	s string
}
type equal struct{ in equalField }
type equalField struct{ n int }
type keyed struct{ in keyedField }
type keyedField struct{ n int }
type stack[T any] struct {
	items []T
	last  T
}
type stacked struct{ in stackedField }
type stackedField struct{ b bool }

func zero[T any]() (z T)             { return }
func newOf[T any]() *T               { return new(T) }
func same[T comparable](a, b T) bool { return a == b }
func count[K comparable](ks ...K) int {
	m := map[K]int{}
	for _, k := range ks {
		m[k]++
	}
	return len(m)
}
func (s *stack[T]) push(v T) { s.items = append(s.items, s.last); s.last = v }
func (s *stack[T]) pop() (v T, ok bool) {
	if len(s.items) == 0 {
		return
	}
	v, s.last = s.last, s.items[len(s.items)-1]
	s.items = s.items[:len(s.items)-1]
	return v, true
}

func typeArgs() {
	z := zero[zeroed]()
	p := newOf[zeroed]()
	p.in.s = "p"
	fmt.Println(z.in.n, z.in.s == "", p.in.s, zero[[2]zeroed]()[1].in.n)
	fmt.Println(same(equal{equalField{1}}, equal{equalField{1}}), same(equal{equalField{1}}, equal{equalField{2}}))
	fmt.Println(count(keyed{keyedField{1}}, keyed{keyedField{1}}, keyed{keyedField{2}}))
	var s stack[stacked]
	s.push(stacked{stackedField{true}})
	v, ok := s.pop()
	w, ok2 := s.pop()
	fmt.Println(v.in.b, ok, w.in.b, ok2)
}

// Zero values the runtime makes.

type missing struct{ in missingField }
type missingField struct{ s []int }
type closed struct{ in closedField }
type closedField struct{ n int }
type made struct{ in madeField }
type madeField struct{ n int }
type grown struct {
	in   grownField
	x, y int32
}
type grownField struct{ a, b int64 }
type pooled struct{ in pooledField }
type pooledField struct{ n int }
type swapped struct{ in swappedField }
type swappedField struct{ n int }
type loaded struct{ in loadedField }
type loadedField struct{ n int }
type asserted struct{ in assertedField }
type assertedField struct{ n int }

func (asserted) area() int { return 1 }

type switched struct{ in switchedField }
type switchedField struct{ n int }

func (switched) area() int { return 2 }

func zeros() {
	m := map[string]missing{}
	fmt.Println(m["x"].in.s == nil, len(m))
	ch := make(chan closed, 1)
	close(ch)
	c, ok := <-ch
	fmt.Println(c.in.n, ok)
	a := make([]made, 2, 4)
	a[:3][2].in.n = 5
	clear(a)
	var arr [3]made
	arr[1].in.n++
	b := arr
	b[1].in.n++
	fmt.Println(a[1].in.n, a[:4][2].in.n, a[:4][3].in.n, arr[1].in.n, b[1].in.n)
	var g []grown
	for range 3 {
		g = append(g, grown{})
	}
	g = append(g, make([]grown, 4)...)
	fmt.Println(len(g), cap(g), unsafe.Sizeof(g[0]))
	pool := sync.Pool{New: func() any { return new(pooled) }}
	fmt.Println(pool.Get().(*pooled).in.n)
	var p atomic.Pointer[swapped]
	fmt.Println(p.Swap(&swapped{swappedField{1}}) == nil, p.Load().in.n)
	var v atomic.Value
	v.Store(loaded{loadedField{3}})
	fmt.Println(v.Load().(loaded).in.n)
	var s shape = asserted{assertedField{4}}
	x := s.(asserted)
	x.in.n++
	y, ok := s.(switched)
	fmt.Println(x.in.n, s.(asserted).in.n, y.in.n, ok)
	switch s := shape(switched{switchedField{6}}).(type) {
	case asserted:
		fmt.Println("asserted", s.in.n)
	case switched:
		fmt.Println("switched", s.in.n)
	}
	list := []made{{madeField{3}}, {madeField{1}}, {madeField{1}}}
	slices.SortFunc(list, func(a, b made) int { return a.in.n - b.in.n })
	fmt.Println(slices.Index(list, made{madeField{3}}), len(slices.Compact(list)))
	fmt.Println(maps.Equal(map[int]made{1: {}}, map[int]made{1: {}}))
}

// Unsafe pointers to structs (fieldunsafe has those to other values).

type fromUnsafe struct{ in unsafeField }
type toUnsafe struct{ in unsafeField }
type unsafeField struct{ first, second half }
type half struct{ a, b int32 }

func unsafes() {
	v := fromUnsafe{unsafeField{half{1, 2}, half{3, 4}}}
	p := (*toUnsafe)(unsafe.Pointer(&v))
	(*half)(unsafe.Add(unsafe.Pointer(p), 8)).b = 5
	fmt.Println(v.in)
}

// Encoded: encoding/json follows the exported fields, pointers and
// interface values.

type encoded struct {
	A  inEncoded
	P  *encodedPtr
	L  []encodedElem
	M  map[string]encodedMap
	I  encodedIface
	no *notEncoded
	inEncodedEmbedded
}
type inEncoded struct{ N int }
type encodedPtr struct{ In *encodedPtrField }
type encodedPtrField struct{ S string }
type encodedElem struct{ N int }
type encodedMap struct{ N int }
type encodedIface interface{ enc() }
type encodedImpl struct{ In encodedImplField }
type encodedImplField struct{ N int }
type inEncodedEmbedded struct{ E encodedDeep }
type encodedDeep struct{ N int }
type notEncoded struct{ in notEncodedField }
type notEncodedField struct{ n int }
type decoded struct {
	A *decodedPtr
	L []decodedElem
}
type decodedPtr struct{ In decodedPtrField }
type decodedPtrField struct{ N int }
type decodedElem struct{ N int }

func (encodedImpl) enc() {}

func encodes() {
	v := encoded{A: inEncoded{1}, P: &encodedPtr{&encodedPtrField{"s"}}, L: []encodedElem{{2}}, M: map[string]encodedMap{"k": {3}}, I: encodedImpl{encodedImplField{4}}, no: &notEncoded{notEncodedField{5}}}
	b, err := json.Marshal(v)
	fmt.Println(string(b), err, v.no.in.n)
	var d decoded
	err = json.Unmarshal([]byte(`{"A":{"In":{"N":1}},"L":[{"N":2},{"N":3}]}`), &d)
	fmt.Println(d.A.In.N, len(d.L), d.L[1].N, err)
}

// Reflection without the functions that give a field.

type counted struct{ a, b, c countedField }
type countedField struct{ n int }
type param struct{ in paramField }
type paramField struct{ a, b int64 }
type result struct{ in resultField }
type resultField struct{ a, b, c int64 }
type methodParam struct{ in methodParamField }
type methodParamField struct{ a, b int32 }
type withMethod struct{}
type ifaceParam struct{ in ifaceParamField }
type ifaceParamField struct{ a, b, c int32 }
type withIface struct{ I interface{ Do(ifaceParam) } }
type made2 struct{ in made2Field }
type made2Field struct{ n int }
type isZero struct{ in isZeroField }
type isZeroField struct{ s string }
type convertFrom struct{ N convertField }
type convertTo struct{ N convertField }
type convertField struct{ n int }
type elem struct{ in elemField }
type elemField struct{ n int }
type sent struct{ in sentField }
type sentField struct{ n [3]int64 }
type setField struct{ n int }
type set struct{ in setField }

func (withMethod) Take(methodParam) {}

func reflects() {
	t := reflect.TypeOf(counted{})
	fmt.Println(t.NumField(), t.Size(), t.Comparable(), t)
	ft := reflect.TypeOf(func(param) *result { return nil })
	fmt.Println(ft.In(0).Size(), ft.In(0).NumField(), ft.Out(0).Elem().Size())
	fmt.Println(reflect.TypeOf(withMethod{}).Method(0).Type.In(1).Size())
	fmt.Println(reflect.TypeFor[withIface]().NumField(), reflect.TypeFor[interface{ Do(ifaceParam) }]().Method(0).Type.In(0).Size())
	n := reflect.New(reflect.TypeOf((*made2)(nil)).Elem())
	fmt.Println(n.Interface().(*made2).in.n, reflect.Zero(n.Type().Elem()).Interface() == any(made2{}))
	fmt.Println(reflect.ValueOf(isZero{}).IsZero(), reflect.ValueOf(isZero{isZeroField{"x"}}).IsZero())
	c := reflect.ValueOf(convertFrom{convertField{7}}).Convert(reflect.TypeOf(convertTo{})).Interface().(convertTo)
	fmt.Println(c.N.n, reflect.TypeOf(struct{ N convertField }{}).AssignableTo(reflect.TypeOf(convertFrom{})))
	fmt.Println(reflect.TypeOf([]*elem{}).Elem().Elem().Size(), reflect.TypeOf(make(chan sent)).Elem().Size())
	x := set{setField{1}}
	reflect.ValueOf(&x).Elem().Set(reflect.ValueOf(set{setField{2}}))
	fmt.Println(x.in.n, reflect.ValueOf(x).Equal(reflect.ValueOf(set{setField{2}})))
}

// Templates call functions and methods with values of the types they take.

type page struct{ User user }
type user struct{ Name title }
type title struct{ S string }

func (u user) Greet(t title) string { return "hello " + t.S }

func templates() {
	t := template.Must(template.New("").Funcs(template.FuncMap{"len2": func(t title) int { return 2 * len(t.S) }}).
		Parse("{{.User.Greet .User.Name}} {{len2 .User.Name}} {{eq .User.Name .User.Name}} {{with .User}}{{.Name.S}}{{end}}\n"))
	if err := t.Execute(os.Stdout, page{user{title{"ann"}}}); err != nil {
		fmt.Println(err)
	}
}

// The standard library compares errors and context keys as interface values.

type notFound struct{ what what }
type what struct{ s string }

func (n notFound) Error() string { return n.what.s + " not found" }

type listed struct{ s []int }

func (listed) Error() string { return "listed" }

type ctxKey struct{ in ctxKeyField }
type ctxKeyField struct{ n int }

func library() {
	err := fmt.Errorf("get: %w", notFound{what{"it"}})
	var nf notFound
	fmt.Println(errors.Is(err, notFound{what{"it"}}), errors.Is(err, notFound{what{"that"}}), errors.As(err, &nf), nf.what.s)
	fmt.Println(errors.Is(listed{}, listed{}))
	ctx := context.WithValue(context.Background(), ctxKey{ctxKeyField{1}}, "v")
	fmt.Println(ctx.Value(ctxKey{ctxKeyField{1}}), ctx.Value(ctxKey{ctxKeyField{2}}))
	func() {
		defer func() { fmt.Println(recover().(panicked).in.n) }()
		panic(panicked{panickedField{8}})
	}()
}

type panicked struct{ in panickedField }
type panickedField struct{ n int }

// Types declared in functions, and those whose fields nothing reads.

type hidden struct {
	in   *hiddenField
	next *hidden
}
type hiddenField struct{ n int }

func (h *hidden) area() int {
	if h.next != nil {
		return h.in.n + h.next.area()
	}
	return h.in.n
}

func locals() {
	type local struct{ in struct{ n int } }
	var v local
	v.in.n = 9
	fmt.Println(any(v) == any(v), v)
	type point struct{ x, y int }
	pts := map[any]bool{point{1, 2}: true}
	fmt.Println(pts[point{1, 2}], pts[point{2, 1}])
	var s shape = &hidden{&hiddenField{1}, &hidden{in: &hiddenField{2}}}
	h, ok := s.(*hidden)
	fmt.Println(s.area(), ok, h.next.in.n, s == shape(h))
}

func main() {
	for _, f := range []func(){prints, compares, typeArgs, zeros, unsafes, encodes, reflects, templates, library, locals} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					fmt.Println("panic:", r)
				}
			}()
			f()
		}()
	}
}
