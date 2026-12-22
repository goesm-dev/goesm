// Package handles has types that only package jspassback gives to
// JavaScript, which calls their methods.
package handles

import "time"

// Doer is what a Box runs.
type Doer interface{ Do() string }

// Box is a handle whose methods take functions and interfaces.
type Box struct{ calls int }

// New returns a Box.
func New() *Box { return &Box{} }

// Call calls f, which only JavaScript passes.
func (b *Box) Call(f func() string) string {
	b.calls++
	return f() + "!"
}

// Run runs d, which only JavaScript passes.
func (b *Box) Run(d Doer) string {
	b.calls++
	return d.Do() + "!"
}

// Slow is a Doer that no Go code converts to one.
type Slow struct{ S string }

// Do waits.
func (s *Slow) Do() string {
	time.Sleep(time.Millisecond)
	return s.S
}
