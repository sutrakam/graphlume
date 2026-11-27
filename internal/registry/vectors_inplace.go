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
// eligible symbol's source, exactly as EmbeddingTx.Sources reads it, and
// stores what comes back.
type VectorWriter interface {
	// Identity names the vectors this writer makes. They are written only
	// into an index whose semantic_meta names the same model, asset digest
	// and dimension, and whose vectors are for the run being written: a
	// model change, or vectors of another run, is left to a full embedding
	// pass, which rewrites every vector at once.
	Identity() (modelID, modelSHA256, dim string)
	// Vectors embeds sources. A source it returns nothing for is left
	// without a vector.
	Vectors(sources []EmbeddingSource) []StoredEmbedding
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

// writeFileVectors stores w's vectors for the eligible symbols just written
// for path, when the index's vectors are w's model's and are runID's. It
// returns how many it stored.
func writeFileVectors(ctx context.Context, tx *sql.Tx, meta map[string]string, runID int64, path string,
	symbols []model.Symbol, w VectorWriter) (int64, error) {
	if w == nil || !metaDescribesRun(meta, runID) {
		return 0, nil
	}
	id, sha, dim := w.Identity()
	if meta["model_id"] != id || meta["model_sha256"] != sha || meta["dim"] != dim {
		return 0, nil
	}
	var sources []EmbeddingSource
	for i := range symbols {
		s := &symbols[i]
		if !Embeddable(s.Kind) || s.ID <= 0 {
			continue
		}
		sources = append(sources, EmbeddingSource{
			SymbolID: s.ID, Kind: string(s.Kind), Name: s.Name, FQN: s.FQN,
			Signature: clipChars(s.Signature, embeddingSignatureChars), Doc: clipChars(s.Doc, embeddingDocChars),
			Path: path, Line: s.Range.Start.Line, Exported: s.Exported,
		})
	}
	if len(sources) == 0 {
		return 0, nil
	}
	put, err := tx.PrepareContext(ctx, putEmbeddingSQL)
	if err != nil {
		return 0, fmt.Errorf("prepare vector write: %w", err)
	}
	defer func() { _ = put.Close() }()
	var n int64
	for _, e := range w.Vectors(sources) {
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
	for _, id := range sorted {
		var run int64
		err := tx.QueryRowContext(ctx, `
			DELETE FROM symbol_embeddings WHERE symbol_id = ?
			RETURNING (SELECT index_run_id FROM symbols WHERE id = ?)`, id, id).Scan(&run)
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
