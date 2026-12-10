package multirepo

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// writeMarkerIndex creates a SQLite file at path holding one marker value.
func writeMarkerIndex(t *testing.T, path, marker string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(`CREATE TABLE marker(v TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO marker(v) VALUES (?)`, marker); err != nil {
		t.Fatal(err)
	}
}

// indexBuilder builds runtimes over one index file, each holding a single
// connection opened on the file as it was at build time, and records which
// generations are closed.
type indexBuilder struct {
	dbPath string
	mu     sync.Mutex
	closed map[*sql.Conn]bool
}

func (b *indexBuilder) build(ctx context.Context, _ string) (*Runtime, error) {
	gen := store.CurrentGeneration(b.dbPath)
	db, err := sql.Open("sqlite", "file:"+b.dbPath+"?mode=ro")
	if err != nil {
		return nil, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	// Open the file now, so the connection reads this generation.
	if err := conn.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	b.mu.Lock()
	b.closed[conn] = false
	b.mu.Unlock()
	return &Runtime{
		Value: conn,
		Stale: gen.Replaced,
		Close: func() {
			_ = conn.Close()
			_ = db.Close()
			b.mu.Lock()
			b.closed[conn] = true
			b.mu.Unlock()
		},
	}, nil
}

func (b *indexBuilder) isClosed(c *sql.Conn) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed[c]
}

func readMarker(t *testing.T, rt *Runtime) string {
	t.Helper()
	var v string
	if err := rt.Value.(*sql.Conn).QueryRowContext(context.Background(), `SELECT v FROM marker`).Scan(&v); err != nil {
		t.Fatalf("read marker: %v", err)
	}
	return v
}

// swapIn builds a new generation of the index in staging and swaps it in.
func swapIn(t *testing.T, dbPath, marker string) {
	t.Helper()
	staging, err := store.PrepareStaging(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	writeMarkerIndex(t, staging, marker)
	if err := store.SwapStaging(dbPath); err != nil {
		t.Fatalf("swap: %v", err)
	}
}

func TestSwapKeepsInFlightCallsOnOldIndex(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "index.db")
	writeMarkerIndex(t, dbPath, "old")
	b := &indexBuilder{dbPath: dbPath, closed: map[*sql.Conn]bool{}}
	p := NewPool(RuntimePoolConfig{}, b.build)
	defer p.Close()
	ctx := context.Background()

	inflight, releaseOld, err := p.Acquire(ctx, "r")
	if err != nil {
		t.Fatal(err)
	}
	if got := readMarker(t, inflight); got != "old" {
		t.Fatalf("before the swap the call read %q", got)
	}
	// An unchanged index is not rebuilt.
	same, releaseSame, err := p.Acquire(ctx, "r")
	if err != nil {
		t.Fatal(err)
	}
	releaseSame()
	if same != inflight {
		t.Fatal("an acquire with the index unchanged built a new runtime")
	}

	swapIn(t, dbPath, "new")

	// The call in flight keeps reading the index it started on.
	if got := readMarker(t, inflight); got != "old" {
		t.Fatalf("the in-flight call read %q after the swap, want old", got)
	}
	// The next call sees the new index.
	next, releaseNext, err := p.Acquire(ctx, "r")
	if err != nil {
		t.Fatal(err)
	}
	defer releaseNext()
	if next == inflight {
		t.Fatal("the call after the swap got the old runtime")
	}
	if got := readMarker(t, next); got != "new" {
		t.Fatalf("the call after the swap read %q, want new", got)
	}
	// The old generation is still in use, so it is still open.
	if b.isClosed(inflight.Value.(*sql.Conn)) {
		t.Fatal("the old generation closed while a call still used it")
	}
	if got := readMarker(t, inflight); got != "old" {
		t.Fatalf("the in-flight call read %q, want old", got)
	}
	releaseOld()
	if p.Len() != 1 {
		t.Fatalf("pool holds %d runtimes, want 1", p.Len())
	}
}

func TestOldGenerationClosed(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "index.db")
	writeMarkerIndex(t, dbPath, "g1")
	b := &indexBuilder{dbPath: dbPath, closed: map[*sql.Conn]bool{}}
	p := NewPool(RuntimePoolConfig{}, b.build)
	defer p.Close()
	ctx := context.Background()

	// In use across the swap: closed at its last release.
	g1, release1, err := p.Acquire(ctx, "r")
	if err != nil {
		t.Fatal(err)
	}
	held, releaseHeld, err := p.Hold(ctx, "r")
	if err != nil || held != g1 {
		t.Fatalf("hold: %v (same runtime: %v)", err, held == g1)
	}
	swapIn(t, dbPath, "g2")
	g2, release2, err := p.Acquire(ctx, "r")
	if err != nil {
		t.Fatal(err)
	}
	release1()
	if b.isClosed(g1.Value.(*sql.Conn)) {
		t.Fatal("the old generation closed while a holder still had it")
	}
	releaseHeld()
	if !b.isClosed(g1.Value.(*sql.Conn)) {
		t.Fatal("the old generation stayed open after its last release")
	}
	release2()
	if p.Bytes() != g2.Bytes {
		t.Fatalf("pool counts %d bytes, want only the new generation's %d", p.Bytes(), g2.Bytes)
	}

	// Idle at the swap: closed by the next acquire, which builds the new one.
	swapIn(t, dbPath, "g3")
	if b.isClosed(g2.Value.(*sql.Conn)) {
		t.Fatal("the swap alone closed a runtime; the pool should notice at the next acquire")
	}
	g3, release3, err := p.Acquire(ctx, "r")
	if err != nil {
		t.Fatal(err)
	}
	defer release3()
	if !b.isClosed(g2.Value.(*sql.Conn)) {
		t.Fatal("an idle old generation stayed open after the next acquire")
	}
	if got := readMarker(t, g3); got != "g3" {
		t.Fatalf("read %q, want g3", got)
	}
	if p.Len() != 1 {
		t.Fatalf("pool holds %d runtimes, want 1", p.Len())
	}
}
