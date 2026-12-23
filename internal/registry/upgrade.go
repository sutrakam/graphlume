package registry

import (
	"context"
	"fmt"

	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

// UpgradeStats reports what an UpgradeEdges call actually did.
//
// The three outcomes are kept apart because they answer different questions. A
// run that inserts thousands and upgrades none means the compiler found
// relationships the heuristic resolver never saw. One that upgrades thousands
// means the resolver was right and can now say so with certainty. One that does
// neither means the index did not line up with the repository at all — and
// that is the failure this whole path is most likely to produce silently.
type UpgradeStats struct {
	// Inserted is edges that did not exist at all.
	Inserted int
	// Upgraded is edges that existed with weaker confidence and were replaced.
	Upgraded int
	// Unchanged is edges already recorded at equal or better confidence.
	Unchanged int
}

func (s UpgradeStats) Total() int { return s.Inserted + s.Upgraded + s.Unchanged }

// The confidence ranking, mirrored from model.Confidence.Rank into SQL.
//
// Duplicated rather than computed in Go because the comparison has to happen
// inside the UPDATE's WHERE clause: reading the stored confidence, deciding in
// Go and writing back would be a read-modify-write race against any concurrent
// writer, and `graphlume watch` is a concurrent writer by design.
//
// Two spellings of one rule, one reading the incoming edge's confidence (a
// column of the batch table) and one the stored column. They are separate
// constants rather than a format string because the query below must be a
// compile-time constant end to end — a SQL string built at runtime is
// indistinguishable, to a reader or a linter, from one built out of user
// input.
//
// All three must agree: these two with each other, and both with
// model.Confidence.Rank. TestConfidenceRankMatchesSQL executes them and holds
// them to it.
const (
	rankOfIncoming = `(CASE b_confidence WHEN 'exact' THEN 4 WHEN 'high' THEN 3 ` +
		`WHEN 'medium' THEN 2 WHEN 'low' THEN 1 ELSE 0 END)`
	rankOfStored = `(CASE confidence WHEN 'exact' THEN 4 WHEN 'high' THEN 3 ` +
		`WHEN 'medium' THEN 2 WHEN 'low' THEN 1 ELSE 0 END)`
)

// upgradeBatchTable holds one batch of incoming edges. Its columns carry a b_
// prefix so that, joined to edges, no name is ambiguous. seq is the edge's
// place in the batch and b_round its round (see UpgradeEdges).
const upgradeBatchTable = `
	CREATE TEMP TABLE upgrade_batch (
		seq          INTEGER PRIMARY KEY,
		b_round      INTEGER NOT NULL,
		b_src        INTEGER NOT NULL,
		b_dst        INTEGER NOT NULL,
		b_kind       TEXT    NOT NULL,
		b_confidence TEXT    NOT NULL,
		b_file       TEXT    NOT NULL,
		b_line       INTEGER NOT NULL,
		b_col        INTEGER NOT NULL,
		b_source     TEXT    NOT NULL,
		b_detail     TEXT    NOT NULL,
		-- The ids edges stores (migration 0031), set by upgradeResolveSQL.
		b_kind_id    INTEGER,
		b_source_id  INTEGER,
		b_file_id    INTEGER,
		b_path       TEXT
	)`

// upgradeNamesSQL adds the batch's new kinds and sources to their tables, and
// upgradeResolveSQL (one parameter: the run) turns the batch's names and
// paths into the ids edges stores.
var (
	upgradeNamesSQL = []string{
		`INSERT INTO edge_kinds (name) SELECT DISTINCT b_kind FROM temp.upgrade_batch
		  WHERE b_kind <> '' AND b_kind NOT IN (SELECT name FROM edge_kinds)`,
		`INSERT INTO edge_sources (name) SELECT DISTINCT b_source FROM temp.upgrade_batch
		  WHERE b_source <> '' AND b_source NOT IN (SELECT name FROM edge_sources)`,
	}
	//nolint:gosec // G202: built only from constant SQL expressions in internal/store
	upgradeResolveSQL = `
	UPDATE temp.upgrade_batch
	   SET b_kind_id   = ` + store.KindID("b_kind") + `,
	       b_source_id = ` + store.SourceID("b_source") + `,
	       b_file_id   = ` + store.EvidenceFileID("?1", "b_file") + `,
	       b_path      = ` + store.EvidencePath("?1", "b_file")
)

// upgradeInsertSQL adds the batch's relationships the edges table does not
// hold, offering every edge in batch order exactly as one INSERT OR IGNORE per
// edge did: the first edge of a new relationship adds it, and every other one
// is ignored (and, as before, uses up an AUTOINCREMENT id, so the ids of the
// rows added are the ones they had). A row that is already there is left to
// upgradeBatchSQL.
const upgradeInsertSQL = `
	INSERT OR IGNORE INTO edges
		(index_run_id, src_id, dst_id, kind_id, confidence,
		 evidence_file_id, evidence_path, evidence_line, evidence_col, source_id, detail)
	SELECT ?, b_src, b_dst, b_kind_id, b_confidence, b_file_id, b_path, b_line, b_col, b_source_id, b_detail
	  FROM temp.upgrade_batch
	 ORDER BY seq`

// upgradeBatchSQL replaces an edge with one round's edge for it only when the
// incoming confidence is strictly stronger than the stored one. The final
// comparison is the whole point: it is what makes a downgrade impossible and a
// re-import a no-op. A row upgradeInsertSQL has just added from an edge
// carries that edge's confidence, so the edge never matches it.
//
// It also preserves what it overwrites. prior_confidence/prior_source hold the
// claim the row carried before the FIRST upgrade to touch it — see migration
// 0001 — because an upgraded edge is not a vanished heuristic edge, it is a
// heuristic edge the compiler agreed with, and `graphlume accuracy` has to be
// able to tell those apart. The CASE guards against a second upgrade
// overwriting the original claim with an intermediate one; no path produces
// that today, since exact is the ceiling and only the importer upgrades, but a
// history column that can be silently rewritten is not a history column.
//
// A row whose detail says its compiler proof predates the code (StaleDetail)
// is the compiler's own edge, lowered: raising it is the compiler proving it
// again, not agreeing with a heuristic claim, so it records no prior. Without
// that an edge only the compiler had would come back from an edit and a
// resolve claiming the resolver had once said 'high'.
//
//nolint:gosec // G202: built only from constant SQL expressions in internal/store
var upgradeBatchSQL = `
	UPDATE edges
	   SET prior_confidence = CASE WHEN ` + firstClaim + ` THEN confidence
	                               ELSE prior_confidence END,
	       prior_source     = CASE WHEN ` + firstClaim + ` THEN ` + store.EdgeSourceName("edges") + `
	                               ELSE prior_source END,
	       prior_detail     = CASE WHEN ` + firstClaim + ` THEN COALESCE(detail, '')
	                               ELSE prior_detail END,
	       confidence   = b_confidence,
	       source_id    = b_source_id,
	       detail       = b_detail,
	       evidence_col = b_col
	  FROM temp.upgrade_batch
	 WHERE b_round = ? AND index_run_id = ? AND src_id = b_src AND dst_id = b_dst AND kind_id = b_kind_id
	   AND evidence_file_id IS b_file_id AND evidence_path IS b_path AND evidence_line = b_line
	   AND ` + rankOfIncoming + ` > ` + rankOfStored

// firstClaim is upgradeBatchSQL's test that the stored row is a claim no
// upgrade has replaced yet, and not a lowered compiler edge.
const firstClaim = `(prior_confidence = '' AND instr(COALESCE(detail, ''), '` + staleMark + `') = 0)`

// UpgradeEdges writes edges into an existing run, replacing weaker facts about
// the same relationship with stronger ones.
//
// THIS IS THE MECHANISM BEHIND THE PRODUCT'S CENTRAL CLAIM. GraphLume promises
// that a heuristic edge is upgraded in place when compiler-backed evidence
// arrives, rather than sitting alongside it as a second opinion. Without this,
// importing a SCIP index would leave every already-known relationship recorded
// as a guess, because the edges table's UNIQUE key spans
// (run, src, dst, kind, evidence_file, evidence_line) and NOT confidence — so
// the compiler's version of a call the resolver had already found collides with
// it, and an INSERT OR IGNORE keeps the weaker row.
//
// It differs from AddResolvedEdges deliberately. That path ignores conflicts,
// which is right for the heuristic resolver: re-running it must be idempotent
// and must never churn rows. This path resolves conflicts by strength, which is
// right for an import that carries better evidence than whatever is there.
//
// Downgrades are impossible. The WHERE clause admits only strictly stronger
// confidence, so importing a stale or weaker index cannot degrade the graph,
// and re-importing the same index twice is a no-op reported as Unchanged.
//
// Every edge is validated first — an 'exact' edge that did not come from a
// compiler is refused here, and again by the SQL CHECK, because neither check
// is trusted alone.
//
// STATEMENTS PER BATCH, NOT PER EDGE. The edges go into a temp table and are
// applied with one INSERT … SELECT and one UPDATE … FROM per round. Written
// one at a time, each edge cost two statements, each with its own statement
// journal, and on a Go repository of 1,600 files that journal was a quarter of
// resolve's CPU. The result is the per-edge one, edge for edge, which
// TestUpgradeEdgesMatchesPerEdge checks against that path on generated sets:
//
//   - The INSERT offers every edge in batch order, as one statement per edge
//     did: a relationship's first edge adds it when it is not there, every
//     other edge is ignored, and the rows added get the ids they had.
//     Validate admits no edge the table's CHECKs would ignore, so an edge is
//     ignored only when its relationship is already there.
//   - The UPDATEs run in rounds, the k-th round holding the k-th edge of each
//     relationship in batch order, so no round names a relationship twice and
//     each stored row meets one incoming edge per statement. A
//     relationship's edges reach its row in batch order, and each raises it
//     only if strictly stronger than what the earlier ones left, as one at a
//     time; the edge that added the row is never stronger than itself.
//   - The INSERT reports the rows added (Inserted), each UPDATE the rows it
//     raised (Upgraded), and every other edge found its row at equal or
//     better confidence (Unchanged).
func (r *Registry) UpgradeEdges(ctx context.Context, runID int64, edges []model.Edge) (UpgradeStats, error) {
	var st UpgradeStats
	if len(edges) == 0 {
		return st, nil
	}
	// An invalid edge refuses the whole batch. The edges before it are still
	// applied, inside the transaction that is then rolled back, so that the
	// counts returned with the error are the ones the per-edge path returned.
	var refused error
	valid := len(edges)
	for i := range edges {
		e := edges[i]
		e.IndexRunID = runID
		if err := e.Validate(); err != nil {
			refused = fmt.Errorf("registry: refusing invalid edge: %w", err)
			valid = i
			break
		}
	}

	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return st, fmt.Errorf("registry: upgrade edges: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, q := range []string{`DROP TABLE IF EXISTS temp.upgrade_batch`, upgradeBatchTable} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return st, fmt.Errorf("registry: upgrade edges: batch table: %w", err)
		}
	}
	load, err := tx.PrepareContext(ctx, `
		INSERT INTO temp.upgrade_batch
			(seq, b_round, b_src, b_dst, b_kind, b_confidence, b_file, b_line, b_col, b_source, b_detail)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return st, fmt.Errorf("registry: upgrade edges: prepare load: %w", err)
	}
	defer func() { _ = load.Close() }()

	// An edge's round is how many edges of its relationship come before it.
	rounds := 0
	nth := make(map[EdgeKey]int, valid)
	for i := range edges[:valid] {
		e := &edges[i]
		k := EdgeKey{Src: e.SrcID, Dst: e.DstID, Kind: string(e.Kind),
			File: e.Evidence.FilePath, Line: e.Evidence.Range.Start.Line}
		round := nth[k]
		nth[k] = round + 1
		rounds = max(rounds, round+1)
		if _, err := load.ExecContext(ctx, i, round,
			e.SrcID, e.DstID, string(e.Kind), string(e.Confidence),
			e.Evidence.FilePath, e.Evidence.Range.Start.Line, e.Evidence.Range.Start.Col,
			string(e.Evidence.Source), e.Evidence.Detail); err != nil {
			return st, fmt.Errorf("registry: upgrade edges: load edge %d->%d: %w", e.SrcID, e.DstID, err)
		}
	}

	for _, q := range upgradeNamesSQL {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return st, fmt.Errorf("registry: upgrade edges: record names: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, upgradeResolveSQL, runID); err != nil {
		return st, fmt.Errorf("registry: upgrade edges: resolve ids: %w", err)
	}
	res, err := tx.ExecContext(ctx, upgradeInsertSQL, runID)
	if err != nil {
		return st, fmt.Errorf("registry: upgrade edges: insert: %w", err)
	}
	inserted, err := res.RowsAffected()
	if err != nil {
		return st, fmt.Errorf("registry: upgrade edges: insert: %w", err)
	}
	st.Inserted = int(inserted)
	for round := 0; round < rounds; round++ {
		res, err := tx.ExecContext(ctx, upgradeBatchSQL, round, runID)
		if err != nil {
			return st, fmt.Errorf("registry: upgrade edges: upgrade: %w", err)
		}
		upgraded, err := res.RowsAffected()
		if err != nil {
			return st, fmt.Errorf("registry: upgrade edges: upgrade: %w", err)
		}
		st.Upgraded += int(upgraded)
	}
	st.Unchanged = valid - st.Inserted - st.Upgraded

	if refused != nil {
		return st, refused
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS temp.upgrade_batch`); err != nil {
		return st, fmt.Errorf("registry: upgrade edges: batch table: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return st, fmt.Errorf("registry: upgrade edges: commit: %w", err)
	}
	return st, nil
}
