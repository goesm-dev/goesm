package natives

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	goesmruntime "github.com/goesm-dev/goesm/runtime"
)

// Every replacement is one Go file excluded from goesm's own build, and every
// function it leaves without a body has an entry in the runtime's natives
// table.
func TestReplacements(t *testing.T) {
	pkgs := Packages()
	if len(pkgs) == 0 {
		t.Fatal("no replacements")
	}
	seen := map[string]bool{}
	for _, path := range pkgs {
		if seen[path] {
			t.Errorf("%s: more than one replacement file", path)
		}
		seen[path] = true
		f, ok := Replacement(path)
		if !ok {
			t.Fatalf("%s: listed but not found", path)
		}
		if !strings.HasPrefix(string(f.Src), "//go:build goesm\n") {
			t.Errorf("%s: must start with //go:build goesm", f.Name)
		}
		file, err := parser.ParseFile(token.NewFileSet(), f.Name, f.Src, 0)
		if err != nil {
			t.Fatal(err)
		}
		if want := path[strings.LastIndex(path, "/")+1:]; file.Name.Name != want {
			t.Errorf("%s: package %s, want %s", f.Name, file.Name.Name, want)
		}
		for _, d := range file.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body != nil {
				continue
			}
			if fd.Recv != nil {
				t.Errorf("%s: method %s without body: natives are package-level functions", f.Name, fd.Name.Name)
				continue
			}
			if name := path + "." + fd.Name.Name; !goesmruntime.HasNative(name) {
				t.Errorf("%s has no native implementation (%s) in runtime/src/natives.ts", name, goesmruntime.NativeName(name))
			}
		}
	}
	for name := range overrides {
		if !goesmruntime.HasNative(name) {
			t.Errorf("override %s has no native implementation (%s)", name, goesmruntime.NativeName(name))
		}
	}
}

// Every function that a patch leaves without a body has an entry in the
// runtime's natives table too.
func TestPatches(t *testing.T) {
	files := PatchedFiles()
	if len(files) == 0 {
		t.Fatal("no patches")
	}
	for _, pf := range files {
		p, ok := Patch(pf[0], pf[1])
		if !ok {
			t.Fatalf("%s/%s: listed but not found", pf[0], pf[1])
		}
		if !PatchFile(p.Name) {
			t.Errorf("PatchFile(%q) = false", p.Name)
		}
		file, err := parser.ParseFile(token.NewFileSet(), p.Name, p.Src, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body == nil && fd.Recv == nil {
				if name := pf[0] + "." + fd.Name.Name; !goesmruntime.HasNative(name) {
					t.Errorf("%s has no native implementation (%s) in runtime/src/natives.ts", name, goesmruntime.NativeName(name))
				}
			}
		}
	}
	if PatchFile("/cache/mod/google.golang.org/protobuf@v1.36.12/encoding/protojson/encode.go") {
		t.Error("a module's own file is taken for a patch")
	}
}

// The declarations a module patch adds are told from those it replaces by
// their names.
func TestAdded(t *testing.T) {
	for name, want := range map[string]bool{
		"goesmPlan": true, "MarshalOptions.goesmHelper": true, "messageState.GoesmOneofWrappers": true,
		"marshal": false, "MarshalOptions.marshal": false, "goesmType.marshal": false,
	} {
		if got := Added(name); got != want {
			t.Errorf("Added(%q) = %v", name, got)
		}
	}
}
