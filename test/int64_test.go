package test

import (
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestRandomInt64 compares random programs computing on int64 and uint64
// with native Go: once with the values goesm chooses to compute on halves
// (internal/lower/pairflow.go), and once with all of them. GOESM_INT64=n
// runs n programs of new seeds, or from 1000, the program of the seed n.
func TestRandomInt64(t *testing.T) {
	requireNode(t)
	seeds := []uint64{1, 2, 3}
	if n, err := strconv.ParseUint(os.Getenv("GOESM_INT64"), 10, 64); err == nil && n >= 1000 {
		seeds = []uint64{n}
	} else if err == nil {
		seeds = nil
		for range n {
			seeds = append(seeds, rand.Uint64())
		}
	}
	runtimes := []string{"node"}
	if hasBun(t) {
		runtimes = append(runtimes, "bun")
	}
	for _, seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			dir := t.TempDir()
			funcs := newInt64Program(seed, 60)
			src := int64Source(funcs)
			for name, text := range map[string]string{"go.mod": "module int64s\n\ngo 1.27\n", "main.go": src} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			bin := filepath.Join(dir, "int64s.exe")
			cmd := exec.Command("go", "build", "-o", bin, ".")
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("go build: %v\n%s\n%s", err, out, src)
			}
			want := strings.Split(runProgram(t, bin).stdout, "\n")
			for _, mode := range []string{"", "all"} {
				t.Setenv("GOESM_SPLIT64", mode)
				bundle := buildPkg(t, dir, ".")
				for _, runtime := range runtimes {
					res := runProgram(t, runtime, bundle)
					got := strings.Split(res.stdout, "\n")
					if len(got) != len(want) {
						t.Errorf("GOESM_SPLIT64=%s %s: %d lines, native Go %d; stderr: %s", mode, runtime, len(got), len(want), res.stderr)
					}
					failed := map[string]bool{}
					for i := range min(len(got), len(want)) {
						name, _, _ := strings.Cut(want[i], " ")
						if got[i] == want[i] || failed[name] {
							continue
						}
						failed[name] = true
						k := slices.IndexFunc(funcs, func(f int64Func) bool { return f.name == name })
						t.Errorf("GOESM_SPLIT64=%s %s: got\n%s\nnative Go\n%s\n%s", mode, runtime, got[i], want[i], funcs[k].text)
					}
				}
			}
		})
	}
}

// int64Header declares what the random functions use. Every function has the
// signature func(a, b uint64, c, d int64, n int) (r uint64, s int64).
const int64Header = `package main

import (
	"fmt"
	"math"
	"math/bits"
)

type named uint64

type state struct {
	u  uint64
	i  int64
	us [4]uint64
	is []int64
}

func (s *state) next(x uint64) uint64 {
	s.u = s.u*6364136223846793005 + x
	s.i ^= int64(s.u >> 7)
	return bits.RotateLeft64(s.u, int(x&63))
}

func (s state) sum() int64 {
	t := s.i + int64(s.u)
	for i, x := range s.us {
		t += int64(x) * int64(i+1)
	}
	for _, x := range s.is {
		t = t<<5 - t + x
	}
	return t
}

func pick(c bool, a, b uint64) uint64 {
	if c {
		return a
	}
	return b
}

func float(x uint64) float64 { return math.Float64frombits(x &^ (1 << 62)) }

var _ = math.Pi

type fn func(a, b uint64, c, d int64, n int) (uint64, int64)

func run(name string, f fn) {
	us := []uint64{0, 1, 3, 0x7fffffff, 0x80000000, 0xffffffff, 0x100000000, 1 << 53, 1<<63 - 1, 1 << 63, 0x9e3779b97f4a7c15, 1<<64 - 1}
	for i, a := range us {
		b := us[(i*5+3)%len(us)]
		func() {
			defer func() {
				e := fmt.Sprint(recover())
				switch e {
				case "<nil>":
				case "runtime error: integer divide by zero", "runtime error: negative shift amount":
					fmt.Println(name, i, "panic") // either, if both operands of an operator panic
				default:
					fmt.Println(name, i, "panic:", e)
				}
			}()
			r, s := f(a, b, int64(b-a), -int64(a>>1), i)
			fmt.Println(name, i, r, s)
		}()
	}
}
`

type int64Func struct{ name, text string }

func int64Source(funcs []int64Func) string {
	var b strings.Builder
	b.WriteString(int64Header)
	for _, f := range funcs {
		b.WriteString("\n" + f.text)
	}
	b.WriteString("\nfunc main() {\n")
	for _, f := range funcs {
		fmt.Fprintf(&b, "\trun(%q, %s)\n", f.name, f.name)
	}
	b.WriteString("}\n")
	return b.String()
}

func newInt64Program(seed uint64, n int) []int64Func {
	r := rand.New(rand.NewPCG(seed, 64))
	var funcs []int64Func
	for i := range n {
		g := &int64Gen{r: r, funcs: funcs}
		name := "f" + strconv.Itoa(i)
		funcs = append(funcs, int64Func{name, g.function(name)})
	}
	return funcs
}

// int64Gen writes a random function. Its expressions have no effects but
// panics (of a division by zero or a negative shift count, which count as the
// same), as Go leaves the order of an effect and a variable's use in one
// expression open.
type int64Gen struct {
	r     *rand.Rand
	funcs []int64Func // the functions it may call
	b     strings.Builder
	vars  []int64Var
	n     int // names
	depth int
	loops int
	lit   bool // in a function literal
}

type int64Var struct {
	name, typ string
	fixed     bool // not to be assigned
}

func (g *int64Gen) function(name string) string {
	named := g.r.IntN(3) == 0
	results := "(uint64, int64)"
	g.vars = []int64Var{{name: "a", typ: "uint64"}, {name: "b", typ: "uint64"}, {name: "c", typ: "int64"}, {name: "d", typ: "int64"}, {name: "n", typ: "int", fixed: true}}
	if named {
		results = "(r uint64, s int64)"
		g.vars = append(g.vars, int64Var{name: "r", typ: "uint64"}, int64Var{name: "s", typ: "int64"})
	}
	g.line("func %s(a, b uint64, c, d int64, n int) %s {", name, results)
	g.line("st := &state{u: a, i: c, is: []int64{c, d, 1, -1}}")
	if named && g.r.IntN(2) == 0 {
		g.line("defer func() {")
		g.block(2)
		g.line("}()")
	}
	for range 3 + g.r.IntN(8) {
		g.stmt()
	}
	if named {
		g.line("r ^= uint64(st.sum())")
		g.line("return")
	} else {
		u, i := []string{"uint64(st.sum())"}, []string{"0"}
		for _, v := range g.vars {
			switch v.typ {
			case "uint64":
				u = append(u, v.name)
			case "int64":
				i = append(i, v.name)
			}
		}
		g.line("return %s, %s", strings.Join(u, "*31 + "), strings.Join(i, " ^ "))
	}
	g.line("}")
	return g.b.String()
}

func (g *int64Gen) line(format string, args ...any) {
	fmt.Fprintf(&g.b, format+"\n", args...)
}

func (g *int64Gen) name() string {
	g.n++
	return "v" + strconv.Itoa(g.n)
}

func (g *int64Gen) one(ss ...string) string { return ss[g.r.IntN(len(ss))] }

func (g *int64Gen) typ() string { return g.one("uint64", "int64") }

// block writes n statements with a scope of their own.
func (g *int64Gen) block(n int) {
	vars := slices.Clone(g.vars)
	g.depth++
	for range n {
		g.stmt()
	}
	g.depth--
	g.vars = vars
}

func (g *int64Gen) declare(name, typ string, fixed bool) {
	g.vars = append(g.vars, int64Var{name, typ, fixed})
}

// assignable returns a variable of type typ to assign, or an element or a
// field.
func (g *int64Gen) assignable(typ string) string {
	if g.r.IntN(5) == 0 {
		if typ == "uint64" {
			return g.one("st.u", "st.us["+g.index()+"]")
		}
		return g.one("st.i", "st.is["+g.index()+"]")
	}
	var names []string
	for _, v := range g.vars {
		if v.typ == typ && !v.fixed {
			names = append(names, v.name)
		}
	}
	return names[len(names)-1-min(g.r.IntN(len(names)), g.r.IntN(len(names)))]
}

func (g *int64Gen) index() string {
	return g.one(strconv.Itoa(g.r.IntN(4)), g.expr("uint64", 0)+"%4", "n&3", "int("+g.expr("int64", 0)+"&3)")
}

func (g *int64Gen) stmt() {
	t := g.typ()
	switch k := g.r.IntN(22); {
	case k < 4:
		n, e := g.name(), g.expr(t, 3)
		g.line("%s", g.one(n+" := "+e, "var "+n+" "+t+" = "+e, "var "+n+" "+t+"\n"+n+" = "+e))
		g.line("_ = %s", n)
		g.declare(n, t, false)
	case k < 7:
		g.line("%s = %s", g.assignable(t), g.expr(t, 3))
	case k < 11:
		op := g.one("+", "-", "*", "&", "|", "^", "&^", "<<", ">>", "/", "%")
		x := g.assignable(t)
		switch op {
		case "<<", ">>":
			g.line("%s %s= %s", x, op, g.count())
		case "/", "%":
			g.line("%s %s= %s", x, op, g.divisor(t))
		default:
			g.line("%s %s= %s", x, op, g.operand(t, 2))
		}
	case k < 12:
		g.line("%s%s", g.assignable(t), g.one("++", "--"))
	case k < 13:
		x, y := g.assignable(t), g.assignable(t)
		if x != y {
			g.line("%s, %s = %s, %s", x, y, g.expr(t, 1), g.expr(t, 2))
		}
	case k < 14:
		n, m := g.name(), g.name()
		g.line("%s, %s := %s", n, m, g.two())
		g.line("_, _ = %s, %s", n, m)
		g.declare(n, "uint64", false)
		g.declare(m, "uint64", false)
	case k < 15:
		g.line("%s, %s = %s", g.one("_", g.assignable("uint64")), "st.us["+g.index()+"]", g.two())
	case k < 16:
		n := g.name()
		g.line("%s := st.next(%s)", n, g.expr("uint64", 2))
		g.line("_ = %s", n)
		g.declare(n, "uint64", false)
	case k < 17 && g.depth == 0 && len(g.funcs) > 0 && len(g.funcs) < 12:
		n, m := g.name(), g.name()
		g.line("%s, %s := %s(%s, %s, %s, %s, n)", n, m, g.funcs[g.r.IntN(len(g.funcs))].name, g.expr("uint64", 1), g.expr("uint64", 1), g.expr("int64", 1), g.expr("int64", 1))
		g.line("_, _ = %s, %s", n, m)
		g.declare(n, "uint64", false)
		g.declare(m, "int64", false)
	case k < 18 && !g.lit && g.loops == 0:
		f, n, p := g.name(), g.name(), g.name()
		g.line("%s := func(%s %s) %s {", f, p, t, t)
		g.lit = true
		vars := slices.Clone(g.vars)
		g.declare(p, t, false)
		g.block(2)
		g.line("return %s", g.expr(t, 2))
		g.lit, g.vars = false, vars
		g.line("}")
		g.line("%s := %s(%s)", n, f, g.expr(t, 1))
		g.line("%s = %s(%s)", n, f, n)
		g.declare(n, t, false)
	case k < 20 && g.loops < 2 && g.depth < 3:
		g.loops++
		vars := slices.Clone(g.vars)
		i := g.name()
		switch g.r.IntN(5) {
		case 0:
			g.line("for %s := %s(0); %s < %d; %s++ {", i, t, i, 1+g.r.IntN(5), i)
			g.declare(i, t, true)
		case 1:
			g.line("for %s := range %s(%d) {", i, t, g.r.IntN(5))
			g.declare(i, t, true)
		case 2:
			g.line("for %s := int64(%d); %s >= -2; %s -= 2 {", i, g.r.IntN(5), i, i)
			g.declare(i, "int64", true)
		case 3:
			g.line("for _, %s := range st.%s {", i, map[string]string{"uint64": "us", "int64": "is"}[t])
			g.declare(i, t, true)
		case 4:
			g.line("for %s := %s; %s != 0; %s = %s >> 9 {", i, g.expr("uint64", 1), i, i, i)
			g.declare(i, "uint64", true)
		}
		g.line("_ = %s", i)
		g.block(1 + g.r.IntN(3))
		if g.r.IntN(4) == 0 {
			g.line("if %s {\n%s\n}", g.cond(1), g.one("break", "continue"))
		}
		g.line("}")
		g.vars = vars
		g.loops--
	case g.depth < 3 && k < 21:
		g.line("if %s {", g.cond(2))
		g.block(1 + g.r.IntN(2))
		if g.r.IntN(2) == 0 {
			g.line("} else {")
			g.block(1 + g.r.IntN(2))
		}
		g.line("}")
	case g.depth < 3:
		g.line("switch %s {", g.expr(t, 2)+" % 5")
		g.line("case %s, 3:", g.expr(t, 1))
		g.block(1)
		g.line("case 0, 1:")
		g.block(1)
		g.line("default:")
		g.block(1)
		g.line("}")
	default:
		g.line("%s ^= %s", g.assignable(t), g.expr(t, 3))
	}
}

// two is a call with two uint64 results.
func (g *int64Gen) two() string {
	x, y := g.expr("uint64", 1), g.expr("uint64", 1)
	switch g.r.IntN(3) {
	case 0:
		return "bits.Mul64(" + x + ", " + y + ")"
	case 1:
		return "bits.Add64(" + x + ", " + y + ", " + g.expr("uint64", 0) + "&1)"
	}
	return "bits.Sub64(" + x + ", " + y + ", " + g.expr("uint64", 0) + ">>63)"
}

var int64Consts = []uint64{1, 2, 3, 5, 7, 10, 16, 60, 100, 255, 1000, 4096, 65535, 65536, 65537, 86400, 1e9, 1 << 31, 1<<32 - 1, 1 << 32, 1<<32 + 1, 0x100000001b3, 1 << 53, 0x9e3779b97f4a7c15 >> 1, 1 << 62, 1<<63 - 1, 1 << 63, 0xbf58476d1ce4e5b9, 1<<64 - 1}

func (g *int64Gen) constant(t string) string {
	c := int64Consts[g.r.IntN(len(int64Consts))]
	if t == "int64" {
		if c >= 1<<63 && g.r.IntN(4) > 0 {
			c >>= 1
		}
		if g.r.IntN(3) == 0 || c >= 1<<63 {
			return "(" + strconv.FormatInt(int64(-c), 10) + ")"
		}
	}
	return strconv.FormatUint(c, 10)
}

// operand is an expression or a constant.
func (g *int64Gen) operand(t string, depth int) string {
	if g.r.IntN(3) == 0 {
		return g.constant(t)
	}
	return g.expr(t, depth)
}

// divisor is rarely zero.
func (g *int64Gen) divisor(t string) string {
	switch g.r.IntN(8) {
	case 0:
		return g.expr(t, 1)
	case 1, 2, 3:
		return "(" + g.expr(t, 1) + " | 1)"
	}
	return g.constant(t)
}

func (g *int64Gen) count() string {
	switch g.r.IntN(8) {
	case 0:
		return "(" + g.expr("uint64", 1) + " & 127)"
	case 1:
		return "uint(" + g.expr("int64", 0) + " & 63)"
	case 2:
		return "n"
	case 3:
		return "(n - 2)"
	case 4:
		return "uint8(" + g.expr("uint64", 0) + ")"
	}
	return strconv.Itoa(g.one1(1, 7, 8, 13, 31, 32, 33, 40, 63, 64, 70, g.r.IntN(64)))
}

func (g *int64Gen) one1(xs ...int) int { return xs[g.r.IntN(len(xs))] }

// expr is an expression of type t (uint64 or int64) that is no constant.
func (g *int64Gen) expr(t string, depth int) string {
	other := map[string]string{"uint64": "int64", "int64": "uint64"}[t]
	if depth == 0 || g.r.IntN(5) == 0 {
		if g.r.IntN(8) == 0 {
			if t == "uint64" {
				return g.one("st.u", "st.us[n&3]")
			}
			return g.one("st.i", "st.is[n&3]")
		}
		var names []string
		for _, v := range g.vars {
			if v.typ == t {
				names = append(names, v.name)
			}
		}
		return names[len(names)-1-min(g.r.IntN(len(names)), g.r.IntN(len(names)))]
	}
	depth--
	switch g.r.IntN(20) {
	case 0, 1, 2, 3, 4, 5:
		return "(" + g.expr(t, depth) + " " + g.one("+", "-", "*", "&", "|", "^", "&^") + " " + g.operand(t, depth) + ")"
	case 6:
		return "(" + g.constant(t) + " " + g.one("+", "-", "*", "&", "|", "^", "&^") + " " + g.expr(t, depth) + ")"
	case 7, 8:
		return "(" + g.expr(t, depth) + " " + g.one("/", "%") + " " + g.divisor(t) + ")"
	case 9, 10, 11:
		return "(" + g.expr(t, depth) + " " + g.one("<<", ">>") + " " + g.count() + ")"
	case 12:
		return "(" + g.one("-", "^", "+") + g.expr(t, depth) + ")"
	case 13, 14:
		return t + "(" + g.expr(other, depth) + ")"
	case 15:
		// Through a narrower type.
		return t + "(" + g.one("uint8", "int8", "uint16", "int16", "uint32", "int32") + "(" + g.expr(g.typ(), depth) + "))"
	case 16:
		// int is a JS number, exact below 2^53.
		return t + "(" + g.one("int", "uint") + "(" + g.expr("uint64", depth) + ">>" + g.one("13", "20", "33", "50") + ")" + g.one("", "*3", "-5") + ")"
	case 17:
		return g.one("min", "max") + "(" + g.expr(t, depth) + ", " + g.operand(t, depth) + ")"
	case 18:
		if t == "int64" {
			return "int64(" + g.expr("uint64", depth) + ")"
		}
		x := g.expr("uint64", depth)
		return g.one("bits.RotateLeft64("+x+", "+g.one("n", "-n", "13", "32", "45", "64", "-7")+")",
			"bits.ReverseBytes64("+x+")", "bits.Reverse64("+x+")", "math.Float64bits(float("+x+"))",
			"pick("+g.cond(depth)+", "+x+", "+g.expr("uint64", depth)+")", "uint64(named("+x+") * 3)")
	}
	x := g.expr("uint64", depth)
	return t + "(" + g.one("bits.Len64("+x+")", "uint(bits.LeadingZeros64("+x+"))", "bits.TrailingZeros64("+x+")", "int32(bits.OnesCount64("+x+"))",
		"len(fmt.Sprint("+x+"))", "float64("+x+")/4", "math.Abs(float64("+g.expr("int64", depth)+"))/4") + ")"
}

func (g *int64Gen) cond(depth int) string {
	t := g.typ()
	c := g.expr(t, depth) + " " + g.one("==", "!=", "<", "<=", ">", ">=") + " " + g.one(g.operand(t, depth), "0")
	switch g.r.IntN(5) {
	case 0:
		return "(" + c + ") && n > 2"
	case 1:
		return "!(" + c + ")"
	}
	return c
}
