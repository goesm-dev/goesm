// reflect.DeepEqual follows the pointers in the fields of values, exported or
// not (see fieldtables).
package main

import (
	"fmt"
	"reflect"
)

type tree struct {
	left, right *tree
	val         *val
	any         any
}
type val struct{ in inVal }
type inVal struct{ n int }
type inAny struct{ p *behind }
type behind struct{ s string }

func build(n int, s string) *tree {
	return &tree{left: &tree{val: &val{inVal{n}}}, any: inAny{&behind{s}}}
}

func main() {
	fmt.Println(reflect.DeepEqual(build(1, "a"), build(1, "a")), reflect.DeepEqual(build(1, "a"), build(2, "a")), reflect.DeepEqual(build(1, "a"), build(1, "b")))
}
