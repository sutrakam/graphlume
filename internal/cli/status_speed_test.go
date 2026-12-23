package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/store"
)

func statusRepo(t *testing.T) string {
	t.Helper()
	root := isolate(t)
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, root, "init", "--index"); err != nil {
		t.Fatalf("init --index: %v\n%s", err, out)
	}
	return root
}

// W-10: the walk took 1.3 s of status's 3.4 s on the private corpus, and status waited for
// it. A walk past its budget is reported as not measured, never waited for.
func TestStatusDoesNotWaitPastTheWalkBudget(t *testing.T) {
	root := statusRepo(t)
	oldFn, oldBudget := changedSinceIndexFn, statusWalkBudget
	t.Cleanup(func() { changedSinceIndexFn, statusWalkBudget = oldFn, oldBudget })
	changedSinceIndexFn = func(ctx context.Context, _ *Global, _ *store.DB, _ int64) ([]string, bool) {
		<-ctx.Done() // a walk that never finishes on its own
		return nil, true
	}
	statusWalkBudget = 50 * time.Millisecond

	start := time.Now()
	out, err := run(t, root, "status", "--json")
	if err != nil {
		t.Fatalf("status: %v\n%s", err, out)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("status waited %s for a walk past its budget", took)
	}
	var st struct {
		Changed int `json:"changed_since_index"`
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil || st.Changed != -1 {
		t.Errorf("changed_since_index = %d (err %v), want -1", st.Changed, err)
	}
	text, err := run(t, root, "status")
	if err != nil || !strings.Contains(text, "not measured") {
		t.Errorf("status must say the comparison was not measured (err %v):\n%s", err, text)
	}
}

// Regression guard for the concurrent path: an edit is still counted.
// Passes before and after the change.
func TestStatusStillCountsAnEditedFile(t *testing.T) {
	parallelTest(t)
	root := statusRepo(t)
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() { println(1) }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, root, "status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Changed int `json:"changed_since_index"`
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil || st.Changed < 1 {
		t.Errorf("changed_since_index = %d (err %v), want >= 1", st.Changed, err)
	}
}
