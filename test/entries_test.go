package test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/evanw/esbuild/pkg/api"

	"github.com/goesm-dev/goesm/internal/build"
)

// One program can start from several packages, as the components of an app
// do: every root package is an entry whose exports JavaScript calls, and the
// packages they share are lowered once, so their state is shared too. An
// entry that another entry imports is called by it as Go code, not through
// the wrappers JavaScript calls (b.Age reads a Go map from a.Ages), while
// JavaScript still calls the entry's methods through them (Counter$Label).
func TestSeveralEntries(t *testing.T) {
	requireNode(t)
	dir := testdata("semantics")
	out := t.TempDir()
	if _, err := build.Build(build.Options{Dir: dir, Patterns: []string{"./entries/a", "./entries/b"}, OutDir: out, Split: true}); err != nil {
		t.Fatal(err)
	}
	mod := func(p string) string {
		return filepath.ToSlash(filepath.Join(out, "example.com", "sem", "entries", p+".js"))
	}
	useEntries(t, mod("a"), mod("b"))

	// A bundle has one entry.
	if _, err := build.Build(build.Options{Dir: dir, Patterns: []string{"./entries/a", "./entries/b"}, OutDir: t.TempDir()}); err == nil || !strings.Contains(err.Error(), "one package") {
		t.Errorf("bundle of two entries: got %v", err)
	}
}

// useEntries runs a script that uses the modules of both entries.
func useEntries(t *testing.T, a, b string) {
	t.Helper()
	script := `
const a = await import(process.argv[1]);
const b = await import(process.argv[2]);
const box = a.Lookup();
box.Set(7);
console.log([a.Add(2), a.Add(3), b.Count(), await b.Wait(), box.Get(), b.AddTwice([1, 1]), b.Doubled(), b.Age(), a.Counter$Label(a.NewCounter(), "あ")[0], a.NewCounter().Label("m")[0], b.Labelled(), await a.Relay(), b.Summed(), b.Key(a.NewCounter().Copy())].join(","));
`
	got := strings.TrimSpace(string(runNode(t, "--input-type=module", "-e", script, a, b)))
	if want := "2,5,5,5,7,72,6,16,あ4,m4,b1,5,6,4"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// TestEntriesInParts divides the modules of the same program between its
// entries (goesm emit-ts -parts) and lets esbuild split them into chunks.
// The program does the same, and an entry does not load what only the other
// one uses, also of a package that both import.
func TestEntriesInParts(t *testing.T) {
	requireNode(t)
	out := t.TempDir()
	goesm := filepath.Join(out, "goesm")
	if msg, err := exec.Command("go", "build", "-o", goesm, "../cmd/goesm").CombinedOutput(); err != nil {
		t.Fatalf("building goesm: %v\n%s", err, msg)
	}
	whole, divided := filepath.Join(out, "whole"), filepath.Join(out, "divided")
	cmd := exec.Command(goesm, "emit-ts", "-o", whole, "-parts", divided, "./entries/a", "./entries/b")
	cmd.Dir = testdata("semantics")
	msg, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("goesm emit-ts: %v\n%s", err, msg)
	}
	for _, f := range []string{filepath.Join(whole, "example.com/sem/entries/shared.ts"), filepath.Join(divided, "example.com/sem/entries/shared$1.ts")} {
		if _, err := os.Stat(f); err != nil || !strings.Contains(string(msg), f+"\n") {
			t.Errorf("%s written and listed: %v", f, err)
		}
	}
	var points []string
	for _, e := range []string{"a", "b"} {
		points = append(points, filepath.Join(divided, "example.com", "sem", "entries", e+".ts"))
	}
	dist := filepath.Join(out, "dist")
	res := api.Build(api.BuildOptions{
		EntryPoints: points,
		Outdir:      dist,
		Bundle:      true,
		Splitting:   true,
		Write:       true,
		Metafile:    true,
		Format:      api.FormatESModule,
		LogLevel:    api.LogLevelSilent,
	})
	for _, e := range res.Errors {
		t.Errorf("esbuild: %s", e.Text)
	}
	if t.Failed() {
		t.FailNow()
	}
	a, b := filepath.ToSlash(filepath.Join(dist, "a.js")), filepath.ToSlash(filepath.Join(dist, "b.js"))
	useEntries(t, a, b)
	const ofA, ofB = "what entry a alone uses", "what entry b alone uses"
	if js := loaded(t, res.Metafile, a); !strings.Contains(js, ofA) || strings.Contains(js, ofB) {
		t.Errorf("entry a loads its own part of package shared: %v, entry b's: %v", strings.Contains(js, ofA), strings.Contains(js, ofB))
	}
	if js := loaded(t, res.Metafile, b); !strings.Contains(js, ofB) || strings.Contains(js, ofA) {
		t.Errorf("entry b loads its own part of package shared: %v, entry a's: %v", strings.Contains(js, ofB), strings.Contains(js, ofA))
	}
}

// loaded returns the code that loading file, an output of the esbuild build
// of metafile, loads: its own and that of the files it imports.
func loaded(t *testing.T, metafile, file string) string {
	t.Helper()
	var meta struct {
		Outputs map[string]struct {
			Imports []struct{ Path, Kind string }
		}
	}
	if err := json.Unmarshal([]byte(metafile), &meta); err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	imports := map[string][]string{}
	for path, o := range meta.Outputs {
		abs := filepath.Join(wd, filepath.FromSlash(path))
		for _, im := range o.Imports {
			if im.Kind == "import-statement" {
				imports[abs] = append(imports[abs], filepath.Join(wd, filepath.FromSlash(im.Path)))
			}
		}
	}
	seen := map[string]bool{}
	var js strings.Builder
	var load func(path string)
	load = func(path string) {
		if seen[path] {
			return
		}
		seen[path] = true
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		js.Write(data)
		for _, im := range imports[path] {
			load(im)
		}
	}
	load(filepath.FromSlash(file))
	return js.String()
}
