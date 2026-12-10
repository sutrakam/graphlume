package cli

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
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
