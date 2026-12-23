package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestConcurrentUserConfigWritesAllLand: 20 goroutines each record a
// different declined key; every key is in the file afterwards. Goroutines
// stand in for processes: the lock is a file lock, which also excludes
// within one process because each TryLock opens its own descriptor.
func TestConcurrentUserConfigWritesAllLand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	// 20 writers take turns; under the race detector on a loaded machine the
	// last can wait past 5s. This test is about no write being lost, not time.
	prev := userConfigLockWait
	userConfigLockWait = 2 * time.Minute
	t.Cleanup(func() { userConfigLockWait = prev })
	path := filepath.Join(home, "config.yml")
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := RememberDeclined(path, fmt.Sprintf("key%02d", i)); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if k := fmt.Sprintf("key%02d", i); !strings.Contains(string(b), k) {
			t.Errorf("%s lost; file:\n%s", k, b)
		}
	}
}
