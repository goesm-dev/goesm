package test

import (
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestRandomInts compares random functions over 8- to 32-bit integers with
// native Go: arithmetic whose intermediate results leave the range of their
// type, shifts by constant, masked and arbitrary counts, conversions between
// all integer types, and uint32 variables assigned in every form, which
// internal/lower/int32.go computes modulo 2^32 and holds as int32 values.
// Each program is built as it is and with GOESM_INT32=all, which holds every
// uint32 variable that can be so.
//
// GOESM_INTS=n runs n programs of new seeds.
func TestRandomInts(t *testing.T) {
	requireNode(t)
	goesm := filepath.Join(t.TempDir(), "goesm.exe")
	if out, err := exec.Command("go", "build", "-o", goesm, "../cmd/goesm").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	seeds := []uint64{1, 2, 3}
	if n, err := strconv.Atoi(os.Getenv("GOESM_INTS")); err == nil {
		seeds = nil
		for range n {
			seeds = append(seeds, rand.Uint64())
		}
	}
	for _, seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			prog := newIntProgram(seed, 200)
			for name, text := range map[string]string{"go.mod": "module ints\n\ngo 1.27\n", "main.go": prog.source()} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			bin := filepath.Join(dir, "native.exe")
			cmd := exec.Command("go", "build", "-o", bin, ".")
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("go build: %v\n%s\n%s", err, out, prog.source())
			}
			want := strings.Split(runProgram(t, bin).stdout, "\n")
			for _, mode := range []string{"", "all"} {
				cmd := exec.Command(goesm, "build", "-o", "dist"+mode, ".")
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "GOESM_INT32="+mode)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("goesm build: %v\n%s", err, out)
				}
				res := runProgram(t, "node", filepath.Join(dir, "dist"+mode, "ints.js"))
				got := strings.Split(res.stdout, "\n")
				if len(got) != len(want) {
					t.Fatalf("GOESM_INT32=%s: %d lines, native Go %d; stderr: %s", mode, len(got), len(want), res.stderr)
				}
				for i := range want {
					if got[i] == want[i] {
						continue
					}
					text := ""
					if i < len(prog.funcs) {
						text = prog.funcs[i]
					}
					t.Errorf("GOESM_INT32=%s: got %q, native Go %q:\n%s", mode, got[i], want[i], text)
				}
			}
		})
	}
}

// intBits are the types of the variables and expressions of a program, with
// their sizes; uint32 is drawn more often than the others.
var (
	intTypes = []string{"uint32", "uint32", "uint32", "int32", "uint16", "int16", "uint8", "int8"}
	intBits  = map[string]int{"uint32": 32, "int32": 32, "uint16": 16, "int16": 16, "uint8": 8, "int8": 8}
)

type intVar struct{ name, typ string }

// intProgram makes the functions of a program. Function i prints line i of
// its output.
type intProgram struct {
	r     *rand.Rand
	funcs []string
	calls []string
	vars  []intVar // those in scope
	n     int      // variables declared so far
}

const intHeader = `package main

import (
	"fmt"
	"math/bits"
)

type named uint32

var (
	array [16]uint32
	slice = make([]uint32, 16)
	text  = []byte("The quick brown fox jumps over the lazy dog")
	seed  uint32 = 2463534242
)

func pair(a, b uint32) (uint32, uint32) {
	a ^= b << 3
	b += a
	return b, a
}

func same(x uint32) uint32 { return x }

func next() uint32 {
	seed ^= seed << 13
	seed ^= seed >> 17
	seed ^= seed << 5
	switch {
	case seed%5 == 0:
		return seed >> 27
	case seed%7 == 0:
		return -(seed >> 28)
	}
	return seed
}

var _ = bits.RotateLeft32(1, 1)

`

func newIntProgram(seed uint64, n int) *intProgram {
	p := &intProgram{r: rand.New(rand.NewPCG(seed, 0))}
	for i := range n {
		var params, args []string
		p.vars = nil
		for j := range 2 + p.r.IntN(4) {
			v := intVar{fmt.Sprintf("p%d", j), p.typ()}
			p.vars = append(p.vars, v)
			params = append(params, v.name+" "+v.typ)
			args = append(args, v.typ+"(next())")
		}
		body := p.stmts(1, 2)
		for _, v := range p.vars {
			body = append(body, "\tr = r*31 + uint64("+v.name+")")
		}
		p.funcs = append(p.funcs, fmt.Sprintf("func f%d(%s) (r uint64) {\n%s\n\tif %s {\n\t\tr++\n\t}\n\treturn\n}\n", i, strings.Join(params, ", "), strings.Join(body, "\n"), p.cond()))
		p.calls = append(p.calls, fmt.Sprintf("f%d(%s)", i, strings.Join(args, ", ")))
	}
	return p
}

func (p *intProgram) source() string {
	var b strings.Builder
	b.WriteString(intHeader)
	for _, f := range p.funcs {
		b.WriteString(f + "\n")
	}
	b.WriteString("func main() {\n\tfor i := range array {\n\t\tarray[i], slice[i] = next(), next()\n\t}\n")
	for _, c := range p.calls {
		b.WriteString("\tfor range 12 {\n\t\tfmt.Print(" + c + ", \" \")\n\t}\n\tfmt.Println()\n")
	}
	b.WriteString("\tfmt.Println(array, slice)\n}\n")
	return b.String()
}

func (p *intProgram) pick(s ...string) string { return s[p.r.IntN(len(s))] }
func (p *intProgram) typ() string             { return p.pick(intTypes...) }

// names returns the variables of type t in scope.
func (p *intProgram) names(t string) []string {
	var names []string
	for _, v := range p.vars {
		if v.typ == t {
			names = append(names, v.name)
		}
	}
	return names
}

// constant returns a constant of type t, often one at the ends of its range.
func (p *intProgram) constant(t string) string {
	bits := intBits[t]
	random := p.r.Int64N(1 << bits)
	if t[0] == 'u' {
		return p.pick("0", "1", "2", "3", "7", "31", fmt.Sprint(1<<bits-1), fmt.Sprint(1<<(bits-1)), fmt.Sprint(1<<(bits-1)-1), fmt.Sprint(random), fmt.Sprint(random))
	}
	return p.pick("0", "1", "(-1)", "2", fmt.Sprintf("(-%d)", 1<<(bits-1)), fmt.Sprint(1<<(bits-1)-1), fmt.Sprintf("(%d)", random-1<<(bits-1)))
}

// leaf returns an operand of type t that is no constant.
func (p *intProgram) leaf(t string) string {
	index := "3"
	if u := p.names("uint32"); len(u) > 0 {
		index = p.pick(u...)
	}
	names := p.names(t)
	switch {
	case t == "uint32" && (len(names) == 0 || p.r.IntN(4) == 0):
		return p.pick("array", "slice") + "[" + index + "&15]"
	case t == "uint8" && (len(names) == 0 || p.r.IntN(4) == 0):
		return "text[" + index + "%43]"
	case len(names) == 0:
		return t + "(len(text))"
	}
	return p.pick(names...)
}

// expr returns an expression of type t with operators nested up to depth
// deep.
func (p *intProgram) expr(t string, depth int) string {
	x := p.r.IntN(100)
	other := func() string { return p.expr(p.typ(), depth-1) }
	switch {
	case depth <= 0 || x < 12:
		return p.leaf(t)
	case x < 60:
		y := p.constant(t)
		if p.r.IntN(4) > 0 {
			y = p.expr(t, depth-1)
		}
		return fmt.Sprintf("(%s %s %s)", p.expr(t, depth-1), p.pick("+", "+", "-", "*", "&", "|", "^", "^", "&^"), y)
	case x < 66:
		return fmt.Sprintf("(%s %s %s)", p.expr(t, depth-1), p.pick("/", "%"), p.pick("3", "7", "10", "("+p.expr(t, 1)+"|1)"))
	case x < 80:
		return fmt.Sprintf("(%s %s %s)", p.expr(t, depth-1), p.pick("<<", ">>"), p.count(intBits[t]))
	case x < 86:
		return "(" + p.pick("-", "^", "+") + p.expr(t, depth-1) + ")"
	case x < 88:
		return fmt.Sprintf("%s(int(%s) %s int(%s))", t, other(), p.pick("+", "-", "&", "|", "^"), other())
	case x < 89:
		return fmt.Sprintf("%s(uint(%s) %s uint(%s))", t, p.expr("uint32", depth-1), p.pick("+", "&", "|", "^"), p.expr("uint16", depth-1))
	case x < 91:
		u := p.pick("uint64", "int64")
		return fmt.Sprintf("%s(%s(%s) %s %s(%s))", t, u, other(), p.pick("+", "*", "^"), u, other())
	case x < 92:
		return fmt.Sprintf("%s(named(%s) ^ named(%s))", t, other(), p.expr("uint32", depth-1))
	case x < 96 || t != "uint32":
		return t + "(" + other() + ")"
	}
	return fmt.Sprintf("bits.RotateLeft32(%s, %s)", p.expr(t, depth-1), p.pick(fmt.Sprint(p.r.IntN(80)-40), "int("+p.expr("int8", 1)+")"))
}

// count returns a shift count for a value of n bits, which may be larger.
func (p *intProgram) count(n int) string {
	return p.pick(fmt.Sprint(p.r.IntN(40)), fmt.Sprint(p.r.IntN(n)), "("+p.expr("uint32", 1)+"&31)", "("+p.expr("uint32", 1)+"%32)", "("+p.expr("uint32", 1)+"&63)", p.expr("uint8", 1))
}

func (p *intProgram) cond() string {
	t := p.typ()
	y := p.constant(t)
	if p.r.IntN(3) > 0 {
		y = p.expr(t, 1)
	}
	return p.expr(t, 2) + " " + p.pick("==", "!=", "<", "<=", ">", ">=") + " " + y
}

// stmts returns a block of statements, with blocks nested up to depth deep.
func (p *intProgram) stmts(indent, depth int) []string {
	var out []string
	tabs := strings.Repeat("\t", indent)
	ln := func(format string, args ...any) { out = append(out, tabs+fmt.Sprintf(format, args...)) }
	declare := func(t string) string {
		name := fmt.Sprintf("v%d", p.n)
		p.n++
		p.vars = append(p.vars, intVar{name, t})
		return name
	}
	for range 2 + p.r.IntN(4) {
		t := p.typ()
		names := p.names(t)
		words := p.names("uint32")
		p.r.Shuffle(len(words), func(i, j int) { words[i], words[j] = words[j], words[i] })
		x := p.r.IntN(100)
		switch {
		case x < 20 || len(names) == 0:
			val := p.expr(t, 3)
			name := declare(t)
			ln(p.pick("%[1]s := %[2]s(%[3]s)", "var %[1]s %[2]s = %[3]s"), name, t, val)
			ln("_ = %s", name)
		case x < 40:
			ln("%s = %s", p.pick(names...), p.expr(t, 3))
		case x < 60:
			name := p.pick(names...)
			switch op := p.pick("+", "-", "*", "&", "|", "^", "&^", "<<", ">>", "/", "%"); op {
			case "<<", ">>":
				ln("%s %s= %s", name, op, p.count(intBits[t]))
			case "/", "%":
				ln("%s %s= (%s | 1)", name, op, p.expr(t, 2))
			default:
				ln("%s %s= %s", name, op, p.expr(t, 2))
			}
		case x < 65:
			ln("%s%s", p.pick(names...), p.pick("++", "--"))
		case x < 72 && len(words) > 2:
			ln("%s, %s, %s = %s, %s, %s", words[0], words[1], words[2], p.expr("uint32", 2), words[0], p.expr("uint32", 1))
		case x < 76 && len(words) > 1:
			ln("%s, %s = pair(%s, %s)", words[0], words[1], p.expr("uint32", 1), p.expr("uint32", 1))
		case x < 82:
			ln("%s[%s&15] %s= %s", p.pick("array", "slice"), p.expr("uint32", 1), p.pick("", "+", "^", "|", "*"), p.expr("uint32", 2))
		case x < 84 && len(words) > 0:
			ln("func() { %s ^= same(%[1]s) }()", words[0])
		case depth > 0:
			scope := len(p.vars)
			switch p.r.IntN(3) {
			case 0:
				ln("for i := uint32(0); i < %d; i++ {", 2+p.r.IntN(7))
				val := "i * " + p.constant("uint32")
				name := declare("uint32")
				ln("\t%s := %s", name, val)
				ln("\t_ = %s", name)
			case 1:
				ln("if %s {", p.cond())
			case 2:
				ln("for _, c := range %s {", p.pick("array", fmt.Sprintf("slice[:%d]", 1+p.r.IntN(15))))
				p.vars = append(p.vars, intVar{"c", "uint32"})
				ln("\tc += %s", p.constant("uint32"))
			}
			out = append(out, p.stmts(indent+1, depth-1)...)
			ln("}")
			p.vars = p.vars[:scope]
		}
	}
	return out
}
