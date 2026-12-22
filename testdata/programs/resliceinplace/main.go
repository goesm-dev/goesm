// Command resliceinplace checks x = x[i:j] and x = append(x, v) of struct
// elements, which goesm does in the slice header that a variable or a field
// owns: other variables that got the slice before must not see the change.
package main

import (
	"fmt"
	"strings"
)

type item struct {
	id   int
	name string
}

type stack struct {
	vals  []int
	items []item
	any   []any
	marks []int
}

func (s *stack) push(v int) {
	s.vals = append(s.vals, v)
	s.items = append(s.items, item{v, fmt.Sprint("i", v)})
	s.any = append(s.any, v)
}

func (s *stack) pop() (int, item, any) {
	n := len(s.vals) - 1
	v, it, a := s.vals[n], s.items[n], s.any[n]
	s.vals = s.vals[:n]
	s.items = s.items[:n]
	s.any = s.any[:len(s.any)-1]
	return v, it, a
}

func (s *stack) mark() { s.marks = append(s.marks, len(s.vals)) }
func (s *stack) reset() {
	s.vals = s.vals[:s.marks[len(s.marks)-1]]
	s.marks = s.marks[:len(s.marks)-1]
}
func (s *stack) values() []int { return s.vals }

func locals() {
	var x []int
	var saved [][]int
	for i := range 20 {
		x = append(x, i)
		if i%3 == 2 {
			x = x[:len(x)-1]
		}
		if i%5 == 4 {
			saved = append(saved, x)
			x = x[1:]
		}
	}
	fmt.Println(x, len(x), cap(x) >= len(x), saved)

	y := x
	for len(x) > 2 {
		x = x[:len(x)-1]
	}
	x = append(x, 100)
	fmt.Println(x, y)
	x = x[:len(y)] // up to the capacity
	fmt.Println(x)

	q := []int{1}
	sum := 0
	for i := range 1000 {
		v := q[0]
		q = q[1:]
		sum += v * i
		q = append(q, v+1, v+2)
		if len(q) > 10 {
			q = q[5:]
		}
	}
	fmt.Println(sum, len(q), q)

	b := []byte("a,bc,,def")
	var parts []string
	for len(b) > 0 {
		i := strings.IndexByte(string(b), ',')
		if i < 0 {
			parts = append(parts, string(b))
			break
		}
		parts = append(parts, string(b[:i]))
		b = b[i+1:]
	}
	fmt.Printf("%q\n", parts)

	// The range expression keeps its slice.
	z := []int{1, 2, 3, 4, 5}
	z = z[:4]
	for i, v := range z {
		z = z[1:]
		z = append(z, v*10)
		fmt.Print(i, v, len(z), " ")
	}
	fmt.Println(z)
	for i := 0; i < len(z); i++ {
		z = z[:len(z)-1]
		fmt.Print(z[i], " ")
	}
	fmt.Println(z)
}

func structs() {
	var a []item
	for i := range 5 {
		a = append(a, item{i, "x"})
	}
	p := &a[1]
	b := a
	a = a[:1]
	a = append(a, item{10, "new"}) // stores into the element p points to
	fmt.Println(a, b, *p, p == &a[1])
	it := item{7, "seven"}
	for range 3 {
		a = append(a, it)
		it.id++
	}
	a = append(a, a[0], a[1])
	a = append(a, a[1:3]...)
	fmt.Println(a, b, it)
	c := make([]item, 0, 8)
	for i := range 4 {
		c = append(c, item{i, "c"})
		if i == 1 {
			d := c
			c = append(c, item{-1, "d"})
			fmt.Println(len(c), len(d), d)
			c = c[:2]
		}
	}
	c = c[:6]
	fmt.Println(c)

	var arrs [][2]int
	e := [2]int{1, 2}
	for i := range 4 {
		arrs = append(arrs, e)
		e[0] = i
		if i == 2 {
			arrs = arrs[1:]
		}
	}
	fmt.Println(arrs, e)
}

func fields() {
	s := &stack{}
	for i := range 6 {
		s.push(i)
	}
	s.mark()
	v := s.values()
	cp := *s
	fmt.Println(s.pop())
	fmt.Println(s.pop())
	s.push(70)
	fmt.Println(v, s.vals, cp.vals, len(cp.items), len(s.items), cp.items[5])
	cp.vals = cp.vals[:2]
	fmt.Println(len(s.vals), len(cp.vals))
	s.push(71)
	s.push(72)
	s.reset()
	fmt.Println(s.vals, s.items, s.any)
	t := s
	t.pop()
	fmt.Println(len(s.vals), len(t.vals))
}

func generic[T any](xs []T, n int) []T {
	var st []T
	for i := range n {
		for _, x := range xs {
			st = append(st, x)
		}
		st = st[:len(st)-1]
		if i == 1 {
			keep := st
			st = append(st[1:], xs...)
			st = st[1:]
			_ = keep
		}
	}
	return st
}

func panics() {
	x := []int{1, 2, 3}
	try := func(f func()) {
		defer func() { fmt.Println(recover()) }()
		f()
	}
	try(func() {
		y := make([]int, 2, 3)
		for i := range 4 {
			y = y[:len(y)-1]
			fmt.Print(i, len(y), " ")
		}
	})
	try(func() {
		y := x
		for i := range 5 {
			y = y[i:]
			fmt.Print(i, y, " ")
		}
	})
	try(func() {
		y := x[:1]
		for i := range 5 {
			y = y[:i+1]
			fmt.Print(i, y, " ")
		}
	})
	var n []int
	for range 2 {
		n = n[:0]
		n = n[0:]
	}
	fmt.Println(n == nil, x)
	h, l := 1, 2
	try(func() {
		y := x
		for range 2 {
			y = y[l:h]
		}
	})
}

// uses of the variable inside the operands of its own statement.
func operands() {
	x := []int{3, 1, 2, 4, 5, 6}
	take := func(s []int) int { return len(s) - 1 }
	var held []int
	hold := func(s []int) int { held = s; return 1 }
	for range 2 {
		x = x[:take(x)]
		x = x[hold(x):]
		x = append(x, hold(x))
	}
	fmt.Println(x, held)
	for x[0] > 2 {
		x = x[1:]
	}
	fmt.Println(x)
}

// A slice appended to itself copies the elements it had.
func selfAppend() {
	a := []int{1, 2, 3, 4, 5, 6, 7, 8}
	x := a[:4]
	for range 2 {
		x = x[:len(x)-1]
	}
	x = append(x, x...)
	fmt.Println(x, a)
	b := []byte("abcdefgh")
	y := b[:4]
	for range 2 {
		y = y[:len(y)-1]
	}
	y = append(y, y...)
	fmt.Printf("%s %s\n", y, b)
	var z []item
	for i := range 3 {
		z = append(z, item{i, "z"})
	}
	z = z[:2]
	z = append(z, z...)
	z[0].id = 9
	fmt.Println(z)
}

func main() {
	locals()
	structs()
	fields()
	fmt.Println(generic([]item{{1, "a"}, {2, "b"}, {3, "c"}}, 3))
	fmt.Println(generic([]string{"a", "b", "c"}, 4))
	fmt.Println(generic([][2]int{{1}, {2}, {3}}, 3))
	panics()
	operands()
	selfAppend()
}
