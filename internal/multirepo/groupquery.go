package multirepo

import (
	"context"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// RRFK is the reciprocal-rank-fusion damping constant.
const RRFK = 60

// RankedList is one member's answer to a group query, best first.
type RankedList struct {
	Member string
	Keys   []string
}

// Fused is one result of a group query after fusion.
type Fused struct {
	Member string `json:"member"`
	Key    string `json:"key"`
	// Rank is the position in the member's own list, from 1.
	Rank int `json:"rank"`
	// Score is the integer reciprocal-rank score, 1e9/(k+rank): larger is
	// better. Fusion decides an order and carries no confidence.
	Score int64 `json:"score"`
}

// FuseRRF merges the members' ranked lists by reciprocal rank fusion with
// damping k (RRFK when k <= 0): each hit scores 1e9/(k+rank) in its own
// list. Members rank their own hits, so a hit is never merged with one of
// another member; the result interleaves the lists by score. Integer
// arithmetic and a name tie-break keep it the same on every run.
func FuseRRF(lists []RankedList, k int) []Fused {
	if k <= 0 {
		k = RRFK
	}
	var out []Fused
	for _, l := range lists {
		for i, key := range l.Keys {
			out = append(out, Fused{Member: l.Member, Key: key, Rank: i + 1, Score: 1_000_000_000 / int64(k+i+1)})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		if out[i].Member != out[j].Member {
			return out[i].Member < out[j].Member
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// Find asks every member for definitions named name and fuses the members'
// lists with FuseRRF. A member that cannot be opened is named in the second
// result and contributes nothing.
func (s *EstateService) Find(ctx context.Context, name string, limit int) ([]Fused, map[string]string, error) {
	members, release := s.open(ctx)
	defer release()
	var lists []RankedList
	down := map[string]string{}
	for _, m := range members {
		if !m.Available() {
			down[m.Name] = m.Unavailable
			continue
		}
		src, ok := m.Source.(GoModuleSource)
		if !ok {
			down[m.Name] = "no index this command can read"
			continue
		}
		hits, err := LookupSymbol(ctx, src, m.RunID, name, DefaultEstateLookupLimit)
		if err != nil {
			down[m.Name] = err.Error()
			continue
		}
		lists = append(lists, RankedList{Member: m.Name, Keys: symbolKeys(hits)})
	}
	out := FuseRRF(lists, RRFK)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, down, nil
}

func symbolKeys(hits []registry.SymbolHit) []string {
	keys := make([]string, 0, len(hits))
	for _, h := range hits {
		keys = append(keys, h.FilePath+":"+h.Name)
	}
	return keys
}
