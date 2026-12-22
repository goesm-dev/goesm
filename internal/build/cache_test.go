package build

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goesm-dev/goesm/internal/loader"
	golower "github.com/goesm-dev/goesm/internal/lower"
)

// A file edited while a build runs: the build must not store the module made
// from one content under the key of the other.
func TestCacheEditDuringBuild(t *testing.T) {
	t.Setenv("GOESMCACHE", t.TempDir())
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/edited\n\ngo 1.27\n")
	source := func(n string) {
		write("p.go", "package edited\n\nimport _ \"embed\"\n\n//go:embed text.txt\nvar text string\n\nfunc N() (int, string) { return "+n+", text }\n")
	}
	lower := func(want ...string) {
		t.Helper()
		l, err := Lower(dir, []string{"."})
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range l.Mods {
			for _, w := range want {
				if m.Path == "example.com/edited" && !strings.Contains(m.TS, w) {
					t.Errorf("no %s in\n%s", w, m.TS)
				}
			}
		}
	}
	load := func() *loader.Program {
		t.Helper()
		prog, err := loader.Load(dir, ".")
		if err != nil {
			t.Fatal(err)
		}
		return prog
	}

	// Between parsing the files and making the keys.
	source("111")
	write("text.txt", "first")
	prog := load()
	source("222")
	if _, err := lowerLoaded(prog, nil); err != nil {
		t.Fatal(err)
	}
	lower("222", "first")
	source("111")
	lower("111", "first")

	// Between making the keys and reading the embedded file.
	write("text.txt", "second")
	prog = load()
	lp := golower.NewProgram(prog.Fset, prog.All, prog.Std)
	lp.Deps = prog.Deps
	entries := []string{"example.com/edited"}
	lp.SetEntries(entries)
	opts := golower.Options{Entries: entries}
	keys, files, ok := moduleKeys(lp, prog, nil, opts)
	if !ok {
		t.Fatal("no keys")
	}
	write("text.txt", "third")
	lowerKeyed(openCache(), lp, prog, nil, opts, keys, files)
	lower("111", "third")
	write("text.txt", "second")
	lower("111", "second")
}
