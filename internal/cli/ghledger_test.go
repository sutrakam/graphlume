package cli

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

// TestLedgerRecordsGHFetch: every gh command GraphLume starts may reach the
// GitHub host itself, so each leaves a ledger line naming gh and that host,
// written before gh starts.
func TestLedgerRecordsGHFetch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	dir := t.TempDir()
	ledger := filepath.Join(dir, "home", download.LedgerFile)
	seen := filepath.Join(dir, "seen")
	gh := filepath.Join(dir, "gh")
	script := "#!/bin/sh\ncat \"$TEST_LEDGER\" > \"$TEST_SEEN\"\n"
	if err := os.WriteFile(gh, []byte(script), 0o700); err != nil { //nolint:gosec // G306: the fake gh must be executable
		t.Fatal(err)
	}
	t.Setenv("TEST_LEDGER", ledger)
	t.Setenv("TEST_SEEN", seen)
	download.SetLedger(ledger)
	t.Cleanup(func() { download.SetLedger("") })

	c := &ghClient{path: gh, host: "ghe.example.test"}
	if _, _, err := c.run(context.Background(), "", "api", "repos/o/r/actions/artifacts"); err != nil {
		t.Fatalf("run: %v", err)
	}
	got, err := os.ReadFile(seen) //nolint:gosec // G304: a path under t.TempDir
	if err != nil {
		t.Fatalf("the fake gh did not run: %v", err)
	}
	line := strings.TrimSpace(string(got))
	if strings.Count(line, "\n") != 0 || !strings.Contains(line, `"tool":"gh"`) || !strings.Contains(line, `"host":"ghe.example.test"`) {
		t.Errorf("ledger when gh started = %q, want one gh line to ghe.example.test", line)
	}
}
