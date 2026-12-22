package test

import (
	"path/filepath"
	"testing"

	"github.com/evanw/esbuild/pkg/api"

	"github.com/goesm-dev/goesm/internal/build"
	"github.com/goesm-dev/goesm/internal/lower"
	"github.com/goesm-dev/goesm/internal/parts"
)

// buildParts builds the package pattern, one entry, with its modules
// divided as if it had other entries that each use some of the declarations
// (parts.SplitAtRandom). It returns the TypeScript module of the package
// and a bundle of it.
func buildParts(t *testing.T, dir, pattern string) (module, bundle string) {
	t.Helper()
	l, err := build.Lower(dir, []string{pattern})
	if err != nil {
		t.Fatalf("goesm %s: %v", pattern, err)
	}
	mods, err := parts.SplitAtRandom(l.Mods, l.Entries, 5, 1)
	if err != nil {
		t.Fatalf("dividing the modules of %s: %v", pattern, err)
	}
	t.Logf("%d modules, %d in parts", len(l.Mods), len(mods))
	out := t.TempDir()
	if err := build.WriteTS(out, mods); err != nil {
		t.Fatal(err)
	}
	module = filepath.Join(out, filepath.FromSlash(lower.ModuleFile(l.Entries[0])))
	bundle = filepath.Join(out, "bundle.js")
	res := api.Build(api.BuildOptions{
		EntryPoints: []string{module},
		Outfile:     bundle,
		Bundle:      true,
		Write:       true,
		Format:      api.FormatESModule,
		Target:      api.ES2022,
		Sourcemap:   api.SourceMapLinked,
		Charset:     api.CharsetUTF8,
		NodePaths:   []string{filepath.Join(dir, "node_modules")},
		External:    []string{"node:*"},
		LogLevel:    api.LogLevelSilent,
	})
	for _, e := range res.Errors {
		t.Errorf("%s, divided: %s", pattern, e.Text)
	}
	if len(res.Errors) > 0 {
		t.FailNow()
	}
	return module, bundle
}

