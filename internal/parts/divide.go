package parts

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/goesm-dev/goesm/internal/lower"
	"github.com/goesm-dev/goesm/internal/sourcemap"
)

// findEvaluated finds the packages whose initialization has an effect or
// a value that depends on when it is computed, and the entries that
// initialize them.
func (p *program) findEvaluated() {
	for _, m := range p.order {
		for _, s := range m.stmts {
			s.fixed = s.effect || !s.flush && (s.kind == "let" || s.kind == "const") && !m.movable(s)
		}
	}
	const (
		visiting = 1
		done     = 2
	)
	state := map[*module]int{}
	var visit func(m *module)
	visit = func(m *module) {
		if state[m] != 0 {
			return
		}
		state[m] = visiting
		m.evals = m.program != nil || slices.ContainsFunc(m.stmts, func(s *stmt) bool { return s.fixed }) ||
			slices.ContainsFunc(m.imports, func(d *importDecl) bool { return d.js })
		var bare []string
		for _, b := range m.bare {
			visit(p.mods[b])
			if b != m.After && p.mods[b].evals {
				m.evals = true
				bare = append(bare, b)
			}
		}
		// A package whose initialization may block goes before m only if
		// initializing m does something.
		if m.After != "" && m.evals {
			bare = append(bare, m.After)
			slices.Sort(bare) // as the lowering does
		}
		m.bare = bare
		state[m] = done
	}
	for _, m := range p.order {
		visit(m)
	}
}

// markEntry marks what the entry m uses: its exports, and what runs when it
// and the packages it imports are initialized.
func (p *program) markEntry(m *module) {
	var from []*stmt
	for _, x := range m.exports {
		if s := m.names[x.local]; s != nil {
			from = append(from, s)
		}
	}
	p.markFrom(m, from)
}

// markFrom marks the statements that a new entry uses, which uses those of
// from itself, and the packages it initializes: main, if it is not nil, and
// those of the statements, with the packages they import.
func (p *program) markFrom(main *module, from []*stmt) {
	i := p.marked
	p.marked++
	var queue []*stmt
	var evaluate func(m *module)
	use := func(s *stmt) {
		group := s.root().together
		if len(group) == 0 {
			group = []*stmt{s}
		}
		for _, g := range group {
			if g.entries.add(i) {
				queue = append(queue, g)
			}
		}
	}
	evaluate = func(m *module) {
		if !m.evals || !m.evaluated.add(i) {
			return
		}
		for _, b := range m.bare {
			evaluate(p.mods[b])
		}
		for _, s := range m.stmts {
			if s.fixed {
				use(s)
			}
		}
	}
	if main != nil {
		evaluate(main)
	}
	for _, s := range from {
		use(s)
	}
	for len(queue) > 0 {
		s := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		evaluate(s.mod)
		for _, d := range s.deps {
			use(d)
		}
	}
}

// part is the module of the statements of a package that the same entries
// use.
type part struct {
	mod     *module
	key     string
	entries int    // how many
	first   bool   // what runs when the package is initialized is here
	path    string // of its module, as Module.Path
	index   int
	stmts   []*stmt
	shared  map[string]bool // its names that other parts of the package use
}

// divide makes the parts of m.
func (p *program) divide(m *module) {
	byKey := map[string]*part{}
	add := func(s set) *part {
		k := s.key()
		if byKey[k] == nil {
			byKey[k] = &part{mod: m, key: k, entries: s.len(), shared: map[string]bool{}}
			m.parts = append(m.parts, byKey[k])
		}
		return byKey[k]
	}
	if m.evals {
		add(m.evaluated).first = true
	}
	for _, s := range m.stmts {
		if s.flush || s.name == "$ir" {
			continue // each part that needs one has its own
		}
		s.part = add(s.entries)
		s.part.stmts = append(s.part.stmts, s)
	}
	// The part at the package's path is the one its initialization is in,
	// or else the one most entries use. An entry's exports are there.
	sort.SliceStable(m.parts, func(i, j int) bool {
		a, b := m.parts[i], m.parts[j]
		if a.first != b.first {
			return a.first
		}
		return a.entries > b.entries
	})
	n := 0
	if len(m.parts) > 1 && slices.Contains(p.entries, m.Path) {
		n = 1
	}
	for _, pt := range m.parts {
		pt.path, pt.index = m.Path, n
		if n > 0 {
			pt.path += "$" + strconv.Itoa(n)
		}
		n++
	}
}

// write writes the modules of the parts of m.
func (p *program) write(m *module) ([]*lower.Module, error) {
	sm, err := sourcemap.Parse(m.Map)
	if err != nil {
		return nil, err
	}
	for _, pt := range m.parts {
		for _, s := range pt.stmts {
			for _, d := range s.deps {
				if d.mod == m && d.part != pt {
					d.part.shared[d.name] = true
				}
			}
		}
	}
	// The mappings of each line, which JSON sorts.
	lines := make([]int, strings.Count(m.src, "\n")+2)
	for i, k := 0, 0; i < len(lines); i++ {
		for k < len(sm.Mappings) && sm.Mappings[k].GenLine < i {
			k++
		}
		lines[i] = k
	}
	var out []*lower.Module
	if len(m.parts) > 1 && m.parts[0].path != m.Path {
		out = append(out, p.entryModule(m))
	}
	for _, pt := range m.parts {
		lm, err := p.writePart(pt, sm, lines)
		if err != nil {
			return nil, err
		}
		if pt.path == m.Path {
			lm.DTS = m.DTS
		}
		out = append(out, lm)
	}
	return out, nil
}

// entryModule is the module of an entry with several parts: it exports
// what they do.
func (p *program) entryModule(m *module) *lower.Module {
	var b strings.Builder
	b.WriteString(m.head)
	for _, pt := range m.parts {
		if pt.first {
			b.WriteString(importLine("", m.Path, pt.path))
		}
		var names []string
		for _, x := range m.exports {
			if s := m.names[x.local]; s != nil && s.part == pt {
				names = append(names, exportName(x))
			}
		}
		if len(names) > 0 {
			fmt.Fprintf(&b, "export { %s } from %s;\n", strings.Join(names, ", "), specifier(m.Path, pt.path))
		}
	}
	return newModule(m, m.Path, b.String(), sourcemap.NewBuilder(), m.DTS)
}

// exportName is how a name of an export list is written to refer to it: a
// string for one that is not an identifier.
func exportName(x export) string {
	if i := strings.Index(x.text, " as "); i >= 0 {
		return x.text[i+len(" as "):]
	}
	return x.text
}

func newModule(m *module, path, ts string, sm *sourcemap.Builder, dts string) *lower.Module {
	data := sm.JSON(path[strings.LastIndexByte(path, '/')+1:] + ".ts")
	return &lower.Module{Path: path, TS: ts + sourcemap.InlineComment(data), Map: data, Native: m.Native, Files: m.Files, DTS: dts}
}

func specifier(from, to string) string {
	return strconv.Quote(lower.RelSpecifier(from, lower.ModuleFile(to)))
}

func importLine(names, from, to string) string {
	if names != "" {
		names += " from "
	}
	return "import " + names + specifier(from, to) + ";\n"
}

// writePart writes one part: what it imports, its statements in their
// order, and what it exports.
func (p *program) writePart(pt *part, sm *sourcemap.Builder, lines []int) (*lower.Module, error) {
	m := pt.mod
	used := map[string]bool{}            // names imported from the runtime and from JavaScript
	aliases := map[*part]string{}        // namespace imports of the parts of other packages
	from := map[*part]map[string]bool{}  // names of the other parts of the package
	type importOf struct{ of, part int } // to sort them: by the import in m, then the part
	order := map[*part]importOf{}
	position := map[string]int{}
	for i, d := range m.imports {
		for _, l := range d.locals {
			position[l] = i
		}
	}
	var body strings.Builder
	line := 0
	out := sourcemap.NewBuilder()
	defines := false
	for _, s := range m.stmts {
		if s.flush && defines {
			body.WriteString(m.src[s.start:s.end])
			line += strings.Count(m.src[s.start:s.end], "\n")
			defines = false
			used["$rt"] = true
		}
		if s.part != pt {
			continue
		}
		defines = defines || s.defines
		for _, n := range s.uses {
			switch d := m.names[n]; {
			case d == nil || n == "$ir":
				used[n] = true
			case d.part != pt:
				if from[d.part] == nil {
					from[d.part] = map[string]bool{}
				}
				from[d.part][n] = true
			}
		}
		// Names of another package go through an import of their part.
		var edits []edit
		for _, x := range s.members {
			alias, ok := aliases[x.to.part]
			if !ok {
				alias = x.alias
				if i := x.to.part.index; i > 0 {
					for alias = fmt.Sprintf("%s$%d", x.alias, i); m.idents[alias]; {
						alias += "$"
					}
				}
				aliases[x.to.part] = alias
				order[x.to.part] = importOf{position[x.alias], x.to.part.index}
			}
			if alias != x.alias {
				edits = append(edits, edit{m.toks[x.tok].start, len(x.alias), alias})
			}
		}
		line = m.copyStmt(s, edits, &body, line, sm, lines, out)
	}

	isUsed := func(d *importDecl) bool {
		return slices.ContainsFunc(d.locals, func(l string) bool { return used[l] })
	}
	var b strings.Builder
	b.WriteString(m.head)
	for _, d := range m.imports {
		if !d.js && isUsed(d) {
			b.WriteString(d.text)
		}
	}
	if pt.first {
		if m.program != nil {
			b.WriteString(m.program.text)
		}
		for _, e := range m.bare {
			b.WriteString(importLine("", m.Path, p.mods[e].parts[0].path))
		}
	}
	others := make([]*part, 0, len(aliases))
	for o := range aliases {
		others = append(others, o)
	}
	sort.Slice(others, func(i, j int) bool {
		a, b := order[others[i]], order[others[j]]
		return a.of < b.of || a.of == b.of && a.part < b.part
	})
	for _, o := range others {
		b.WriteString(importLine("* as "+aliases[o], m.Path, o.path))
	}
	for _, d := range m.imports {
		switch {
		case !d.js:
		case isUsed(d):
			b.WriteString(d.text)
		case pt.first:
			// What uses its exports is in other parts.
			b.WriteString("import " + d.literal + ";\n")
		}
	}
	for _, o := range m.parts {
		if len(from[o]) == 0 {
			continue
		}
		var names []string
		for n := range from[o] {
			names = append(names, "$_"+n+" as "+n)
		}
		slices.Sort(names)
		b.WriteString(importLine("{ "+strings.Join(names, ", ")+" }", m.Path, o.path))
	}
	if used["$ir"] {
		b.WriteString("let $ir: any;\n")
	}
	out.Shift(strings.Count(b.String(), "\n"))
	b.WriteString(body.String())
	var exports []string
	for _, x := range m.exports {
		if s := m.names[x.local]; s != nil && s.part == pt {
			exports = append(exports, x.text)
		}
	}
	var shared []string
	for n := range pt.shared {
		if m.byName["$_"+n] != "" {
			return nil, fmt.Errorf("it exports $_%s", n)
		}
		shared = append(shared, n+" as $_"+n)
	}
	slices.Sort(shared)
	if exports = append(exports, shared...); len(exports) > 0 {
		fmt.Fprintf(&b, "export { %s };\n", strings.Join(exports, ", "))
	}
	return newModule(m, pt.path, b.String(), out, ""), nil
}

// edit replaces n bytes of a module at pos.
type edit struct {
	pos, n int
	text   string
}

// copyStmt copies s with the edits to b, whose next line is line, with its
// source positions, and returns the line after it.
func (m *module) copyStmt(s *stmt, edits []edit, b *strings.Builder, line int, sm *sourcemap.Builder, lines []int, out *sourcemap.Builder) int {
	pos := s.start
	for from := s.line; pos < s.end; from++ {
		end := s.end
		if n := strings.IndexByte(m.src[pos:s.end], '\n'); n >= 0 {
			end = pos + n + 1
		}
		// The columns after an edit on the line move.
		type shift struct{ col, by int }
		var shifts []shift
		start := pos
		for len(edits) > 0 && edits[0].pos < end {
			e := edits[0]
			edits = edits[1:]
			b.WriteString(m.src[pos:e.pos])
			b.WriteString(e.text)
			pos = e.pos + e.n
			shifts = append(shifts, shift{sourcemap.UTF16Len(m.src[start:e.pos]), len(e.text) - e.n})
		}
		b.WriteString(m.src[pos:end])
		pos = end
		for k := lines[from]; k < lines[from+1]; k++ {
			x := sm.Mappings[k]
			x.GenLine = line
			col := x.GenCol
			for _, sh := range shifts {
				if sh.col < x.GenCol {
					col += sh.by
				}
			}
			x.GenCol = col
			name, content := sm.Source(x.Source)
			x.Source = out.AddSource(name, content)
			out.Add(x)
		}
		line++
	}
	return line
}
