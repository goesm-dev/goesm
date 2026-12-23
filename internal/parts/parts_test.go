package parts

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf16"

	"golang.org/x/tools/txtar"

	"github.com/goesm-dev/goesm/internal/build"
	"github.com/goesm-dev/goesm/internal/lower"
	"github.com/goesm-dev/goesm/internal/sourcemap"
)

var update = flag.Bool("update", false, "write what Split returns to the files of testdata")

// TestSplit divides small programs written the way the lowering writes
// modules. A file of testdata has the modules of one as in/<path>.ts and
// those that Split makes of them as out/<path>.ts; the lines "entries:" and
// "after:" of its comment name its entries and set Module.After, and "cost:"
// sets the cost of a chunk, which is 0 without it.
func TestSplit(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "*.txtar"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no programs in testdata (%v)", err)
	}
	for _, file := range files {
		t.Run(strings.TrimSuffix(filepath.Base(file), ".txtar"), func(t *testing.T) {
			ar, err := txtar.ParseFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var entries []string
			after := map[string]string{}
			cost := 0
			for line := range strings.Lines(string(ar.Comment)) {
				if s, ok := strings.CutPrefix(line, "entries:"); ok {
					entries = strings.Fields(s)
				}
				if s, ok := strings.CutPrefix(line, "after:"); ok {
					f := strings.Fields(s)
					after[f[0]] = f[1]
				}
				if s, ok := strings.CutPrefix(line, "cost:"); ok {
					if cost, err = strconv.Atoi(strings.TrimSpace(s)); err != nil {
						t.Fatal(err)
					}
				}
			}
			var mods []*lower.Module
			want := map[string]string{}
			kept := ar.Files[:0:0]
			for _, f := range ar.Files {
				if path, ok := strings.CutPrefix(f.Name, "in/"); ok {
					path = strings.TrimSuffix(path, ".ts")
					mods = append(mods, &lower.Module{Path: path, TS: string(f.Data), Map: sourcemap.NewBuilder().JSON("x.ts"), After: after[path]})
					kept = append(kept, f)
				} else {
					want[f.Name] = string(f.Data)
				}
			}
			p, err := newProgram(mods, entries)
			if err != nil {
				t.Fatal(err)
			}
			out, err := p.split(cost)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range out {
				name, got := "out/"+m.Path+".ts", sourcemap.CutInline(m.TS)
				kept = append(kept, txtar.File{Name: name, Data: []byte(got)})
				if got != want[name] && !*update {
					t.Errorf("%s is\n%s\nwant\n%s", name, got, want[name])
				}
				delete(want, name)
			}
			for name := range want {
				if !*update {
					t.Errorf("no %s", name)
				}
			}
			if *update {
				if err := os.WriteFile(file, txtar.Format(&txtar.Archive{Comment: ar.Comment, Files: kept}), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// link parses the modules texts, by import path, and links them.
func link(t *testing.T, texts map[string]string) *program {
	t.Helper()
	p := &program{mods: map[string]*module{}}
	for path, ts := range texts {
		m, err := parse(&lower.Module{Path: path, TS: ts})
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		p.mods[path] = m
		p.order = append(p.order, m)
	}
	for _, m := range p.order {
		if err := p.link(m); err != nil {
			t.Fatalf("%s: %v", m.Path, err)
		}
	}
	return p
}

// TestMovable checks which declarations stay with the initialization of
// their package: those named fixed…, whose value depends on when it is
// computed, and none of the others.
func TestMovable(t *testing.T) {
	p := link(t, map[string]string{
		"p": `import * as $rt from "./@goesm/runtime/index.ts";
import * as $jsabi from "./@goesm/runtime/jsabi.ts";
import * as $natives from "./@goesm/runtime/natives.ts";
import * as errors from "./errors.ts";
import * as q from "./q.ts";
import $js1 from "x.js";
let num: number = -1.5e+3;
let text: string = "a;b";
let big: bigint = (5n);
let nothing: any = null;
let list: $rt.S<number> = /* @__PURE__ */ (() => $rt.sliceLit<number>([1, 2, (3 + 4)]))();
let nested: $rt.S<any> = /* @__PURE__ */ (() => $rt.sliceLit<any>([new T(1), new q.T($rt.noElems, "x", -1)]))();
let table: $rt.M<string, any> = /* @__PURE__ */ (() => $rt.mapLit($rt.tString, ["a", (x: any): any => f(x), "b", async (): Promise<void> => { await f(1); }, "c", 3]))();
let failure: any = /* @__PURE__ */ (() => errors.New("it failed"))();
let callsImport: any = /* @__PURE__ */ (() => $rt.cell((x: any): any => $js1(x)))();
let same: $rt.S<number> = /* @__PURE__ */ (() => list)();
let cast: any = /* @__PURE__ */ (() => $rt.sliceLit<any>([list as any, (list as any), q.Const as any]))();
let boxed: any = /* @__PURE__ */ (() => $rt.cell(list))();
let other: any = /* @__PURE__ */ (() => q.Const)();
let zero: any = /* @__PURE__ */ (() => $z1())();
let fixedCall: number = /* @__PURE__ */ (() => f(1))();
let fixedCalls: number = /* @__PURE__ */ (() => $rt.sliceLit<number>([1, f(1)]))();
let fixedElement: number = /* @__PURE__ */ (() => $rt.index(list, 0))();
let fixedAfter: any = /* @__PURE__ */ (() => $rt.sliceLit<any>([(): any => f(1), f(2)]))();
let fixedField: any = /* @__PURE__ */ (() => list!.$array)();
let fixedCast: any = /* @__PURE__ */ (() => (list as any).$array)();
let fixedOtherField: any = /* @__PURE__ */ (() => (q.Const).length)();
let fixedVariable: number = /* @__PURE__ */ (() => count)();
let fixedOther: number = /* @__PURE__ */ (() => q.Count)();
let fixedCopy: any = /* @__PURE__ */ (() => $rt.stringToBytes(text))();
let fixedNative: any = /* @__PURE__ */ (() => $natives.now)();
let fixedImport: string = /* @__PURE__ */ (() => $jsabi.jsString($js1))();
let fixedLater: any = /* @__PURE__ */ (() => handler)();
let fixedEffect: number = f(2);
const $z1 = () => 0;
const typed = (a: number): number => (count + a);
const pointer = /* @__PURE__ */ (() => $rt.ptrTo(T$type))();
class T { constructor(public v: number) {} }
const T$type = /* @__PURE__ */ $rt.defined("p", "T", () => $rt.structOf([["v", $rt.tInt]], T),
  undefined, T, () => ({
    "Get": [(r: any) => f(r.v), $t1],
  }));
const $t1 = () => $rt.funcOf([$t2()], [$rt.tInt], false);
const $t2 = () => $rt.sliceOf($rt.tInt);
const signature = /* @__PURE__ */ (() => $rt.ptrTo($t1()))();
let count: number = 0;
let handler: any = () => { handler = null; };
function f(n: number): number {
  count += n;
  return count;
}
const $jsm = /* @__PURE__ */ (() => {
  (T.prototype as any)["f"] = function (this: any, n: number) { return f(n); };
})();
const $goesm = { path: "p", funcs: { f: { fn: f, async: false } } };
export { f, $goesm };
`,
		"q": `import * as $rt from "./@goesm/runtime/index.ts";
class T {
}
let Const: string = "c";
let Count: number = 0;
function Inc(): void {
  ++Count;
}
export { T, Const, Count, Inc };
`,
		"errors": `function New(s: string): any {
  return { s };
}
export { New };
`,
	})
	p.findEvaluated()
	for _, m := range p.order {
		for _, s := range m.stmts {
			if s.fixed != strings.HasPrefix(s.name, "fixed") {
				t.Errorf("%s.%s: fixed is %v", m.Path, s.name, s.fixed)
			}
		}
		if m.evals != (m.Path == "p") {
			t.Errorf("%s: evals is %v", m.Path, m.evals)
		}
	}
}

// TestAssignments checks that the statements that assign a variable are
// found, as each is in the part that declares it, and whether they assign
// it once, where they are.
func TestAssignments(t *testing.T) {
	const decls = "let a: number = 0;\nlet b: any = null;\nconst c = { a: 1 };\n"
	for _, c := range []struct{ stmt, want string }{
		{"a = 1;", "a"},
		{"[a, b] = f();", "a b"},
		{"[a, b.x] = f(c[a]);", "a"},
		{"[b[a], c[f(a)]] = f(a);", ""},
		{"b.a = 1;", ""},
		{"b.a++;", ""},
		{"f({ a: 1, b: 2 });", ""},
		{"f(a == 1, a === 1, a <= 1, a);", ""},
		{"a ??= 1;", "a"},
		{"function g(): void { a = 1; }", "a later"},
		{"function g(): void { return a--; }", "a later"},
		{"function g(): void { ++a; }", "a later"},
		{"function g(): void { [a, b] = [b, a]; }", "a later b later"},
		{"function g(): void { for (a of c) {} for (b in c) {} }", "a later b later"},
		{"function g(): void { a >>>= 1; b **= 2; }", "a later b later"},
		{"const g = (): number => (a ??= 1);", "a later"},
		{"b = () => { a = 1; };", "b a later"},
		{"class g { x = () => { a = 1; } }", "a later"},
		{"function g(): string { return `${b = 1}`; }", "b later"},
		{"function g(): string { return `a = 1`; }", ""},
		{"function g(): boolean { return /a = 1/.test(b); }", ""},
		{"function g(): void { /* a = 1 */ } // a = 1", ""},
	} {
		p := link(t, map[string]string{"p": decls + c.stmt + "\n"})
		stmts := p.order[0].stmts
		var got []string
		for _, a := range stmts[len(stmts)-1].assigns {
			got = append(got, a.name)
			if a.later {
				got = append(got, "later")
			}
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("%s assigns %q, want %q", c.stmt, s, c.want)
		}
	}
}

// TestUses checks which names a statement mentions.
func TestUses(t *testing.T) {
	const decls = "import { x as $js1 } from \"x.js\";\nfunction a(): void {}\nfunction as(): void {}\nclass b {}\n"
	for _, c := range []struct{ stmt, want string }{
		{"const g = a;", "a"},
		{"const g: b | null = null;", "b"},
		{"function g(): void { a(); new b(); }", "a b"},
		{"function g(): void { this.a(); x?.b; }", ""},
		{"const g = { a: 1, b: a };", "a"},
		{"class g { a(): void {} static b = 1; c(): void { $js1(); } }", "$js1"},
		{"const g = (c as any) as string;", ""},
		{"function g(c: any): any { return as(c!as any, [c]as any); }", "as"},
		{"function g(): any { return as; }", "as"},
		{"const g = `${a}`;", "a"},
		{"const g = 4 / a / 2;", "a"},
		{"const g = 1; // a", ""},
	} {
		p := link(t, map[string]string{"p": decls + c.stmt + "\n"})
		stmts := p.order[0].stmts
		if got := strings.Join(stmts[len(stmts)-1].uses, " "); got != c.want {
			t.Errorf("%s mentions %q, want %q", c.stmt, got, c.want)
		}
	}
}

// TestParseErrors checks that a text the lowering does not write is an
// error rather than a wrong division.
func TestParseErrors(t *testing.T) {
	for _, c := range []struct{ ts, want string }{
		{"let a: number = 1", "line 1: statement without an end"},
		{"let a: number = 1;\nlet a: number = 2;\n", "line 2: a declared again"},
		{"let [a, b] = f();\n", "line 1: unexpected declaration"},
		{"let a = \"x;\n", "line 1: string without an end"},
		{"let a = `x${1;\n", "line 2: template without an end"},
		{"export default a;\n", "line 1: unexpected export"},
	} {
		if _, err := parse(&lower.Module{TS: c.ts}); err == nil || err.Error() != c.want {
			t.Errorf("%q: got %v, want %s", c.ts, err, c.want)
		}
	}
}

// TestPositions checks that the parts of a package have all its code, each
// piece once and at the source position it had in the package's module, and
// that they export together what it did.
func TestPositions(t *testing.T) {
	l, err := build.Lower(filepath.Join("..", "..", "testdata", "semantics"), []string{"./stdlibuse"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := newProgram(l.Mods, l.Entries)
	if err != nil {
		t.Fatal(err)
	}
	var some []*stmt
	for _, m := range p.order {
		for i, s := range m.stmts {
			if i%7 == 0 {
				some = append(some, s)
			}
		}
	}
	p.markFrom(nil, some)
	mods, err := p.split(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(mods) < len(l.Mods)*3/2 {
		t.Errorf("%d modules, only %d parts", len(l.Mods), len(mods))
	}
	want, got := map[string]int{}, map[string]int{}
	for _, m := range l.Mods {
		addPositions(t, want, m.Path, m)
		addExports(want, m.Path, m)
	}
	for _, m := range mods {
		path, _, _ := strings.Cut(m.Path, "$")
		addPositions(t, got, path, m)
		addExports(got, path, m)
	}
	if len(want) == 0 {
		t.Error("no positions")
	}
	for pos, n := range want {
		if got[pos] != n {
			t.Errorf("%s: %d times, want %d", pos, got[pos], n)
		}
		delete(got, pos)
	}
	for pos := range got {
		t.Errorf("%s is only in a part", pos)
	}
}

// exportList is the list of what a module declares and exports.
var exportList = regexp.MustCompile(`(?m)^export \{ (.*) \};$`)

// addExports counts the exports of m, without those that only its other
// parts import.
func addExports(counts map[string]int, path string, m *lower.Module) {
	for _, list := range exportList.FindAllStringSubmatch(m.TS, -1) {
		for _, x := range strings.Split(list[1], ", ") {
			if !strings.Contains(x, " as $_") {
				counts[path+" exports "+x]++
			}
		}
	}
}

// alias is the end of a name for the import of a part of another package.
var alias = regexp.MustCompile(`(\$[0-9]+)?\$*$`)

// addPositions counts the positions of m by what is there, the word and the
// source position it maps to.
func addPositions(t *testing.T, counts map[string]int, path string, m *lower.Module) {
	t.Helper()
	sm, err := sourcemap.Parse(m.Map)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(m.TS, "\n")
	for _, x := range sm.Mappings {
		word := []rune(string(utf16.Decode(utf16.Encode([]rune(lines[x.GenLine]))[x.GenCol:])))
		n := 0
		for n < len(word) && (word[n] == '_' || word[n] == '$' || unicode.IsLetter(word[n]) || unicode.IsDigit(word[n])) {
			n++
		}
		text := string(word[:n])
		if n == 0 {
			text = string(word[:1])
		} else if n < len(word) && word[n] == '.' {
			text = alias.ReplaceAllString(text, "")
		}
		name, _ := sm.Source(x.Source)
		counts[fmt.Sprintf("%s: %s at %s:%d:%d", path, text, name, x.SrcLine+1, x.SrcCol+1)]++
	}
}

// TestMerge merges the sets of entries of a program divided at random, and of
// small random programs.
func TestMerge(t *testing.T) {
	l, err := build.Lower(filepath.Join("..", "..", "testdata", "semantics"), []string{"./stdlibuse"})
	if err != nil {
		t.Fatal(err)
	}
	for _, cost := range []int{4000, 50_000} {
		p, err := newProgram(l.Mods, l.Entries)
		if err != nil {
			t.Fatal(err)
		}
		markAtRandom(p, 8, 1)
		if saved := testMerge(t, p, cost); saved == 0 {
			t.Errorf("cost %d: nothing merged", cost)
		}
	}
	for seed := range uint64(2000) {
		for _, cost := range []int{0, 20, 200} {
			r := rand.New(rand.NewPCG(seed, 0))
			p := &program{}
			var all []*stmt
			for i := range 2 + r.IntN(5) {
				m := &module{Module: &lower.Module{Path: strconv.Itoa(i)}}
				p.order = append(p.order, m)
				for j := range 2 + r.IntN(6) {
					s := &stmt{mod: m, name: strconv.Itoa(j), end: 1 + r.IntN(100)}
					for range min(r.IntN(3), len(all)) {
						s.deps = append(s.deps, all[r.IntN(len(all))])
					}
					if j > 0 && r.IntN(5) == 0 {
						union(m.stmts[r.IntN(j)], s)
					}
					m.stmts = append(m.stmts, s)
					all = append(all, s)
				}
			}
			for range 2 + r.IntN(5) {
				var from []*stmt
				for range 1 + r.IntN(4) {
					from = append(from, all[r.IntN(len(all))])
				}
				p.markFrom(nil, from)
			}
			testMerge(t, p, cost)
			if t.Failed() {
				t.Fatalf("seed %d", seed)
			}
		}
	}
}

// testMerge merges the sets of p and checks the result.
func testMerge(t *testing.T, p *program, cost int) (saved int) {
	t.Helper()
	used := map[*stmt]set{}
	for _, m := range p.order {
		for _, s := range m.stmts {
			used[s] = s.entries
		}
	}
	before := loaded(p, used, cost)
	saved = p.merge(cost)
	// Where a part has lost what all its entries used, some do not load it.
	after := loaded(p, used, cost)
	if off := before - after - saved; max(off, -off) > saved/10 || cost == 0 && saved > 0 {
		t.Errorf("cost %d: the entries load %d bytes, %d before, merge returned %d", cost, after, before, saved)
	}
	for _, m := range p.order {
		for _, s := range m.stmts {
			if used[s].minus(s.entries) > 0 {
				t.Errorf("cost %d: not all entries that use %s of %s have it", cost, s.name, m.Path)
			}
			for _, d := range s.deps {
				if s.entries.minus(d.entries) > 0 {
					t.Errorf("cost %d: %s of %s without %s of %s, which it needs", cost, s.name, m.Path, d.name, d.mod.Path)
				}
			}
			for _, g := range s.root().together {
				if g.entries.key() != s.entries.key() {
					t.Errorf("cost %d: %s of %s without %s", cost, s.name, m.Path, g.name)
				}
			}
			if m.evals && s.entries.minus(m.evaluated) > 0 {
				t.Errorf("cost %d: %s of %s in entries that do not initialize the package", cost, s.name, m.Path)
			}
		}
	}
	return saved
}

// loaded returns how many bytes the entries of p load together if they use
// the statements as used says: each loads the parts with a statement it
// uses, and those that they import. The parts that the same entries load,
// more than one, make a chunk, which costs each of them cost.
func loaded(p *program, used map[*stmt]set, cost int) (bytes int) {
	type part struct {
		m       *module
		entries string
	}
	partOf := func(s *stmt) part { return part{s.mod, s.entries.key()} }
	stmts := map[part][]*stmt{}
	for s := range used {
		stmts[partOf(s)] = append(stmts[partOf(s)], s)
	}
	by := map[part]set{}
	for i := range p.marked {
		var load func(part)
		load = func(k part) {
			if u := by[k]; u.add(i) {
				by[k] = u
				for _, s := range stmts[k] {
					for _, d := range s.deps {
						load(partOf(d))
					}
				}
			}
		}
		var e set
		e.add(i)
		for s, u := range used {
			if e.minus(u) == 0 {
				load(partOf(s))
			}
		}
	}
	chunks := map[string]int{}
	for k, u := range by {
		chunks[u.key()] = u.len()
		for _, s := range stmts[k] {
			bytes += u.len() * s.size()
		}
	}
	for _, n := range chunks {
		if n > 1 {
			bytes += n * cost
		}
	}
	return bytes
}
