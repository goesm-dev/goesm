// Command structmoves checks the uses of struct and array variables that
// goesm does not copy: the last use of a variable, range variables that the
// loop holds in locals, and the elements of a slice that grows. Every value must stay what it was when it was
// copied in Go.
package main

import "fmt"

type item struct {
	id    int
	name  string
	price float64
}

func (it item) String() string { return fmt.Sprint(it.id, "/", it.name, "/", it.price) }

type big struct {
	a, b, c, d, e, f, g, h, i int
	in                        item
}

type tagged struct {
	item
	tags [2]string
}

type pair struct {
	k string
	v item
}

func items(n int) []item {
	var s []item
	for i := range n {
		s = append(s, item{i, "n" + string(rune('a'+i%26)), float64(i) / 2})
	}
	return s
}

func ranges() {
	src := items(6)
	var kept []item
	for _, it := range src {
		if it.id%2 == 0 {
			kept = append(kept, it)
		}
	}
	kept[0].name = "changed"
	src[2].name = "source"
	fmt.Println(src, kept)

	// The variable is the element as it was when the iteration began.
	var before []item
	for i, it := range src {
		src[i].id = -it.id
		src[i].name += "!"
		before = append(before, it)
	}
	fmt.Println(src, before)

	byID := map[int]item{}
	var ps []pair
	var boxes []any
	ch := make(chan item, len(src))
	for _, it := range src {
		byID[it.id] = it
		ps = append(ps, pair{it.name, it})
		boxes = append(boxes, it)
		ch <- it
	}
	for i := range src {
		src[i] = item{}
	}
	close(ch)
	for it := range ch {
		fmt.Print(it, " ")
	}
	fmt.Println(len(byID), byID[-3], ps, boxes)

	// Twice, assigned, in a nested loop, in a function literal.
	var twice []item
	var fs []func() item
	for _, it := range kept {
		twice = append(twice, it, it)
		for range 2 {
			twice = append(twice, it)
		}
		x := it
		x.id += 100
		twice = append(twice, x)
		fs = append(fs, func() item { return it })
	}
	twice[0].id, twice[3].id = 7, 8
	for _, f := range fs {
		a := f()
		a.name = "copy"
		fmt.Print(f(), a, " ")
	}
	fmt.Println(twice)
	fmt.Println(find(kept, 2), find(kept, 3))
	for k, it := range map[string]item{"one": {1, "x", 2}} {
		kept = append(kept, it)
		it.name = k
		kept = append(kept, it)
	}
	fmt.Println(kept, total(kept))
	for _, e := range []struct{}{{}, {}} {
		boxes = append(boxes[:0], e)
	}
	fmt.Println(boxes)
}

func find(s []item, id int) item {
	for _, it := range s {
		if it.id == id {
			return it
		}
	}
	return item{name: "none"}
}

func cost(it item) float64 { it.price *= 2; return it.price }

func total(s []item) (t float64) {
	for _, it := range s {
		if it.id > 0 {
			t += cost(it)
		}
	}
	return t
}

func lastUses() {
	var out []big
	var arrs [][3]int
	var kept []*big
	for i := range 4 {
		var b big
		b.a = i
		b.in.name = "in"
		arr := [3]int{i}
		arr[1] = i * i
		if i == 2 {
			b.i = 9
			out = append(out, b) // not the last use
			b.in.name = "changed"
		}
		out = append(out, b)
		arrs = append(arrs, arr)
	}
	out[0].in.name = "first"
	arrs[0][2] = 5
	fmt.Println(out, arrs, len(kept))

	// Declared outside the loop of the use.
	var acc big
	accs := out[:0:0]
	for i := range 3 {
		acc.b += i
		accs = append(accs, acc)
	}
	fmt.Println(accs)

	// The statement writes the variable after reading it.
	v := big{a: 1}
	v.a, accs = 2, append(accs, v)
	fmt.Println(accs[3].a)
	w := big{a: 3}
	w, accs = big{a: 4}, append(accs, w)
	fmt.Println(accs[4].a)

	// A pointer reaches the variable, or a function literal.
	for i := range 2 {
		b := big{a: i}
		p := &b
		kept = append(kept, p)
		c := big{b: i}
		inc := func() { c.b++ }
		accs = append(accs, b, c)
		p.a += 10
		inc()
	}
	fmt.Println(accs[5:], kept[0].a, kept[1].a)

	// Loops around the use through their parts.
	n := 0
	for b := (big{}); n < 3; b.a++ {
		n++
		accs = append(accs[:n], b)
	}
	fmt.Println(accs[1].a, accs[2].a, accs[3].a)
	t := tagged{item{1, "t", 0}, [2]string{"a", "b"}}
	list := []tagged{t}
	for _, e := range list {
		list = append(list, e)
		list[0].tags[0] = "z"
		e.tags[1] = "y"
		list = append(list, e)
	}
	fmt.Println(list)

	// Moved into several kinds of places.
	a1, a2, a3, a4 := big{a: 1}, big{a: 2}, big{a: 3}, big{a: 4}
	m := map[string]big{}
	m["k"] = a1
	hold := struct {
		b big
		x any
	}{a2, a3}
	y := a4
	y.a++
	e := m["k"]
	e.a = 50
	fmt.Println(m["k"].a, hold.b.a, hold.x.(big).a, y.a, e.a)
	hold.b.a = 7
	z := hold
	z.b.a = 8
	fmt.Println(hold.b.a, z.b.a, param(z))
}

func param(p struct {
	b big
	x any
}) int {
	q := []struct {
		b big
		x any
	}{p}
	q[0].b.a = 99
	s := keep(q[0].b)
	return s[0].a + q[0].b.a
}

func keep(b big) []big {
	s := []big{b} // a parameter may be the caller's value
	s[0].a++
	return s
}

func retry(n int) (out []big) {
	b := big{}
again:
	b.a++
	if b.a < n {
		out = append(out, b)
		goto again
	}
	return append(out, b)
}

type source struct {
	m map[string]big
	a any
	s []big
	p *big
	v [2]big
}

func (s *source) two() (big, error) { return s.v[1], nil }

func (s *source) named() (b big, err error) {
	b = s.v[1]
	return
}

// Variables whose values come from elsewhere.
func sources() {
	src := &source{map[string]big{"k": {a: 1}}, big{a: 2}, []big{{a: 3}}, &big{a: 4}, [2]big{{a: 5}, {a: 6}}}
	ch := make(chan big, 2)
	ch <- src.s[0]
	ch <- src.s[0]
	var out []*[1]big
	add := func(b big) {
		x := b
		out = append(out, &[1]big{x})
	}
	v1, ok1 := src.m["k"]
	out = append(out, &[1]big{v1})
	v2, ok2 := src.a.(big)
	out = append(out, &[1]big{v2})
	v3, ok3 := <-ch
	out = append(out, &[1]big{v3})
	v4, err := src.two()
	out = append(out, &[1]big{v4})
	v5, _ := src.named()
	out = append(out, &[1]big{v5})
	v6 := *src.p
	out = append(out, &[1]big{v6})
	v7 := src.v[0]
	out = append(out, &[1]big{v7})
	v8 := src.v
	arrs := [][2]big{v8}
	var v9 big
	v9, _ = src.two()
	out = append(out, &[1]big{v9})
	var v10 any = src.s[0]
	switch v := v10.(type) {
	case big:
		out = append(out, &[1]big{v})
	}
	if v := src.s[0]; v.a > 0 {
		out = append(out, &[1]big{v})
	}
	for v := range ch {
		out = append(out, &[1]big{v})
		break
	}
	for v := range func(yield func(big) bool) { _ = yield(src.v[0]) && yield(src.s[0]) } {
		out = append(out, &[1]big{v})
	}
	add(src.v[1])
	for i, p := range out {
		p[0].a += 100 * i
		p[0].in.id = i
	}
	arrs[0][0].a = -1
	for _, p := range out {
		fmt.Print(p[0].a, " ")
	}
	fmt.Println(ok1, ok2, ok3, err, src.m, src.a, src.s, *src.p, src.v, v10)
}

func main() {
	ranges()
	lastUses()
	sources()
	oldRange()
	grow()
	growRanged()
	growField()
	growGeneric()
	fmt.Println(len(retry(3)), retry(3)[0].a, retry(3)[2].a)
}
