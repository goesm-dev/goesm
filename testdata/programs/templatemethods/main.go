// Command templatemethods prints the results of methods that only a
// template calls. Their types have a String or an Error method that nothing
// else in the program needs.
package main

import (
	"fmt"
	"os"
	"text/template"
	"time"
)

// Level is only the result of Entry.Level.
type Level int

func (l Level) String() string { return [...]string{"debug", "info", "error"}[l] }

type failure struct{ code int }

func (f *failure) Error() string { return fmt.Sprintf("failure %d", f.code) }

type tag struct{ name string }

func (t tag) String() string { return "#" + t.name }

// Entry is what the template prints.
type Entry struct{ At time.Time }

func (Entry) Level() Level           { return 2 }
func (Entry) Failure(code int) error { return &failure{code} }
func (Entry) Tags(names ...string) (ts []tag) {
	for _, n := range names {
		ts = append(ts, tag{n})
	}
	return ts
}

const text = `{{.At.Month}} {{.At.Weekday}} {{.Level}}
{{with .Failure 7}}{{.}} {{printf "%v" .}}{{end}}
{{range $i, $t := .Tags "a" "b"}}{{$i}}={{$t}} {{end}}
{{.Tags "c" | len}} {{.At.Sub .At}}
`

func main() {
	t := template.Must(template.New("entry").Parse(text))
	e := Entry{time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	if err := t.Execute(os.Stdout, e); err != nil {
		fmt.Println(err)
	}
}
