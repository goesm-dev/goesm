package build

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/goesm-dev/goesm/internal/lower"
)

// TestWriteTSRelativeImports checks that WriteTS makes the specifiers of a
// //goesm:import file relative, in an import, one for its effects and one on
// the first call, and leaves a string literal equal to the file's path as it
// is.
func TestWriteTSRelativeImports(t *testing.T) {
	dir := t.TempDir()
	lib := filepath.Join(dir, "src", "lib.ts")
	ts := `import { f } from "` + filepath.ToSlash(lib) + `";` + "\n" +
		`import "` + filepath.ToSlash(lib) + `";` + "\n" +
		`const $jsLazy1 = (): Promise<any> => ($jsLazy1$m ??= import("` + filepath.ToSlash(lib) + `"));` + "\n" +
		`const path = "` + filepath.ToSlash(lib) + `";` + "\n"
	m := &lower.Module{Path: "example.com/app", TS: ts, Native: true, Files: []string{lib}}
	out := filepath.Join(dir, "out")
	if err := WriteTS(out, []*lower.Module{m}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(out, "example.com", "app.ts"))
	if err != nil {
		t.Fatal(err)
	}
	want := `import { f } from "../../src/lib.ts";` + "\n" +
		`import "../../src/lib.ts";` + "\n" +
		`const $jsLazy1 = (): Promise<any> => ($jsLazy1$m ??= import("../../src/lib.ts"));` + "\n" +
		`const path = "` + filepath.ToSlash(lib) + `";` + "\n"
	if string(got) != want {
		t.Errorf("WriteTS wrote\n%s\nwant\n%s", got, want)
	}
}
