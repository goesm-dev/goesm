//go:build go1.21

package main

import "fmt"

// Before Go 1.22 the iterations of a loop share its variables.
func oldRange() {
	src := []big{{a: 1}, {a: 2}, {a: 3}}
	var out []big
	var small []item
	for _, b := range src {
		out = append(out, b)
	}
	for _, it := range []item{{1, "a", 1}, {2, "b", 2}} {
		small = append(small, it)
	}
	out[2].a = 30
	small[1].id = 20
	fmt.Println(out, src, small)
}
