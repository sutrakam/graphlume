package cli

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A wait that runs out while other writers took the lock in turn says so,
// instead of naming only the last holder's few seconds against a 30s wait.
func TestLockTimeoutNamesAHandOff(t *testing.T) {
	parallelTest(t)
	lock := filepath.Join(t.TempDir(), "reindex.lock")
	write := func(pid string) {
		t.Helper()
		if err := os.WriteFile(lock+".pid", []byte(pid+"\ngraphlume watch\n"+
			strconv.FormatInt(time.Now().Unix(), 10)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("111")
	if got := lockTimeoutError(lock, "111", false).Error(); strings.Contains(got, "passed between") {
		t.Errorf("same holder throughout, yet the message reports a hand-off: %s", got)
	}
	write("222")
	got := lockTimeoutError(lock, "111", false).Error()
	if !strings.Contains(got, "passed between other runs") || !strings.Contains(got, "freshness.fair_lock: true") {
		t.Errorf("hand-off not reported, or fair_lock not suggested: %s", got)
	}
	if got := lockTimeoutError(lock, "111", true).Error(); strings.Contains(got, "fair_lock") {
		t.Errorf("fair_lock suggested while it is already on: %s", got)
	}
	if !strings.HasPrefix(got, "another index is running (pid 222") {
		t.Errorf("the current holder is not named first: %s", got)
	}
}
