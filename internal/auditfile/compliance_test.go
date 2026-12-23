package auditfile

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestComplianceMinRetention: the writer refuses a compliance log whose
// rotated files would be removed before 365 days.
func TestComplianceMinRetention(t *testing.T) {
	p := filepath.Join(t.TempDir(), "audit.jsonl")
	if _, err := Open(p, Options{Compliance: true, MaxAge: 30 * 24 * time.Hour}); err == nil {
		t.Fatal("a 30-day retention was accepted under compliance")
	}
	for _, o := range []Options{
		{Compliance: true, MaxAge: MinComplianceRetention},
		{Compliance: true},
		{MaxAge: time.Hour},
	} {
		if _, err := Open(p, o); err != nil {
			t.Errorf("%+v: %v", o, err)
		}
	}
}

// TestComplianceFailClosed: Ready reports an error when the log cannot be
// written, so the server can answer 503 instead of an unlogged answer.
func TestComplianceFailClosed(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "audit.jsonl")
	w, err := Open(p, Options{Compliance: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Ready(); err != nil {
		t.Fatalf("a writable log is not ready: %v", err)
	}
	// The log becomes unwritable: replaced by a directory.
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := w.Ready(); err == nil {
		t.Fatal("Ready is nil although the log cannot be written")
	}
	// A failed write is remembered until a write succeeds.
	_, werr := w.Write([]byte("{}\n"))
	if werr == nil {
		t.Fatal("write to a directory succeeded")
	}
	if err := w.Ready(); err == nil {
		t.Error("Ready is nil right after a failed write")
	}
	_ = os.Remove(p)
	w.failedAt.Store(0)
	if err := w.Ready(); err != nil {
		t.Errorf("a log that can be created again is still not ready: %v", err)
	}
}
