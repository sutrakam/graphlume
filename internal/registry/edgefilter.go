package registry

import (
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/internal/store"
)

// edgeFilterSQL is the WHERE tail for filter on the edges table aliased e,
// leaving out the kinds in excludeKinds, and its arguments, in placeholder
// order.
//
// It reads edges, not edges_v. Through the view a kind condition tested a
// subquery's result on each row, so idx_edges_src and idx_edges_dst
// ((src_id or dst_id), kind_id, index_run_id) were searched on their first
// column only and every edge at the symbol was read to test its kind. Here
// the names become ids through one uncorrelated lookup of edge_kinds, which
// SQLite runs once per statement, as graph.hopQuery does, and the index is
// searched on kind_id as well. A name edge_kinds does not hold matches
// nothing, as it did through the view.
func edgeFilterSQL(filter EdgeFilter, excludeKinds []string) (string, []any) {
	var b strings.Builder
	var args []any
	if len(filter.Kinds) > 0 {
		b.WriteString(` AND ` + store.EdgeKindIDIn("e", len(filter.Kinds)))
		for _, k := range filter.Kinds {
			args = append(args, k)
		}
	}
	if len(excludeKinds) > 0 {
		b.WriteString(` AND e.kind_id NOT IN (SELECT id FROM edge_kinds WHERE name IN (` +
			strings.TrimSuffix(strings.Repeat("?,", len(excludeKinds)), ",") + `))`)
		for _, k := range excludeKinds {
			args = append(args, k)
		}
	}
	if rank := filter.MinConfidence.Rank(); rank > 0 {
		b.WriteString(` AND ` + fmt.Sprintf(confidenceRankCase, "e.confidence") + ` >= ?`)
		args = append(args, rank)
	}
	if w, wargs := withinSQL(filter.Within); w != "" {
		b.WriteString(w)
		args = append(args, wargs...)
	}
	if x, xargs := excludeFilesSQL(filter.ExcludeFiles); x != "" {
		b.WriteString(x)
		args = append(args, xargs...)
	}
	return b.String(), args
}
