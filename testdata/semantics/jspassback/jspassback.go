// Package jspassback is called from JavaScript (test/js/poc.test.mjs),
// which passes values Go gave it back to Go. Each function and method below
// takes such a value in another way, and no Go code passes one that waits.
package jspassback

import (
	"fmt"
	"io"
	"time"

	"example.com/sem/jspassback/handles"
)

type slowReader struct{ s string }

// Read waits.
func (r *slowReader) Read(p []byte) (int, error) {
	time.Sleep(time.Millisecond)
	return copy(p, r.s), io.EOF
}

// NewSlow returns a reader whose Read waits.
func NewSlow(s string) io.Reader { return &slowReader{s} }

// ReadAll reads r, which only JavaScript passes: no Go code calls it.
func ReadAll(r io.Reader) string {
	b := make([]byte, 16)
	n, _ := r.Read(b)
	return string(b[:n])
}

var later = func() string {
	time.Sleep(time.Millisecond)
	return "later"
}

// Later returns a function that waits, which Go stores nowhere else.
func Later() func() string { return later }

// Box is a handle whose method takes a function.
type Box struct{ calls int }

// NewBox returns a Box.
func NewBox() *Box { return &Box{} }

// Call calls f, which JavaScript may pass back from Later.
func (b *Box) Call(f func() string) string {
	b.calls++
	return f() + "!"
}

// Doer is an interface that JavaScript passes values for.
type Doer interface{ Do() string }

type slowDoer struct{ s string }

// Do waits.
func (d *slowDoer) Do() string {
	time.Sleep(time.Millisecond)
	return d.s
}

// NewDoer returns a Doer whose Do waits.
func NewDoer(s string) Doer { return &slowDoer{s} }

// DoField takes a Doer in a struct type without a name.
func DoField(x struct{ D Doer }) string { return x.D.Do() + "!" }

// CallField takes a function in a struct type without a name.
func CallField(x struct{ F func() string }) string { return x.F() + "!" }

// Nested holds Doers that are several types away from it.
type Nested struct {
	M map[string][]*struct{ D Doer }
}

// DoNested takes a Doer deep inside its argument.
func DoNested(x Nested) string { return x.M["a"][0].D.Do() + "!" }

// DoResult uses the result of a JavaScript function.
func DoResult(get func() struct{ D Doer }) string {
	x := get()
	return x.D.Do() + get().D.Do() + "!"
}

// Hook returns a function that JavaScript calls.
func Hook() func(struct{ D Doer }) string {
	return func(x struct{ D Doer }) string { return x.D.Do() + "!" }
}

// Options is a struct that JavaScript makes, with a method.
type Options struct{ OnDone func() string }

// Run calls a function of its receiver.
func (o Options) Run() string { return o.OnDone() + "!" }

// Waiter is a handle that no Go code converts to a Doer.
type Waiter struct{ s string }

// NewWaiter returns a Waiter.
func NewWaiter(s string) *Waiter { return &Waiter{s} }

// Do waits.
func (w *Waiter) Do() string {
	time.Sleep(time.Millisecond)
	return w.s
}

// DoAll takes Doers.
func DoAll(ds []Doer) (s string) {
	for _, d := range ds {
		s += d.Do()
	}
	return s
}

// Cell is a generic handle.
type Cell[T any] struct{ v T }

// Fill calls f.
func (c *Cell[T]) Fill(f func() T) T {
	c.v = f()
	return c.v
}

// NewCell returns a Cell inside an any.
func NewCell() any { return &Cell[string]{} }

// NewHandle returns a handle of a type of another package.
func NewHandle() *handles.Box { return handles.New() }

// NewSlowHandle returns a handle of another package that is a Doer.
func NewSlowHandle(s string) *handles.Slow { return &handles.Slow{S: s} }

type holder struct{ d Doer }

// Set keeps d.
func (h *holder) Set(d Doer) { h.d = d }

// Do uses what Set kept.
func (h *holder) Do() string { return h.d.Do() + "!" }

// Holder is a handle that no function returns.
var Holder = &holder{}

// HasHolder keeps Holder in the program.
func HasHolder() bool { return Holder != nil }

// Shown is the type of a handle whose field only fmt gets to, in Show: no Go
// code converts it to an interface type.
type Shown struct{ Part shownPart }

type shownPart int

func (shownPart) String() string { return "shown" }

// Close makes a *Shown a handle.
func (*Shown) Close() {}

// NewShown returns a Shown.
func NewShown() *Shown { return &Shown{} }

// Keeper is an interface whose values no Go code converts to another
// interface type.
type Keeper interface{ Keep() }

type kept struct{ Part keptPart }

func (*kept) Keep() {}

type keptPart int

func (keptPart) String() string { return "kept" }

// NewKeeper returns a Keeper.
func NewKeeper() Keeper { return &kept{} }

// Show prints x, which JavaScript passes.
func Show(x any) string { return fmt.Sprint(x) }
