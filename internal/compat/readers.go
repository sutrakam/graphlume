package compat

import (
	"slices"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// readers answers "who still uses this base symbol in the head".
type readers struct {
	// byFQN is the base symbols by FQN.
	baseByFQN map[string][]model.Symbol
	// users maps a base symbol id to the head labels of its users.
	users map[int64][]string
}

// usageKinds are the relationships that mean "uses".
var usageKinds = map[model.EdgeKind]bool{
	model.EdgeCalls: true, model.EdgeReferences: true, model.EdgeReads: true,
	model.EdgeWrites: true, model.EdgeInstantiates: true, model.EdgeExtends: true,
	model.EdgeImplements: true, model.EdgeImports: true,
}

func symPath(s model.Symbol, paths map[int64]string) string { return paths[s.FileID] }

func label(s model.Symbol, paths map[int64]string) string {
	return symPath(s, paths) + ":" + s.Name
}

func newReaders(base, head Side) *readers {
	r := &readers{baseByFQN: map[string][]model.Symbol{}, users: map[int64][]string{}}
	byID := map[int64]model.Symbol{}
	for _, s := range base.Symbols {
		byID[s.ID] = s
		r.baseByFQN[s.FQN] = append(r.baseByFQN[s.FQN], s)
	}
	inHead := map[string]bool{}
	for _, s := range head.Symbols {
		inHead[symPath(s, head.Paths)+"\x00"+s.FQN] = true
	}
	for _, e := range base.Edges {
		if !usageKinds[e.Kind] {
			continue
		}
		src, ok := byID[e.SrcID]
		if !ok {
			continue
		}
		if !inHead[symPath(src, base.Paths)+"\x00"+src.FQN] {
			continue // the reader was removed too
		}
		r.users[e.DstID] = append(r.users[e.DstID], label(src, base.Paths))
	}
	return r
}

// of returns the sorted, deduplicated, capped readers of the base symbols with
// this FQN, and how many were left out.
func (r *readers) of(fqn string) ([]string, int) {
	var all []string
	for _, s := range r.baseByFQN[fqn] {
		all = append(all, r.users[s.ID]...)
	}
	slices.Sort(all)
	all = slices.Compact(all)
	if len(all) > MaxReaders {
		return all[:MaxReaders], len(all) - MaxReaders
	}
	return all, 0
}
