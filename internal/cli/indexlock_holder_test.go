package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEveryLockHolderNamesItself(t *testing.T) {
	parallelTest(t)
	p := filepath.Join(t.TempDir(), "reindex.lock")
	l, err := lockWithin(context.Background(), p, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := lockHolder(p); !strings.HasPrefix(got, "pid ") || !strings.Contains(got, ", ") {
		t.Errorf("holder = %q, want pid and command", got)
	}
	if err := l.Unlock(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p + ".pid"); !os.IsNotExist(err) {
		t.Errorf("sidecar left after Unlock: %v", err)
	}
}
