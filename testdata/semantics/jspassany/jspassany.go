// Package jspassany gives JavaScript a struct in an interface value, whose
// function JavaScript passes back (test/js/poc.test.mjs). It imports nothing
// that uses reflection: no Go code reads the field.
package jspassany

var ch = make(chan string, 1)

// Event has a handler that waits.
type Event struct{ Handle func() string }

// NewEvent returns an Event.
func NewEvent(s string) any {
	return Event{func() string { ch <- s; return <-ch }}
}

// Run calls f.
func Run(f func() string) string { return f() + "!" }
