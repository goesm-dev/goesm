package main

import "fmt"

// Growing a slice of structs: the elements move to the larger array only
// while nothing else refers to them.

type node struct {
	n    int
	kids [2]int
}

func (n *node) add(d int) *node { n.n += d; n.kids[1]++; return n }
func (n node) get() int         { return n.n }

func sum(s []node) (t int) {
	for _, n := range s {
		t = (t*7 + n.n + n.kids[1]) % 1000003
	}
	return t
}

func grow() {
	const n = 40
	var s []node
	var ptrs []*node
	var ints []*int
	var arrs [][]int
	var parts [][]node
	for i := range n {
		s = append(s, node{n: i})
		switch i % 6 {
		case 0:
			ptrs = append(ptrs, &s[i])
		case 1:
			ints = append(ints, &s[i/2].n)
		case 2:
			arrs = append(arrs, s[i/2].kids[:])
		case 3:
			parts = append(parts, s[:i/2])
		case 4:
			ptrs = append(ptrs, s[i-1].add(3))
		case 5:
			f := s[0].add
			f(1)
		}
		s[i/3].n += 100
		s[i/4].kids[0]++
	}
	for i, p := range ptrs {
		p.n += 1000 * i
	}
	for _, p := range ints {
		*p *= 2
	}
	for _, a := range arrs {
		a[1] += 5
	}
	for _, p := range parts {
		p[0].n = -p[0].n
		fmt.Print(sum(p), " ")
	}
	fmt.Println(s, sum(s), s[3].get())
}

// The loop reads the array as it was when it began.
func growRanged() {
	s := []node{}
	for i := range 5 {
		s = append(s, node{n: i})
	}
	for i, v := range s {
		s = append(s, v)
		s[4].n += 10
		s[i].kids[0] = v.n
	}
	fmt.Println(s)
	for i := range s {
		s = append(s, node{n: i})
		s[0].n++
	}
	t := s
	s = append(s, node{n: 1}, node{n: 2}, node{n: 3})
	s[0].n = 77
	s = append(s, s[1:4]...)
	s[1].n = 78
	s = append(s, t...)
	s = append(s, nil...)
	fmt.Println(len(s), len(t), s, t)
	a, b := s, s[:0]
	b = append(b, node{n: 5})
	for i := range 100 {
		b = append(b, node{n: i})
		if i%30 == 0 {
			b[0].n = i
			fmt.Print(a[0].n, b[0].n, " ")
		}
	}
	fmt.Println(a[1], b[1])
}

type table struct {
	rows []node
	n    int
}

func (t *table) add(n int) { t.rows = append(t.rows, node{n: n}); t.n++ }

func (t *table) last() *node { return &t.rows[len(t.rows)-1] }

func (t *table) drop() { t.rows = t.rows[:len(t.rows)-1] }

func (t *table) part(i, j int) []node { return t.rows[i:j] }

func growField() {
	t := &table{}
	var ps []*node
	var copies []table
	var parts [][]node
	for i := range 30 {
		t.add(i)
		if i%7 == 0 {
			ps = append(ps, t.last())
		}
		if i%9 == 1 {
			copies = append(copies, *t)
			u := *t
			u.rows[0].n += 1000
			t.n = -t.n
			*t = u
		}
		if i%11 == 3 {
			parts = append(parts, t.part(0, i))
		}
		if i%5 == 4 {
			t.drop()
			t.add(-i)
			t.rows[i/2].n += 7
		}
	}
	for _, p := range ps {
		p.n *= 3
	}
	fmt.Println(t.rows, sum(t.rows), t.n)
	for _, c := range copies {
		c.add(1)
		c.rows[0].n--
		fmt.Print(sum(c.rows), " ")
	}
	for _, p := range parts {
		p[1].n++
		fmt.Print(sum(p), " ")
	}
	fmt.Println(sum(t.rows))
}

func collect[T any](n int, f func(int) T) (out []T, first []*T) {
	for i := range n {
		out = append(out, f(i))
		if i%4 == 0 {
			first = append(first, &out[0])
		}
	}
	return out, first
}

func growGeneric() {
	ns, ps := collect(20, func(i int) node { return node{n: i} })
	for i, p := range ps {
		p.n += 10 * (i + 1)
	}
	is, qs := collect(20, func(i int) int { return i })
	for i, q := range qs {
		*q += i
	}
	as, rs := collect(9, func(i int) [2]int { return [2]int{i, -i} })
	for i, r := range rs {
		r[1] = 50 + i
	}
	fmt.Println(ns, is, as)
}
