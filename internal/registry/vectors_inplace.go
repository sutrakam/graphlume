package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"unicode/utf8"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Vectors on the incremental path.
//
// An incremental pass replaces a changed file's symbols in place, one file
// per transaction (see ReplaceFile). The file's vectors go with its old
// symbols through the foreign key. If the new symbols' vectors were written
// by a later, separate transaction, a reader in between would see the run
// half embedded: the file's new symbols with no vectors, and semantic_meta
// counting vectors that are gone.
//
// So every write here that removes a run's symbols keeps semantic_meta true
// to the vectors in the same transaction (count and generation), and
// ReplaceFile, given a VectorWriter, writes the new symbols' vectors in its
// own transaction too. A reader sees each file's old symbols with their
// vectors or its new symbols with theirs.

// EmbeddableKinds are the symbol kinds semantic search embeds: functions,
// methods, types, classes, interfaces and route handlers. Fields, variables
// and constants say too little on their own, and tests are found through
// what they cover.
var EmbeddableKinds = []model.EntityKind{
	model.KindClass, model.KindInterface, model.KindTypeAlias,
	model.KindFunction, model.KindMethod, model.KindEndpoint,
}

// Embeddable reports whether a symbol kind is embedded.
func Embeddable(k model.EntityKind) bool {
	for _, e := range EmbeddableKinds {
		if e == k {
			return true
		}
	}
	return false
}

// VectorWriter embeds the symbols ReplaceFile writes, inside its
// transaction. The registry knows nothing about models: it hands over each
// eligible symbol's source, exactly as EmbeddingTx.Sources reads it, with the
// vectors the file's previous symbols held, and stores what comes back.
type VectorWriter interface {
	// Identity names the vectors this writer makes. They are written only
	// into an index whose semantic_meta names the same model, asset digest
	// and dimension, and whose vectors are for the run being written: a
	// model change, or vectors of another run, is left to a full embedding
	// pass, which rewrites every vector at once.
	Identity() (modelID, modelSHA256, dim string)
	// Vectors embeds sources. prior are the vectors the file's symbols held
	// before this write replaced them: a source whose qualified name and
	// text are those of a prior vector can take it, under its new id, instead
	// of being embedded again. A source it returns nothing for is left
	// without a vector.
	Vectors(sources []EmbeddingSource, prior []PriorVector) []StoredEmbedding
}

// PriorVector is a vector a write is about to delete, with the qualified
// name of the symbol that held it.
type PriorVector struct {
	FQN string
	StoredEmbedding
}

// WithVectors writes the replacement symbols' vectors in ReplaceFile's own
// transaction. See VectorWriter.
func WithVectors(w VectorWriter) ReplaceOption {
	return func(o *replaceOpts) { o.vectors = w }
}

const putEmbeddingSQL = `
		INSERT INTO symbol_embeddings(symbol_id, text_hash, scale, vec_int8, vec_bin)
		VALUES(?,?,?,?,?)
		ON CONFLICT(symbol_id) DO UPDATE SET
		    text_hash = excluded.text_hash, scale = excluded.scale,
		    vec_int8 = excluded.vec_int8, vec_bin = excluded.vec_bin`

// fileVectorCount counts the vectors of one file's symbols in a run.
func fileVectorCount(ctx context.Context, tx *sql.Tx, runID int64, path string) (int64, error) {
	var n int64
	err := tx.QueryRowContext(ctx, `
		SELECT count(*) FROM symbol_embeddings e
		  JOIN symbols s ON s.id = e.symbol_id
		  JOIN files f ON f.id = s.file_id
		 WHERE f.index_run_id = ? AND f.path = ?`, runID, path).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count the file's vectors: %w", err)
	}
	return n, nil
}

// metaDescribesRun reports whether semantic_meta describes runID's vectors.
func metaDescribesRun(meta map[string]string, runID int64) bool {
	return meta["run_id"] != "" && meta["run_id"] == strconv.FormatInt(runID, 10)
}

// noteVectorChange records, in the transaction that made it, that runID's
// vectors changed: removed went, added came. semantic_meta's count follows,
// and its generation moves on so a reader holding the old sign bits reloads
// them. Nothing is recorded when the meta does not describe runID.
func noteVectorChange(ctx context.Context, tx *sql.Tx, meta map[string]string, runID, removed, added int64) error {
	if (removed == 0 && added == 0) || !metaDescribesRun(meta, runID) {
		return nil
	}
	embedded, _ := strconv.ParseInt(meta["embedded"], 10, 64)
	embedded = max(0, embedded-removed+added)
	gen, _ := strconv.ParseInt(meta["generation"], 10, 64)
	for _, kv := range [][2]string{
		{"embedded", strconv.FormatInt(embedded, 10)},
		{"generation", strconv.FormatInt(gen+1, 10)},
	} {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO semantic_meta(k, v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v = excluded.v`, kv[0], kv[1]); err != nil {
			return fmt.Errorf("record the vector change: %w", err)
		}
		meta[kv[0]] = kv[1]
	}
	return nil
}

// writesVectors reports whether w writes vectors into this index for runID:
// the index's vectors are w's model's and are runID's.
func writesVectors(meta map[string]string, runID int64, w VectorWriter) bool {
	if w == nil || !metaDescribesRun(meta, runID) {
		return false
	}
	id, sha, dim := w.Identity()
	return meta["model_id"] == id && meta["model_sha256"] == sha && meta["dim"] == dim
}

// fileVectors returns the vectors of path's symbols in runID, which the
// write that replaces the file hands to w (VectorWriter.Vectors), or nothing
// when w writes no vectors here.
func fileVectors(ctx context.Context, tx *sql.Tx, meta map[string]string, runID int64, path string,
	w VectorWriter) ([]PriorVector, error) {
	if !writesVectors(meta, runID, w) {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT s.fqn, e.symbol_id, e.text_hash, e.scale, e.vec_int8, e.vec_bin
		  FROM symbol_embeddings e
		  JOIN symbols s ON s.id = e.symbol_id
		  JOIN files f ON f.id = s.file_id
		 WHERE f.index_run_id = ? AND f.path = ?
		 ORDER BY e.symbol_id`, runID, path)
	if err != nil {
		return nil, fmt.Errorf("read the file's vectors: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []PriorVector
	for rows.Next() {
		var p PriorVector
		if err := rows.Scan(&p.FQN, &p.SymbolID, &p.TextHash, &p.Scale, &p.Q, &p.Bits); err != nil {
			return nil, fmt.Errorf("scan the file's vectors: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// writeFileVectors stores w's vectors for the eligible symbols just written
// for path, when the index's vectors are w's model's and are runID's. prior
// are the vectors the file's previous symbols held (fileVectors); a symbol in
// kept still holds its vector and is skipped. It returns how many it stored.
func writeFileVectors(ctx context.Context, tx *sql.Tx, meta map[string]string, runID int64, path string,
	symbols []model.Symbol, prior []PriorVector, w VectorWriter, kept map[int64]bool) (int64, error) {
	if !writesVectors(meta, runID, w) {
		return 0, nil
	}
	var sources []EmbeddingSource
	var ids []int64
	for i := range symbols {
		s := &symbols[i]
		if !Embeddable(s.Kind) || s.ID <= 0 || kept[s.ID] {
			continue
		}
		sources = append(sources, EmbeddingSource{
			SymbolID: s.ID, Kind: string(s.Kind), Name: s.Name, FQN: s.FQN,
			Signature: clipChars(s.Signature, embeddingSignatureChars), Doc: clipChars(s.Doc, embeddingDocChars),
			Path: path, Line: s.Range.Start.Line, Exported: s.Exported,
		})
		ids = append(ids, s.ID)
	}
	if len(sources) == 0 {
		return 0, nil
	}
	callees, err := calleeNames(ctx, tx, runID, ids)
	if err != nil {
		return 0, err
	}
	for i := range sources {
		sources[i].Callees = callees[sources[i].SymbolID]
	}
	put, err := tx.PrepareContext(ctx, putEmbeddingSQL)
	if err != nil {
		return 0, fmt.Errorf("prepare vector write: %w", err)
	}
	defer func() { _ = put.Close() }()
	var n int64
	for _, e := range w.Vectors(sources, prior) {
		if _, err := put.ExecContext(ctx, e.SymbolID, e.TextHash, e.Scale, e.Q, e.Bits); err != nil {
			return n, fmt.Errorf("write the vector of symbol %d: %w", e.SymbolID, err)
		}
		n++
	}
	return n, nil
}

// clipChars is SQLite's substr(s, 1, n) for valid UTF-8: the first n
// characters. EmbeddingTx.Sources cuts the stored text that way, and the
// text a vector was made from must hash the same whichever path made it.
func clipChars(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	i := 0
	for k := range s {
		if i == n {
			return s[:k]
		}
		i++
	}
	return s
}

// dropChangedVectors deletes the vectors of symbols whose embedded text (name,
// signature or doc) a write just changed in place, in that write's
// transaction, and records it in semantic_meta. A stored vector therefore
// always matches its symbol's current text: a symbol either has the vector of
// the text it holds or none, which is what lets an embedding pass fill only
// the symbols without one (pipeline.EmbedRun).
func dropChangedVectors(ctx context.Context, tx *sql.Tx, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	meta, err := readSemanticMeta(ctx, tx)
	if err != nil {
		return err
	}
	sorted := append([]int64(nil), ids...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	removed := map[int64]int64{}
	// Prepared once: modernc compiles a statement again on every call.
	drop, err := tx.PrepareContext(ctx, `
		DELETE FROM symbol_embeddings WHERE symbol_id = ?1
		RETURNING (SELECT index_run_id FROM symbols WHERE id = ?1)`)
	if err != nil {
		return fmt.Errorf("drop changed vectors: prepare: %w", err)
	}
	defer func() { _ = drop.Close() }()
	for _, id := range sorted {
		var run int64
		err := drop.QueryRowContext(ctx, id).Scan(&run)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("drop the vector of symbol %d: %w", id, err)
		}
		removed[run]++
	}
	runs := make([]int64, 0, len(removed))
	for run := range removed {
		runs = append(runs, run)
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i] < runs[j] })
	for _, run := range runs {
		if err := noteVectorChange(ctx, tx, meta, run, removed[run], 0); err != nil {
			return err
		}
	}
	return nil
}

// callersOfGoneNames returns the symbols of other files that call, with exact
// or high confidence, a symbol of path whose name the replacement symbols no
// longer carry. Their embedded text names the callee, so their vectors go
// when the file is replaced (dropChangedVectors). Nothing is read unless the
// index holds vectors for runID.
func callersOfGoneNames(ctx context.Context, tx *sql.Tx, meta map[string]string, runID int64, path string,
	next []model.Symbol) ([]int64, error) {
	if !metaDescribesRun(meta, runID) {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT DISTINCT x.src_id, d.name
		  FROM edges_v x
		  JOIN symbols d ON d.id = x.dst_id
		  JOIN files df ON df.id = d.file_id
		  JOIN symbols s ON s.id = x.src_id
		  JOIN files sf ON sf.id = s.file_id
		 WHERE x.index_run_id = ? AND x.kind = ? AND x.confidence IN (?, ?)
		   AND df.index_run_id = ? AND df.path = ? AND sf.path <> ?`,
		runID, string(model.EdgeCalls), string(model.ConfidenceExact), string(model.ConfidenceHigh), runID, path, path)
	if err != nil {
		return nil, fmt.Errorf("read the file's callers: %w", err)
	}
	defer func() { _ = rows.Close() }()
	names := make(map[string]bool, len(next))
	for i := range next {
		names[next[i].Name] = true
	}
	var out []int64
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, fmt.Errorf("scan the file's callers: %w", err)
		}
		if !names[name] {
			out = append(out, id)
		}
	}
	return out, rows.Err()
}
