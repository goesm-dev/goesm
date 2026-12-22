// Package atinit waits while the program initializes, in function literals
// that follow functions nothing calls.
package atinit

import "fmt"

func unused() { fmt.Println("unused") }

// Known passes run the only function it calls.
var Known = func() (s string) {
	c := newChan("known")
	run(func() { s = <-c })
	return s
}()

func run(f func()) { f() }

func unusedToo() { fmt.Println("unused too") }

var steps = map[string]func(){"print": func() { fmt.Println("step") }}

// Unknown passes runAny a function that waits and one from a map.
var Unknown = func() (s string) {
	c := newChan("unknown")
	runAny(func() { s = <-c })
	runAny(steps["print"])
	return s
}()

func runAny(f func()) { f() }

// Late is set by init.
var Late string

func init() {
	c := newChan("init")
	func() { runAny(func() { Late = <-c }) }()
}

func newChan(s string) chan string {
	c := make(chan string)
	go func() { c <- s }()
	return c
}
