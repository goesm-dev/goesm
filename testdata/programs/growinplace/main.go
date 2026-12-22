// Command growinplace checks slices whose arrays goesm grows in place, and
// makes no longer than their elements: x = append(x, v) while nothing else
// holds the slice. The elements up to the capacity are zero, and other
// variables, pointers and arrays that share the array see what they do in Go.
package main

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"unsafe"
)

type num int

func (n *num) inc() { *n++ }

type point struct{ x, y int }

// spare returns the elements of s between its length and its capacity, after
// checking that there are some, without depending on how many.
func spare[T any](s []T) []T {
	if cap(s) == len(s) {
		s = append(s, s[0])
		s = s[:len(s)-1]
	}
	return s[len(s) : len(s)+1]
}

func zeros() {
	var (
		is []int
		ss []string
		bs []bool
		ls []int64
		us []uint64
		fs []float64
		cs []complex128
		as []any
		ps []*point
		ms []map[string]int
		es []error
		ns []num
		rs []point
		ar [][2]int
		sl [][]int
		by []byte
	)
	for i := range 5 {
		is = append(is, i+1)
		ss = append(ss, "s")
		bs = append(bs, true)
		ls = append(ls, int64(i+1))
		us = append(us, uint64(i+1))
		fs = append(fs, 1.5)
		cs = append(cs, 1i)
		as = append(as, i)
		ps = append(ps, &point{i, i})
		ms = append(ms, map[string]int{"a": i})
		es = append(es, fmt.Errorf("e%d", i))
		ns = append(ns, num(i+1))
		rs = append(rs, point{i + 1, i})
		ar = append(ar, [2]int{i + 1})
		sl = append(sl, []int{i})
		by = append(by, 'x')
	}
	fmt.Println(is[5:6], ls[5:6], us[5:6], fs[5:6], bs[5:6], cs[5:6], as[5:6], ps[5:6], ms[5:6], es[5:6], ns[5:6], rs[5:6], ar[5:6], sl[5:6], by[5:6])
	fmt.Printf("%q %d\n", ss[5:6], spare(is))
	ss = ss[:6]
	ss = append(ss, "t")
	is = is[:cap(is)]
	is[len(is)-1] = 9
	is = is[:5]
	is = append(is, 6)
	fmt.Printf("%q %v %v\n", ss, is, is[:cap(is)][cap(is)-1])
	fmt.Println(spare(collect(5, func(i int) string { return "g" }))[0] == "", spare(collect(3, func(i int) any { return i })), spare(collect(7, func(i int) point { return point{i, i} })))
}

func collect[T any](n int, f func(int) T) (out []T) {
	for i := range n {
		out = append(out, f(i))
	}
	return out
}

func sharing() {
	var s []int
	var subs [][]int
	var ptrs []*int
	for i := range 40 {
		s = append(s, i)
		switch i % 5 {
		case 1:
			subs = append(subs, s[i/2:])
		case 2:
			ptrs = append(ptrs, &s[i/2])
		case 3:
			subs = append(subs, s[:i/2:i/2+1])
		case 4:
			t := s
			t = append(t, -i)
			subs = append(subs, t)
		}
		s[i/2] += 100
	}
	for i, p := range ptrs {
		*p = -1000 * i
	}
	for i := range subs {
		subs[i] = append(subs[i], 7)
		subs[i][0]++
	}
	fmt.Println(s)
	fmt.Println(subs)

	x := []num{1, 2, 3}
	for i := range 6 {
		x = append(x, num(i))
		if i == 2 {
			x[0].inc()
			f := x[1].inc
			x = append(x, 50)
			f()
		}
	}
	fmt.Println(x)

	// A window over an array, moved along it.
	var q []string
	sum := 0
	for i := range 100 {
		q = append(q, fmt.Sprint(i))
		if len(q) > 7 {
			q = q[1:]
		}
		sum += len(q[0]) * len(q)
	}
	fmt.Println(q, sum)
	q = append(q[:2], q...)
	fmt.Println(q)
	q = append(q, q...)
	fmt.Println(len(q), q[len(q)-1])
	var e []string
	e = append(e, e...)
	e = append(e, q[:0]...)
	fmt.Println(e == nil, len(e))
	e = append(e, "a", "b", "c")
	e = append(e, e[1:]...)
	g := e
	e = append(e, nil...)
	e = append(e, "z")
	g = append(g, "y")
	fmt.Println(e, g[:5], g[5])
}

func arrays() {
	var s []int
	for i := range 4 {
		s = append(s, i)
	}
	s = append(s, 4)[:4]
	p := (*[4]int)(s)
	s = append(s, 40)
	p[0] = 10
	s[1] = 11
	fmt.Println(*p, len(p), s, [2]int(s))
	for i := range p {
		p[i]++
	}
	c := slices.Clip(s)
	q := (*[5]int)(c)
	c = append(c, 1)
	c[0] = -5
	s = append(s, 60) // after the array of q
	fmt.Println(*q, s, c)

	var u []int32
	for i := range 5 {
		u = append(u, int32(i))
	}
	v := unsafe.Slice(&u[0], 6)
	v[5] = 55
	u = append(u, 5)
	w := unsafe.Slice(unsafe.SliceData(u), len(u))
	w[1] = 77
	fmt.Println(v, u, w)
	var r []string
	for range 5 {
		r = append(r, "r")
	}
	first := &r[0]
	fmt.Printf("%q\n", unsafe.Slice(first, 7))
	var pts []point
	for i := range 5 {
		pts = append(pts, point{i, i})
	}
	var n []int
	for i := range 5 {
		n = append(n, i)
	}
	el := &(*[1]int)(n)[0]
	fmt.Println(unsafe.Slice(el, 7))
	n = append(n[:3:3], 9)
	el = reflect.ValueOf(n).Index(0).Addr().Interface().(*int)
	fmt.Println(unsafe.Slice(el, 6))
	n = append(n[:3:3], 9)
	scan(reflect.ValueOf(&n).Elem().Index(1).Addr().Interface())
	m := make([]int, 0, 1)
	for i := range 3 {
		m = append(m, i)
	}
	scan(&m[0])

	z := unsafe.Slice(unsafe.SliceData(pts), 6)
	z[5].x = 3
	fmt.Println(z, pts[:6])
}

type doc struct {
	Items []int
	Names []string
	Any   []any
}

func library() {
	var d doc
	for i := range 3 {
		d.Items = append(d.Items, i)
		d.Names = append(d.Names, "n")
		d.Any = append(d.Any, i)
	}
	items, names, vals := d.Items[:0], d.Names[:1], d.Any[:2]
	d.Items, d.Names, d.Any = items, names, vals
	if err := json.Unmarshal([]byte(`{"Items":[5,6,7,8,9,10],"Names":["a","b"],"Any":[1,"x",null,{"k":[1]}]}`), &d); err != nil {
		fmt.Println(err)
	}
	fmt.Println(d, len(items[:3]), names[:3])

	var s []string
	for range 5 {
		s = append(s, "r")
	}
	v := reflect.ValueOf(&s).Elem()
	v.SetLen(6)
	fmt.Printf("%q\n", s)
	v.Set(reflect.Append(v, reflect.ValueOf("end")))
	v.Grow(3)
	v.SetLen(v.Len() + 2)
	fmt.Printf("%q %d\n", s, v.Slice3(1, 2, 3).Cap())
	s = slices.Insert(s, 2, "i", "j")
	s = slices.Delete(s, 0, 1)
	s = slices.Grow(s, 20)
	s = append(s, "g")
	slices.Reverse(s)
	fmt.Printf("%q %q\n", s, s[len(s):len(s)+2])
	copy(s[3:], s)
	clear(s[:2])
	fmt.Printf("%q\n", s)
}

// scan prints the element p points to and the two after it.
func scan(p any) { fmt.Println(unsafe.Slice(p.(*int), 3)) }

// posts appends in the post statement of a loop, where the append is an
// expression.
func posts() {
	var s []int
	for i := 0; len(s) < 40; s = append(s, i*i) {
		i++
	}
	t := []string{"a"}
	var u []string
	for ; len(t) < 5; t, u = append(t, "b"), t {
	}
	st := s
	for i := 0; i < 3; st = st[:len(st)-1] {
		i++
	}
	fmt.Println(s, t, u, len(st))
}

func main() {
	posts()
	zeros()
	sharing()
	arrays()
	library()
}
