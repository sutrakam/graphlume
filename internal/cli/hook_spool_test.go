package cli

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/hookledger"
)

// The pre-tool hook is a process per tool call. Recording its decision must
// not open hooks.db: opening and closing SQLite cost more than the decision
// itself. The row is spooled, and whoever reads the ledger next finds it.
func TestPreToolRecordsWithoutOpeningTheLedger(t *testing.T) {
	parallelTest(t)
	root := hookProject(t)
	for _, ext := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(hookledger.Path(root) + ext)
	}
	if _, ok := preToolUse(t, root, "Bash", map[string]any{"command": "echo hi"}); ok {
		t.Fatal("a plain command was answered, not passed through")
	}
	if _, err := os.Stat(hookledger.Path(root)); err == nil {
		t.Fatal("the hook opened hooks.db to record a passthrough")
	}
	if fi, err := os.Stat(hookledger.SpoolPath(root)); err != nil || fi.Size() == 0 {
		t.Fatalf("the decision was not spooled: %v", err)
	}
	l, err := hookledger.OpenReadOnly(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	rows, err := l.Since(context.Background(), time.Now().Add(-time.Hour))
	if err != nil || len(rows) != 1 || rows[0].Tool != "Bash" || rows[0].Hash != hookledger.Hash("echo hi") {
		t.Fatalf("the ledger's reader sees %+v, %v; want the one Bash decision", rows, err)
	}
}
