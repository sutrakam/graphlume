package eval

import (
	stdctx "context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"os"
	"runtime"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// TestEmbeddingDump is the determinism gate's probe (plan §8): it embeds the
// committed run of GRAPHLUME_EVAL_DUMP_DB with GRAPHLUME_EVAL_MODEL and
// prints the SHA-256 of every stored vector, in symbol order. The same index
// and asset must give the same digest on every run and every architecture.
// GRAPHLUME_EVAL_DUMP_OUT, when set, receives the dumped bytes.
func TestEmbeddingDump(t *testing.T) {
	dbPath, modelPath := os.Getenv("GRAPHLUME_EVAL_DUMP_DB"), os.Getenv("GRAPHLUME_EVAL_MODEL")
	if dbPath == "" || modelPath == "" {
		t.Skip("set GRAPHLUME_EVAL_DUMP_DB and GRAPHLUME_EVAL_MODEL")
	}
	ctx := stdctx.Background()
	db, err := store.Open(ctx, store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := store.CheckVersion(ctx, db.DB); err != nil {
		t.Fatal(err)
	}
	var run int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM index_runs WHERE committed = 1`).Scan(&run); err != nil {
		t.Fatal(err)
	}
	m, err := semantic.Load(modelPath, semantic.Expect{})
	if err != nil {
		t.Fatal(err)
	}
	st, err := pipeline.EmbedRun(ctx, registry.New(db), run, pipeline.EmbedOptions{
		Model: m, ModelSHA256: fileSHA256(t, modelPath), MaxSymbols: config.DefaultSemanticMaxSymbols,
	})
	if err != nil {
		t.Fatal(err)
	}
	digest, rows, dump := dumpEmbeddings(t, ctx, db)
	if out := os.Getenv("GRAPHLUME_EVAL_DUMP_OUT"); out != "" {
		if err := os.WriteFile(out, dump, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("embedded %d (unchanged %d); %d rows; sha256 %s; %s/%s", st.Embedded, st.Unchanged, rows, digest, runtime.GOOS, runtime.GOARCH)
}

// dumpEmbeddings serialises symbol_embeddings in symbol order: id (8 bytes,
// big-endian), text hash, scale (IEEE-754 bits, 8 bytes), int8 vector, sign
// bits.
func dumpEmbeddings(t *testing.T, ctx stdctx.Context, db *store.DB) (string, int, []byte) {
	t.Helper()
	rows, err := db.QueryContext(ctx, `SELECT symbol_id, text_hash, scale, vec_int8, vec_bin
		FROM symbol_embeddings ORDER BY symbol_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []byte
	n := 0
	for rows.Next() {
		var id int64
		var hash, q, bits []byte
		var scale float64
		if err := rows.Scan(&id, &hash, &scale, &q, &bits); err != nil {
			t.Fatal(err)
		}
		out = binary.BigEndian.AppendUint64(out, uint64(id)) // #nosec G115 -- a row id, serialised bit for bit
		out = append(out, hash...)
		out = binary.BigEndian.AppendUint64(out, math.Float64bits(scale))
		out = append(out, q...)
		out = append(out, bits...)
		n++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(out)
	return hex.EncodeToString(sum[:]), n, out
}
