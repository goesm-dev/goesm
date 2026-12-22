// Functions that return function literals calling what the function was
// passed: whether a call of the literal waits depends on the call that made
// it.
package main

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

func wait(s string) string {
	c := make(chan string)
	time.AfterFunc(time.Millisecond, func() { c <- s })
	return <-c
}

var (
	table  = sync.OnceValue(func() []int { return []int{1, 2, 3} })
	remote = sync.OnceValue(func() []int { return []int{len(wait("remote"))} })

	setup  = sync.OnceFunc(func() { total++ })
	dial   = sync.OnceFunc(func() { wait("dial"); total += 10 })
	config = sync.OnceValues(func() (string, error) { return "config", errors.New("no file") })
	load   = sync.OnceValues(func() (string, error) { return wait("load"), nil })
	total  int
)

func sum() (n int) {
	for _, v := range table() {
		n += v
	}
	return n
}

func first() int { return remote()[0] }

func prepare() int { setup(); setup(); return total }
func connect() int { dial(); dial(); return total }

func settings() string {
	s, err := config()
	return fmt.Sprint(s, ": ", err)
}

func fetch() string {
	s, err := load()
	return fmt.Sprint(s, " ", err)
}

// A handler and its middlewares.
type handler func(req string) string

func logged(next handler) handler {
	return func(req string) string { return "[" + next(req) + "]" }
}

func upper(next handler) handler {
	return func(req string) string { return strings.ToUpper(next(req)) }
}

// both makes its handlers with others.
func both(h handler) handler { return logged(upper(h)) }

func echo(req string) string { return req }
func ask(req string) string  { return wait(req + "?") }

func serve(req string) string { return both(echo)(req) }

func forward(req string) string {
	h := upper(ask)
	h = logged(h)
	return h(req)
}

// lazy returns a closure of sync.OnceValue, made by a function of its own.
func lazy[T any](get func() T) func() T {
	v := sync.OnceValue(get)
	return func() T { return v() }
}

var (
	size = lazy(func() int { return 42 })
	ping = lazy(func() string { return wait("pong") })
)

func area() int    { return size() * size() }
func pong() string { return ping() + ping() }

// A counter of a generic type wraps functions too.
type counter[T any] struct{ n int }

func (c *counter[T]) count(f func(T) T) func(T) T {
	return func(v T) T { c.n++; return f(v) }
}

func double(n int) int {
	var c counter[int]
	f := c.count(func(n int) int { return 2 * n })
	return f(f(n)) + c.n
}

func slowly(s string) string {
	var c counter[string]
	return c.count(wait)(s) + fmt.Sprint(c.n)
}

// lines returns a function reading from what lines is passed.
func lines(r io.Reader) func() string {
	return func() string {
		b := make([]byte, 4)
		n, err := r.Read(b)
		return fmt.Sprintf("%q %v", b[:n], err)
	}
}

type slowReader struct{ r io.Reader }

func (s slowReader) Read(p []byte) (int, error) { wait(""); return s.r.Read(p) }

func head(s string) string     { return lines(strings.NewReader(s))() }
func slowHead(s string) string { return lines(slowReader{strings.NewReader(s)})() }

// remember keeps the closure it returned last: the caller gets one of an
// earlier call.
var kept = handler(echo)

func remember(h handler) handler {
	old := kept
	kept = func(req string) string { return h(req) + "." }
	return old
}

func later(req string) string {
	remember(ask)
	return remember(echo)(req)
}

// again nils its parameter after the call.
func again(f func() string) func() string {
	s := ""
	return func() string {
		if f != nil {
			s = f()
			f = nil
		}
		return s
	}
}

func cached() string {
	f := again(func() string { return "cached" })
	return f() + f()
}

func main() {
	fmt.Println(sum(), first(), first(), prepare(), connect(), settings(), fetch(), fetch())
	fmt.Println(serve("a"), forward("b"), area(), pong(), double(3), slowly("s"))
	fmt.Println(head("hello"), slowHead("hello"), later("c"), cached(), again(func() string { return wait("again") })())
	// Two goroutines that find the function running wait for it.
	once := sync.OnceValue(func() string { return wait("once") })
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { fmt.Println(once()) })
	}
	wg.Wait()
}
