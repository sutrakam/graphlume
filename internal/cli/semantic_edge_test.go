package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/download"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// Concurrency, crash and edge cases of semantic search at the command level
// (plan §9, concurrency and edge). The model is the committed tiny test
// asset served by httptest, as in semantic_cmd_test.go. The crash and
// disk-full cases re-run this test binary as a child process running one
// command, so a real process can be killed or given a file-size limit.

// edgeRepo writes files*funcs documented Go functions (plus one variable per
// file) and returns the root. Names are drawn from the tiny model's
// vocabulary often enough that every vector has tokens.
func edgeRepo(t *testing.T, files, funcs int) string {
	t.Helper()
	root := t.TempDir()
	words := []string{"capture", "payment", "refund", "settle", "batch", "user", "name", "card", "charge", "get"}
	for f := 0; f < files; f++ {
		var b strings.Builder
		fmt.Fprintf(&b, "package p%d\n\nvar Count%d = %d\n\n", f, f, f)
		for i := 0; i < funcs; i++ {
			w1, w2 := words[(f+i)%len(words)], words[(f*7+i*3)%len(words)]
			fmt.Fprintf(&b, "// %s%s%d_%d does the %s of the %s.\nfunc %s%s%d_%d() {}\n\n",
				w1, strings.ToUpper(w2[:1])+w2[1:], f, i, w1, w2, w1, strings.ToUpper(w2[:1])+w2[1:], f, i)
		}
		dir := filepath.Join(root, fmt.Sprintf("p%d", f))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "p.go"), []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func mustRun(t *testing.T, root string, args ...string) string {
	t.Helper()
	out, err := run(t, root, args...)
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return out
}

// runCtx is run with a context and no *testing.T helpers, for goroutines.
func runCtx(ctx context.Context, projectRoot string, args ...string) (string, error) {
	root := NewRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetIn(strings.NewReader(""))
	root.SetArgs(append([]string{"--project", projectRoot, "--quiet"}, args...))
	err := root.ExecuteContext(ctx)
	return out.String(), err
}

// vecSnapshot is what one reader transaction sees.
type vecSnapshot struct {
	committed int64
	metaRun   int64
	metaCount int64 // semantic_meta "embedded"
	vectors   int64 // vectors on the committed run's symbols
	malformed int64 // rows whose blobs are not the model's shape
	// partialFiles are files of the committed run with vectors for some of
	// their eligible symbols but not all: half a file embedded.
	partialFiles int64
}

func readSnapshot(ctx context.Context, db *store.DB, dim int) (vecSnapshot, error) {
	var s vecSnapshot
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return s, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := tx.QueryRowContext(ctx, `SELECT id FROM index_runs WHERE committed = 1`).Scan(&s.committed); err != nil {
		return s, err
	}
	meta := map[string]string{}
	rows, err := tx.QueryContext(ctx, `SELECT k, v FROM semantic_meta`)
	if err != nil {
		return s, err
	}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			_ = rows.Close()
			return s, err
		}
		meta[k] = v
	}
	_ = rows.Close()
	s.metaRun, _ = strconv.ParseInt(meta["run_id"], 10, 64)
	s.metaCount, _ = strconv.ParseInt(meta["embedded"], 10, 64)
	if err := tx.QueryRowContext(ctx, `
		SELECT count(*) FROM symbol_embeddings e JOIN symbols s ON s.id = e.symbol_id
		 WHERE s.index_run_id = ?`, s.committed).Scan(&s.vectors); err != nil {
		return s, err
	}
	if err := tx.QueryRowContext(ctx, `
		SELECT count(*) FROM (
		  SELECT s.file_id, count(e.symbol_id) AS have, count(*) AS eligible
		    FROM symbols s LEFT JOIN symbol_embeddings e ON e.symbol_id = s.id
		   WHERE s.index_run_id = ? AND s.kind IN ('function', 'method', 'class', 'interface', 'type_alias', 'endpoint')
		   GROUP BY s.file_id)
		 WHERE have > 0 AND have < eligible`, s.committed).Scan(&s.partialFiles); err != nil {
		return s, err
	}
	err = tx.QueryRowContext(ctx, `
		SELECT count(*) FROM symbol_embeddings
		 WHERE length(vec_int8) != ? OR length(vec_bin) != ? OR length(text_hash) != 32`, dim, dim/8).Scan(&s.malformed)
	return s, err
}

func integrityOK(t *testing.T, root string) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile), ReadOnly: true})
	if err != nil {
		t.Fatalf("open the index: %v", err)
	}
	defer func() { _ = db.Close() }()
	var res string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&res); err != nil || res != "ok" {
		t.Fatalf("integrity_check = %q, %v", res, err)
	}
	var orphans int
	if err := db.QueryRowContext(ctx, `
		SELECT count(*) FROM symbol_embeddings e LEFT JOIN symbols s ON s.id = e.symbol_id WHERE s.id IS NULL`).Scan(&orphans); err != nil {
		t.Fatal(err)
	}
	if orphans != 0 {
		t.Fatalf("%d vectors belong to no symbol", orphans)
	}
}

func appendFunc(t *testing.T, path, name string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // a test file
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(f, "\n// %s charges the card.\nfunc %s() {}\n", name, name); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestEdgeEnableRacesIndexWatchAndReaders: `semantic enable` runs while
// `index` updates the repository, `watch` follows it, and the tool server
// and a raw reader read the index. Nothing deadlocks (every command finishes
// within a bounded wait), every command succeeds, no reader ever sees a
// malformed vector row, and afterwards the index is intact and enable makes
// the vectors current. Run with -race -count=20.
//
// No reader may see a half-embedded run: the committed run's vectors must
// always number what semantic_meta records for that run, and no file may
// hold vectors for some of its eligible symbols and not others. An
// incremental update writes a file's new symbols and their vectors in one
// transaction, and records the change in semantic_meta in that same
// transaction.
func TestEdgeEnableRacesIndexWatchAndReaders(t *testing.T) {
	f := newSemFixture(t, false)
	root := edgeRepo(t, 12, 20)
	mustRun(t, root, "init")
	mustRun(t, root, "index")
	dim := f.currentPin().Dim

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	watchCtx, stopWatch := context.WithCancel(ctx)
	defer stopWatch()

	var (
		wg       sync.WaitGroup
		errMu    sync.Mutex
		failures []string
		halfSeen atomic.Int64
		reads    atomic.Int64
	)
	fail := func(format string, a ...any) {
		errMu.Lock()
		failures = append(failures, fmt.Sprintf(format, a...))
		errMu.Unlock()
	}
	writersDone := make(chan struct{})

	// watch, until the writers are done.
	wg.Add(1)
	go func() {
		defer wg.Done()
		out, err := runCtx(watchCtx, root, "watch", "--debounce", "20ms")
		if err != nil && watchCtx.Err() == nil {
			fail("watch: %v\n%s", err, out)
		}
	}()

	var writers sync.WaitGroup
	// semantic enable, twice.
	writers.Add(1)
	go func() {
		defer writers.Done()
		for i := 0; i < 2; i++ {
			if out, err := runCtx(ctx, root, "semantic", "enable"); err != nil {
				fail("semantic enable #%d: %v\n%s", i, err, out)
			}
		}
	}()
	// index after each edit.
	writers.Add(1)
	go func() {
		defer writers.Done()
		for i := 0; i < 3; i++ {
			path := filepath.Join(root, fmt.Sprintf("p%d", i), "p.go")
			fh, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // a test file
			if err != nil {
				fail("edit: %v", err)
				return
			}
			_, _ = fmt.Fprintf(fh, "\n// chargeCard%d charges the card.\nfunc chargeCard%d() {}\n", i, i)
			_ = fh.Close()
			if out, err := runCtx(ctx, root, "index"); err != nil {
				fail("index #%d: %v\n%s", i, err, out)
			}
		}
	}()
	go func() { writers.Wait(); close(writersDone) }()

	// The tool server and status, read-only, until the writers are done.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-writersDone:
				return
			default:
			}
			args := []string{"tool", "call", "search", "query=charge the card", "mode=semantic"}
			if i%2 == 1 {
				args = []string{"--json", "semantic", "status"}
			}
			if out, err := runCtx(ctx, root, args...); err != nil {
				fail("%v: %v\n%s", args, err, out)
			}
		}
	}()
	// A raw reader checking each vecSnapshot.
	wg.Add(1)
	go func() {
		defer wg.Done()
		db, err := store.Open(ctx, store.Options{Path: filepath.Join(root, IndexDir, IndexFile), ReadOnly: true})
		if err != nil {
			fail("reader open: %v", err)
			return
		}
		defer func() { _ = db.Close() }()
		for {
			select {
			case <-writersDone:
				return
			default:
			}
			s, err := readSnapshot(ctx, db, dim)
			if err != nil {
				if ctx.Err() == nil {
					fail("reader: %v", err)
				}
				return
			}
			reads.Add(1)
			if s.malformed != 0 {
				fail("a reader saw %d malformed vector rows", s.malformed)
			}
			if s.metaRun == s.committed && s.metaCount > 0 && s.vectors != s.metaCount {
				halfSeen.Add(1)
			}
			if s.partialFiles != 0 {
				fail("a reader saw %d files with vectors for only some of their eligible symbols", s.partialFiles)
			}
		}
	}()

	select {
	case <-writersDone:
	case <-ctx.Done():
	}
	stopWatch()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		buf := make([]byte, 1<<20)
		n := runtime.Stack(buf, true)
		t.Fatalf("commands still running 60s after the writers finished (deadlock?):\n%s", buf[:n])
	}
	if ctx.Err() != nil {
		t.Fatalf("the race did not finish within its bound: %v", ctx.Err())
	}
	for _, msg := range failures {
		t.Error(msg)
	}
	integrityOK(t, root)

	if n := halfSeen.Load(); n > 0 {
		t.Errorf("%d of %d reader snapshots saw the committed run with a different number of vectors than semantic_meta records for it (a half-embedded run)", n, reads.Load())
	}
	t.Logf("%d reader snapshots", reads.Load())
	mustRun(t, root, "semantic", "enable")
	st := semStatusJSON(t, root)
	if !st.Current || st.Embedded != st.Eligible || st.Eligible == 0 {
		t.Fatalf("after the race and a final enable: %+v", st)
	}
}

// TestEdgeSkippedIncrementalEmbedIsRepairedByTheNextPass: an incremental
// update whose embedding did not happen (the model was unreadable for that
// pass; equally a writer without the model, a crash or a cancel) leaves the
// changed file's symbols without vectors. The next `index`, with nothing
// changed, embeds them: the vectors are not complete for the run, although
// their run id still matches.
func TestEdgeSkippedIncrementalEmbedIsRepairedByTheNextPass(t *testing.T) {
	data, pin := tinyAsset(t)
	good, _ := tinyRuntime(t, data, pin)
	broken, w := tinyRuntime(t, nil, pin) // consent, no cached model
	root := isolate(t)
	src := "package main\n\nfunc capturePayment() { refund() }\n\nfunc refund() {}\n"
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := runWithRuntime(t, good, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	if n, _ := vectorCount(t, root); n != 2 {
		t.Fatalf("%d vectors after the first index, want 2", n)
	}
	appendFunc(t, filepath.Join(root, "main.go"), "settleBatch")
	if out, err := runWithRuntime(t, broken, root, "index"); err != nil {
		t.Fatalf("index with an unreadable model must fail open: %v\n%s", err, out)
	}
	if len(w.all()) != 1 {
		t.Fatalf("want one diagnostic, got %q", w.all())
	}
	// The model is back. Nothing changed since, so this pass is a no-op
	// update; it is the "next pass" the diagnostic promised.
	good2, _ := tinyRuntime(t, data, pin)
	if out, err := runWithRuntime(t, good2, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	n, meta := vectorCount(t, root)
	t.Logf("after the repair pass: %d vectors of 3 eligible symbols, meta run %s, committed %s", n, meta["run_id"], meta["committed"])
	if n != 3 {
		t.Fatalf("the next index left %d of 3 eligible symbols with vectors; the skipped embedding was not repaired", n)
	}
	if meta["embedded"] != "3" {
		t.Fatalf("semantic_meta after the repair pass: %v", meta)
	}
}

// ---------------------------------------------------------------- children

const cliEdgeHelperEnv = "GRAPHLUME_CLI_EDGE_HELPER"

// cliEdgeJob is one command for a child process.
type cliEdgeJob struct {
	Pin       semantic.Pin `json:"pin"`
	Root      string       `json:"root"`
	Args      []string     `json:"args"`
	FileLimit uint64       `json:"file_limit"`
	// Home and ConfigHome are the parent's: TestMain gives every test
	// process a fresh HOME, and the child must share the parent's cache and
	// user config.
	Home       string `json:"home"`
	ConfigHome string `json:"config_home"`
}

// TestEdgeCLIHelperProcess is the child: it pins the job's model, applies
// the file-size limit, runs one command and exits with its status.
func TestEdgeCLIHelperProcess(t *testing.T) {
	raw := os.Getenv(cliEdgeHelperEnv)
	if raw == "" {
		t.Skip("helper process only")
	}
	var job cliEdgeJob
	if err := json.Unmarshal([]byte(raw), &job); err != nil {
		fmt.Printf("RESULT bad job: %v\n", err)
		os.Exit(3)
	}
	ownHome := os.Getenv("HOME") // TestMain's, removed before exit
	_ = os.Setenv("HOME", job.Home)
	_ = os.Setenv("USERPROFILE", job.Home)
	_ = os.Setenv("GRAPHLUME_CONFIG_HOME", job.ConfigHome)
	semanticDefaultName = job.Pin.ModelID
	lookupSemanticPin = func(id string) (semantic.Pin, bool) { return job.Pin, id == job.Pin.ModelID }
	if job.FileLimit > 0 {
		lim := syscall.Rlimit{Cur: job.FileLimit, Max: job.FileLimit}
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &lim); err != nil {
			fmt.Printf("RESULT setrlimit: %v\n", err)
			os.Exit(3)
		}
	}
	out, err := runCtx(context.Background(), job.Root, job.Args...)
	fmt.Print(out)
	code := 0
	if err != nil {
		fmt.Printf("\nRESULT error: %v\n", err)
		code = 1
	} else {
		fmt.Printf("\nRESULT ok\n")
	}
	if strings.Contains(filepath.Base(ownHome), "graphlume-cli-home-") {
		_ = os.RemoveAll(ownHome)
	}
	os.Exit(code)
}

func cliChild(t *testing.T, job cliEdgeJob) *exec.Cmd {
	t.Helper()
	job.Home, job.ConfigHome = os.Getenv("HOME"), os.Getenv("GRAPHLUME_CONFIG_HOME")
	raw, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestEdgeCLIHelperProcess$", "-test.count=1") //nolint:gosec // the test binary itself
	cmd.Env = append(os.Environ(), cliEdgeHelperEnv+"="+string(raw))
	return cmd
}

// TestEdgeKill9DuringEmbeddingThenRecovery: `semantic enable` killed with
// SIGKILL at points across its run (before, during and after the embedding)
// never leaves a corrupt index or a partly embedded run: the run has all its
// vectors or none. The next enable recovers to a current state.
func TestEdgeKill9DuringEmbeddingThenRecovery(t *testing.T) {
	f := newSemFixture(t, false)
	root := edgeRepo(t, 40, 60)
	mustRun(t, root, "init")
	mustRun(t, root, "index")
	pin := f.currentPin()
	// Cache the model first, so the kills land in the embedding, not the
	// download.
	if out, err := run(t, root, "semantic", "enable"); err != nil {
		t.Fatalf("enable: %v\n%s", err, out)
	}
	if _, err := run(t, root, "semantic", "disable"); err != nil {
		t.Fatal(err)
	}
	if err := config.RecordSemanticConsent(filepath.Join(os.Getenv("GRAPHLUME_CONFIG_HOME"), "config.yml"), pin.ModelID, pin.SHA256); err != nil {
		t.Fatal(err)
	}

	// How long an unkilled enable takes, from a cold start.
	start := time.Now()
	probe := cliChild(t, cliEdgeJob{Pin: pin, Root: root, Args: []string{"semantic", "enable"}})
	if out, err := probe.CombinedOutput(); err != nil {
		t.Fatalf("probe enable: %v\n%s", err, out)
	}
	full := time.Since(start)
	eligible := semStatusJSON(t, root).Eligible
	t.Logf("an unkilled enable of %d symbols took %s", eligible, full.Round(time.Millisecond))

	rng := rand.New(rand.NewSource(1))
	var partial, empty, complete int
	for i := 0; i < 12; i++ {
		if _, err := run(t, root, "semantic", "disable"); err != nil {
			t.Fatal(err)
		}
		if err := config.RecordSemanticConsent(filepath.Join(os.Getenv("GRAPHLUME_CONFIG_HOME"), "config.yml"), pin.ModelID, pin.SHA256); err != nil {
			t.Fatal(err)
		}
		cmd := cliChild(t, cliEdgeJob{Pin: pin, Root: root, Args: []string{"semantic", "enable"}})
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		delay := time.Duration(rng.Int63n(int64(full)))
		time.Sleep(delay)
		_ = cmd.Process.Signal(syscall.SIGKILL)
		_ = cmd.Wait()

		integrityOK(t, root)
		n, _ := vectorCount(t, root)
		switch {
		case n == 0:
			empty++
		case int64(n) == eligible:
			complete++
		default:
			partial++
			t.Errorf("kill after %s left %d of %d vectors: a partly embedded run", delay, n, eligible)
		}
		// Readers still work.
		if out, err := run(t, root, "tool", "call", "search", "query=charge card"); err != nil {
			t.Fatalf("search after a kill: %v\n%s", err, out)
		}
	}
	t.Logf("12 kills: %d left no vectors, %d all vectors, %d a partial set", empty, complete, partial)

	if out, err := run(t, root, "semantic", "enable"); err != nil {
		t.Fatalf("recovery enable: %v\n%s", err, out)
	}
	st := semStatusJSON(t, root)
	if !st.Current || st.Embedded != st.Eligible {
		t.Fatalf("after recovery: %+v", st)
	}
}

// TestEdgeDiskFullDuringEmbedding: `semantic enable` whose embedding cannot
// be written (RLIMIT_FSIZE below what the vectors need) says consent is
// recorded but the index was not embedded, leaves the index intact and
// readable, and a later enable with room embeds everything.
func TestEdgeDiskFullDuringEmbedding(t *testing.T) {
	f := newSemFixture(t, false)
	root := edgeRepo(t, 40, 60)
	mustRun(t, root, "init")
	mustRun(t, root, "index")
	pin := f.currentPin()
	// Cache the model so only the embedding writes.
	if out, err := run(t, root, "semantic", "enable"); err != nil {
		t.Fatalf("enable: %v\n%s", err, out)
	}
	if _, err := run(t, root, "semantic", "disable"); err != nil {
		t.Fatal(err)
	}
	mustRun(t, root, "index")
	if n, _ := vectorCount(t, root); n != 0 {
		t.Fatalf("%d vectors after disable", n)
	}
	// Every write past 64 KiB in any file fails, as on a full disk: the
	// vectors' transaction is several hundred KiB of WAL.
	cmd := cliChild(t, cliEdgeJob{Pin: pin, Root: root, Args: []string{"semantic", "enable"}, FileLimit: 64 << 10})
	out, err := cmd.CombinedOutput()
	t.Logf("disk-full enable: %v\n%s", err, out)
	if err == nil {
		t.Fatalf("enable succeeded with a 64 KiB file-size limit:\n%s", out)
	}
	if !strings.Contains(string(out), "RESULT error") {
		t.Fatalf("the child did not fail through the command (killed by SIGXFSZ?): %v", err)
	}
	if !strings.Contains(string(out), "consent is recorded") {
		t.Errorf("the error does not say consent is recorded although the model was verified:\n%s", out)
	}
	integrityOK(t, root)
	if n, _ := vectorCount(t, root); n != 0 {
		t.Errorf("a failed embedding left %d vectors", n)
	}
	if out, err := run(t, root, "tool", "call", "search", "query=charge"); err != nil || !strings.Contains(out, "p") {
		t.Fatalf("lexical search after a disk-full embedding: %v\n%s", err, out)
	}
	mustRun(t, root, "semantic", "enable")
	if st := semStatusJSON(t, root); !st.Current || st.Embedded != st.Eligible {
		t.Fatalf("after enable with room: %+v", st)
	}
}

// TestEdgeConcurrentEnableProcessesShareOneCache: two `semantic enable`
// processes on one machine and one repository. Neither corrupts the cache or
// the index; both succeed, one downloads and the other waits for it and
// reuses the asset (the cache's lock), and the second waits for the index
// lock to embed.
func TestEdgeConcurrentEnableProcessesShareOneCache(t *testing.T) {
	f := newSemFixture(t, false)
	root := edgeRepo(t, 10, 20)
	mustRun(t, root, "init")
	mustRun(t, root, "index")
	pin := f.currentPin()
	const n = 2
	cmds := make([]*exec.Cmd, n)
	outs := make([]bytes.Buffer, n)
	for i := range cmds {
		cmds[i] = cliChild(t, cliEdgeJob{Pin: pin, Root: root, Args: []string{"semantic", "enable"}})
		cmds[i].Stdout, cmds[i].Stderr = &outs[i], &outs[i]
	}
	for _, c := range cmds {
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
	}
	var failed []string
	for i, c := range cmds {
		if err := c.Wait(); err != nil {
			failed = append(failed, fmt.Sprintf("process %d: %v\n%s", i, err, outs[i].String()))
		}
	}
	integrityOK(t, root)
	for i := range outs {
		t.Logf("process %d:\n%s", i, outs[i].String())
	}
	if err := verifyCached(f); err != nil {
		t.Fatalf("cache after two enables: %v", err)
	}
	if !f.consent().Covers(pin.ModelID, pin.SHA256) {
		t.Fatalf("consent after two enables: %+v", f.consent())
	}
	if l := f.cacheLeftovers(); len(l) != 0 {
		t.Errorf("leftovers in the cache: %v", l)
	}
	if st := semStatusJSON(t, root); !st.Current || st.Embedded != st.Eligible {
		t.Errorf("status after two enables: %+v", st)
	}
	t.Logf("%d enables made %d requests", n, f.requestCount())
	if len(failed) > 0 {
		t.Fatal(strings.Join(failed, "\n"))
	}
	if got := f.requestCount(); got != 1 {
		t.Errorf("%d concurrent enables made %d download requests, want 1", n, got)
	}
}

func verifyCached(f *semFixture) error {
	b, err := os.ReadFile(f.cacheFile())
	if err != nil {
		return err
	}
	_, err = semantic.Decode(b, semantic.Expect{ModelID: f.currentPin().ModelID, Dim: f.currentPin().Dim})
	return err
}

// TestEdgeRepositoryShapes: an empty repository, one with no eligible
// symbols, and one with non-UTF-8 identifiers and 10,000-character doc lines
// all enable, report a current status and answer queries.
func TestEdgeRepositoryShapes(t *testing.T) {
	cases := map[string]map[string]string{
		"empty":       {},
		"no eligible": {"v.go": "package v\n\nvar A = 1\n\nconst B = 2\n"},
		"odd text": {
			"doc.go": "package d\n\n// " + strings.Repeat("payment ", 1250) + "\nfunc Charge() {}\n\n/* " +
				strings.Repeat("x", 10_000) + " */\nfunc Refund() {}\n",
			"bad.py":   "def caf\xe9_\xff(x):\n    return x\n\nclass R\xe9sum\xe9:\n    \"\"\"" + strings.Repeat("\xff", 2000) + "\"\"\"\n    pass\n",
			"utf8.js":  "function 支払い() {}\nfunction ñandú() {}\n",
			"nul.go":   "package d\n\n// has a \x00 nul\nfunc WithNul() {}\n",
			"long.txt": strings.Repeat("a", 100_000),
		},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			newSemFixture(t, false)
			root := t.TempDir()
			for p, src := range files {
				if err := os.WriteFile(filepath.Join(root, p), []byte(src), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			mustRun(t, root, "init")
			mustRun(t, root, "index")
			out := mustRun(t, root, "semantic", "enable")
			st := semStatusJSON(t, root)
			if !st.Current || st.Embedded != st.Eligible {
				t.Errorf("status = %+v\n%s", st, out)
			}
			if name != "odd text" && st.Eligible != 0 {
				t.Errorf("%d eligible symbols, want 0", st.Eligible)
			}
			if name == "odd text" && st.Eligible < 3 {
				t.Errorf("only %d eligible symbols in the odd-text repository", st.Eligible)
			}
			for _, q := range []string{"query=charge", "query=café", "query=支払い"} {
				if out, err := run(t, root, "tool", "call", "search", q, "mode=semantic"); err != nil {
					t.Errorf("search %s: %v\n%s", q, err, out)
				}
			}
			if out, err := run(t, root, "context", "charge the card"); err != nil {
				t.Errorf("context: %v\n%s", err, out)
			}
			integrityOK(t, root)
		})
	}
}

// TestEdgeQueryShapesOverMCP: stop words only, punctuation only, empty and
// 100 KB queries, in every mode, with semantic search on and off. None is an
// internal error; a request for meaning without semantic search says how to
// enable it, and the 100 KB query answers quickly by meaning.
func TestEdgeQueryShapesOverMCP(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.indexed()
	queries := map[string]string{
		"stopwords":      "the a of and to is",
		"punctuation":    "!!! ??? ... ;;; ---",
		"empty":          "",
		"100KB":          strings.Repeat("charge the card for the payment ", 100_000/32+1),
		"one 100KB word": strings.Repeat("x", 100_000),
	}
	check := func(state string) {
		for name, q := range queries {
			for _, mode := range []string{"lexical", "semantic", "hybrid"} {
				// The full-text engine takes a 100 KB phrase query in about
				// a second (half a minute under -race), and that is not the
				// semantic path's to cap; only meaning is asked for it.
				if name == "100KB" && (state == "off" || mode != "semantic") {
					continue
				}
				start := time.Now()
				out, err := run(t, root, "tool", "call", "search", "query="+q, "mode="+mode)
				took := time.Since(start)
				if strings.Contains(out, "internal") || strings.Contains(out, "panic") {
					t.Errorf("%s/%s/%s: internal error:\n%.400s", state, name, mode, out)
				}
				// An empty query is the caller's to fix: an invalid
				// argument is the right answer, any other failure is not.
				if err != nil && !strings.Contains(out, "invalid_argument") && !strings.Contains(err.Error(), "argument") {
					t.Errorf("%s/%s/%s: %v\n%.400s", state, name, mode, err, out)
				}
				// Only the semantic path caps the query (plan §9); the
				// full-text path takes the whole 100 KB to the engine, so
				// only "on/semantic" is held to a bound and the rest is
				// logged.
				if state == "on" && mode == "semantic" && took > 5*time.Second {
					t.Errorf("%s/%s/%s took %s", state, name, mode, took)
				} else if took > time.Second {
					t.Logf("%s/%s/%s took %s", state, name, mode, took.Round(time.Millisecond))
				}
				// A query with no letter or digit is answered before the mode
				// matters, with its own note.
				if state == "off" && mode != "lexical" && err == nil && name != "empty" && name != "punctuation" &&
					!strings.Contains(out, "graphlume semantic enable") {
					t.Errorf("off/%s/%s: no note saying how to enable semantic search:\n%.600s", name, mode, out)
				}
				if state == "off" && strings.Contains(out, "discovery_mode") {
					t.Errorf("off/%s/%s: a semantic result without semantic search", name, mode)
				}
			}
		}
	}
	check("off")
	mustRun(t, root, "semantic", "enable")
	check("on")
}

// TestEdgeMaxSymbolsBounds: semantic.max_symbols 1 and a huge value are
// caps; 0 and a negative value are refused by `semantic enable` and, with
// consent already recorded, turn semantic search off with a note while index
// and lexical search carry on.
func TestEdgeMaxSymbolsBounds(t *testing.T) {
	for _, tc := range []struct {
		name    string
		value   string
		kept    int64 // -1: all
		refused bool
	}{
		{"one", "1", 1, false},
		{"huge", "9223372036854775807", -1, false},
		{"zero is refused", "0", 0, true},
		{"negative", "-1", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSemFixture(t, false)
			root := f.indexed()
			cfgPath := filepath.Join(os.Getenv("GRAPHLUME_CONFIG_HOME"), "config.yml")
			if err := os.WriteFile(cfgPath, []byte("semantic:\n  max_symbols: "+tc.value+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := run(t, root, "semantic", "enable")
			if tc.refused {
				if err == nil || !strings.Contains(err.Error()+out, "max_symbols") {
					t.Fatalf("max_symbols %s accepted: %v\n%s", tc.value, err, out)
				}
				// Consent recorded earlier, and the bad cap written later: a
				// bad semantic-only setting must not break index or lexical
				// search; it turns semantic search off, saying so.
				if err := config.RecordSemanticConsent(cfgPath, f.pin.ModelID, f.pin.SHA256); err != nil {
					t.Fatal(err)
				}
				for _, args := range [][]string{{"index"}, {"tool", "call", "search", "query=refund"}} {
					if out, err := run(t, root, args...); err != nil {
						t.Fatalf("%v with max_symbols %s fails: %v\n%.300s", args, tc.value, err, out)
					}
				}
				if st := semStatusJSON(t, root); st.Active || !strings.Contains(st.Note, "max_symbols is "+tc.value) {
					t.Errorf("status with max_symbols %s: %+v", tc.value, st)
				}
				return
			}
			if err != nil {
				t.Fatalf("enable with max_symbols %s: %v\n%s", tc.value, err, out)
			}
			st := semStatusJSON(t, root)
			want := st.Eligible
			if tc.kept >= 0 {
				want = tc.kept
			}
			if st.Embedded != want || !st.Current {
				t.Fatalf("max_symbols %s: %+v, want %d embedded and current", tc.value, st, want)
			}
			if tc.kept == 1 && st.Capped != st.Eligible-1 {
				t.Errorf("max_symbols 1: capped %d of %d", st.Capped, st.Eligible)
			}
		})
	}
}

// TestEdgeOfflineWithStaleConsent: the user agreed to an asset this build no
// longer pins, and GRAPHLUME_OFFLINE=1. Every command works lexically with no
// request; status says the pin changed; enable without --yes stops and says
// how to accept; with --yes it fails clearly because the new asset is not
// cached and nothing may be fetched.
func TestEdgeOfflineWithStaleConsent(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.indexed()
	mustRun(t, root, "semantic", "enable")
	data, _ := tinyAsset(t)
	f.publish(variantAsset(t, data, "01"))
	before := f.requestCount()
	t.Setenv(download.OfflineEnv, "1")
	withTerminal(t, false)

	for _, args := range [][]string{{"index"}, {"context", "charge the card"}, {"tool", "call", "search", "query=card", "mode=semantic"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v with stale consent offline: %v\n%s", args, err, out)
		}
	}
	st := semStatusJSON(t, root)
	if st.Active || !strings.Contains(st.Note, "different model") {
		t.Errorf("status with stale consent: %+v", st)
	}
	out, err := run(t, root, "semantic", "enable")
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Errorf("enable with stale consent and no terminal: %v\n%s", err, out)
	}
	out, err = run(t, root, "semantic", "enable", "--yes")
	if err == nil || !errors.Is(err, download.ErrOffline) && !strings.Contains(err.Error(), "GRAPHLUME_OFFLINE") {
		t.Errorf("enable --yes offline without the new asset: %v\n%s", err, out)
	}
	if got := f.requestCount() - before; got != 0 {
		t.Fatalf("%d requests while offline", got)
	}
	if c := f.consent(); c.Covers(f.currentPin().ModelID, f.currentPin().SHA256) {
		t.Fatalf("consent for the new asset recorded offline: %+v", c)
	}
}

// TestEdgeDimMismatchAssetFallsBackOnce: a cached asset whose SHA-256 is the
// pinned one but whose dim is not the pin's (a pin built wrongly) is refused
// by the loader: one diagnostic, lexical results, index succeeds.
func TestEdgeDimMismatchAssetFallsBackOnce(t *testing.T) {
	data, pin := tinyAsset(t)
	pin.Dim = 32
	rt, w := tinyRuntime(t, data, pin)
	root := isolate(t)
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte(semanticTestSource), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve"}} {
		if out, err := runWithRuntime(t, rt, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	if n, _ := vectorCount(t, root); n != 0 {
		t.Fatalf("%d vectors from a mismatching asset", n)
	}
	got := w.all()
	if len(got) != 1 || !strings.Contains(got[0], "dim") {
		t.Fatalf("want one diagnostic naming dim, got %q", got)
	}
}
