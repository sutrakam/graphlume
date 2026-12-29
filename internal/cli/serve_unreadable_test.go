package cli

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sutrakam/graphlume/internal/store"
)

// An index that is there and will not open is not a missing one. The answer
// said "no index yet" and gave the commands that build one, which cannot
// help: a newer index needs a newer graphlume and an older one a migration.
func TestServeOnAnIndexItCannotOpenSaysWhyAndNotToBuildOne(t *testing.T) {
	parallelTest(t)
	exe, err := ownExecutable()
	if err != nil {
		t.Fatal(err)
	}
	exec := func(stmt string) func(*testing.T, string) {
		return func(t *testing.T, dbPath string) {
			t.Helper()
			db, err := sql.Open("sqlite", dbPath)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			if _, err := db.Exec(stmt); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name, status string
		breakIndex   func(*testing.T, string)
		want, never  []string
	}{
		{
			name: "newer", status: "newer",
			breakIndex: exec(`INSERT INTO schema_migrations(version,name,checksum,applied_unix) VALUES(99,'future','abc',0)`),
			// The binary to upgrade is the one the client launched, which
			// need not be the one on the user's PATH; and the running process
			// stays the old build until it is restarted.
			want:  []string{"newer graphlume", "v99", exe, Version, "restart"},
			never: []string{"graphlume init", "graphlume index", "graphlume migrate", "does not need restarting"},
		},
		{
			name: "outdated", status: "outdated",
			breakIndex: exec(`DELETE FROM schema_migrations WHERE version = (SELECT MAX(version) FROM schema_migrations)`),
			want:       []string{"graphlume migrate", "does not need restarting"},
			never:      []string{"graphlume init"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := isolate(t)
			writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
			g := testGlobal(t, root)
			ctx := context.Background()
			srv, stop, err := openPendingAgentServer(ctx, g, agentServerOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer stop()
			inv, err := srv.NewInvoker(ctx, "test")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = inv.Close() }()
			buildIndex(t, root)
			tc.breakIndex(t, g.DBPath())

			res, err := inv.Call(ctx, "overview", json.RawMessage(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			if res.IsError || !strings.HasPrefix(res.Text, "UNKNOWN — ") {
				t.Errorf("want an ordinary answer that opens UNKNOWN, got error %v:\n%s", res.IsError, res.Text)
			}
			var env struct {
				Summary     string   `json:"summary"`
				IndexStatus string   `json:"index_status"`
				Notes       []string `json:"notes"`
			}
			if err := json.Unmarshal(res.Structured, &env); err != nil || env.IndexStatus != tc.status {
				t.Errorf("index_status %q (%v), want %q", env.IndexStatus, err, tc.status)
			}
			abs, err := filepath.Abs(root)
			if err != nil {
				t.Fatal(err)
			}
			for form, text := range map[string]string{"text": res.Text, "structured": env.Summary + "\n" + strings.Join(env.Notes, "\n")} {
				for _, want := range append(tc.want, abs) {
					if !strings.Contains(text, want) {
						t.Errorf("%s does not say %q:\n%s", form, want, text)
					}
				}
				for _, never := range append(tc.never, "no index yet") {
					if strings.Contains(text, never) {
						t.Errorf("%s says %q:\n%s", form, never, text)
					}
				}
			}
		})
	}
}

// Any other reason is given as it is, with no advice this answer cannot know
// to be right. An index deleted since the open failed is a missing one again.
func TestAnIndexThatWillNotOpenForAnotherReason(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	// An empty folder in no repository is no project, and is answered as one.
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(root, "index.db")
	p := &pendingServer{g: testGlobal(t, root), root: root, db: db}
	openErr := errors.New("disk I/O error")

	status := func() (string, string) {
		t.Helper()
		var env struct {
			Summary     string   `json:"summary"`
			IndexStatus string   `json:"index_status"`
			Notes       []string `json:"notes"`
		}
		raw, ok := p.absent(openErr).StructuredContent.(json.RawMessage)
		if !ok {
			t.Fatal("no structured answer")
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatal(err)
		}
		return env.IndexStatus, env.Summary + "\n" + strings.Join(env.Notes, "\n")
	}

	if got, text := status(); got != "absent" || !strings.Contains(text, "no index yet") {
		t.Errorf("no index file: status %q, want absent:\n%s", got, text)
	}
	if err := os.WriteFile(db, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, text := status()
	if got != "unreadable" || !strings.Contains(text, "disk I/O error") || !strings.Contains(text, db) {
		t.Errorf("status %q, want unreadable with the reason and the file:\n%s", got, text)
	}
	if strings.Contains(text, "no index yet") || strings.Contains(text, "graphlume init") {
		t.Errorf("says to build an index that is there:\n%s", text)
	}
}

// A server a client launches on an index it cannot open starts, and gives the
// reason in every answer: the client shows an exit only as "server
// disconnected". It answers from the index once that opens, with no restart.
func TestServeStartsOnAnIndexItCannotOpen(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	buildIndex(t, root)
	g := testGlobal(t, root)
	mark := func(stmt string) {
		t.Helper()
		db, err := sql.Open("sqlite", g.DBPath())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	mark(`INSERT INTO schema_migrations(version,name,checksum,applied_unix) VALUES(99,'future','abc',0)`)
	ctx := context.Background()
	opts := agentServerOptions{NoAudit: true}

	// Started by a person, or with --http: the error, as before.
	var newer *store.ErrSchemaNewer
	if _, _, _, err := openServe(ctx, g, opts, false); !errors.As(err, &newer) {
		t.Fatalf("without a client the error must be returned, got %v", err)
	}

	srv, stop, pending, err := openServe(ctx, g, opts, true)
	if err != nil || !pending {
		t.Fatalf("pending %v, err %v; want a running server", pending, err)
	}
	defer stop()
	clientT, serverT := sdk.NewInMemoryTransports()
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); _ = srv.Run(runCtx, serverT) }()
	defer func() { cancel(); <-done }()
	sess, err := sdk.NewClient(&sdk.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()
	s := &swapSession{t: t, sess: sess}

	if in := sess.InitializeResult().Instructions; strings.Contains(in, "had no index") || !strings.Contains(in, "could not be opened") {
		t.Errorf("the instructions do not say the index could not be opened:\n%.400s", in)
	}
	if got := s.call("overview", nil); !strings.Contains(got, "newer graphlume") || strings.Contains(got, "no index yet") {
		t.Errorf("the answer does not give the reason:\n%s", got)
	}

	mark(`DELETE FROM schema_migrations WHERE version = 99`)
	var got string
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if got = s.call("overview", nil); !strings.Contains(got, "newer graphlume") {
			break
		}
	}
	if !strings.Contains(got, "status: ready") {
		t.Errorf("the index opens now and the server still does not answer from it:\n%s", got)
	}
}

// Only the index's own failure is answered this way. A configuration the
// server refuses to run with still stops it.
func TestServeStillExitsForAnotherFailure(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	buildIndex(t, root)
	opts := agentServerOptions{NoAudit: true, Estate: filepath.Join(root, "missing-estate.yml")}
	if _, _, pending, err := openServe(context.Background(), testGlobal(t, root), opts, true); err == nil || pending {
		t.Fatalf("pending %v, err %v; want the estate error", pending, err)
	}
}
