// Package jsexport is called from JavaScript through the JS calling ABI
// (test/js/poc.test.mjs): its exported functions take and return plain
// JavaScript values.
package jsexport

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"syscall/js"
	"time"
	"unsafe"

	"example.com/sem/jsexport/registry"
)

// Weekday is the Japanese name of the day of the week of a date.
func Weekday(year, month, day int) string {
	names := [...]string{"日曜日", "月曜日", "火曜日", "水曜日", "木曜日", "金曜日", "土曜日"}
	return names[time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC).Weekday()]
}

// Count is the number of runes and of bytes of s.
func Count(s string) (runes, bytes int) {
	return len([]rune(s)), len(s)
}

var ErrEmpty = errors.New("empty input")

// Same returns v itself.
func Same(v js.Value) js.Value { return v }

// SameLater returns v itself after a wait.
func SameLater(v js.Value) js.Value {
	time.Sleep(time.Millisecond)
	return v
}

// Sum adds comma-separated integers.
func Sum(s string) (int, error) {
	if strings.TrimSpace(s) == "" {
		return 0, ErrEmpty
	}
	total := 0
	for _, f := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(f))
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// IsEmpty reports whether err is ErrEmpty.
func IsEmpty(err error) bool { return errors.Is(err, ErrEmpty) }

// Check fails for a negative n.
func Check(n int) error {
	if n < 0 {
		return errors.New("negative: " + strconv.Itoa(n))
	}
	return nil
}

type Item struct {
	Name     string `json:"name"`
	Price    int    `json:"price"`
	Quantity int    `json:"quantity,omitempty"`
	Tags     []string
	secret   int
}

type Order struct {
	ID    int64
	Items []Item
	Note  *string
}

// Total is the price of an order.
func Total(o Order) int {
	t := 0
	for _, it := range o.Items {
		q := it.Quantity
		if q == 0 {
			q = 1
		}
		t += it.Price * q
	}
	return t
}

// Cheapest returns the cheapest item, with its name in upper case.
func Cheapest(items []Item) Item {
	best := items[0]
	for _, it := range items[1:] {
		if it.Price < best.Price {
			best = it
		}
	}
	best.Name = strings.ToUpper(best.Name)
	return best
}

// Cart is used from JavaScript through a pointer: its type has methods.
type Cart struct {
	owner string
	items []Item
}

func NewCart(owner string) *Cart { return &Cart{owner: owner} }

func (c *Cart) Add(items ...Item) { c.items = append(c.items, items...) }

func (c *Cart) Len() int { return len(c.items) }

func (c Cart) Owner() string { return c.owner }

func (c *Cart) Items() []Item { return c.items }

// Join joins its arguments.
func Join(sep string, parts ...string) string { return strings.Join(parts, sep) }

// MapStrings applies f to each string.
func MapStrings(xs []string, f func(string) string) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = f(x)
	}
	return out
}

// Apply calls f, which JavaScript may pass back from LaterFunc: no Go code
// calls it, so only JavaScript says what f is.
func Apply(f func() string) string { return f() + "!" }

// Callback holds a function JavaScript gives.
type Callback struct {
	F func() string
}

// ApplyField calls the function of c, which JavaScript may pass back from
// LaterFunc: no Go code stores one in the field.
func ApplyField(c Callback) string { return c.F() + "?" }

// keep gives JavaScript f, which it may pass back to ApplyInt.
//
//goesm:import "./keep.ts" keep
func keep(f func(n int) string) { panic("goesm:import") }

// KeepLater gives keep a function that waits, which no Go code stores
// anywhere else.
func KeepLater() { keep(func(n int) string { return Later(strconv.Itoa(n)) }) }

// ApplyInt calls f, which JavaScript may pass back from keep.
func ApplyInt(f func(n int) string) string { return f(7) + "!" }

// LaterFunc returns a function that waits.
func LaterFunc(s string) func() string {
	return func() string { return Later(s) }
}

// Exclaim is passed to JavaScript as a function.
func Exclaim() func(string) string {
	return func(s string) string { return s + "!" }
}

// Bytes returns b reversed.
func Bytes(b []byte) []byte {
	out := make([]byte, len(b))
	for i, c := range b {
		out[len(b)-1-i] = c
	}
	return out
}

func Square64(x int64) int64 { return x * x }

func Counts(words []string) map[string]int {
	m := map[string]int{}
	for _, w := range words {
		m[w]++
	}
	return m
}

func Lengths(words []string) map[int][]string {
	m := map[int][]string{}
	for _, w := range words {
		m[len(w)] = append(m[len(w)], w)
	}
	return m
}

// Decode decodes JSON into an any.
func Decode(s string) (any, error) {
	var v any
	err := json.Unmarshal([]byte(s), &v)
	return v, err
}

// Describe reports the dynamic type of v.
func Describe(v any) string {
	switch v := v.(type) {
	case nil:
		return "nil"
	case string:
		return "string " + v
	case float64:
		return "float64 " + strconv.FormatFloat(v, 'g', -1, 64)
	case bool:
		return "bool"
	case []any:
		return "array of " + strconv.Itoa(len(v))
	case map[string]any:
		return "object of " + strconv.Itoa(len(v))
	case *Cart:
		return "cart of " + v.owner
	}
	return "other"
}

// Later waits, so it is a Promise in JavaScript.
func Later(s string) string {
	time.Sleep(time.Millisecond)
	return "later " + s
}

// NewBuilder returns a handle of a type of another package: JavaScript
// calls its methods as on the entry package's types.
func NewBuilder(s string) *strings.Builder {
	b := &strings.Builder{}
	b.WriteString(s)
	return b
}

// Node embeds itself; JavaScript sees the fields of the outer Node only.
type Node struct {
	*Node
	Value int
}

func MakeNode(v int) Node { return Node{&Node{nil, v + 1}, v} }

// Depth is the length of the chain of embedded Nodes.
func Depth(n Node) int {
	d := 0
	for p := n.Node; p != nil; p = p.Node {
		d++
	}
	return d
}

// Inc increments the int p points to: JavaScript passes the int.
func Inc(p *int) int {
	*p++
	return *p
}

// Parser returns a function that JavaScript calls like an exported one.
func Parser() func(string) (int, error) {
	return func(s string) (int, error) { return strconv.Atoi(s) }
}

func Grouper() func([]string) map[int][]string { return Lengths }

// Func returns functions of several shapes inside an `any`.
func Func(name string) any {
	switch name {
	case "none":
		return func() { calls++ }
	case "calls":
		return func() int { return calls }
	case "same":
		return func(f func()) bool { f(); return calls > 0 }
	case "two":
		return func(a, b string) (string, int) { return b + a, len(a) }
	case "sum":
		return func(first int, rest ...int) int {
			for _, n := range rest {
				first += n
			}
			return first
		}
	case "check":
		return func(ok bool) error {
			if ok {
				return nil
			}
			return ErrEmpty
		}
	case "parse":
		return func(s string, base int) (int64, error) { return strconv.ParseInt(s, base, 64) }
	case "later":
		return func(s string) (string, int) { return Later(s), len(s) }
	case "fail":
		return func() { panic("だめ") }
	}
	return nil
}

var calls int

// Greeter is an interface JavaScript passes a handle as, though Go never
// converts the handle's type to it.
type Greeter interface{ Greet() string }

type Dog struct{ name string }

func NewDog(name string) *Dog { return &Dog{name} }
func (d *Dog) Greet() string  { return d.name + ": わん" }
func Greet(g Greeter) string  { return g.Greet() }

// Box is a generic type with methods: the class of its handles is shared by
// every instantiation, so no exported signature can name one.
type Box[T any] struct{ v T }

func (b *Box[T]) Get() T  { return b.v }
func (b *Box[T]) Set(v T) { b.v = v }

// rawBox has the layout of a Box[int].
type rawBox struct{ n int }

// Lookup returns handles inside an `any`, as a lookup table of values of
// different types does: JavaScript still calls their methods.
func Lookup(name string) any {
	switch name {
	case "box":
		return &Box[int]{v: 7}
	case "names":
		return &Box[[]string]{v: []string{"あ"}}
	case "cast":
		return (*Box[int])(unsafe.Pointer(&rawBox{11}))
	case "registry":
		// Boxed by another package of the module.
		return registry.Get()
	case "boxed":
		return registry.GetBoxed()
	case "held":
		return registry.GetHeld()
	case "list":
		return registry.GetList()
	case "pair":
		return registry.GetPair()
	case "outer":
		return registry.GetOuter()
	case "values":
		return registry.Values()
	case "runner":
		return registry.GetRunner()
	}
	return nil
}

// Renamed names its fields with js tags, which take precedence over json
// tags.
type Renamed struct {
	ID   int    `json:"id" js:"ID"`
	Name string `json:"name"`
	Skip int    `js:"-"`
	Note string `json:"n" js:"note,omitempty"`
}

func Rename(r Renamed) Renamed {
	r.ID++
	r.Skip++
	return r
}

// NilParts returns nil slices and maps, which JavaScript gets empty.
func NilParts() ([]int, []string, []byte, map[string]int, map[int]int) {
	return nil, nil, nil, nil, nil
}

// Event has times: JavaScript sees a time.Time as a Date, and a *time.Time
// as a Date or null.
type Event struct {
	Name string     `json:"name"`
	At   time.Time  `json:"at"`
	End  *time.Time `json:"end"`
}

// Launch is a time with nanoseconds and a location, which a Date does not
// keep.
func Launch() time.Time {
	return time.Date(2026, 11, 22, 9, 30, 15, 123456789, time.FixedZone("JST", 9*3600))
}

// Clock is the current time, with a monotonic reading.
func Clock() time.Time { return time.Now() }

// TimeOf describes a time.Time JavaScript passed: its location, Unix
// milliseconds, nanoseconds and whether it is the zero time.
func TimeOf(t time.Time) string {
	return t.Location().String() + " " + strconv.FormatInt(t.UnixMilli(), 10) + " " + strconv.Itoa(t.Nanosecond()) + " " + strconv.FormatBool(t.IsZero())
}

// Postpone moves an event, and its end if it has one, by an hour.
func Postpone(e Event) Event {
	e.At = e.At.Add(time.Hour)
	if e.End != nil {
		end := e.End.Add(time.Hour)
		e.End = &end
	}
	return e
}

// Index keys times by their position.
func Index(ts []time.Time) map[string]time.Time {
	m := map[string]time.Time{}
	for i, t := range ts {
		m[strconv.Itoa(i)] = t
	}
	return m
}

// Moments returns times inside an any: in a map, a slice, a pointer and a
// struct.
func Moments() any {
	t := Launch()
	return map[string]any{"at": t, "list": []any{t, 1}, "ptr": &t, "event": Event{Name: "x", At: t}, "none": (*time.Time)(nil)}
}

// TypeOf names the Go type of a value JavaScript passed for an any.
func TypeOf(v any) string {
	switch v := v.(type) {
	case nil:
		return "nil"
	case string:
		return "string " + v
	}
	return "other"
}

// Stamped embeds a time.Time, which JavaScript sees as a field named Time.
type Stamped struct {
	time.Time
	Name string
}

// Restamp moves the time of s by an hour.
func Restamp(s Stamped) Stamped {
	s.Time = s.Add(time.Hour)
	return s
}

// Marked embeds a *time.Time, a field named Time that may be null.
type Marked struct {
	*time.Time
	Name string `json:"name"`
}

// Remark moves the time of m by an hour, when it has one.
func Remark(m Marked) Marked {
	if m.Time != nil {
		t := m.Add(time.Hour)
		m.Time = &t
	}
	return m
}
