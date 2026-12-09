package registry

import (
	"sort"
	"strconv"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// # Stable symbol identity
//
// A symbol's identity is where it is and what it is called, never what it
// looks like: the file, the chain of definitions that contain it, its kind and
// its name (the SCIP descriptor shape; rust-analyzer's AstId is the same idea).
// Two definitions with the same identity in one file (overloads, redefinitions)
// are told apart by an ordinal, numbered in signature order and then source
// order. The signature orders a group and is never part of identity: a changed
// parameter list keeps the id, so the callers' bindings and the compiler's
// proof survive, and the signature diff (changedNames) re-selects the callers.
//
// model.Symbol has no parent field, so the chain is read from the ranges the
// extractor wrote: a definition's owner is the innermost other definition of
// the same file whose range strictly contains it. That is the same for every
// language, and a body edit, which moves ends but not nesting, leaves it alone.

const (
	// stableKeySep separates the path from the descriptor chain, and
	// stableKeyPart one descriptor from the next. Neither occurs in a path or a
	// name a parser reads.
	stableKeySep  = "\x1f"
	stableKeyPart = "\x1e"
)

// StableKeys returns each symbol's stable key, in input order. The keys of one
// file are unique by construction.
func StableKeys(path string, syms []model.Symbol) []string {
	groups := StableGroups(path, syms)
	byGroup := map[string][]int{}
	for i, g := range groups {
		byGroup[g] = append(byGroup[g], i)
	}
	out := make([]string, len(syms))
	for g, idx := range byGroup {
		sortByOrdinal(syms, idx)
		for ord, i := range idx {
			out[i] = g + "(" + strconv.Itoa(ord) + ")"
		}
	}
	return out
}

// StableGroups returns each symbol's identity without the ordinal: the path
// and the descriptor chain (kind:name of each owner, outermost first, then of
// the symbol itself).
func StableGroups(path string, syms []model.Symbol) []string {
	owners := ownerIndex(syms)
	out := make([]string, len(syms))
	for i := range syms {
		var chain []string
		for o := owners[i]; o >= 0; o = owners[o] {
			chain = append(chain, descriptor(syms[o]))
		}
		for l, r := 0, len(chain)-1; l < r; l, r = l+1, r-1 {
			chain[l], chain[r] = chain[r], chain[l]
		}
		chain = append(chain, descriptor(syms[i]))
		out[i] = path + stableKeySep + strings.Join(chain, stableKeyPart)
	}
	return out
}

// SymbolMatch pairs a file's stored definitions with the ones replacing them.
// Indexes are into the old and cur slices given to MatchSymbols, ascending.
type SymbolMatch struct {
	Pairs   [][2]int // {old, new}, ordered by old
	Removed []int    // old definitions with no partner
	Added   []int    // new definitions with no partner
}

// MatchSymbols matches old against cur in two passes per identity group:
// equal signatures first, in source order; then, if exactly one old and one
// new member are left, those two (a changed signature keeps its id). Any other
// leftover is removed or added.
func MatchSymbols(path string, old, cur []model.Symbol) SymbolMatch {
	og, ng := StableGroups(path, old), StableGroups(path, cur)
	oldBy, newBy := map[string][]int{}, map[string][]int{}
	for i, g := range og {
		oldBy[g] = append(oldBy[g], i)
	}
	for i, g := range ng {
		newBy[g] = append(newBy[g], i)
	}
	var m SymbolMatch
	for g, os := range oldBy {
		ns := newBy[g]
		sortByOrdinal(old, os)
		sortByOrdinal(cur, ns)
		usedNew := make([]bool, len(ns))
		var oLeft []int
		for _, oi := range os {
			o := SignatureOf(old[oi])
			k := o.Key()
			found := -1
			for j, ni := range ns {
				c := SignatureOf(cur[ni])
				if o.SigHash == 0 {
					// A row stored before symbols.sig_hash pairs by the
					// fields it has; ReplaceFile still counts it as changed.
					c.SigHash = 0
				}
				if !usedNew[j] && c.Key() == k {
					found = j
					break
				}
			}
			if found < 0 {
				oLeft = append(oLeft, oi)
				continue
			}
			usedNew[found] = true
			m.Pairs = append(m.Pairs, [2]int{oi, ns[found]})
		}
		var nLeft []int
		for j, ni := range ns {
			if !usedNew[j] {
				nLeft = append(nLeft, ni)
			}
		}
		if len(oLeft) == 1 && len(nLeft) == 1 {
			m.Pairs = append(m.Pairs, [2]int{oLeft[0], nLeft[0]})
			continue
		}
		m.Removed = append(m.Removed, oLeft...)
		m.Added = append(m.Added, nLeft...)
	}
	for g, ns := range newBy {
		if _, ok := oldBy[g]; !ok {
			m.Added = append(m.Added, ns...)
		}
	}
	sort.Slice(m.Pairs, func(i, j int) bool { return m.Pairs[i][0] < m.Pairs[j][0] })
	sort.Ints(m.Removed)
	sort.Ints(m.Added)
	return m
}

func descriptor(s model.Symbol) string { return string(s.Kind) + ":" + s.Name }

type spanPos struct{ line, col int }

func (a spanPos) before(b spanPos) bool {
	return a.line < b.line || (a.line == b.line && a.col < b.col)
}

// spanOf is a definition's extent; an end before the start (an extractor that
// wrote none) is the start, so the definition can be owned but owns nothing.
func spanOf(s model.Symbol) (start, end spanPos) {
	start = spanPos{s.Range.Start.Line, s.Range.Start.Col}
	end = spanPos{s.Range.End.Line, s.Range.End.Col}
	if end.before(start) {
		end = start
	}
	return start, end
}

// strictlyContains reports whether a's range holds b's and is not the same range.
func strictlyContains(a, b model.Symbol) bool {
	as, ae := spanOf(a)
	bs, be := spanOf(b)
	if as == bs && ae == be {
		return false
	}
	return !bs.before(as) && !ae.before(be)
}

// ownerIndex returns, for each symbol, the index of its owner or -1.
func ownerIndex(syms []model.Symbol) []int {
	order := make([]int, len(syms))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(x, y int) bool {
		as, ae := spanOf(syms[order[x]])
		bs, be := spanOf(syms[order[y]])
		if as != bs {
			return as.before(bs)
		}
		if ae != be {
			return be.before(ae) // the longer range first: it is the outer one
		}
		return order[x] < order[y]
	})
	owners := make([]int, len(syms))
	var stack []int
	for _, i := range order {
		for len(stack) > 0 && !strictlyContains(syms[stack[len(stack)-1]], syms[i]) {
			stack = stack[:len(stack)-1]
		}
		owners[i] = -1
		if len(stack) > 0 {
			owners[i] = stack[len(stack)-1]
		}
		stack = append(stack, i)
	}
	return owners
}

// sortByOrdinal orders a group's member indexes by signature, then start,
// then input index.
func sortByOrdinal(syms []model.Symbol, idx []int) {
	sort.SliceStable(idx, func(a, b int) bool {
		sa, sb := syms[idx[a]], syms[idx[b]]
		// Without the declaration hash, so a key's ordinal is what it was
		// before symbols.sig_hash existed and an index keeps its keys.
		ga, gb := SignatureOf(sa), SignatureOf(sb)
		ga.SigHash, gb.SigHash = 0, 0
		ka, kb := ga.Key(), gb.Key()
		if ka != kb {
			return ka < kb
		}
		pa, _ := spanOf(sa)
		pb, _ := spanOf(sb)
		if pa != pb {
			return pa.before(pb)
		}
		return idx[a] < idx[b]
	})
}
