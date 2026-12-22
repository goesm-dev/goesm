// An unsafe pointer to a field that is not a struct goes on to the next field
// of a struct type whose fields nothing else reads (see fieldtables).
package main

import (
	"fmt"
	"unsafe"
)

type shape interface{ area() int }

type rect struct{ w, h int32 }

func (r *rect) area() int { return int(r.w * r.h) }

func main() {
	r := &rect{2, 3}
	*(*int32)(unsafe.Add(unsafe.Pointer(&r.w), unsafe.Offsetof(r.h)))++
	fmt.Println(shape(r).area())
}
