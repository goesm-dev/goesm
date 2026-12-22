package parts

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/txtar"

	"github.com/goesm-dev/goesm/internal/lower"
	"github.com/goesm-dev/goesm/internal/sourcemap"
)

var update = flag.Bool("update", false, "write what Split returns to the files of testdata")

// TestSplit divides small programs written the way the lowering writes
// modules. A file of testdata has the modules of one as in/<path>.ts and
// those that Split makes of them as out/<path>.ts; the lines "entries:" and
// "after:" of its comment name its entries and set Module.After.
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
			for line := range strings.Lines(string(ar.Comment)) {
				if s, ok := strings.CutPrefix(line, "entries:"); ok {
					entries = strings.Fields(s)
				}
				if s, ok := strings.CutPrefix(line, "after:"); ok {
					f := strings.Fields(s)
					after[f[0]] = f[1]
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
			out, err := Split(mods, entries)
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
let imported: string = /* @__PURE__ */ (() => $jsabi.jsString($js1))();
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
let fixedLater: any = /* @__PURE__ */ (() => handler)();
let fixedEffect: number = f(2);
const $z1 = () => 0;
const typed = (a: number): number => (count + a);
const pointer = /* @__PURE__ */ (() => $rt.ptrTo(T$type))();
class T { constructor(public v: number) {} }
const T$type = /* @__PURE__ */ $rt.defined("p", "T", () => {
  $rt.setUnderlying(T$type, $rt.structOf([["v", $rt.tInt]], T), T);
});
$rt.flushTypes();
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
