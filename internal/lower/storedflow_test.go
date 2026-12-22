package lower

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

type verbArg struct{ n int }

// Format prints the argument as fmt does not print the name of its type.
func (a verbArg) Format(s fmt.State, verb rune) { fmt.Fprintf(s, "<%d>", a.n) }

// TestTypeVerbs checks that the arguments typeVerbs returns are among those
// whose value fmt does not print, and that it finds the usual ones.
func TestTypeVerbs(t *testing.T) {
	for _, tt := range []struct {
		format string
		want   []int
	}{
		{"", nil},
		{"%T", []int{0}},
		{"%v %T, %d%% of %T", []int{1, 3}},
		{"%%T %T", []int{0}},
		{"%-20T|%+#T|%5.3T|%.T", []int{0, 1, 2, 3}},
		{"%é %T", []int{1}},
		{"%!%T", []int{1}},
		{"%T %", []int{0}},
		{"%5-T", nil},
		{"%5.3 T", nil},
		{"%[1]T", nil},
		{"%v %[1]T", nil},
		{"%*T", nil},
		{"%.*T", nil},
		{"%1000001T", nil},
		{"%.1000001T", nil},
	} {
		got := typeVerbs(tt.format)
		if !slices.Equal(got, tt.want) {
			t.Errorf("typeVerbs(%q) = %v, want %v", tt.format, got, tt.want)
		}
		args := make([]any, 5)
		for i := range args {
			args[i] = verbArg{i}
		}
		out := fmt.Sprintf(tt.format, args...)
		for _, i := range got {
			if strings.Contains(out, fmt.Sprintf("<%d>", i)) {
				t.Errorf("Sprintf(%q) prints the value of argument %d: %s", tt.format, i, out)
			}
		}
	}
}
