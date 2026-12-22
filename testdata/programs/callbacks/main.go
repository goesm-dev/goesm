// Functions that wait, given to code that only calls them in ways the
// compiler follows: the calls of other functions of the same types do not
// wait because of them, and the calls that reach them do.
package main

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"time"
)

var ch = make(chan string, 1)

func wait(s string) string { ch <- s; return <-ch }

// cleanup calls functions the compiler does not know one by one. None of
// those that wait is among them.
func cleanup(undo []func()) {
	for i := len(undo) - 1; i >= 0; i-- {
		undo[i]()
	}
}

// A task's exported fields are read by name only.
type task struct {
	Name string
	Run  func()
}

func (t *task) start() { t.Run() }

// plan and slowPlan return one function each that waits and one that does
// not.
func plan(s string) (now, later func() string) {
	return func() string { return s + " now" }, func() string { return wait(s + " later") }
}

func quick(s string) string {
	now, _ := plan(s)
	return now()
}

func slow(s string) string {
	_, later := plan(s)
	return later()
}

// prefix(p)(s) calls the function that a call returns.
func prefix(p string) func(string) string {
	return func(s string) string { return p + s }
}

func waiting(p string) func(string) string {
	return func(s string) string { return wait(p + s) }
}

func title(s string) string { return prefix("* ")(s) }
func delay(s string) string { return waiting("~ ")(s) }

// words ranges over sequences that a variable and a call give.
func words(s string) (n int) {
	fields := strings.FieldsSeq(s)
	for range fields {
		n++
	}
	for range strings.SplitSeq(s, "a") {
		n++
	}
	return n
}

// run gets a function that waits from a call, and others through the
// function value in runner.
func run(f func()) { f() }

var runners = []func(func()){run}

// An event's handler is read by reflection too.
type event struct{ Handle func() string }

func fire(v any) string {
	return v.(reflect.Value).Field(0).Interface().(func() string)()
}

// last is assigned by a range clause.
func last(fs []func() string) string {
	var f func() string
	for _, f = range fs {
	}
	return f()
}

type clock struct{ done sync.WaitGroup }

func (c *clock) tick() { wait("tick"); c.done.Done() }

func main() {
	var c clock
	c.done.Add(3)
	time.AfterFunc(time.Millisecond, func() { wait("timer"); c.done.Done() })
	time.AfterFunc(time.Millisecond, c.tick)
	stopped := time.AfterFunc(time.Hour, func() { wait("never") })
	again := time.AfterFunc(time.Hour, func() { wait("again"); c.done.Done() })
	fmt.Println(stopped.Stop(), stopped.Stop(), again.Reset(time.Millisecond))
	c.done.Wait()

	var log []string
	add := func(s string) func() { return func() { log = append(log, s) } }
	cleanup([]func(){add("first"), add("second")})
	(&task{"slow", func() { log = append(log, wait("task")) }}).start()
	fmt.Println(strings.Join(log, " "), quick("a"), slow("b"), title("c"), delay("d"), words("a b a"))

	run(func() { log = append(log, wait("run")) })
	runners[0](add("runner"))
	e := event{func() string { return wait("event") }}
	fmt.Println(log[len(log)-2:], fire(reflect.ValueOf(e)))
	fmt.Println(last([]func() string{func() string { return "x" }, func() string { return wait("y") }}))
}
