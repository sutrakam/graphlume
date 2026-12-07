package store

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// resetStepObserverForTesting makes the next Step read the configuration
// again.
func resetStepObserverForTesting(t *testing.T) {
	t.Helper()
	reset := func() {
		if stepObserver.obs != nil {
			_ = stepObserver.obs.close()
		}
		stepObserver.once, stepObserver.obs = sync.Once{}, nil
	}
	reset()
	t.Cleanup(reset)
}

// setObserveConfigForTesting replaces the environment-derived configuration
// for one test.
func setObserveConfigForTesting(t *testing.T, c observeConfig) {
	t.Helper()
	observeOnce.Do(func() {})
	old := observeCfg
	observeCfg = c
	crashSeen.n = 0
	t.Cleanup(func() { observeCfg, crashSeen.n = old, 0 })
}

func readTxRecords(t *testing.T, path string) []txRecord {
	t.Helper()
	f, err := os.Open(path) //nolint:gosec // G304: a test temp file
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var out []txRecord
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var r txRecord
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("record %q: %v", sc.Text(), err)
		}
		out = append(out, r)
	}
	return out
}

func TestTxStatsRecordsEachWriteTransaction(t *testing.T) {
	out := filepath.Join(t.TempDir(), "tx.jsonl")
	setObserveConfigForTesting(t, observeConfig{txStats: out})
	ctx := context.Background()
	db, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	if db.obs == nil {
		t.Fatal("measurement on, but the plain driver was opened")
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE t (x INTEGER)`); err != nil { // autocommit write
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO t VALUES (1)`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	ro, err := db.BeginTx(ctx, nil) // a transaction that only reads
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := ro.QueryRowContext(ctx, `SELECT count(*) FROM t`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if err := ro.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	recs := readTxRecords(t, out)
	if len(recs) != 2 {
		t.Fatalf("records = %+v, want the CREATE and the INSERT transaction", recs)
	}
	const site = "store.TestTxStatsRecordsEachWriteTransaction"
	if recs[0].Kind != "stmt" || recs[0].Site != site || !recs[0].OK {
		t.Errorf("first record = %+v, want a statement from %s", recs[0], site)
	}
	if recs[1].Kind != "tx" || recs[1].Site != site || !recs[1].OK || recs[1].WALBytes <= 0 || recs[1].PID != os.Getpid() {
		t.Errorf("second record = %+v, want a committed transaction from %s with the WAL's size", recs[1], site)
	}
}

func TestObserveOffOpensThePlainDriver(t *testing.T) {
	setObserveConfigForTesting(t, observeConfig{})
	db, err := Open(context.Background(), Options{Path: filepath.Join(t.TempDir(), "index.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if db.obs != nil {
		t.Fatal("no measurement variable set, but the measurement connector was installed")
	}
}

func TestObserveConfigFromEnv(t *testing.T) {
	env := map[string]string{EnvTxStats: "/x/tx.jsonl"}
	c := observeConfigFromEnv(func(k string) string { return env[k] })
	if c.txStats != "/x/tx.jsonl" || !c.enabled() {
		t.Fatalf("config = %+v", c)
	}
	if (observeConfigFromEnv(func(string) string { return "" })).enabled() {
		t.Fatal("empty environment enables measurement")
	}
}

func TestIsWriteSQL(t *testing.T) {
	for q, want := range map[string]bool{
		"INSERT INTO t VALUES (1)":                           true,
		"  update t set x = 1":                               true,
		"DELETE FROM t":                                      true,
		"CREATE INDEX i ON t(x)":                             true,
		"WITH a AS (SELECT 1) INSERT INTO t SELECT * FROM a": true,
		"-- note\nINSERT INTO t VALUES (2)":                  true,
		"SELECT * FROM t":                                    false,
		"WITH a AS (SELECT 1) SELECT * FROM a":               false,
		"PRAGMA busy_timeout = 10":                           false,
		"PRAGMA incremental_vacuum(2048)":                    true,
		"pragma INCREMENTAL_VACUUM":                          true,
		"PRAGMA freelist_count":                              false,
	} {
		if got := isWriteSQL(q); got != want {
			t.Errorf("isWriteSQL(%q) = %v, want %v", q, got, want)
		}
	}
}
