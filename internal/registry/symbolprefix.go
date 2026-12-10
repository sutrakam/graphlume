package registry

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/namefold"
)

// SymbolsByPrefix lists definitions whose name starts with prefix, case and
// normalisation folded (see internal/namefold), ordered by name then place so
// a page boundary is stable. It returns up to limit rows after skipping
// offset, and whether more rows follow. within, when set, narrows to a path
// prefix in SQL, before the page is cut, as FindSymbolsByNamePaged does.
//
// The exact lookup stays exact; this is what the portal's search asks for so a
// half-typed name finds its definitions without reading every name in memory.
func (r *Registry) SymbolsByPrefix(ctx context.Context, runID int64, prefix, kind, within string, limit, offset int) ([]SymbolHit, bool, error) {
	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	p := namefold.Fold(strings.TrimSpace(prefix))
	if p == "" {
		return nil, false, nil
	}
	pat := likeEscape(p) + "%"
	q := `
		SELECT s.id, s.name, s.fqn, s.kind, f.path, s.start_line, s.end_line,
		       s.confidence, s.source, s.exported, COALESCE(s.signature, ''), COALESCE(s.doc, '')
		  FROM symbols s
		  JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind <> 'file'
		   AND (s.name_fold LIKE ? ESCAPE '\' OR (s.name_fold = '' AND lower(s.name) LIKE ? ESCAPE '\')) `
	args := []any{runID, pat, pat}
	if kind != "" {
		q += ` AND s.kind = ?`
		args = append(args, kind)
	}
	if w, wargs := withinColumnSQL("f.path", within); w != "" {
		q += w
		args = append(args, wargs...)
	}
	q += ` ORDER BY s.name, f.path, s.start_line, s.id LIMIT ? OFFSET ?`
	args = append(args, limit+1, offset)
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, false, fmt.Errorf("registry: symbols by prefix %q: %w", prefix, err)
	}
	defer rows.Close()
	var out []SymbolHit
	for rows.Next() {
		var h SymbolHit
		var exported int
		if err := rows.Scan(&h.ID, &h.Name, &h.FQN, &h.Kind, &h.FilePath,
			&h.StartLine, &h.EndLine, &h.Confidence, &h.Source, &exported, &h.Signature, &h.Doc); err != nil {
			return nil, false, err
		}
		h.Exported = exported == 1
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, nil
}

// FuzzySymbolsPaged is FuzzySymbols as pages: the same resemblance ranking
// (prefix, substring, letters in order, a typo or two), every definition of
// every ranked name, best name first, offset rows skipped, up to limit rows
// returned and whether more follow. within narrows each name's definitions to
// a path prefix before the page is cut.
func (r *Registry) FuzzySymbolsPaged(ctx context.Context, runID int64, name, kind, within string, limit, offset int) ([]FuzzyHit, bool, error) {
	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	q := namefold.Fold(strings.TrimSpace(name))
	if q == "" {
		return nil, false, nil
	}
	names, err := r.fuzzyCandidateNames(ctx, runID, q, kind)
	if err != nil {
		return nil, false, err
	}
	type scored struct {
		name  string
		score float64
	}
	var ranked []scored
	for _, n := range names {
		if s := FuzzyScore(q, n); s >= fuzzyMinScore {
			ranked = append(ranked, scored{n, s})
		}
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return ranked[i].name < ranked[j].name
	})
	want := offset + limit + 1
	var all []FuzzyHit
	for _, c := range ranked {
		if len(all) >= want {
			break
		}
		hits, err := r.FindSymbolsByNamePaged(ctx, runID, c.name, kind, within, want, 0)
		if err != nil {
			return nil, false, err
		}
		for _, h := range hits {
			all = append(all, FuzzyHit{SymbolHit: h, Score: c.score})
		}
	}
	if offset >= len(all) {
		return nil, false, nil
	}
	all = all[offset:]
	more := len(all) > limit
	if more {
		all = all[:limit]
	}
	return all, more, nil
}
