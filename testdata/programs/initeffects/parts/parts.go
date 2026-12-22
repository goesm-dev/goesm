// Package parts has variables nothing uses, whose initializers change the
// exported variables: through function values they pass to other functions,
// through memory that a copy shares, and through methods that fmt calls.
package parts

import (
	"bytes"
	"errors"
	"fmt"
	"iter"
	"log"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

type item struct {
	name string
	n    int
	next *item
}

var (
	Trace   []string
	Numbers = []int{5, 3, 9, 1}
	Spare   = make([]int, 0, 4)
	Table   = map[string]int{"a": 1}
	Counter int
	Once    int
	Log     bytes.Buffer
	Zone    = new(time.Location)

	items = []*item{{name: "x"}, {name: "y"}, {name: "z"}}
	byKey = map[string]*item{"x": items[0], "z": items[2]}
	once  sync.Once
)

// Items formats what the initializers did to items.
func Items() string {
	var b strings.Builder
	for _, it := range items {
		fmt.Fprintf(&b, "%s=%d ", it.name, it.n)
	}
	return b.String()
}

func note(s string) bool {
	Trace = append(Trace, s)
	return true
}

// Function values that are called by what they are passed to.

func call(f func()) bool                    { f(); return true }
func callLater(f func()) bool               { return call(f) }
func with(f func(*item), it *item) bool     { f(it); return true }
func pass(f func(func()), g func()) bool    { f(g); return true }
func each(f func(*item), its ...*item) bool { return eachOf(f, its) }
func eachOf(f func(*item), its []*item) bool {
	for _, it := range its {
		f(it)
	}
	return true
}
func pick(b bool, f, g func()) bool {
	if b {
		f = g
	}
	f()
	return true
}
func bump(it *item) { it.n++ }

type hook func()

func (h *hook) set(f func()) { *h = f }
func (h hook) run()          { h() }

func reset(h hook) bool {
	h.set(func() { note("set through a method") })
	h()
	return true
}
func swap(f func()) bool {
	p := &f
	*p = func() { note("set through a pointer") }
	f()
	return true
}

func named()          { note("named") }
func (it *item) hit() { it.n += 10 }

var _u1 = call(func() { note("literal") })
var _u2 = callLater(named)
var _u3 = with(bump, items[0])
var _u4 = with(func(it *item) { it.next = &item{name: "n"}; it.n += 2 }, items[1])
var _u5 = pass(func(g func()) { g() }, func() { note("passed on") })
var _u6 = each(bump, items[1], items[2])
var _u7 = pick(true, func() {}, func() { note("reassigned parameter") })
var _u8 = call(items[2].hit)
var _u9 = func() bool {
	n := 0
	call(func() { n++ })
	if n == 1 {
		Counter++
	}
	return true
}()
var _u10 = call((func())(named))
var _u11 = call(func() { call(func() { call(func() { note("nested") }) }) })
var _u12 = call(func() { defer note("deferred") })

var _ua = reset(func() {})
var _ub = swap(func() {})
var _uc = func() bool {
	f := func() {}
	p := &f
	*p = func() { note("set a local through a pointer") }
	f()
	return true
}()
var _ud = func() bool { hook(func() { note("method of a function") }).run(); return true }()

// Iterators.

func seq(its []*item) iter.Seq[*item] {
	return func(yield func(*item) bool) {
		note("sequence starts")
		for _, it := range its {
			if !yield(it) {
				return
			}
		}
	}
}
func drain(s iter.Seq[*item]) int {
	n := 0
	for it := range s {
		it.n += 100
		n++
	}
	return n
}

var _u13 = drain(seq(items[:1]))
var _u14 = slices.Collect(seq(items[1:2]))
var _u15 = drain(slices.Values(items[2:]))
var _u16 = slices.IndexFunc(items, func(it *item) bool { it.n++; return false })

// Memory shared with a copy, a slice's spare capacity, and elements sorted
// in place.

var _u17 = func() bool {
	c := slices.Clone(items)
	c[0].n += 1000
	d := slices.Concat(items[1:2], items[2:])
	d[0].n += 1000
	m := maps.Clone(byKey)
	m["z"].n += 1000
	e := slices.Collect(maps.Values(byKey))
	for _, it := range e {
		it.n += 1000
	}
	return true
}()
var _u18 = func() bool { slices.Sort(Numbers); return true }()
var _u19 = append(Spare, 7, 8)
var _u20 = append(Spare[:2:3], 9)
var _u21 = func() bool { s := Numbers[1:]; sort.Slice(s, func(i, j int) bool { return s[i] > s[j] }); return true }()
var _u22 = func() bool {
	put := func(k string, v int) { Table[k] = v }
	for i, k := range []string{"b", "c"} {
		put(k, i)
	}
	return true
}()
var _u23 = strings.Map(func(r rune) rune { Counter += 10; return r }, "ab")
var _u24 = strings.FieldsFunc("a b", func(r rune) bool { Counter += 100; return r == ' ' })

// Methods that fmt calls, and errors that wrap others.

type loud string

func (l loud) String() string { note("String of " + string(l)); return string(l) }

type loudError struct{}

func (loudError) Error() string { note("Error"); return "loud" }

var errPlain = errors.New("plain")
var errLoud error = loudError{}
var errNow = errPlain

var _u25 = fmt.Sprintf("%v", loud("a"))
var _u26 = fmt.Errorf("wrapped: %w", errLoud)
var _u27 = fmt.Sprint(errNow, 1)
var _u28 = func() bool { errNow = errLoud; return fmt.Errorf("again: %w", errNow) != nil }()

// Loggers and once.

var _u29 = func() bool { l := log.New(&Log, "log: ", 0); l.Print("written"); return true }()
var _u30 = func() bool { once.Do(func() { Once++ }); once.Do(func() { Once++ }); return true }()
var _u31 = func() bool { *Zone = *time.FixedZone("Test", 3600); return true }()
var _u32 = func() bool { time.Local = time.FixedZone("Here", 7200); return true }()

// Addresses of variables without pointers in them, and of ones that share
// memory with others.

var (
	Total = 5
	Size  = struct{ w, h int }{1, 2}
	Grid  = [4]int{1, 2, 3, 4}
	Start = time.Unix(100, 0).UTC()
	first = holder{it: items[0]}
	last  = holder{it: items[2]}
)

type holder struct {
	it *item
	n  int
}

func (h *holder) hit() bool  { h.it.n += 10000; return true }
func add(p *int) bool        { *p += 10; return true }
func fill(s []int) bool      { s[0] = 7; return true }
func zero(t *time.Time) bool { *t = time.Time{}; return true }
func hold(h *holder) bool    { h.it.n += 20000; return true }
func through(p **item) bool  { (*p).n += 40000; return true }
func locals(n int, a [2]int) bool {
	p, q := &n, a[:]
	*p, q[0] = 1, 1
	return true
}

func total() *int { return &Total }
func grid() []int { return Grid[3:] }

var _u33 = add(&Total)
var _u34 = add(&Size.h)
var _u35 = add(&Grid[1])
var _u36 = fill(Grid[2:])
var _u37 = zero(&Start)
var _u38 = first.hit()
var _u39 = hold(&first)
var _u40 = through(&last.it)
var _u41 = func() bool { p := &Total; *p *= 2; return true }()
var _u42 = func() bool { it := items[1]; p := &it; (*p).n += 10000; return true }()
var _u43 = locals(1, [2]int{})
var _u44 = func() bool { *total() += 1000; grid()[0] = 8; return true }()
var _u45 = func() bool { var v any = &Total; *v.(*int) += 2000; return true }()

// The Location of a time.Time, written through a type parameter.

func zeroOf[T any](p *T) bool               { var z T; *p = z; return true }
func resetAll[T any](ps ...*T) bool         { return zeroOf(ps[0]) }
func locationOf(t time.Time) *time.Location { return t.Location() }

var (
	Zones = []*time.Location{time.FixedZone("A", 5400), time.FixedZone("B", 5400), time.FixedZone("C", 5400), time.FixedZone("D", 5400)}
	zoneA = time.FixedZone("E", 5400)
	ZoneE = zoneA
	zoned = time.Unix(0, 0).In(Zones[2])
)

var _u46 = zeroOf(Zones[0])
var _u47 = resetAll(Zones[1], Zones[1])
var _u48 = zeroOf(zoned.Location())
var _u49 = zeroOf(locationOf(time.Unix(0, 0).In(Zones[3])))
var _u50 = zeroOf(zoneA)

// A function that a call returns next to other results.

func pair() (func(), int)                      { return func() { note("returned with a number") }, 1 }
func withPair(f func(func(), int)) bool        { f(pair()); return true }
func twice(f func(func(), int), g func()) bool { f(g, 2); return true }

var _u51 = withPair(func(g func(), n int) { g() })
var _u52 = twice(func(g func(), n int) { g() }, func() { note("passed with a number") })

// Locations that others hold too.

var _u53 = func() bool { z, _ := time.LoadLocation("UTC"); *z = *time.FixedZone("Changed", 0); return true }()
var _u54 = zeroOf(time.FixedZone("", 18000))
var _u55 = func() bool { *time.FixedZone("", 21600) = *time.FixedZone("Six", 21600); return true }()

// Function values that a callback gets as elements of a slice, or with the
// type of a type parameter.

func withAll(f func([]func()), gs []func()) bool { f(gs); return true }
func withFunc[F any](f func(F), g F) bool        { f(g); return true }
func withResults[F any](f func(F, int), g func() (F, int)) bool {
	f(g())
	return true
}
func inside[F any](run func(func(func(F))), g F) bool {
	run(func(k func(F)) { k(g) })
	return true
}

var _u56 = withAll(func(gs []func()) { gs[0]() }, []func(){func() { note("element") }})
var _u57 = withFunc(func(g func()) { g() }, func() { note("type parameter") })
var _u58 = withResults(func(g func(), n int) { g() }, func() (func(), int) { return func() { note("result") }, 1 })
var _u59 = inside(func(r func(func(func()))) { r(func(h func()) { h() }) }, func() { note("inside") })
