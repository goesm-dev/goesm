// Package hooks is reached only through //go:linkname.
package hooks

import (
	"fmt"
	"strings"
	_ "unsafe"
)

var calls []string

func init() {
	calls = append(calls, "init")
}

// Before rewrites its caller's argument.
func Before(name string, n *int) string {
	calls = append(calls, "before "+name)
	*n += len(calls)
	return strings.ToUpper(name)
}

func after(name string) {
	calls = append(calls, "after "+name)
}

// waiter returns a function that waits, as only its body says.
func waiter(name string) func() string {
	return func() string {
		c := make(chan string, 1)
		c <- "waited for " + name
		return <-c
	}
}

//go:linkname pushed main.pushed
func pushed(x int) int

func Greet() string {
	return fmt.Sprintf("%s; pushed(4)=%d", strings.Join(calls, ", "), pushed(4))
}

type parcel struct{ V interface{ Content() } }

func show(p *parcel) { fmt.Println(p.V) }
