package config

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lockfile"
)

// userConfigLockWait bounds how long a write to config.yml waits for another
// process's write. Writes take milliseconds; this is for a stuck disk. A test
// that queues many writers lengthens it.
var userConfigLockWait = 5 * time.Second

// lockUserConfig serialises read-modify-write of the user config across
// processes. Every function that calls readUserDoc and then writeUserDoc
// holds it from before the read to after the write.
func lockUserConfig(path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create %s: %w", filepath.Dir(path), err)
	}
	l, err := lockfile.Within(context.Background(), path+".lock", userConfigLockWait)
	if err != nil {
		return nil, fmt.Errorf("lock user config %s: %w", path, err)
	}
	return func() { _ = l.Unlock() }, nil
}
