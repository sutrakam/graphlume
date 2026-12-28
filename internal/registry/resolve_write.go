package registry

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

// EnclosingSymbol is a symbol's line span, used to attribute a reference to the
// function or method that contains it.
//
// This is what makes "who calls this" answerable. An edge whose source is a
// FILE tells an agent that some code in TransactionService.java calls
// updateStatus; an edge whose source is a SYMBOL tells it that
// TransactionService.processCallback does. Only the second is actionable.
type EnclosingSymbol struct {
	ID        int64
	Name      string
	StartLine int
	EndLine   int

	// StartCol and EndCol place the span within its first and last lines, for
	// the reference that must be told from its neighbours on one line (a
	// supertype in the header of a class whose methods share the line).
	StartCol int
	EndCol   int

	// FQN is the symbol's qualified name. Carried because, where a language's
	// qualified names state the owning class, the symbol a call is written in
	// says which class `self` is — and that is the one receiver whose class
	// needs no inference at all.
	FQN string

	// Kind is the symbol's kind. A symbol of FileCallerKind is the synthetic
	// caller of the file's own code, not a definition: FileSymbols returns it
	// like any other row and loadFilePage moves it to FileRefs.FileCaller.
	Kind string

	// Singleton is true for a Ruby method defined on the class itself
	// (`def self.x`). It says which of a class's two kinds of method a bare
	// call written inside this one reaches. See model.Symbol.
	Singleton bool

	// OptIn is true for a definition in a Go file the default build leaves
	// out. See model.Symbol.
	OptIn bool
}

// FileSymbols returns a file's symbols ordered by position, for enclosure
// lookups during resolution.
//
// The order is total, and the same for any two indexes of one file. A caller
// keeps the LAST symbol that holds a line, so between two that start and end
// on the same lines the order decides which one a call is attributed to. A
// symbol with no columns comes after those that have them: it is one an
// analyser made to stand for the line (an endpoint for an rpc, a deployment
// unit for a provider block), and it is the source of what the line refers
// to, as it already was against a definition that runs on past the line.
// Among those with columns the one that starts further right (the inner of
// two on one line) comes later, then kind and qualified name, which a
// re-index does not change. The id is last and only separates rows that are
// otherwise the same row. Lines alone left the tie to the sorter, whose
// answer changed with how many rows the file had and the order they were
// written in, so an index from scratch and a refresh of the same tree named
// different callers.
func (r *Registry) FileSymbols(ctx context.Context, fileID int64) ([]EnclosingSymbol, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, name, start_line, end_line, fqn, kind, start_col, end_col, flags
		  FROM symbols
		 WHERE file_id = ?
		 ORDER BY start_line, end_line DESC, end_col = 0, start_col, end_col DESC, kind, fqn, id`, fileID)
	if err != nil {
		return nil, fmt.Errorf("registry: file symbols %d: %w", fileID, err)
	}
	defer rows.Close()

	var out []EnclosingSymbol
	for rows.Next() {
		var s EnclosingSymbol
		var flags int
		if err := rows.Scan(&s.ID, &s.Name, &s.StartLine, &s.EndLine, &s.FQN, &s.Kind, &s.StartCol, &s.EndCol, &flags); err != nil {
			return nil, err
		}
		s.Singleton = flags&model.SymbolFlagSingleton != 0
		s.OptIn = flags&model.SymbolFlagOptIn != 0
		out = append(out, s)
	}
	return out, rows.Err()
}

// AddResolvedEdges writes edges produced by resolution.
//
// Every edge is validated before it is written. That check is not defensive
// boilerplate: it is the mechanism preventing an inferred relationship from
// ever being recorded as compiler-proven, and it is backed by a SQL CHECK so a
// buggy writer cannot bypass it either.
//
// Duplicates are ignored rather than treated as errors. Resolution is
// idempotent by design — re-running it after a SCIP index arrives, or after the
// resolver improves, must be safe.
// Returns the number of edges that were actually INSERTED. That is not
// len(edges): the statement is INSERT OR IGNORE, so an edge already present is
// silently skipped, and reporting the input length made `graphlume resolve`
// claim 7,233 edges on a repository whose graph held 7,076 — the difference
// being duplicates the caller had no way to know about.
func (r *Registry) AddResolvedEdges(ctx context.Context, runID int64, edges []model.Edge) (int, error) {
	if len(edges) == 0 {
		return 0, nil
	}

	// Validate the whole batch before opening a transaction. Validating
	// each edge just before its own INSERT would give the same
	// guarantee — a refused edge aborts the transaction and nothing lands —
	// but doing it up front keeps an invalid edge from ever reaching SQLite.
	for i := range edges {
		e := edges[i]
		e.IndexRunID = runID
		if err := e.Validate(); err != nil {
			return 0, fmt.Errorf("registry: refusing invalid edge: %w", err)
		}
	}

	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, fmt.Errorf("registry: add edges: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	inserted, err := addResolvedEdgesTx(ctx, tx, runID, edges)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return inserted, nil
}

// addResolvedEdgesTx is AddResolvedEdges on a caller's transaction.
func addResolvedEdgesTx(ctx context.Context, tx *sql.Tx, runID int64, edges []model.Edge) (int, error) {
	if len(edges) == 0 {
		return 0, nil
	}
	for i := range edges {
		e := edges[i]
		e.IndexRunID = runID
		if err := e.Validate(); err != nil {
			return 0, fmt.Errorf("registry: refusing invalid edge: %w", err)
		}
	}

	if err := ensureEdgeNames(ctx, tx, edges); err != nil {
		return 0, err
	}
	var inserted int
	args := make([]any, 0, edgeChunk*edgeCols)
	insert := func(stmt *sql.Stmt, batch []model.Edge) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		args = args[:0]
		for i := range batch {
			e := batch[i]
			args = append(args,
				runID, e.SrcID, e.DstID, string(e.Kind), string(e.Confidence),
				e.Evidence.FilePath, e.Evidence.Range.Start.Line, e.Evidence.Range.Start.Col,
				string(e.Evidence.Source), e.Evidence.Detail)
		}
		res, err := stmt.ExecContext(ctx, args...)
		if err != nil {
			return fmt.Errorf("registry: insert %d edge(s) starting %d->%d: %w",
				len(batch), batch[0].SrcID, batch[0].DstID, err)
		}
		// RowsAffected on a multi-row INSERT OR IGNORE is sqlite3_changes(),
		// which counts only the rows that actually landed — a duplicate inside
		// the statement is skipped exactly as it was one statement at a time, so
		// the reported total is unchanged.
		if n, err := res.RowsAffected(); err == nil {
			inserted += int(n)
		}
		return nil
	}

	// Full chunks share one prepared statement; only the short trailing chunk
	// needs SQL of its own.
	whole, rest := len(edges)/edgeChunk, len(edges)%edgeChunk
	if whole > 0 {
		stmt, err := tx.PrepareContext(ctx, insertEdgesSQL(edgeChunk))
		if err != nil {
			return 0, fmt.Errorf("registry: add edges: prepare: %w", err)
		}
		defer func() { _ = stmt.Close() }()
		for i := 0; i < whole; i++ {
			if err := insert(stmt, edges[i*edgeChunk:(i+1)*edgeChunk]); err != nil {
				return 0, err
			}
		}
	}
	if rest > 0 {
		stmt, err := tx.PrepareContext(ctx, insertEdgesSQL(rest))
		if err != nil {
			return 0, fmt.Errorf("registry: add edges: prepare remainder: %w", err)
		}
		defer func() { _ = stmt.Close() }()
		if err := insert(stmt, edges[len(edges)-rest:]); err != nil {
			return 0, err
		}
	}
	return inserted, nil
}

// edgeCols is the column count of one edge row; edgeChunk is how many rows go
// into one INSERT. 200 x 10 = 2,000 bound parameters, well inside SQLite's
// 32,766 limit.
const (
	edgeCols  = 10
	edgeChunk = 200
)

// insertEdgesSQL builds a multi-row INSERT OR IGNORE for n edges.
func insertEdgesSQL(n int) string {
	var b strings.Builder
	b.Grow(160 + n*24)
	// The rows come in the order of the old text columns and are turned into
	// ids here (migration 0031); WHERE true keeps ON CONFLICT from parsing as
	// a join constraint.
	b.WriteString(`WITH v (r, s, d, k, c, f, l, col, src, det) AS (VALUES `)
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString("(?,?,?,?,?,?,?,?,?,?)")
	}
	b.WriteString(`)
		INSERT OR IGNORE INTO edges
			(index_run_id, src_id, dst_id, kind_id, confidence,
			 evidence_file_id, evidence_path, evidence_line, evidence_col, source_id, detail)
		SELECT r, s, d, ` + store.KindID("k") + `, c, ` + store.EvidenceFileID("r", "f") + `, ` +
		store.EvidencePath("r", "f") + `, l, col, ` + store.SourceID("src") + `, det
		  FROM v WHERE true`)
	// A compiler row already at this key was kept across an edit
	// (WithKeptGoCompilerEdges) with its prior claim cleared: record the
	// resolver's claim there, exactly as UpgradeEdges records it when a
	// compiler upgrades a heuristic row. Any other conflict is ignored, as
	// before.
	b.WriteString(` ON CONFLICT (index_run_id, src_id, dst_id, kind_id, ifnull(evidence_file_id, 0), ifnull(evidence_path, ''), evidence_line)
		DO UPDATE SET prior_confidence = excluded.confidence,
		              prior_source = (SELECT name FROM edge_sources WHERE id = excluded.source_id)
		 WHERE edges.source_id = 1 AND edges.prior_confidence = '' AND excluded.source_id <> 1`)
	return b.String()
}

// ensureEdgeNames adds the kinds and sources of edges that edge_kinds and
// edge_sources do not hold yet (migration 0031), so the ids an insert looks up
// exist.
func ensureEdgeNames(ctx context.Context, tx *sql.Tx, edges []model.Edge) error {
	seen := map[string]struct{}{}
	for i := range edges {
		for _, n := range [2]string{"k" + string(edges[i].Kind), "s" + string(edges[i].Evidence.Source)} {
			if _, ok := seen[n]; ok {
				continue
			}
			seen[n] = struct{}{}
			q := store.EnsureEdgeKindSQL
			if n[0] == 's' {
				q = store.EnsureEdgeSourceSQL
			}
			if _, err := tx.ExecContext(ctx, q, n[1:]); err != nil {
				return fmt.Errorf("registry: record edge name %q: %w", n[1:], err)
			}
		}
	}
	return nil
}
