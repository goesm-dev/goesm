package parts

import (
	"cmp"
	"slices"
)

// chunkCost is what one more chunk costs an entry that loads it, in bytes of
// TypeScript: a request, the imports and exports that connect it with the
// others, and a compressor that starts over.
const chunkCost = 4000

// merge gives small sets of entries up for larger ones. A bundler makes a
// chunk of what exactly the same entries use, and in a program with many
// entries most of these sets share only a few small declarations. merge
// lets all entries of a set that contains a small one load its statements,
// with what these need, where that costs them less than the chunk costs
// (cost) the entries of the small set.
func (p *program) merge(cost int) {
	m := &merger{cost: cost, groups: map[string]*group{}}
	for _, mod := range p.order {
		for _, s := range mod.stmts {
			if s.entries.len() > 0 {
				m.move(s, s.entries)
			}
		}
	}
	for again := true; again; {
		again = false
		for _, g := range m.sorted() {
			if g.n > 0 && m.mergeGroup(g) {
				again = true
			}
		}
	}
}

type merger struct {
	cost   int
	groups map[string]*group // by set.key
}

// group is what the same entries use.
type group struct {
	key     string
	entries set
	stmts   []*stmt // those whose group is another one now are not in it any more
	n, size int     // of the statements in it, and their bytes
}

// sorted returns the groups, the smallest first.
func (m *merger) sorted() []*group {
	var gs []*group
	for _, g := range m.groups {
		if g.n > 0 {
			gs = append(gs, g)
		}
	}
	slices.SortFunc(gs, func(a, b *group) int {
		return cmp.Or(cmp.Compare(a.size, b.size), cmp.Compare(a.key, b.key))
	})
	return gs
}

// move puts s in the group of entries.
func (m *merger) move(s *stmt, entries set) {
	if g := s.group; g != nil {
		g.n--
		g.size -= s.end - s.start
	}
	k := entries.key()
	g := m.groups[k]
	if g == nil {
		g = &group{key: k, entries: entries}
		m.groups[k] = g
	}
	g.stmts = append(g.stmts, s)
	g.n++
	g.size += s.end - s.start
	s.group, s.entries = g, entries
}

// mergeGroup merges g with the group with which that saves the most, if
// there is one, and reports whether it did.
func (m *merger) mergeGroup(g *group) bool {
	var best []*stmt
	var with set
	most := 0
	limit := g.entries.len() * m.cost
	for _, to := range m.sorted() {
		if to == g || g.entries.minus(to.entries) > 0 || to.entries.minus(g.entries)*g.size > limit {
			continue
		}
		if stmts, saved := m.raise(g, to.entries, limit); saved > most {
			best, with, most = stmts, to.entries, saved
		}
	}
	for _, s := range best {
		m.move(s, s.entries.union(with))
	}
	return most > 0
}

// raise returns the statements that the entries of to load in addition if
// they use those of g, and what that saves: nothing if it is more than limit,
// or if one of the entries would initialize a package that it does not
// initialize without it.
func (m *merger) raise(g *group, to set, limit int) (stmts []*stmt, saved int) {
	var queue []*stmt
	seen := map[*stmt]bool{}
	add := func(ss []*stmt) {
		for _, s := range ss {
			if !seen[s] {
				seen[s] = true
				queue = append(queue, s)
			}
		}
	}
	for _, s := range g.stmts {
		if s.group == g {
			add([]*stmt{s})
		}
	}
	loaded := 0
	leaves := map[*group]int{}
	for len(queue) > 0 {
		s := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		n := to.minus(s.entries)
		if n == 0 {
			continue
		}
		if s.mod.evals && to.minus(s.mod.evaluated) > 0 {
			return nil, 0
		}
		if loaded += n * (s.end - s.start); loaded > limit {
			return nil, 0
		}
		stmts = append(stmts, s)
		leaves[s.group]++
		add(s.deps)
		add(s.root().together)
	}
	saved = -loaded
	made := map[string]bool{}
	for from, n := range leaves {
		if n == from.n {
			saved += from.entries.len() * m.cost
		}
		u := from.entries.union(to)
		if k := u.key(); !made[k] && (m.groups[k] == nil || m.groups[k].n == 0) {
			made[k] = true
			saved -= u.len() * m.cost
		}
	}
	return stmts, saved
}
