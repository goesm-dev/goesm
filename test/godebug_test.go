package test

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// TestGODEBUG runs testdata/programs/hostinit with GODEBUG set: the last
// setting of a name counts, and one with a pattern of the call stacks it is
// for is off, as goesm has no call stacks.
func TestGODEBUG(t *testing.T) {
	requireNode(t)
	dir := testdata("programs")
	bin := filepath.Join(t.TempDir(), "hostinit")
	build := exec.Command("go", "build", "-o", bin, "./hostinit")
	build.Dir = dir
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	js := buildPkg(t, dir, "./hostinit")
	for _, c := range []struct {
		godebug string
		limits  bool // the setting limits the query to 2 parameters
	}{
		{"urlmaxqueryparams=2", true},
		{"urlmaxqueryparams=100,http2server=0,urlmaxqueryparams=2,urlmaxqueryparam=100", true},
		{"urlmaxqueryparams=2,urlmaxqueryparams=100", false},
		{"xurlmaxqueryparams=2,urlmaxqueryparams", false},
	} {
		t.Setenv("GODEBUG", c.godebug)
		want := runProgram(t, bin)
		if got := runProgram(t, "node", js); got != want {
			t.Errorf("GODEBUG=%s: got %+v, native Go %+v", c.godebug, got, want)
		}
		if limits := want.stdout[:2] == "0 "; limits != c.limits {
			t.Errorf("GODEBUG=%s: native Go printed %q", c.godebug, want.stdout)
		}
	}
	// Native Go turns this one on for some call stacks and prints them.
	t.Setenv("GODEBUG", "urlmaxqueryparams=2#1")
	if got := runProgram(t, "node", js); got.stdout[:2] != "3 " || got.stderr != "" {
		t.Errorf("a setting with a pattern: got %+v", got)
	}
}
