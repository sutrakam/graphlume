package cli

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
)

// TestFailClosedOnAuditHandler: while the audit log cannot be written, a
// compliance server answers 503 to a tool request and still answers its
// health probe; a nil check passes everything.
func TestFailClosedOnAuditHandler(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	down := errors.New("disk full")
	h := failClosedOnAudit(ok, func() error { return down })
	for path, want := range map[string]int{mcpPath: 503, "/api/v1/tools": 503, healthPath: 200} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, nil))
		if rec.Code != want {
			t.Errorf("%s with the log down: %d, want %d", path, rec.Code, want)
		}
	}
	down = nil
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, mcpPath, nil))
	if rec.Code != 200 {
		t.Errorf("log writable again: %d, want 200", rec.Code)
	}
	if failClosedOnAudit(ok, nil) == nil {
		t.Error("nil check returned no handler")
	}

	var g auditGate
	if g.Ready() != nil {
		t.Error("a gate with no log open must be ready")
	}
	g.set(func() error { return down })
	down = errors.New("x")
	if g.Ready() == nil {
		t.Error("gate ignores the log's check")
	}
}

func TestAuditOptionsCompliance(t *testing.T) {
	cfg := config.Defaults()
	cfg.AuditCompliance = true
	if !auditOptions(cfg).Compliance {
		t.Error("audit.compliance did not reach the writer")
	}
}

// TestServeAllFailsClosedOnAudit: serve --all opens one audit log for every
// repository and hands its check to the HTTP handler, so under
// audit.compliance a server of many repositories stops answering while the
// log cannot be written, as the server of one project does.
func TestServeAllFailsClosedOnAudit(t *testing.T) {
	a, _ := twoProjects(t)
	g := globalFor(t, a, "")
	g.cfg.AuditCompliance = true
	dir := filepath.Join(t.TempDir(), "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	opts := agentServerOptions{AuditPath: filepath.Join(dir, "audit.jsonl")}
	var httpOpts httpServeOptions
	closeAudit, err := openServeAllAudit(g, &opts, &httpOpts)
	if err != nil {
		t.Fatal(err)
	}
	defer closeAudit()
	if opts.Audit == nil || httpOpts.AuditReady == nil {
		t.Fatalf("no shared log or no readiness check: log %v, check set %v", opts.Audit != nil, httpOpts.AuditReady != nil)
	}
	if err := httpOpts.AuditReady(); err != nil {
		t.Fatalf("a writable log is not ready: %v", err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if httpOpts.AuditReady() == nil {
		t.Error("the check passes while the log cannot be written")
	}
}

// TestServeAllReadiness: a server of several repositories is ready while one
// of them has a finished index and no sync is failing.
func TestServeAllReadiness(t *testing.T) {
	_, rs := serveAllFixtureWith(t, multirepo.RuntimePoolConfig{})
	ctx := context.Background()
	if at, err := rs.ready(ctx); err != nil || at.IsZero() {
		t.Fatalf("indexed repositories: not ready (%v)", err)
	}
	rs.syncFailed.Store("alpha", errors.New("fetch refused"))
	if _, err := rs.ready(ctx); err == nil {
		t.Error("ready while a sync is failing")
	}
	rs.syncFailed.Delete("alpha")
	none := &repoServer{repos: []servedRepo{{ID: "gone", DBPath: filepath.Join(t.TempDir(), "missing.db")}}}
	if _, err := none.ready(ctx); err == nil {
		t.Error("ready with no served index")
	}
}
