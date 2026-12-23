// Package loader is goesm's Go frontend. It does no parsing, module
// resolution or type checking of its own: everything is delegated to the go
// command (via golang.org/x/tools/go/packages) and to go/types, so goesm accepts
// exactly the Go that the current toolchain accepts, with the module semantics
// (go.mod, go.sum, go.work, GOPROXY, ...) the go command implements.
package loader

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"go/version"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/goesm-dev/goesm/internal/natives"
	"golang.org/x/tools/go/packages"
)

// Target build constraints. GOOS=js GOARCH=wasm is the existing Go port that
// matches a JS host most closely: it selects js-specific files in the
// standard library and gives go/types the 64-bit wasm sizes.
var TargetEnv = []string{"GOOS=js", "GOARCH=wasm", "CGO_ENABLED=0"}

// BuildTags select the standard library's portable Go implementations where
// it has assembly ones: purego (crypto and others) and math_big_pure_go.
// goesm cannot use assembly, and these build tags are also how gc builds
// these packages without it.
var BuildTags = []string{"purego", "math_big_pure_go"}

// Program is a loaded, type-checked package graph.
type Program struct {
	Fset *token.FileSet
	// Roots are the packages named on the command line.
	Roots []*packages.Package
	// All packages in dependency order (dependencies first).
	All []*packages.Package
	// Std is the set of standard library packages (sources in GOROOT).
	Std map[*packages.Package]bool
	// Deps is the set of packages from modules other than those of the
	// roots: third-party dependencies.
	Deps map[*packages.Package]bool
	// Sums has the SHA-256 of the content each file was parsed from, which
	// the file on disk may no longer have.
	Sums map[string][sha256.Size]byte
}

// Diagnostic is a frontend error reported at its original .go position.
type Diagnostic struct {
	Layer string // "go list", "go/parser", "go/types"
	Pos   string // file:line:col as reported by the Go frontend
	Msg   string
}

func (d Diagnostic) String() string {
	if d.Pos == "" || d.Pos == "-" {
		return fmt.Sprintf("%s [%s]", d.Msg, d.Layer)
	}
	return fmt.Sprintf("%s: %s [%s]", d.Pos, d.Msg, d.Layer)
}

// Error aggregates frontend diagnostics.
type Error struct{ Diags []Diagnostic }

func (e *Error) Error() string {
	var b strings.Builder
	for i, d := range e.Diags {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(d.String())
	}
	return b.String()
}

// Load loads the packages matching patterns (ordinary Go package patterns
// such as ./main or example.com/app/...) relative to dir.
func Load(dir string, patterns ...string) (*Program, error) {
	return LoadOverlay(dir, nil, patterns...)
}

// LoadOverlay is Load with file contents that replace or add files on disk,
// keyed by absolute path. It is the go command's own overlay mechanism
// (go build -overlay, packages.Config.Overlay): the go command still resolves
// packages and modules, it only reads these files from memory. Hosts that
// embed Go in other files (such as gosfc for Vue SFCs) use it to hand goesm a
// generated file without writing it into the user's source tree.
func LoadOverlay(dir string, overlay map[string][]byte, patterns ...string) (*Program, error) {
	root, modcache := goEnv(dir)
	return load(dir, root, modcache, overlay, patterns...)
}

// load is LoadOverlay for the given GOROOT and GOMODCACHE.
func load(dir, root, modcache string, overlay map[string][]byte, patterns ...string) (*Program, error) {
	fset := token.NewFileSet()
	if extra := patchImports(root); len(extra) > 0 {
		all := map[string][]byte{}
		for f, data := range extra {
			all[f] = data
		}
		for f, data := range overlay {
			all[f] = data
		}
		overlay = all
	}
	goOverlay, mem := splitOverlay(overlay, modcache)
	var sums fileSums
	cfg := &packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles |
			packages.NeedImports | packages.NeedDeps | packages.NeedTypes |
			packages.NeedSyntax | packages.NeedTypesInfo | packages.NeedTypesSizes |
			packages.NeedModule,
		Dir:        dir,
		Env:        append(os.Environ(), TargetEnv...),
		BuildFlags: []string{"-tags=" + strings.Join(BuildTags, ",")},
		Fset:       fset,
		ParseFile:  replacingParser(root, modcache, mem, &sums),
		Overlay:    goOverlay,
	}
	var roots []*packages.Package
	var err error
	// go/packages type-checks a package against the imports the go command
	// listed for its files on disk, so a module patch that imports a package
	// the original file does not (one of its dependencies) needs loadMem,
	// which resolves such imports by path. Unlike the standard library's
	// files (patchImports), a module's files are only found by listing.
	if mem == nil && natives.HasModulePatches() {
		mem = &memOverlay{files: map[string][]byte{}, added: map[string][]string{}}
	}
	if mem != nil {
		roots, err = loadMem(cfg, mem, &sums, root, modcache, patterns)
	} else {
		roots, err = packages.Load(cfg, patterns...)
	}
	if err != nil {
		return nil, err
	}

	var all []*packages.Package
	packages.Visit(roots, nil, func(p *packages.Package) {
		all = append(all, p) // post-order: dependencies first
	})
	all = reachable(roots, all)
	var diags []Diagnostic
	for _, p := range all {
		for _, e := range p.Errors {
			layer := "go list"
			switch e.Kind {
			case packages.ParseError:
				layer = "go/parser"
			case packages.TypeError:
				layer = "go/types"
			}
			diags = append(diags, Diagnostic{Layer: layer, Pos: e.Pos, Msg: e.Msg})
		}
	}
	if len(diags) > 0 {
		sort.SliceStable(diags, func(i, j int) bool { return diags[i].Pos < diags[j].Pos })
		if hint := VersionHint(dir); hint != "" {
			diags = append(diags, Diagnostic{Layer: "goesm", Msg: hint})
		}
		return nil, &Error{Diags: diags}
	}
	std := map[*packages.Package]bool{}
	for _, p := range all {
		if root != "" && p.Module == nil && len(p.GoFiles) > 0 && strings.HasPrefix(p.GoFiles[0], filepath.Join(root, "src")+string(filepath.Separator)) {
			std[p] = true
		}
	}
	rootMods := map[string]bool{}
	for _, r := range roots {
		if r.Module != nil {
			rootMods[r.Module.Path] = true
		}
	}
	deps := map[*packages.Package]bool{}
	for _, p := range all {
		if !std[p] && p.Module != nil && !rootMods[p.Module.Path] {
			deps[p] = true
		}
	}
	return &Program{Fset: fset, Roots: roots, All: all, Std: std, Deps: deps, Sums: sums.sums}, nil
}

// fileSums collects Program.Sums while the files are parsed.
type fileSums struct {
	mu   sync.Mutex
	sums map[string][sha256.Size]byte
}

func (f *fileSums) add(name string, data []byte) {
	sum := sha256.Sum256(data)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sums == nil {
		f.sums = map[string][sha256.Size]byte{}
	}
	f.sums[name] = sum
}

// patchImports returns overlay entries for the standard library files
// whose patches (internal/natives) import packages the files do not: the go
// command lists the imports of a package from its files, and go/packages
// type-checks it against those only, so each such file gets blank imports of
// the packages its patch adds. (A GOROOT beneath GOMODCACHE, a toolchain the
// go command downloaded, takes the part of the overlay goesm applies itself;
// see splitOverlay.)
func patchImports(goroot string) map[string][]byte {
	if goroot == "" {
		return nil
	}
	var overlay map[string][]byte
	for _, pf := range natives.PatchedFiles() {
		p, _ := natives.Patch(pf[0], pf[1])
		patchFile, err := parser.ParseFile(token.NewFileSet(), p.Name, p.Src, parser.ImportsOnly)
		if err != nil {
			continue // reported when the patch is applied
		}
		name := filepath.Join(goroot, "src", filepath.FromSlash(pf[0]), pf[1])
		src, err := os.ReadFile(name)
		if err != nil {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly)
		if err != nil {
			continue
		}
		have := map[string]bool{}
		for _, is := range f.Imports {
			have[is.Path.Value] = true
		}
		var add []string
		for _, is := range patchFile.Imports {
			if !have[is.Path.Value] {
				have[is.Path.Value] = true
				add = append(add, "import _ "+is.Path.Value+"\n")
			}
		}
		if len(add) == 0 {
			continue
		}
		// After the package clause, where imports may go.
		end := int(f.Name.End()) - 1
		line := bytes.IndexByte(src[end:], '\n')
		if line < 0 {
			continue
		}
		at := end + line + 1
		data := append(append(append([]byte{}, src[:at]...), strings.Join(add, "")...), src[at:]...)
		if overlay == nil {
			overlay = map[string][]byte{}
		}
		overlay[name] = data
	}
	return overlay
}

// goEnv returns GOROOT and GOMODCACHE for the target.
func goEnv(dir string) (goroot, modcache string) {
	cmd := exec.Command("go", "env", "GOROOT", "GOMODCACHE")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), TargetEnv...)
	out, err := cmd.Output()
	if err != nil {
		return "", ""
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 {
		return "", ""
	}
	return strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1])
}

// replacingParser parses Go files as go/packages would, except for the
// standard library packages that goesm replaces (internal/natives): the
// first file of such a package to be parsed becomes the replacement, the
// others become empty files (only their package clause is kept).
//
// A file of a module in the module cache gets the natives patch of its
// package and file name too, when internal/natives has one that fits the
// file (see modulePatch).
//
// mem holds the part of an overlay the go command does not accept (see
// splitOverlay), whose files the parser reads from memory. sums gets what
// each file was parsed from.
func replacingParser(goroot, modcache string, mem *memOverlay, sums *fileSums) func(*token.FileSet, string, []byte) (*ast.File, error) {
	src := filepath.Join(goroot, "src") + string(filepath.Separator)
	var mu sync.Mutex
	replaced := map[string]bool{} // package dirs whose replacement was handed out
	return func(fset *token.FileSet, filename string, data []byte) (*ast.File, error) {
		const mode = parser.AllErrors | parser.ParseComments | parser.SkipObjectResolution
		pkgDir := filepath.Dir(filename)
		var importPath string
		if goroot != "" && strings.HasPrefix(filename, src) {
			importPath = filepath.ToSlash(strings.TrimPrefix(pkgDir, src))
		}
		repl, ok := natives.Replacement(importPath)
		if importPath == "" || !ok {
			if d, ok := mem.file(filename); ok {
				data = d
			}
			sums.add(filename, data)
			f, err := parser.ParseFile(fset, filename, data, mode)
			if err != nil {
				return nil, err
			}
			if names := natives.Patched(importPath); importPath != "" && names != nil {
				return patch(fset, f, names, importPath, filepath.Base(filename))
			}
			if modPath, ok := moduleImportPath(modcache, pkgDir); importPath == "" && ok {
				return modulePatch(fset, f, modPath, filename)
			}
			return f, nil
		}
		mu.Lock()
		first := !replaced[pkgDir]
		replaced[pkgDir] = true
		mu.Unlock()
		if first {
			return parser.ParseFile(fset, repl.Name, repl.Src, mode)
		}
		f, err := parser.ParseFile(fset, filename, data, parser.PackageClauseOnly)
		if err != nil {
			return nil, err
		}
		return &ast.File{Package: f.Package, Name: f.Name, FileStart: f.FileStart, FileEnd: f.FileEnd}, nil
	}
}

// moduleImportPath returns the import path of the package in directory dir
// of the module cache modcache: dir without the cache and the module
// version, with the cache's escaped capitals ("!a" for "A") restored.
func moduleImportPath(modcache, dir string) (string, bool) {
	if modcache == "" {
		return "", false
	}
	rel, err := filepath.Rel(modcache, dir)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return "", false
	}
	rel = filepath.ToSlash(rel)
	at := strings.IndexByte(rel, '@')
	if at < 0 {
		return "", false
	}
	rest := ""
	if slash := strings.IndexByte(rel[at:], '/'); slash >= 0 {
		rest = rel[at+slash:]
	}
	var b strings.Builder
	escaped := false
	for _, c := range rel[:at] + rest {
		switch {
		case c == '!':
			escaped = true
			continue
		case escaped && 'a' <= c && c <= 'z':
			c -= 'a' - 'A'
		}
		escaped = false
		b.WriteRune(c)
	}
	return b.String(), true
}

// modulePatch applies the natives patch of the file filename of package
// importPath, a package of a module, to its syntax f. Unlike a standard
// library package, whose source is that of the Go version goesm supports, a
// module comes in many versions, so the package's patches are applied only
// when each of them fits its file (patchFits), and all of them or none, since
// one may use what another adds. Any other version keeps its own source.
func modulePatch(fset *token.FileSet, f *ast.File, importPath, filename string) (*ast.File, error) {
	base := filepath.Base(filename)
	names := map[string]bool{}
	patches := 0
	for _, pf := range natives.PatchedFiles() {
		if pf[0] != importPath {
			continue
		}
		patches++
		p, _ := natives.Patch(importPath, pf[1])
		ps, err := parser.ParseFile(token.NewFileSet(), p.Name, p.Src, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			return nil, err
		}
		of := f
		if pf[1] != base {
			of, err = parser.ParseFile(token.NewFileSet(), filepath.Join(filepath.Dir(filename), pf[1]), nil, parser.SkipObjectResolution)
			if err != nil {
				return f, nil // a version without the file
			}
		}
		if !patchFits(ps, of) {
			return f, nil
		}
		if pf[1] == base {
			for _, d := range ps.Decls {
				for _, n := range natives.DeclNames(d) {
					names[n] = true
				}
			}
		}
	}
	if patches == 0 || len(names) == 0 {
		return f, nil
	}
	return patch(fset, f, names, importPath, base)
}

// patchFits reports whether the module patch ps fits the file f: f declares
// everything ps replaces, functions with the same parameter and result
// types, and has the identifiers that a comment
// "//goesm:requires name name..." of ps lists, for what the patch relies on
// besides. Declarations of ps whose names start with goesm (or Goesm) are
// additions, not replacements.
func patchFits(ps, f *ast.File) bool {
	has := map[string]ast.Decl{}
	for _, d := range f.Decls {
		for _, n := range natives.DeclNames(d) {
			has[n] = d
		}
	}
	for _, d := range ps.Decls {
		for _, n := range natives.DeclNames(d) {
			if natives.Added(n) {
				continue
			}
			o, ok := has[n]
			if !ok {
				return false
			}
			pd, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if od, ok := o.(*ast.FuncDecl); !ok || signature(pd.Type) != signature(od.Type) {
				return false
			}
		}
	}
	idents := map[string]bool{}
	for _, g := range ps.Comments {
		for _, c := range g.List {
			names, ok := strings.CutPrefix(c.Text, "//goesm:requires ")
			if !ok {
				continue
			}
			if len(idents) == 0 {
				ast.Inspect(f, func(n ast.Node) bool {
					if id, ok := n.(*ast.Ident); ok {
						idents[id.Name] = true
					}
					return true
				})
			}
			for _, n := range strings.Fields(names) {
				if !idents[n] {
					return false
				}
			}
		}
	}
	return true
}

// signature returns the parameter and result types of a function as they
// are written, without the names.
func signature(t *ast.FuncType) string {
	var b strings.Builder
	for _, l := range []*ast.FieldList{t.Params, t.Results} {
		b.WriteByte('(')
		if l != nil {
			for _, f := range l.List {
				for range max(1, len(f.Names)) {
					b.WriteString(types.ExprString(f.Type) + ",")
				}
			}
		}
		b.WriteByte(')')
	}
	return b.String()
}

// patch applies the natives patches of package importPath to its file f
// (base is its file name). The declarations the patches replace are renamed
// to _, which keeps them type-checked (and their imports used) while nothing
// can refer to them, and goesm does not emit blank functions; a replaced
// variable's original initializer still runs. The patch of this file, if
// any, is added to it.
//
// A patch function whose doc comment has the directive
// "//goesm:original name" keeps the declaration it replaces, renamed to name,
// so it can call it.
//
// A patch variable declaration whose doc comment has the directive
// "//goesm:droporiginal" removes the declarations of the variables it
// replaces instead, so their original initializers do not run.
//
// A package may have several init functions, so a patch's init replaces only
// those of the file it patches.
//
// A patch whose package comment has the directive "//goesm:replacefile" takes
// the place of the whole file, for one whose types the patch changes: what it
// replaces would not type-check.
func patch(fset *token.FileSet, f *ast.File, names map[string]bool, importPath, base string) (*ast.File, error) {
	var pf *ast.File
	if p, ok := natives.Patch(importPath, base); ok {
		var err error
		pf, err = parser.ParseFile(fset, p.Name, p.Src, parser.AllErrors|parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		if replacesFile(pf) {
			f.Decls, f.Imports = pf.Decls, pf.Imports
			return f, nil
		}
	}
	patchesInit := false
	originals := map[string]string{} // replaced declaration -> name it keeps
	dropped := map[string]bool{}     // replaced variables whose declarations go
	if pf != nil {
		for _, d := range pf.Decls {
			if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.VAR && g.Doc != nil {
				for _, c := range g.Doc.List {
					if strings.TrimSpace(c.Text) == "//goesm:droporiginal" {
						for _, n := range natives.DeclNames(g) {
							dropped[n] = true
						}
					}
				}
			}
			fd, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			if fd.Recv == nil && fd.Name.Name == "init" {
				patchesInit = true
			}
			if fd.Doc == nil {
				continue
			}
			for _, c := range fd.Doc.List {
				if name, ok := strings.CutPrefix(c.Text, "//goesm:original "); ok {
					originals[natives.DeclNames(fd)[0]] = strings.TrimSpace(name)
				}
			}
		}
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			ns := natives.DeclNames(d)
			if d.Recv == nil && d.Name.Name == "init" {
				if patchesInit {
					d.Name = ast.NewIdent("_")
				}
			} else if len(ns) == 1 && names[ns[0]] {
				if name, ok := originals[ns[0]]; ok {
					d.Name = ast.NewIdent(name)
				} else {
					d.Name = ast.NewIdent("_")
				}
			}
		case *ast.GenDecl:
			specs := d.Specs[:0]
			for _, s := range d.Specs {
				if vs, ok := s.(*ast.ValueSpec); ok && allDropped(vs, dropped) {
					continue
				}
				specs = append(specs, s)
			}
			d.Specs = specs
			for _, s := range d.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					if names[s.Name.Name] {
						s.Name = ast.NewIdent("_")
					}
				case *ast.ValueSpec:
					for i, n := range s.Names {
						if names[n.Name] {
							s.Names[i] = ast.NewIdent("_")
						}
					}
				}
			}
		}
	}
	if pf == nil {
		return f, nil
	}
	have := map[string]bool{}
	for _, is := range f.Imports {
		have[importKey(is)] = true
	}
	var imports, rest []ast.Decl
	for _, d := range pf.Decls {
		if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.IMPORT {
			var specs []ast.Spec
			for _, s := range g.Specs {
				if is := s.(*ast.ImportSpec); !have[importKey(is)] {
					specs = append(specs, is)
					f.Imports = append(f.Imports, is)
				}
			}
			if len(specs) > 0 {
				g.Specs = specs
				imports = append(imports, g)
			}
			continue
		}
		rest = append(rest, d)
	}
	f.Decls = append(append(imports, f.Decls...), rest...)
	return f, nil
}

// replacesFile reports whether the patch pf has the directive
// "//goesm:replacefile".
func replacesFile(pf *ast.File) bool {
	if pf.Doc != nil {
		for _, c := range pf.Doc.List {
			if c.Text == "//goesm:replacefile" {
				return true
			}
		}
	}
	return false
}

// allDropped reports whether every variable vs declares is in dropped.
func allDropped(vs *ast.ValueSpec, dropped map[string]bool) bool {
	for _, n := range vs.Names {
		if !dropped[n.Name] {
			return false
		}
	}
	return len(vs.Names) > 0
}

func importKey(is *ast.ImportSpec) string {
	if is.Name != nil {
		return is.Name.Name + " " + is.Path.Value
	}
	return is.Path.Value
}

// reachable keeps the packages actually imported (by their syntax, after
// replacements) from the roots: a replaced package's original imports, such
// as the gc runtime's internals, are loaded by the go command but not built.
func reachable(roots, all []*packages.Package) []*packages.Package {
	keep := map[*packages.Package]bool{}
	var visit func(p *packages.Package)
	visit = func(p *packages.Package) {
		if keep[p] {
			return
		}
		keep[p] = true
		if p.Types == nil {
			return
		}
		// p.Imports is keyed by the import path as written; a vendored
		// standard library package (golang.org/x/net/idna imported by
		// net/http) has the package path vendor/golang.org/x/net/idna.
		byPath := map[string]*packages.Package{}
		for _, dep := range p.Imports {
			byPath[dep.PkgPath] = dep
		}
		for _, ip := range p.Types.Imports() {
			if dep := byPath[ip.Path()]; dep != nil {
				visit(dep)
			}
		}
	}
	for _, r := range roots {
		visit(r)
	}
	var out []*packages.Package
	for _, p := range all {
		if keep[p] {
			out = append(out, p)
		}
	}
	return out
}

// VersionHint explains a frontend/toolchain skew. go/types is linked into the
// goesm binary, so the newest Go syntax goesm understands is that of the
// toolchain goesm was built with. goesm does not pin a Go version; running it
// via `go tool goesm` (a tool directive in go.mod) or `go run` rebuilds it with
// the toolchain the module selects.
func VersionHint(dir string) string {
	cmd := exec.Command("go", "env", "GOVERSION")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	tool := strings.TrimSpace(string(bytes.TrimSpace(out)))
	self := runtime.Version()
	if version.IsValid(tool) && version.IsValid(self) && version.Compare(version.Lang(tool), version.Lang(self)) > 0 {
		return fmt.Sprintf("goesm was built with %s but the go command selects %s; rebuild goesm with the current toolchain (e.g. `go tool goesm` with a tool directive) so its frontend understands %s syntax", self, tool, version.Lang(tool))
	}
	return ""
}
