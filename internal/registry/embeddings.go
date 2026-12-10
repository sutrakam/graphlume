package registry

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// The storage side of opt-in semantic search (migration 0002). The registry
// stores and returns bytes; it knows nothing about models, tokenisers or
// how a vector is compared, which live above it in internal/semantic.
//
// A stored vector is a discovery aid, never a claim about a relationship:
// nothing here reads or writes a confidence.

// Bounds on the text read per symbol. The embedder reads at most a few
// hundred characters, so a 10,000-character doc comment is cut here rather
// than carried through memory for every symbol of a large repository.
const (
	embeddingSignatureChars = 512
	embeddingDocChars       = 1024
	// EmbeddingCallees is how many callee names a symbol's text carries.
	EmbeddingCallees = 3
)

// EmbeddingSource is one symbol's input to the embedding writer.
type EmbeddingSource struct {
	SymbolID  int64
	Kind      string
	Name      string
	FQN       string
	Signature string
	Doc       string
	Path      string
	Line      int
	Exported  bool
	// Callees are the names of up to EmbeddingCallees symbols this one calls
	// with exact or high confidence, by name.
	Callees []string
}

// StoredEmbedding is one row of symbol_embeddings.
type StoredEmbedding struct {
	SymbolID int64
	TextHash []byte
	Scale    float64
	Q        []byte
	Bits     []byte
}

// EmbeddingTx is one write to the vectors, inside a single transaction: a
// reader sees every vector of a pass or none of it, never half a pass.
// Callers hold the index lock for its whole life, as for every other write.
type EmbeddingTx struct {
	tx  *sql.Tx
	put *sql.Stmt
	del *sql.Stmt
}

// BeginEmbeddings opens a write to the vectors.
func (r *Registry) BeginEmbeddings(ctx context.Context) (*EmbeddingTx, error) {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return nil, fmt.Errorf("registry: begin embeddings: %w", err)
	}
	// A write first, so the transaction holds the write lock before it reads
	// the meta, the sources and the hashes it then writes against (see
	// ReplaceFile): it changes no row.
	if _, err := tx.ExecContext(ctx, `UPDATE semantic_meta SET v = v WHERE k = 'generation'`); err != nil {
		_ = tx.Rollback()
		return nil, fmt.Errorf("registry: begin embeddings: %w", err)
	}
	put, err := tx.PrepareContext(ctx, putEmbeddingSQL)
	if err != nil {
		_ = tx.Rollback()
		return nil, fmt.Errorf("registry: prepare embedding write: %w", err)
	}
	del, err := tx.PrepareContext(ctx, `DELETE FROM symbol_embeddings WHERE symbol_id = ?`)
	if err != nil {
		_ = put.Close()
		_ = tx.Rollback()
		return nil, fmt.Errorf("registry: prepare embedding delete: %w", err)
	}
	return &EmbeddingTx{tx: tx, put: put, del: del}, nil
}

// ReadEmbeddings opens a read-only view of the vectors: one snapshot, which
// holds no write lock, for the reads an embedding pass plans its work from
// (Meta, Missing, Sources, Hashes, PriorVectors). Put, Delete, ClearAll and
// SetMeta fail on it. Release it with Rollback.
func (r *Registry) ReadEmbeddings(ctx context.Context) (*EmbeddingTx, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("registry: begin embeddings read: %w", err)
	}
	return &EmbeddingTx{tx: tx}, nil
}

// errReadOnlyEmbeddings is returned by a write on a ReadEmbeddings view.
var errReadOnlyEmbeddings = fmt.Errorf("registry: write on a read-only embeddings view")

// Sources returns the run's symbols of the given kinds, in id order.
func (t *EmbeddingTx) Sources(ctx context.Context, runID int64, kinds []string) ([]EmbeddingSource, error) {
	return t.sources(ctx, runID, kinds, false)
}

// Missing counts the run's symbols of the given kinds and returns those of
// them that hold no vector, in id order: all an embedding pass has to read
// when every vector the run holds is current (see dropChangedVectors).
func (t *EmbeddingTx) Missing(ctx context.Context, runID int64, kinds []string) (int, []EmbeddingSource, error) {
	if len(kinds) == 0 {
		return 0, nil, nil
	}
	kindList, err := kindsJSON(kinds)
	if err != nil {
		return 0, nil, fmt.Errorf("registry: missing embeddings: %w", err)
	}
	var eligible, missing int
	if err := t.tx.QueryRowContext(ctx, `
		SELECT count(*), count(*) - count(e.symbol_id)
		  FROM symbols s
		  LEFT JOIN symbol_embeddings e ON e.symbol_id = s.id
		 WHERE s.index_run_id = ? AND s.kind IN (SELECT value FROM json_each(?))`,
		runID, kindList).Scan(&eligible, &missing); err != nil {
		return 0, nil, fmt.Errorf("registry: missing embeddings: %w", err)
	}
	if missing == 0 {
		return eligible, nil, nil
	}
	out, err := t.sources(ctx, runID, kinds, true)
	return eligible, out, err
}

// kindsJSON is kinds, sorted, as the JSON array the queries read with
// json_each.
func kindsJSON(kinds []string) (string, error) {
	sorted := append([]string(nil), kinds...)
	sort.Strings(sorted)
	b, err := json.Marshal(sorted)
	return string(b), err
}

// sources reads the run's symbols of the given kinds, in id order; with
// missing, only those that hold no vector.
func (t *EmbeddingTx) sources(ctx context.Context, runID int64, kinds []string, missing bool) ([]EmbeddingSource, error) {
	if len(kinds) == 0 {
		return nil, nil
	}
	kindList, err := kindsJSON(kinds)
	if err != nil {
		return nil, fmt.Errorf("registry: embedding sources: %w", err)
	}
	q := `
		SELECT s.id, s.kind, s.name, s.fqn,
		       substr(COALESCE(s.signature, ''), 1, ?), substr(COALESCE(s.doc, ''), 1, ?),
		       f.path, s.start_line, s.exported
		  FROM symbols s
		  JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind IN (SELECT value FROM json_each(?))`
	if missing {
		q += `
		   AND NOT EXISTS (SELECT 1 FROM symbol_embeddings e WHERE e.symbol_id = s.id)`
	}
	q += `
		 ORDER BY s.id`
	args := []any{embeddingSignatureChars, embeddingDocChars, runID, kindList}
	rows, err := t.tx.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: embedding sources: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []EmbeddingSource
	for rows.Next() {
		var s EmbeddingSource
		if err := rows.Scan(&s.SymbolID, &s.Kind, &s.Name, &s.FQN, &s.Signature, &s.Doc,
			&s.Path, &s.Line, &s.Exported); err != nil {
			return nil, fmt.Errorf("registry: scan embedding source: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_ = rows.Close()
	ids := make([]int64, len(out))
	for i := range out {
		ids[i] = out[i].SymbolID
	}
	callees, err := calleeNames(ctx, t.tx, runID, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Callees = callees[out[i].SymbolID]
	}
	return out, nil
}

// calleeNames returns, for each of ids, the names of up to EmbeddingCallees
// symbols it calls with exact or high confidence, the first by name. These
// are part of a symbol's embedded text.
func calleeNames(ctx context.Context, q queryer, runID int64, ids []int64) (map[int64][]string, error) {
	out := map[int64][]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.QueryContext(ctx, `
		SELECT src_id, name FROM (
		  SELECT src_id, name, ROW_NUMBER() OVER (PARTITION BY src_id ORDER BY name) AS rn FROM (
		    SELECT DISTINCT x.src_id AS src_id, d.name AS name
		      FROM edges_v x JOIN symbols d ON d.id = x.dst_id
		     WHERE x.index_run_id = ? AND x.kind = ? AND x.confidence IN (?, ?) AND x.dst_id <> x.src_id
		       AND x.src_id IN (SELECT value FROM json_each(?))))
		 WHERE rn <= ?
		 ORDER BY src_id, name`,
		runID, string(model.EdgeCalls), string(model.ConfidenceExact), string(model.ConfidenceHigh),
		jsonIDs(ids), EmbeddingCallees)
	if err != nil {
		return nil, fmt.Errorf("registry: embedding callees: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, fmt.Errorf("registry: scan embedding callee: %w", err)
		}
		out[id] = append(out[id], name)
	}
	return out, rows.Err()
}

// Hashes returns the text hash of every vector the run's symbols hold.
func (t *EmbeddingTx) Hashes(ctx context.Context, runID int64) (map[int64][]byte, error) {
	rows, err := t.tx.QueryContext(ctx, `
		SELECT e.symbol_id, e.text_hash
		  FROM symbol_embeddings e
		  JOIN symbols s ON s.id = e.symbol_id
		 WHERE s.index_run_id = ?`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: embedding hashes: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[int64][]byte{}
	for rows.Next() {
		var id int64
		var h []byte
		if err := rows.Scan(&id, &h); err != nil {
			return nil, fmt.Errorf("registry: scan embedding hash: %w", err)
		}
		out[id] = h
	}
	return out, rows.Err()
}

// PriorRef is a vector held by a symbol of another run, with where the
// symbol was and what it was called.
type PriorRef struct {
	Path string
	FQN  string
	StoredEmbedding
}

// PriorVectors returns every vector held by a symbol that is not of runID:
// during a rebuild, the published run's, which a symbol of the new run with
// the same path, qualified name and text hash can take (Put under its own
// id) rather than be embedded again. They are read in one scan and held for
// the pass (328 bytes a vector plus its path and name): a copy per symbol
// inside the database, which holds nothing, made the pass slower than
// embedding again.
func (t *EmbeddingTx) PriorVectors(ctx context.Context, runID int64) ([]PriorRef, error) {
	rows, err := t.tx.QueryContext(ctx, `
		SELECT f.path, s.fqn, e.symbol_id, e.text_hash, e.scale, e.vec_int8, e.vec_bin
		  FROM symbol_embeddings e
		  JOIN symbols s ON s.id = e.symbol_id
		  JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id <> ?
		 ORDER BY e.symbol_id`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: prior vectors: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []PriorRef
	for rows.Next() {
		var p PriorRef
		if err := rows.Scan(&p.Path, &p.FQN, &p.SymbolID, &p.TextHash, &p.Scale, &p.Q, &p.Bits); err != nil {
			return nil, fmt.Errorf("registry: scan prior vector: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Meta returns semantic_meta.
func (t *EmbeddingTx) Meta(ctx context.Context) (map[string]string, error) {
	return readSemanticMeta(ctx, t.tx)
}

// SetMeta writes the given keys, leaving others as they are.
func (t *EmbeddingTx) SetMeta(ctx context.Context, kv map[string]string) error {
	if t.put == nil {
		return errReadOnlyEmbeddings
	}
	keys := make([]string, 0, len(kv))
	for k := range kv {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if _, err := t.tx.ExecContext(ctx,
			`INSERT INTO semantic_meta(k, v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v = excluded.v`,
			k, kv[k]); err != nil {
			return fmt.Errorf("registry: write semantic meta %s: %w", k, err)
		}
	}
	return nil
}

// ClearAll deletes every vector of every run, and reports how many there
// were. It is what a model change does: vectors from two models never mix.
func (t *EmbeddingTx) ClearAll(ctx context.Context) (int64, error) {
	if t.put == nil {
		return 0, errReadOnlyEmbeddings
	}
	res, err := t.tx.ExecContext(ctx, `DELETE FROM symbol_embeddings`)
	if err != nil {
		return 0, fmt.Errorf("registry: clear embeddings: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// Put writes one vector, replacing the symbol's previous one.
func (t *EmbeddingTx) Put(ctx context.Context, e StoredEmbedding) error {
	if t.put == nil {
		return errReadOnlyEmbeddings
	}
	if _, err := t.put.ExecContext(ctx, e.SymbolID, e.TextHash, e.Scale, e.Q, e.Bits); err != nil {
		return fmt.Errorf("registry: write embedding for symbol %d: %w", e.SymbolID, err)
	}
	return nil
}

// Delete removes one symbol's vector.
func (t *EmbeddingTx) Delete(ctx context.Context, symbolID int64) error {
	if t.del == nil {
		return errReadOnlyEmbeddings
	}
	if _, err := t.del.ExecContext(ctx, symbolID); err != nil {
		return fmt.Errorf("registry: delete embedding for symbol %d: %w", symbolID, err)
	}
	return nil
}

// Commit publishes the write.
func (t *EmbeddingTx) Commit() error {
	t.closeStmts()
	if err := t.tx.Commit(); err != nil {
		return fmt.Errorf("registry: commit embeddings: %w", err)
	}
	return nil
}

// Rollback abandons the write. Safe after Commit.
func (t *EmbeddingTx) Rollback() {
	t.closeStmts()
	_ = t.tx.Rollback()
}

func (t *EmbeddingTx) closeStmts() {
	if t.put != nil {
		_ = t.put.Close()
	}
	if t.del != nil {
		_ = t.del.Close()
	}
}

// DropEmbeddings deletes every vector of every run and the semantic_meta
// record that describes them, in one transaction, and reports how many
// vectors there were. It is what `graphlume semantic disable` does to an
// index: a reader sees the vectors or none, never part of them. The caller
// holds the index lock, as for every write.
func (r *Registry) DropEmbeddings(ctx context.Context) (int64, error) {
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, fmt.Errorf("registry: begin drop embeddings: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `DELETE FROM symbol_embeddings`)
	if err != nil {
		return 0, fmt.Errorf("registry: drop embeddings: %w", err)
	}
	n, _ := res.RowsAffected()
	if _, err := tx.ExecContext(ctx, `DELETE FROM semantic_meta`); err != nil {
		return 0, fmt.Errorf("registry: drop semantic meta: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("registry: commit drop embeddings: %w", err)
	}
	return n, nil
}

// CountEmbeddable counts the run's symbols of the given kinds: how many
// symbols semantic search could embed, before the cap.
func (r *Registry) CountEmbeddable(ctx context.Context, runID int64, kinds []string) (int64, error) {
	if len(kinds) == 0 {
		return 0, nil
	}
	sorted := append([]string(nil), kinds...)
	sort.Strings(sorted)
	kindList, err := json.Marshal(sorted)
	if err != nil {
		return 0, fmt.Errorf("registry: count embeddable: %w", err)
	}
	var n int64
	if err := r.db.QueryRowContext(ctx, `
		SELECT count(*) FROM symbols s
		 WHERE s.index_run_id = ? AND s.kind IN (SELECT value FROM json_each(?))`,
		runID, string(kindList)).Scan(&n); err != nil {
		return 0, fmt.Errorf("registry: count embeddable: %w", err)
	}
	return n, nil
}

// SemanticMeta returns semantic_meta, empty when semantic search has never
// written a vector.
func (r *Registry) SemanticMeta(ctx context.Context) (map[string]string, error) {
	return readSemanticMeta(ctx, r.db)
}

func readSemanticMeta(ctx context.Context, q queryer) (map[string]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT k, v FROM semantic_meta`)
	if err != nil {
		return nil, fmt.Errorf("registry: read semantic meta: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, fmt.Errorf("registry: scan semantic meta: %w", err)
		}
		out[k] = v
	}
	return out, rows.Err()
}

// EmbeddingSigns returns the sign bits of every non-zero vector the run's
// symbols hold, in symbol id order, with the path of each symbol's file: the
// input to the Hamming shortlist. A zero vector (a symbol with no known
// token) matches nothing and is left out. Symbols of one file share one path
// string.
func (r *Registry) EmbeddingSigns(ctx context.Context, runID int64) ([]int64, [][]byte, []string, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.symbol_id, e.vec_bin, f.path
		  FROM symbol_embeddings e
		  JOIN symbols s ON s.id = e.symbol_id
		  JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND e.scale <> 0
		 ORDER BY e.symbol_id`, runID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("registry: embedding signs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	var bits [][]byte
	var paths []string
	interned := map[string]string{}
	for rows.Next() {
		var id int64
		var b []byte
		var p sql.RawBytes
		if err := rows.Scan(&id, &b, &p); err != nil {
			return nil, nil, nil, fmt.Errorf("registry: scan embedding signs: %w", err)
		}
		path, ok := interned[string(p)]
		if !ok {
			path = string(p)
			interned[path] = path
		}
		ids = append(ids, id)
		bits = append(bits, b)
		paths = append(paths, path)
	}
	return ids, bits, paths, rows.Err()
}

// Embeddings returns the stored vectors of the given symbols of the run.
// Symbols without one are absent from the map.
func (r *Registry) Embeddings(ctx context.Context, runID int64, ids []int64) (map[int64]StoredEmbedding, error) {
	out := make(map[int64]StoredEmbedding, len(ids))
	const page = 500
	for start := 0; start < len(ids); start += page {
		chunk := ids[start:min(start+page, len(ids))]
		args := make([]any, 0, len(chunk)+1)
		args = append(args, runID)
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := r.db.QueryContext(ctx, embeddingsByIDsSQL(len(chunk)), args...)
		if err != nil {
			return nil, fmt.Errorf("registry: read embeddings: %w", err)
		}
		for rows.Next() {
			var e StoredEmbedding
			if err := rows.Scan(&e.SymbolID, &e.TextHash, &e.Scale, &e.Q, &e.Bits); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("registry: scan embedding: %w", err)
			}
			out[e.SymbolID] = e
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// EmbeddingStats counts the run's vectors and the bytes they store.
func (r *Registry) EmbeddingStats(ctx context.Context, runID int64) (count, bytes int64, err error) {
	err = r.db.QueryRowContext(ctx, `
		SELECT count(*), COALESCE(sum(length(e.text_hash) + 8 + length(e.vec_int8) + length(e.vec_bin)), 0)
		  FROM symbol_embeddings e
		  JOIN symbols s ON s.id = e.symbol_id
		 WHERE s.index_run_id = ?`, runID).Scan(&count, &bytes)
	if err != nil {
		return 0, 0, fmt.Errorf("registry: embedding stats: %w", err)
	}
	return count, bytes, nil
}

// SymbolsByIDs returns the run's symbols among ids, with their file paths.
// Ids the run does not hold are absent from the map.
func (r *Registry) SymbolsByIDs(ctx context.Context, runID int64, ids []int64) (map[int64]SymbolHit, error) {
	out := make(map[int64]SymbolHit, len(ids))
	const page = 500
	for start := 0; start < len(ids); start += page {
		chunk := ids[start:min(start+page, len(ids))]
		args := make([]any, 0, len(chunk)+1)
		args = append(args, runID)
		for _, id := range chunk {
			args = append(args, id)
		}
		rows, err := r.db.QueryContext(ctx, symbolsByIDsSQL(len(chunk)), args...)
		if err != nil {
			return nil, fmt.Errorf("registry: symbols by id: %w", err)
		}
		for rows.Next() {
			var h SymbolHit
			if err := rows.Scan(&h.ID, &h.Name, &h.FQN, &h.Kind, &h.FilePath, &h.StartLine, &h.EndLine,
				&h.Confidence, &h.Source, &h.Exported); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("registry: scan symbol: %w", err)
			}
			out[h.ID] = h
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	return out, nil
}

// embeddingsByIDsSQL reads the vectors of n given symbols of one run (the
// run id, then the n ids).
//
// The run filter is written `+s.index_run_id` so it cannot use an index:
// with statistics, SQLite otherwise chose an index on it (idx_symbols_name or _fqn) and walked
// every symbol of the run instead of probing the n ids by primary key (81 ms
// against 0.24 ms on a 253k-symbol index).
func embeddingsByIDsSQL(n int) string {
	return `
			SELECT e.symbol_id, e.text_hash, e.scale, e.vec_int8, e.vec_bin
			  FROM symbol_embeddings e
			  JOIN symbols s ON s.id = e.symbol_id
			 WHERE +s.index_run_id = ? AND e.symbol_id IN (` + placeholders(n) + `)`
}

// symbolsByIDsSQL reads n given symbols of one run with their paths (the run
// id, then the n ids). See embeddingsByIDsSQL for the unindexable run filter.
func symbolsByIDsSQL(n int) string {
	return `
			SELECT s.id, s.name, s.fqn, s.kind, f.path, s.start_line, s.end_line,
			       s.confidence, s.source, s.exported
			  FROM symbols s
			  JOIN files f ON f.id = s.file_id
			 WHERE +s.index_run_id = ? AND s.id IN (` + placeholders(n) + `)`
}
