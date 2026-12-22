package parts

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/goesm-dev/goesm/internal/lower"
	"github.com/goesm-dev/goesm/internal/sourcemap"
)

// parse divides a module into its imports, its statements and its exports.
func parse(lm *lower.Module) (*module, error) {
	m := &module{Module: lm, src: sourcemap.CutInline(lm.TS), aliases: map[string]string{}, locals: map[string]bool{}, byName: map[string]string{}, names: map[string]*stmt{}, idents: map[string]bool{}}
	var err error
	if m.toks, err = scan(m.src); err != nil {
		return nil, err
	}
	if len(m.toks) == 0 {
		return m, nil
	}
	for _, t := range m.toks {
		if t.kind == ident {
			m.idents[m.src[t.start:t.end]] = true
		}
	}
	start := strings.LastIndexByte(m.src[:m.toks[0].start], '\n') + 1
	m.head = m.src[:start]
	line := strings.Count(m.head, "\n")
	depth, first := 0, 0
	for i, t := range m.toks {
		if t.kind != punct {
			continue
		}
		switch m.src[t.start:t.end] {
		case "(", "[", "{", "${":
			depth++
			continue
		case ")", "]":
			depth--
			continue
		case "}":
			depth--
		case ";":
		default:
			continue
		}
		// A statement ends with ";" or "}" at the end of a line.
		end := len(m.src)
		if n := strings.IndexByte(m.src[t.end:], '\n'); n >= 0 {
			end = t.end + n + 1
		}
		if depth > 0 || i+1 < len(m.toks) && m.toks[i+1].start < end {
			continue
		}
		s := &stmt{mod: m, start: start, end: end, first: first, last: i + 1, line: line}
		if err := m.add(s); err != nil {
			return nil, fmt.Errorf("line %d: %v", line+1, err)
		}
		line += strings.Count(m.src[start:end], "\n")
		start, first = end, i+1
	}
	if first < len(m.toks) {
		return nil, fmt.Errorf("line %d: statement without an end", line+1)
	}
	return m, nil
}

// text is the text of token i.
func (m *module) text(i int) string {
	if i < 0 || i >= len(m.toks) {
		return ""
	}
	return m.src[m.toks[i].start:m.toks[i].end]
}

func (m *module) isIdent(i int) bool {
	return i >= 0 && i < len(m.toks) && m.toks[i].kind == ident
}

// add adds a statement: an import, the list of exports, or one that goes
// into a part.
func (m *module) add(s *stmt) error {
	switch t := m.text(s.first); t {
	case "import":
		if n := m.text(s.first + 1); n != "(" && n != "." {
			return m.addImport(s)
		}
	case "export":
		return m.addExports(s)
	case "function", "async", "class":
		i := s.first + 1
		s.kind = "class"
		if t != "class" {
			s.kind = "function"
			if t == "async" {
				i++
			}
			if m.text(i) == "*" {
				i++
			}
		}
		if !m.isIdent(i) || t == "async" && m.text(s.first+1) != "function" {
			return fmt.Errorf("unexpected declaration")
		}
		s.name = m.text(i)
	case "const", "let":
		if !m.isIdent(s.first + 1) {
			return fmt.Errorf("unexpected declaration")
		}
		s.kind, s.name = t, m.text(s.first+1)
		depth := 0
		for i := s.first + 2; i < s.last && s.init == 0; i++ {
			switch m.text(i) {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				depth--
			case "=":
				if depth == 0 {
					s.init = i + 1
				}
			}
		}
		s.effect = s.init != 0 && s.name != "$goesm" && !m.pure(s)
		if s.init != 0 && m.text(s.init) == "$rt" {
			s.defines = m.text(s.init+2) == "defined"
			s.generic = m.text(s.init+2) == "generic"
		}
	default:
		s.effect = true
		if t == "$rt" && m.text(s.first+2) == "flushTypes" {
			s.effect, s.flush = false, true
		}
	}
	if s.name != "" {
		if m.names[s.name] != nil {
			return fmt.Errorf("%s declared again", s.name)
		}
		m.names[s.name] = s
	}
	m.stmts = append(m.stmts, s)
	return nil
}

// pure reports whether evaluating the initializer of s has no effect: it is
// a literal or a function, or marked for bundlers with /* @__PURE__ */, as
// the lowering marks every other one without effects.
func (m *module) pure(s *stmt) bool {
	from := m.toks[s.init-1].end
	if strings.HasPrefix(strings.TrimLeft(m.src[from:], " "), "/* @__PURE__ */") {
		return true
	}
	i := s.init
	for t := m.text(i); t == "(" || t == "-"; t = m.text(i) {
		i++
	}
	switch t := m.toks[i]; {
	case t.kind == literal:
		i++
	case t.kind == ident:
		switch m.text(i) {
		case "null", "undefined", "true", "false":
			i++
		}
	}
	for m.text(i) == ")" {
		i++
	}
	switch m.text(i) {
	case ";":
		return i > s.init
	case "=>": // () => ...
		return m.text(s.init) == "("
	}
	return false
}

func (m *module) addImport(s *stmt) error {
	d := &importDecl{text: m.src[s.start:s.end]}
	i := s.last - 2
	if m.toks[i].kind != literal || i > s.first+1 && m.text(i-1) != "from" {
		return fmt.Errorf("unexpected import")
	}
	var err error
	if d.spec, err = strconv.Unquote(m.text(i)); err != nil {
		return fmt.Errorf("import of %s: %v", m.text(i), err)
	}
	for j := s.first + 1; j < i-1; j++ {
		// The names before "," and "}" and the last one: a, {b as c}, * as d.
		if n := m.text(j + 1); m.isIdent(j) && (n == "," || n == "}" || j+1 == i-1) {
			d.locals = append(d.locals, m.text(j))
			m.locals[m.text(j)] = true
		}
	}
	m.imports = append(m.imports, d)
	return nil
}

// fromRuntime reports whether d imports a module of the runtime.
func (d *importDecl) fromRuntime() bool {
	return strings.HasSuffix(path.Dir(d.spec), "@goesm/runtime")
}

func (m *module) addExports(s *stmt) error {
	if m.text(s.first+1) != "{" || m.text(s.last-2) != "}" {
		return fmt.Errorf("unexpected export")
	}
	for i := s.first + 2; i < s.last-2; i++ {
		e := export{local: m.text(i), name: m.text(i), text: m.text(i)}
		if m.text(i+1) == "as" {
			e.name = m.text(i + 2)
			if m.toks[i+2].kind == literal {
				var err error
				if e.name, err = strconv.Unquote(e.name); err != nil {
					return fmt.Errorf("export of %s: %v", m.text(i+2), err)
				}
			}
			e.text = m.src[m.toks[i].start:m.toks[i+2].end]
			i += 2
		}
		if n := m.text(i + 1); n != "," && n != "}" {
			return fmt.Errorf("unexpected export")
		}
		i++
		m.exports = append(m.exports, e)
		m.byName[e.name] = e.local
	}
	return nil
}

// link finds what the statements of m mention, in m and in other modules.
func (p *program) link(m *module) error {
	for _, d := range m.imports {
		if !strings.HasPrefix(d.spec, "./") && !strings.HasPrefix(d.spec, "../") {
			continue // from JavaScript
		}
		file := path.Join(path.Dir(lower.ModuleFile(m.Path)), d.spec)
		if file == lower.ProgramFile {
			m.program = d
			continue
		}
		pkg := strings.TrimSuffix(file, ".ts")
		if p.mods[pkg] == nil {
			if strings.HasPrefix(file, "@goesm/") {
				continue
			}
			return fmt.Errorf("import of %s, which is not in the program", d.spec)
		}
		if len(d.locals) == 0 {
			m.bare = append(m.bare, pkg)
			continue
		}
		m.aliases[d.locals[0]] = pkg
		delete(m.locals, d.locals[0])
	}
	for _, s := range m.stmts {
		if s.flush {
			continue
		}
		m.scanUses(s)
		for _, n := range s.uses {
			if to := m.names[n]; to != nil && to != s && n != "$ir" {
				s.deps = append(s.deps, to)
			}
		}
		for i, x := range s.members {
			target := p.mods[m.aliases[x.alias]]
			to := target.names[target.byName[x.name]]
			if to == nil {
				return fmt.Errorf("line %d: %s.%s: %s does not export it", s.line+1, x.alias, x.name, target.Path)
			}
			s.members[i].to = to
			s.deps = append(s.deps, to)
		}
		for _, n := range s.assigns {
			v := m.names[n]
			if v == nil || v == s || n == "$ir" {
				continue
			}
			v.reassigned = v.reassigned || s.kind == "function" || s.kind == "class"
			union(v, s)
		}
	}
	return nil
}

// union puts a and b in one part.
func union(a, b *stmt) {
	a, b = a.root(), b.root()
	if a == b {
		return
	}
	if len(a.together) == 0 {
		a.together = []*stmt{a}
	}
	if len(b.together) == 0 {
		b.together = []*stmt{b}
	}
	a.together = append(a.together, b.together...)
	b.together, b.with = nil, a
}

func (s *stmt) root() *stmt {
	for s.with != nil {
		s = s.with
	}
	return s
}

// assignment are the operators that assign to what is before them.
var assignment = map[string]bool{
	"=": true, "+=": true, "-=": true, "*=": true, "/=": true, "%=": true, "**=": true, "<<=": true, ">>=": true, ">>>=": true,
	"&=": true, "|=": true, "^=": true, "&&=": true, "||=": true, "??=": true, "++": true, "--": true,
}

// memberStart are the tokens before the name of a member of a class.
var memberStart = map[string]bool{
	"{": true, "}": true, ";": true, "*": true,
	"static": true, "async": true, "get": true, "set": true, "declare": true, "readonly": true,
}

// scanUses finds the names that s mentions, in code and in types: the ones
// that are the module's or imported, a name of another package with the
// import it goes through. A name is taken for a mention also where it is
// not one, as a method of the same name or the parameter of a constructor;
// that costs a dependency at most. Local names never hide the names of
// packages and package-level declarations (pkgEmitter.reserved).
func (m *module) scanUses(s *stmt) {
	seen := map[string]bool{}
	assigned := map[string]bool{}
	assign := func(n string) {
		if v := m.names[n]; v != nil && v.kind == "let" && !assigned[n] {
			assigned[n] = true
			s.assigns = append(s.assigns, n)
		}
	}
	var open []int
	for i := s.first; i < s.last; i++ {
		if m.toks[i].kind == punct {
			switch m.text(i) {
			case "(", "[", "{", "${":
				open = append(open, i)
			case ")", "]", "}":
				from := open[len(open)-1]
				open = open[:len(open)-1]
				if m.text(i) == ")" || m.text(i+1) != "=" {
					break
				}
				// [a, b] = f()
				for j := from; j < i; j++ {
					if m.isIdent(j) && m.text(j-1) != "." {
						assign(m.text(j))
					}
				}
			}
			continue
		}
		if m.toks[i].kind != ident || i == s.first+1 && s.kind != "" {
			continue
		}
		n, prev, next := m.text(i), m.text(i-1), m.text(i+1)
		if prev == "." || prev == "?." {
			continue
		}
		if m.aliases[n] != "" {
			if next == "." && m.isIdent(i+2) {
				s.members = append(s.members, member{tok: i, alias: n, name: m.text(i + 2)})
			}
			continue
		}
		if m.names[n] == nil && !m.locals[n] {
			continue
		}
		if next == ":" && (prev == "{" || prev == ",") {
			continue // the key of an object literal, a field of a type
		}
		if s.kind == "class" && len(open) == 1 && memberStart[prev] {
			continue
		}
		if assignment[next] || prev == "++" || prev == "--" || prev == "(" && (next == "of" || next == "in") {
			assign(n)
		}
		if !seen[n] {
			seen[n] = true
			s.uses = append(s.uses, n)
		}
	}
}

// typeMakers and valueMakers are the runtime's functions that make types
// and values of their arguments alone. The second ones keep the arguments
// as they are.
var (
	typeMakers = []string{
		"arrayOf", "chanOf", "defined", "funcOf", "interfaceOf", "mapOf", "named", "ptrTo", "sliceOf", "structOf", "withMethods",
		"complex", "fromJSString", "makeChan", "makeMap", "makeSlice", "noElems", "stringToBytes", "stringToRunes",
	}
	valueMakers = []string{"cell", "iface", "mapLit", "ptrIface", "sliceLit"}
)

// movable reports whether the initializer of s gives the same value
// whenever it is evaluated, so that it can be evaluated when a part that
// uses it is loaded: a literal or a composite one, a function, a type, an
// error made by errors.New, a value imported from JavaScript. One that
// calls other Go functions or reads variables that change stays with the
// initialization of the package.
func (m *module) movable(s *stmt) bool {
	if s.init == 0 || s.defines || s.generic || !strings.Contains(m.src[m.toks[s.init-1].end:m.toks[s.init].start], "@__PURE__") {
		return true // a literal, or a function that is not called
	}
	var calls []string // for each open bracket, the function whose arguments are in it
	for i := s.init; i < s.last; i++ {
		switch t := m.toks[i]; t.kind {
		case punct:
			switch m.text(i) {
			case "(":
				f, ok := m.callee(i)
				if !ok && i != s.last-3 { // the last one calls the function around it all
					return false
				}
				calls = append(calls, f)
			case "[", "{":
				calls = append(calls, "")
			case ")", "]", "}":
				calls = calls[:len(calls)-1]
			}
		case ident:
			n, prev, next := m.text(i), m.text(i-1), m.text(i+1)
			if prev == "." || prev == "?." {
				continue
			}
			if n == "await" || n == "$natives" {
				return false
			}
			to := m.names[n]
			if m.aliases[n] != "" {
				k := slices.IndexFunc(s.members, func(x member) bool { return x.tok == i })
				if k < 0 {
					continue
				}
				to, next = s.members[k].to, m.text(i+3)
			}
			if to == nil || to.kind != "let" {
				continue
			}
			// The variable itself, which nothing assigns again, is the
			// value: what it holds may change.
			if to.reassigned || next == "." || next == "?." || next == "[" || next == "(" {
				return false
			}
			for _, f := range calls {
				if f != "" && !slices.Contains(valueMakers, f) {
					return false
				}
			}
		}
	}
	return true
}

// callee returns the function that the "(" at token i calls if it is one of
// the runtime's or a class: "" for a bracket that calls nothing or makes a
// value of its arguments. It is not ok for other calls.
func (m *module) callee(i int) (string, bool) {
	j := i - 1
	if t := m.text(j); t == ">" || t == ">>" || t == ">>>" {
		// f<T>(x)
		n := 0
		for ; j > 0; j-- {
			switch m.text(j) {
			case ">", ">>", ">>>":
				n += len(m.text(j))
			case "<":
				n--
			}
			if n == 0 {
				break
			}
		}
		j--
	}
	if !m.isIdent(j) {
		t := m.text(j)
		return "", t != ")" && t != "]" && t != "}"
	}
	f := m.text(j)
	if m.text(j-1) == "." {
		if m.text(j-3) == "." || m.text(j-3) == "?." {
			return "", false
		}
		x := m.text(j - 2)
		switch {
		case m.text(j-3) == "new":
			return "", true
		case x == "$rt":
			return f, slices.Contains(typeMakers, f) || slices.Contains(valueMakers, f)
		case x == "$jsabi":
			return f, true
		case m.aliases[x] == "errors" && f == "New":
			return "", true
		}
		return "", m.aliases[x] != "" && strings.HasSuffix(f, "$type")
	}
	switch m.text(j - 1) {
	case "new":
		return "", true
	}
	if f == "return" || strings.HasSuffix(f, "$type") {
		return "", true
	}
	if to := m.names[f]; to != nil {
		// A constant function makes a zero value.
		return "", to.kind == "const" || m.Path == "errors" && f == "New"
	}
	return "", false
}
