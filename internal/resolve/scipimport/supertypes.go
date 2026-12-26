package scipimport

import (
	"context"
	"strings"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// settleSupertypes gives each inheritance edge of one file the kind its clause
// states.
//
// A compiler index has one flag for all of it: scip-typescript marks every
// ancestor of a class, direct or not, as implemented by it, so `class C
// extends Base {}` arrived as "C implements Base" and stood beside the
// parser's "C extends Base". What the flag does not say is written in the
// source, and the parser recorded it: a supertype's position and whether its
// clause is `extends` or `implements`. The compiler resolved the name at that
// same position, so the two together are the declared relation, proven at both
// halves as a CALLS edge is (scip.PromoteCalls).
//
//   - A use the compiler resolved at a supertype's position becomes the
//     relation of that clause.
//   - The flag's own edge between the same two types is then a second record of
//     it, of a kind nobody declared, and is dropped.
//   - The flag's edge to a class that none of the type's clauses names is an
//     ancestor's ancestor. A class reaches a class by extending, which the
//     edges of the clauses in between already say, so it is dropped. One to an
//     interface stays: a class does implement what its base implements.
//   - Where the parser read no clause of the type the flag stands as it is.
//
// A definition is never its own supertype. One comes of an interface member the
// index holds no symbol for, joined by its name to the member that implements it.
func (imp *Importer) settleSupertypes(ctx context.Context, tb *tables, path string, edges []model.Edge) ([]model.Edge, error) {
	stated := false
	for i := range edges {
		if edges[i].Kind == model.EdgeImplements {
			stated = true
			break
		}
	}
	clauses, err := imp.reg.SupertypeClauses(ctx, tb.fileIDs[path])
	if err != nil {
		return nil, err
	}
	if !stated && len(clauses) == 0 {
		return edges, nil
	}
	isType := func(id int64) bool {
		k := tb.kindOf[id]
		return k == model.KindClass || k == model.KindInterface
	}

	type pair struct{ src, dst int64 }
	declared := map[pair]bool{}
	named := map[int64]bool{}
	settled := make([]bool, len(edges))
	for i := range edges {
		e := &edges[i]
		if e.Kind != model.EdgeReferences || e.Evidence.FilePath != path || !isType(e.SrcID) || e.SrcID == e.DstID {
			continue
		}
		kind, ok := clauses[registry.ClauseAt{Line: e.Evidence.Range.Start.Line, Col: e.Evidence.Range.Start.Col}]
		if !ok {
			continue
		}
		e.Kind = kind
		settled[i] = true
		named[e.SrcID] = true
		declared[pair{e.SrcID, e.DstID}] = true
	}

	kept := edges[:0]
	for i, e := range edges {
		if e.Kind == model.EdgeImplements && !settled[i] {
			switch {
			case e.SrcID == e.DstID, declared[pair{e.SrcID, e.DstID}]:
				continue
			case named[e.SrcID] && isType(e.SrcID) && tb.kindOf[e.DstID] == model.KindClass:
				continue
			}
		}
		kept = append(kept, e)
	}
	return kept, nil
}

// ownerDiffers reports whether a member the compiler names in one type was
// joined, by its name alone, to a member of another type: `Named#name` to
// `Leaf.name`, because the index holds no symbol for the interface's property
// and the file has one member of that name. For a relation between members that
// is a different member, not a definition that moved.
func ownerDiffers(compiler, indexed string) bool {
	want := lastOwner(compiler)
	if want == "" {
		return false
	}
	name := indexed[strings.LastIndexByte(indexed, ':')+1:]
	segs := strings.Split(name, ".")
	return len(segs) < 2 || segs[len(segs)-2] != want
}

// lastOwner is the type that owns the member a compiler symbol names (`Named`
// of "…/Named#name."), or "" when the symbol is not a member of a type.
func lastOwner(symbol string) string {
	hash := strings.LastIndexByte(symbol, '#')
	if hash < 0 || hash == len(symbol)-1 || symbol[hash+1] == '[' {
		// `impl#[Type]method().`: rust-analyzer writes the type after the mark.
		return ""
	}
	owner := symbol[:hash]
	if i := strings.LastIndexAny(owner, "/#`"); i >= 0 {
		owner = owner[i+1:]
	}
	return owner
}
