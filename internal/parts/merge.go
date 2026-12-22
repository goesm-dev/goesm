package parts

import (
	"cmp"
	"maps"
	"slices"
)

// chunkCost is what one more chunk costs an entry that loads it, in bytes of
// TypeScript: a request, the names it imports from the others, and a
// compressor that starts over.
const chunkCost = 16_000

// merge gives small sets of entries up for larger ones. A bundler makes a
// chunk of what exactly the same entries use, unless that is one entry,
// which has a chunk anyway, and in a program with many entries most of these
// sets share only a few small declarations. merge moves the statements of
// such a set to parts of their packages that more entries use, with what
// they need, if loading them costs the other entries less than a chunk of
// their own costs (cost) the entries of the set. It returns how much less
// all entries load then, counted with their chunks.
//
// A statement moves only to a part that its package has without it. In a
// part of its own, the same modules as before would import it, and the
// bundler would leave it in their chunk. And as the entries that use the
// part initialize the package and the ones it imports, they initialize none
// in addition with what the statement needs.
func (p *program) merge(cost int) (saved int) {
	m := &merger{cost: cost, groups: map[string]*group{}}
	for _, mod := range p.order {
		for _, s := range mod.stmts {
			if s.entries.len() > 0 {
				m.group(s.entries).add(s)
			}
		}
	}
	for {
		before := saved
		for _, g := range slices.SortedFunc(maps.Values(m.groups), smaller) {
			saved += m.dissolve(g)
		}
		if saved == before {
			return saved
		}
	}
}

type merger struct {
	cost   int
	groups map[string]*group // by set.key
}

// group is what the same entries use, in all packages.
type group struct {
	key     string
	entries set
	stmts   []*stmt
	size    int // of the statements
}

func smaller(a, b *group) int {
	return cmp.Or(cmp.Compare(a.size, b.size), cmp.Compare(a.key, b.key))
}

func (m *merger) group(entries set) *group {
	k := entries.key()
	if m.groups[k] == nil {
		m.groups[k] = &group{key: k, entries: entries}
	}
	return m.groups[k]
}

// chunk is what the entries of g load for a chunk of its own.
func (m *merger) chunk(g *group) int {
	if n := g.entries.len(); n > 1 {
		return n * m.cost
	}
	return 0
}

func (g *group) add(s *stmt) {
	g.stmts = append(g.stmts, s)
	g.size += s.size()
	s.group, s.entries = g, g.entries
}

func (s *stmt) size() int { return s.end - s.start }

// dissolve moves the statements of g to other parts of their packages, if
// that saves something, and returns how much.
func (m *merger) dissolve(g *group) (saved int) {
	var mods []*module
	stmts := map[*module][]*stmt{}
	for _, s := range g.stmts {
		if stmts[s.mod] == nil {
			mods = append(mods, s.mod)
		}
		stmts[s.mod] = append(stmts[s.mod], s)
	}
	moves := &moves{m: m, to: map[*stmt]*group{}}
	for _, mod := range mods {
		// The part in which they cost the least.
		var best []*stmt
		var to *group
		least := m.chunk(g) - moves.loaded
		seen := map[*group]bool{g: true, nil: true}
		for _, s := range mod.stmts {
			if seen[s.group] {
				continue
			}
			seen[s.group] = true
			if g.entries.minus(s.group.entries) > 0 {
				continue
			}
			if more, n := moves.need(stmts[mod], s.group.entries, least); n < least {
				best, to, least = more, s.group, n
			}
		}
		if to == nil {
			return 0
		}
		moves.add(best, to.entries)
	}

	// The chunks that vanish and those that have to be made.
	saved = -moves.loaded
	change := map[*group]int{}
	for _, s := range moves.stmts {
		change[s.group]--
		change[moves.to[s]]++
	}
	for g, n := range change {
		if n < 0 && len(g.stmts)+n == 0 {
			saved += m.chunk(g)
		}
		if n > 0 && len(g.stmts) == 0 {
			saved -= m.chunk(g)
		}
	}
	if saved <= 0 {
		return 0
	}
	for g := range change {
		g.stmts = slices.DeleteFunc(g.stmts, func(s *stmt) bool {
			if moves.to[s] != nil {
				g.size -= s.size()
			}
			return moves.to[s] != nil
		})
	}
	for _, s := range moves.stmts {
		moves.to[s].add(s)
	}
	return saved
}

// moves are the statements that get more entries, in order.
type moves struct {
	m      *merger
	stmts  []*stmt
	to     map[*stmt]*group
	loaded int // the bytes that entries load in addition
}

// entries returns the entries that use s after the moves.
func (m *moves) entries(s *stmt) set {
	if to := m.to[s]; to != nil {
		return to.entries
	}
	return s.entries
}

// need returns the statements that the entries of to load in addition if
// they use those of from, and how many bytes that costs all of them. It
// looks no further once that is limit.
func (m *moves) need(from []*stmt, to set, limit int) (stmts []*stmt, bytes int) {
	queue := slices.Clone(from)
	seen := map[*stmt]bool{}
	for len(queue) > 0 && bytes < limit {
		s := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		n := to.minus(m.entries(s))
		if seen[s] || n == 0 {
			continue
		}
		seen[s] = true
		stmts = append(stmts, s)
		bytes += n * s.size()
		queue = append(queue, s.deps...)
		queue = append(queue, s.root().together...)
	}
	return stmts, bytes
}

func (m *moves) add(stmts []*stmt, to set) {
	for _, s := range stmts {
		m.loaded += to.minus(m.entries(s)) * s.size()
		if m.to[s] == nil {
			m.stmts = append(m.stmts, s)
		}
		m.to[s] = m.m.group(m.entries(s).union(to))
	}
}
