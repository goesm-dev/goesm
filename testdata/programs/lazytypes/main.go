// Lazytypes looks into types for the first time in different ways: each type
// makes its underlying type and its method tables when something needs them.
package main

import (
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

type namer interface{ Name() string }
type adder interface{ Add(int) int }

// Called through an interface first: a struct, a pointer, a struct with a
// field named v, a slice, a func and an int.
type (
	flat   struct{ a, b int }
	self   struct{ n int }
	holder struct{ t, v string }
	list   []string
	fn     func() string
	num    int
)

func (f flat) Name() string     { return fmt.Sprint("flat", f.a, f.b) }
func (s *self) Name() string    { s.n++; return fmt.Sprint("self", s.n) }
func (h holder) Name() string   { return h.t + h.v }
func (h *holder) Add(n int) int { h.v += "+"; return n + len(h.v) }
func (l list) Name() string     { return strings.Join(l, "-") }
func (f fn) Name() string       { return f() }
func (n num) Name() string      { return fmt.Sprint("num", int(n)) }
func (n *num) Add(m int) int    { *n += num(m); return int(*n) }

// Types that refer to themselves and to each other, also from their methods.
type tree struct {
	left, right *tree
	byName      map[string]tree
	walk        func(tree, func(*tree) bool) []tree
	val         int
}

func (t *tree) Visit(f func(*tree)) *tree {
	if t != nil {
		t.left.Visit(f)
		f(t)
		t.right.Visit(f)
	}
	return t
}

type ping struct{ n int }
type pong struct{ n int }
type pinger interface{ Ping() ponger }
type ponger interface{ Pong() pinger }

func (p ping) Ping() ponger  { return &pong{p.n + 1} }
func (p *pong) Pong() pinger { return ping{p.n * 2} }

type cloner interface{ Clone() cloner }
type sheep struct{ gen int }

func (s sheep) Clone() cloner { return sheep{s.gen + 1} }

// Asserted to an interface first, with and without the method it asks for.
type almost struct{}

func (almost) Add(int, int) int { return 0 }

type hidden struct{}

func (hidden) name() string { return "hidden" }

// Embedding: promoted methods of a value, a pointer and an interface.
type base struct{ id int }

func (b base) ID() int      { return b.id }
func (b *base) SetID(n int) { b.id = n }

type outer struct {
	base
	namer
}
type ptrOuter struct{ *base }
type ider interface{ ID() int }
type setter interface {
	ider
	SetID(int)
}

// Reflected on first.
type shown struct {
	A int `json:"a,omitempty"`
	B []shown
	c *shown
}

func (shown) M1()            {}
func (*shown) M2(int) string { return "" }

type color uint8

func (c color) String() string { return [...]string{"red", "green"}[c] }

type coded struct{ code int }

func (e coded) Error() string        { return fmt.Sprint("code ", e.code) }
func (e coded) Is(target error) bool { return target == errAny }

var errAny = errors.New("any")

type point struct{ x, y int }
type grid [2]point
type box[T any] struct{ v T }

func (b box[T]) Get() T        { return b.v }
func (b *box[T]) Set(v T)      { b.v = v }
func zero[T any]() T           { var z T; return z }
func describe(v any) string    { t := reflect.TypeOf(v); return fmt.Sprint(t, t.Kind(), t.NumMethod()) }
func try(f func()) (err error) { defer func() { err, _ = recover().(error) }(); f(); return nil }

type untouched struct{ in *untouched }

func (untouched) Name() string { return "untouched" }

// Before main, and before the other variables: from an initializer.
var early = func() string {
	var n namer = list{"a", "b"}
	return n.Name()
}()

func main() {
	fmt.Println(early)
	h := holder{"t", "v"}
	n := num(3)
	for _, v := range []namer{flat{1, 2}, &self{}, h, fn(func() string { return "fn" }), n, &n, &h} {
		fmt.Println(v.Name())
		if a, ok := v.(adder); ok {
			fmt.Println(a.Add(4), v.Name())
		}
	}

	t := &tree{val: 2, left: &tree{val: 1}, right: &tree{val: 3}}
	sum := 0
	t.Visit(func(t *tree) { sum += t.val })
	var v any = t
	_, visits := v.(interface{ Visit(func(*tree)) *tree })
	_, wrong := v.(interface{ Visit(func(tree)) *tree })
	fmt.Println(sum, visits, wrong, reflect.TypeOf(*t))
	var p pinger = ping{1}
	fmt.Println(p.Ping().Pong().(ping).n)
	fmt.Println(cloner(sheep{}).Clone().Clone().(sheep).gen)

	for _, v := range []any{almost{}, &almost{}, hidden{}, 1, nil} {
		_, a := v.(adder)
		_, b := v.(namer)
		_, c := v.(interface{ name() string })
		fmt.Println(a, b, c)
	}

	o := &outer{base{1}, flat{3, 4}}
	var s setter = o
	s.SetID(7)
	fmt.Println(s.ID(), o.Name(), ider(*o).ID(), ptrOuter{&o.base}.ID())
	s = ptrOuter{&o.base}
	s.SetID(8)
	fmt.Println(ider(o).ID())
	var anon any = struct {
		base
		x int
	}{base{5}, 6}
	fmt.Println(anon.(ider).ID())
	_, ok := anon.(setter)
	fmt.Println(ok)

	st := reflect.TypeOf((*shown)(nil))
	for _, t := range []reflect.Type{st, st.Elem()} {
		fmt.Println(t, t.Kind(), t.NumMethod())
	}
	for i := range st.Elem().NumField() {
		f := st.Elem().Field(i)
		fmt.Println(f.Name, f.Type, f.Tag.Get("json"), f.PkgPath)
	}
	fmt.Println(describe(color(1)), color(1), describe(grid{}), describe(box[color]{1}), describe(&box[int]{}))
	fmt.Printf("%v %+v %T %v\n", grid{{1, 2}}, shown{A: 1}, []shown{}, map[point]color{{1, 2}: 1})

	fmt.Println(errors.Is(fmt.Errorf("wrap: %w", coded{3}), errAny))
	var c coded
	fmt.Println(errors.As(fmt.Errorf("wrap: %w", coded{4}), &c), c)

	g := box[grid]{}
	g.Set(grid{{1, 1}, {2, 2}})
	fmt.Println(g.Get(), zero[grid](), zero[*tree]() == nil, zero[box[point]]())
	m := map[any]string{point{1, 2}: "point", grid{}: "grid", color(0): "color"}
	fmt.Println(m[point{1, 2}], m[grid{}], m[color(0)], m[uint8(0)] == "")

	var np *flat
	for _, n := range []namer{np, (*list)(nil)} {
		fmt.Println(try(func() { fmt.Println(n.Name()) }))
	}
	fmt.Println(try(func() { _ = v.(namer) }))
	fmt.Println(try(func() { _ = v.(pinger) }))
	fmt.Println(try(func() { m[list{}] = "" }))

	names := []string{}
	for _, x := range []any{untouched{}, &untouched{}} {
		names = append(names, fmt.Sprintf("%T", x))
	}
	sort.Strings(names)
	fmt.Println(names)
}
