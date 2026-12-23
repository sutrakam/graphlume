package cli

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/hookledger"
	"github.com/sutrakam/graphlume/internal/hookrouter"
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

// The resident form (the hook_pre_tool tool) records its decision the way the
// command hook does: one spooled row, no hooks.db opened, and the ledger's
// next reader sees it.
func TestResidentPreToolSpoolsLikeTheCommandHook(t *testing.T) {
	parallelTest(t)
	root := hookProject(t)
	for _, ext := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(hookledger.Path(root) + ext)
	}
	ctx := context.WithValue(context.Background(), hookTimesKey{}, hookTimes{input: time.Minute, wall: time.Minute, decide: time.Minute, record: time.Minute})
	in := hookrouter.Input{SessionID: "resident", CWD: root, ToolName: "Bash", ToolInput: map[string]any{"command": "echo hi"}}
	if answer := residentPreTool(ctx, &Global{Project: root}, in, nil, root); len(answer) != 0 {
		t.Fatalf("a plain command was answered: %s", answer)
	}
	if _, err := os.Stat(hookledger.Path(root)); err == nil {
		t.Fatal("the resident hook opened hooks.db to record a passthrough")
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
