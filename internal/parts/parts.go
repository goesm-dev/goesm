// Package parts divides the modules of a program with several entries
// between them (goesm emit-ts -parts).
//
// A bundler puts a module in one chunk, and a page loads the chunks of the
// modules it imports, whatever it uses of them. goesm emits one module per
// Go package: when one page calls time.Now and another formats and parses
// times, both load what the other one needs of package time, and an app's
// own packages, which its pages share, are loaded whole by each of them.
//
// Split writes the declarations of a package that the same entries use to a
// module of their own, a part, so that a bundler can put each in a chunk
// that only those entries load. The part of p.ts with what runs when the
// package is initialized stays at p.ts; the others are p$1.ts, p$2.ts and so
// on ("$" cannot occur in an import path). An entry with several parts is a
// module that exports what they do. Declarations no entry uses are left out.
//
// The program does the same as before:
//
//   - Every statement is in one part, with those that assign the variables
//     it declares, as an imported binding cannot be assigned.
//   - A part imports only parts that at least the same entries use, in
//     packages its own one imports, or in its own package parts that more
//     entries use: the imports have no cycle.
//   - The parts at p.ts import each other as the modules did, so the
//     statements with effects run in the same order. What is evaluated
//     elsewhere, with the first part that needs it and later perhaps when a
//     page loads more, are declarations whose value does not depend on when
//     that is (movable).
//
// Split works on the TypeScript that the lowering returns, of which the
// module cache may hold a part, and moves its source maps along.
package parts

import (
	"fmt"
	"math/bits"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/goesm-dev/goesm/internal/lower"
)

// Split returns the modules of a program whose entries are the packages
// entries, divided as the package comment describes. A program with one
// entry stays as it is.
func Split(mods []*lower.Module, entries []string) ([]*lower.Module, error) {
	if len(entries) < 2 {
		return mods, nil
	}
	p, err := newProgram(mods, entries)
	if err != nil {
		return nil, err
	}
	return p.split(chunkCost)
}

// SplitAtRandom is Split for a program that has n more entries, each of
// which uses some of its declarations chosen at random, and in which a chunk
// costs little: goesm's tests run their programs divided this way.
func SplitAtRandom(mods []*lower.Module, entries []string, n int, seed uint64) ([]*lower.Module, error) {
	p, err := newProgram(mods, entries)
	if err != nil {
		return nil, err
	}
	markAtRandom(p, n, seed)
	return p.split(100)
}

func markAtRandom(p *program, n int, seed uint64) {
	r := rand.New(rand.NewPCG(seed, 0))
	for i := range n {
		// The first one uses the most, as what a declaration needs comes
		// with it.
		var from []*stmt
		for _, m := range p.order {
			for _, s := range m.stmts {
				if s.name != "" && r.IntN(20<<(2*i)) == 0 {
					from = append(from, s)
				}
			}
		}
		p.markFrom(nil, from)
	}
}

// newProgram parses the modules and marks what the entries use.
func newProgram(mods []*lower.Module, entries []string) (*program, error) {
	p := &program{mods: map[string]*module{}, entries: entries}
	for _, lm := range mods {
		m, err := parse(lm)
		if err != nil {
			return nil, fmt.Errorf("the module of %s: %v", lm.Path, err)
		}
		p.mods[lm.Path] = m
		p.order = append(p.order, m)
	}
	for _, m := range p.order {
		if err := p.link(m); err != nil {
			return nil, fmt.Errorf("the module of %s: %v", m.Path, err)
		}
	}
	p.findEvaluated()
	for _, e := range entries {
		p.markEntry(p.mods[e])
	}
	return p, nil
}

// split divides the modules between the entries, for a cost of a chunk
// (merge).
func (p *program) split(cost int) ([]*lower.Module, error) {
	p.merge(cost)
	for _, m := range p.order {
		p.divide(m)
	}
	var out []*lower.Module
	for _, m := range p.order {
		ms, err := p.write(m)
		if err != nil {
			return nil, fmt.Errorf("the module of %s: %v", m.Path, err)
		}
		out = append(out, ms...)
	}
	return out, nil
}

type program struct {
	mods    map[string]*module // by import path
	order   []*module
	entries []string
	marked  int // the number of entries whose statements are marked
}

// module is the module of a Go package, divided into its statements.
type module struct {
	*lower.Module
	src     string // the TypeScript without its map
	toks    []token
	head    string // the comments at its start
	imports []*importDecl
	// bare are the packages it imports to initialize them first.
	bare    []string
	program *importDecl       // the import of the runtime's program.ts
	aliases map[string]string // namespace import of a package -> import path
	locals  map[string]bool   // names imported from the runtime and from JavaScript
	exports []export          // in order
	byName  map[string]string // exported name -> name in the module
	stmts   []*stmt
	names   map[string]*stmt // the declaration of each name
	idents  map[string]bool  // every identifier in it

	evals     bool // initializing the package or one it imports has an effect
	evaluated set  // the entries that initialize it
	parts     []*part
}

type importDecl struct {
	text    string
	literal string // the specifier as it is written
	spec    string
	locals  []string
	js      bool // a //goesm:import module, not a package or the runtime
}

type export struct {
	local, name string
	text        string // as it is written
}

// stmt is a top-level statement: a declaration of one name, or a statement
// with an effect, such as an assignment or a call.
type stmt struct {
	mod         *module
	start, end  int    // its text: whole lines
	first, last int    // its tokens
	line        int    // of start
	kind        string // function, class, const or let; "" for others
	name        string
	init        int // the first token of the initializer, 0 without one
	effect      bool
	flush       bool     // $rt.flushTypes(), which sets up the types declared before
	defines     bool     // declares a type that flushTypes sets up
	generic     bool     // declares a generic type, whose function sets one up for its arguments
	uses        []string // names of the module and imports from elsewhere
	members     []member // names of other packages
	assigns     []assignment
	deps        []*stmt
	with        *stmt // the statement standing for the ones that have to be in one part
	together    []*stmt
	fixed       bool // stays with the initialization of the package
	reassigned  bool // code that may run later assigns the variable it declares
	entries     set
	group       *group
	part        *part
}

// member is a mention of alias.name.
type member struct {
	tok         int // of the alias
	alias, name string
	to          *stmt
}

// assignment is an assignment to a variable of the module.
type assignment struct {
	name  string
	later bool // not by the statement itself, but by a function or a block in it
}

// set is a set of entries, by index.
type set []uint64

func (s *set) add(i int) bool {
	for len(*s) <= i/64 {
		*s = append(*s, 0)
	}
	if (*s)[i/64]&(1<<(i%64)) != 0 {
		return false
	}
	(*s)[i/64] |= 1 << (i % 64)
	return true
}

func (s set) len() int { return s.minus(nil) }

// minus returns how many entries are in s and not in t.
func (s set) minus(t set) int {
	n := 0
	for i, w := range s {
		if i < len(t) {
			w &^= t[i]
		}
		n += bits.OnesCount64(w)
	}
	return n
}

func (s set) union(t set) set {
	if len(s) < len(t) {
		s, t = t, s
	}
	u := slices.Clone(s)
	for i, w := range t {
		u[i] |= w
	}
	return u
}

// key is the same for two sets with the same entries.
func (s set) key() string {
	var b strings.Builder
	for _, w := range s {
		fmt.Fprintf(&b, "%016x", w)
	}
	return strings.TrimRight(b.String(), "0")
}
