// Command mapkeys checks maps with keys of every kind: goesm turns a key into
// a JavaScript value that is equal for equal keys only, a number for two small
// integers and a string for most other structs and arrays. For each pair of
// a set of values it prints whether one finds the other.
package main

import (
	"fmt"
	"math"
	"sort"
)

type point struct{ x, y int }

type mixed struct {
	a int8
	b string
	c string
	d bool
}

type nested struct {
	p point
	s string
	_ int
	f float64
}

type named struct{ name string }

type wrap struct{ v any }

type tagged struct {
	id  uint32
	tag string
}

type names struct{ first, last string }

type wide struct{ a, b uint64 }

type refs struct {
	p *int
	q any
}

// check enters each value in a map alone and looks the others up in it, then
// counts the distinct ones.
func check[K comparable](what string, ks []K) {
	fmt.Print(what, ":")
	for _, k := range ks {
		m := map[K]int{k: 1}
		for _, l := range ks {
			_, ok := m[l]
			if ok != (k == l) {
				fmt.Print(" WRONG")
			}
			if ok {
				fmt.Print("1")
			} else {
				fmt.Print("0")
			}
		}
		fmt.Print(" ")
	}
	m := map[K]int{}
	for i, k := range ks {
		m[k] += i
	}
	n := len(m)
	for _, k := range ks {
		delete(m, k)
	}
	fmt.Println(n, len(m))
}

type color int
type label string

func main() {
	nan, zero := math.NaN(), 0.0
	big := 1 << 25
	check("points", []point{{0, 0}, {0, 1}, {1, 0}, {-1, 0}, {0, -1}, {big, 0}, {big - 1, 0}, {-big, 0}, {-big - 1, 0}, {0, big}, {1, -big}, {1 << 50, 3}, {3, 1 << 50}, {0, 0}})
	check("arrays", [][2]int{{0, 0}, {0, 1}, {1, 0}, {big, -big}, {-big, big}, {12, 3}, {1, 23}})
	check("three", [][3]int{{1, 2, 3}, {12, 3, 0}, {1, 23, 0}, {1, 2, 3}})
	check("digests", [][4]byte{{}, {0, 0, 0, 1}, {1}, {255, 255, 255, 255}, {1}})
	check("no elements", [][0]int{{}, {}})
	check("strings", [][2]string{{"", ""}, {"a", ""}, {"", "a"}, {"1:a", "b"}, {"a1", ":b"}, {"a", "1:b"}, {"\x00", "\x00"}, {"a", ""}})
	check("mixed", []mixed{{1, "a", "b", true}, {1, "ab", "", true}, {1, "", "ab", true}, {1, "a", "b", false}, {-1, "a", "b", true}, {1, "1:", "", true}, {1, "a", "b", true}})
	check("nested", []nested{{point{1, 2}, "s", 0, 0}, {point{1, 2}, "s", 0, -zero}, {point{1, 2}, "s", 0, nan}, {point{2, 1}, "s", 0, 1.5}, {point{1, 2}, "s", 0, math.Inf(1)}})
	check("named", []named{{""}, {"a"}, {"\x00a"}, {"a"}})
	check("tagged", []tagged{{1, "2"}, {12, ""}, {1, ",2"}, {1, "2"}, {math.MaxUint32, "2"}})
	check("names", []names{{"a", "b"}, {"ab", ""}, {"", "ab"}, {"1:a", "b"}, {"a", "b"}})
	check("wide", []wide{{0, 0}, {math.MaxUint64, 0}, {0, math.MaxUint64}, {1, 11}, {11, 1}, {0, 0}})
	check("floats", []float64{0, math.Copysign(0, -1), 1, 1.5, nan, math.Inf(1), math.Inf(-1), 1e300})
	check("float32s", []float32{0, 0.1, float32(nan), 1})
	check("complex", []complex128{0, 1, 1i, complex(nan, 0), complex(0, math.Copysign(0, -1)), complex(1, 11), complex(11, 1)})
	check("bools", []bool{true, false, true})
	check("struct{}", []struct{}{{}, {}})

	i, j := 1, 1
	check("pointers", []*int{nil, &i, &j, &i})
	check("refs", []refs{{&i, 1}, {&j, 1}, {nil, nil}, {&i, int8(1)}, {&i, &j}, {&i, 1}})
	c, d := make(chan int), make(chan int)
	check("channels", []chan int{nil, c, d, c})

	vals := []any{nil, 0, 1, -1, "", "1", "a", "\x00", "\x00a", "\x00<", "nil,", true, false, "true", color(1), label("a"), label("1"), 1.0, 1.5, 0.0,
		math.Copysign(0, -1), nan, int8(1), int64(1), uint64(1), uint(1), uint8(1), 'a', point{1, 1}, point{1, 2}, &i, &j, c, d, [2]int{1, 1}, [2]any{1, "a"},
		[2]any{"a", 1}, wrap{1}, wrap{"1"}, wrap{point{1, 1}}, struct{}{}, complex64(1), complex128(1), (*int)(nil), (*point)(nil), named{"a"}, "a"}
	check("any", vals)
	var wraps []wrap
	for _, v := range vals {
		wraps = append(wraps, wrap{v})
	}
	check("wrap", wraps)

	// The keys of a map are copies, and a lookup makes none.
	p := point{1, 2}
	m := map[point]string{p: "a"}
	p.x = 5
	m[p] = "b"
	p.y = 6
	for k := range m {
		k.x = 100
	}
	fmt.Println(m, m[point{1, 2}], m[point{5, 2}], m[p] == "")
	arr := [2]int{1, 2}
	am := map[[2]int]int{arr: 1}
	arr[0] = 9
	am[arr]++
	am[[2]int{1, 2}]++
	fmt.Println(am)

	// The key a map keeps: gc replaces an equal one.
	fm := map[float64]string{0: "+0"}
	fm[math.Copysign(0, -1)] = "-0"
	for k := range fm {
		fmt.Println(len(fm), math.Signbit(k))
	}

	for _, f := range []func(){
		func() { _ = map[any]int{[]int{1}: 1} },
		func() { _ = map[any]int{1: 1}[map[string]int{}] },
		func() { _ = map[wrap]int{{1}: 1}[wrap{func() {}}] },
		func() { delete(map[any]int{1: 1}, any([1][]int{})) },
		func() { _ = map[any]int{1: 1}[struct{ v []int }{}] },
	} {
		func() {
			defer func() { fmt.Println(recover()) }()
			f()
		}()
	}

	// Ranges over keys alone.
	sum := 0
	for k := range map[int]bool{1: true, 2: true, 3: false} {
		sum += k
	}
	var nilMap map[string]int
	for range nilMap {
		sum++
	}
	for k := range nilMap {
		sum += len(k)
	}
	shrinking := map[int]int{1: 1, 2: 2, 3: 3, 4: 4}
	n := 0
	for k := range shrinking {
		n++
		for l := range shrinking {
			if l != k {
				delete(shrinking, l)
			}
		}
	}
	var got []string
	for k := range map[color]int{1: 1, 2: 1} {
		got = append(got, fmt.Sprint(k))
	}
	for k := range map[*int]int{&i: 1} {
		*k = 7
	}
	sort.Strings(got)
	fmt.Println(sum, n, len(shrinking), got, i)
}
