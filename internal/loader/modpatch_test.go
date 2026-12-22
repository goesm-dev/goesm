package loader

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestModuleImportPath derives the import paths of package directories in
// the module cache.
func TestModuleImportPath(t *testing.T) {
	cache := filepath.FromSlash("/cache/mod")
	for _, c := range []struct {
		dir, want string
		ok        bool
	}{
		{"google.golang.org/protobuf@v1.36.12/internal/encoding/json", "google.golang.org/protobuf/internal/encoding/json", true},
		{"github.com/!burnt!sushi/toml@v1.5.0", "github.com/BurntSushi/toml", true},
		{"github.com/a/b/v2@v2.0.0-20260101000000-abcdef/c", "github.com/a/b/v2/c", true},
		{"cache/download/x", "", false},
	} {
		got, ok := moduleImportPath(cache, filepath.Join(cache, filepath.FromSlash(c.dir)))
		if got != c.want || ok != c.ok {
			t.Errorf("moduleImportPath(%q) = %q, %v; want %q, %v", c.dir, got, ok, c.want, c.ok)
		}
	}
	if _, ok := moduleImportPath(cache, filepath.FromSlash("/elsewhere/x@v1")); ok {
		t.Error("a directory outside the module cache has a module import path")
	}
	if _, ok := moduleImportPath("", filepath.FromSlash("/cache/mod/x@v1")); ok {
		t.Error("an empty module cache has module import paths")
	}
}

// parseSource parses src as the file name.
func parseSource(t *testing.T, name, src string) (*token.FileSet, *ast.File) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	return fset, f
}

// funcs counts the functions of f by name.
func funcs(f *ast.File) map[string]int {
	m := map[string]int{}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok {
			m[fd.Name.Name]++
		}
	}
	return m
}

// TestModulePatch applies the protobuf JSON decoder's patch to a file that
// declares the function it replaces, and leaves a version of the file that
// does not declare it as it is.
func TestModulePatch(t *testing.T) {
	const pkg, base = "google.golang.org/protobuf/internal/encoding/json", "decode_string.go"
	fset, f := parseSource(t, base, "package json\n\nimport \"unicode/utf8\"\n\nvar _ = utf8.RuneSelf\n\nfunc indexNeedEscapeInBytes(b []byte) int { return 0 }\n\nfunc other() {}\n")
	got, err := modulePatch(fset, f, pkg, base)
	if err != nil {
		t.Fatal(err)
	}
	if fs := funcs(got); fs["indexNeedEscapeInBytes"] != 1 || fs["_"] != 1 || fs["other"] != 1 {
		t.Errorf("patched functions = %v; want the patch's indexNeedEscapeInBytes, the original renamed to _, and other", fs)
	}

	fset, f = parseSource(t, base, "package json\n\nfunc renamed(b []byte) int { return 0 }\n")
	got, err = modulePatch(fset, f, pkg, base)
	if err != nil {
		t.Fatal(err)
	}
	if fs := funcs(got); len(fs) != 1 || fs["renamed"] != 1 {
		t.Errorf("functions of a version without indexNeedEscapeInBytes = %v; want it unpatched", fs)
	}
}

// TestModulePatches applies the patches of a package with several patched
// files to all of them, or to none when one does not fit.
func TestModulePatches(t *testing.T) {
	const pkg = "google.golang.org/protobuf/encoding/protojson"
	const encode = `package protojson

import "google.golang.org/protobuf/proto"

type MarshalOptions struct {
	EmitUnpopulated, EmitDefaultValues, UseProtoNames, UseEnumNumbers bool
}

func (o MarshalOptions) marshal(b []byte, m proto.Message) ([]byte, error) {
	skipNull, TextName, JSONName := 0, 0, 0
	return nil, nil
}
`
	const decode = `package protojson

import (
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

type UnmarshalOptions struct {
	DiscardUnknown bool
	RecursionLimit int
}

func (o UnmarshalOptions) unmarshal(b []byte, m proto.Message) error {
	discardUnknown, isNullValue, isKnownValue := 0, 0, protowire.DefaultRecursionLimit
	return nil
}
`
	for _, c := range []struct {
		name, encode, decode string // "" if the version has no such file
		want                 bool
	}{
		{"both fit", encode, decode, true},
		{"decode.go misses a field", encode, strings.ReplaceAll(decode, "DiscardUnknown bool", "Discard bool"), false},
		{"decode.go misses a name", encode, strings.ReplaceAll(decode, "isKnownValue", "known"), false},
		{"encode.go misses a name", strings.ReplaceAll(encode, "EmitDefaultValues", "Other"), decode, false},
		{"another signature", strings.Replace(encode, "b []byte, m proto.Message", "m proto.Message", 1), decode, false},
		{"no decode.go", encode, "", false},
	} {
		dir := t.TempDir()
		for name, src := range map[string]string{"encode.go": c.encode, "decode.go": c.decode} {
			if src != "" {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o666); err != nil {
					t.Fatal(err)
				}
			}
		}
		for name, src := range map[string]string{"encode.go": c.encode, "decode.go": c.decode} {
			if src == "" {
				continue
			}
			file := filepath.Join(dir, name)
			fset, f := parseSource(t, file, src)
			got, err := modulePatch(fset, f, pkg, file)
			if err != nil {
				t.Fatal(err)
			}
			added := map[string]string{"encode.go": "goesmMarshalOriginal", "decode.go": "goesmUnmarshalOriginal"}[name]
			if fs := funcs(got); (fs[added] == 1) != c.want {
				t.Errorf("%s: functions of %s = %v; want patched = %v", c.name, name, fs, c.want)
			}
		}
	}
	// A file without a patch of a package with patches stays as it is.
	fset, f := parseSource(t, "doc.go", "package protojson\n\nfunc doc() {}\n")
	if got, err := modulePatch(fset, f, pkg, filepath.Join(t.TempDir(), "doc.go")); err != nil || got != f {
		t.Errorf("modulePatch(doc.go) = %v, %v; want the file itself", got, err)
	}
}

// TestPatchFits compares what a patch replaces and requires with a file.
func TestPatchFits(t *testing.T) {
	const file = "package p\n\ntype T struct{ field int }\n\nvar v int\n\nfunc f(a, b int, c string) (n int, err error) { return }\n\nfunc (t *T) m() {}\n"
	for _, c := range []struct {
		patch string
		want  bool
	}{
		{"func f(x int, y int, z string) (int, error) { return 0, nil }", true},
		{"func f(x int, y string) (int, error) { return 0, nil }", false},
		{"func f(x, y int, z string) int { return 0 }", false},
		{"func (t *T) m() {}", true},
		{"func (t *T) m(n int) {}", false},
		{"func (t *T) other() {}", false},
		{"func (t *T) goesmOther() {}", true},
		{"func goesmAdded()", true},
		{"func added()", false},
		{"func v() {}", false},
		{"var v string", true},
		{"type T struct{}", true},
		{"//goesm:requires field T\n\nfunc goesmAdded()", true},
		{"//goesm:requires field\n//goesm:requires gone\n\nfunc goesmAdded()", false},
	} {
		_, ps := parseSource(t, "patch.go", "package p\n\n"+c.patch+"\n")
		_, f := parseSource(t, "p.go", file)
		if got := patchFits(ps, f); got != c.want {
			t.Errorf("patchFits(%q) = %v", c.patch, got)
		}
	}
}
