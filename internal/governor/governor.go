// Package governor bounds how many background passes run at once on this
// machine, across every repository: a pass holds one of N slot locks for as
// long as it runs. The OS frees a crashed holder's slot.
package governor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lockfile"
)

// ErrNoSlot is returned when every slot stayed taken for the whole wait.
var ErrNoSlot = errors.New("every background slot is taken")

// Slot is a held slot; Release frees it. A nil *Slot is valid and does nothing.
type Slot struct{ l *lockfile.Lock }

// Release frees the slot.
func (s *Slot) Release() {
	if s != nil && s.l != nil {
		_ = s.l.Unlock()
		s.l = nil
	}
}

// DefaultDir is where the slots live: the user cache directory.
func DefaultDir() (string, error) {
	c, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(c, "graphlume", "slots"), nil
}

// Acquire takes one of slots slots in dir, waiting up to wait. slots <= 0 is
// no bound: it returns an empty slot at once.
func Acquire(ctx context.Context, dir string, slots int, wait time.Duration) (*Slot, error) {
	if slots <= 0 {
		return &Slot{}, nil
	}
	if err := os.MkdirAll(filepath.Clean(dir), 0o700); err != nil { //nolint:gosec // G703: dir is the per-user governor directory under the user cache, chosen by governorDir, not request input
		return nil, fmt.Errorf("governor: %w", err)
	}
	deadline := time.Now().Add(wait)
	for {
		for i := 0; i < slots; i++ {
			l, err := lockfile.TryLock(filepath.Join(dir, fmt.Sprintf("slot-%d", i)))
			if err == nil {
				return &Slot{l: l}, nil
			}
			if !errors.Is(err, lockfile.ErrLocked) {
				return nil, fmt.Errorf("governor: %w", err)
			}
		}
		if !time.Now().Before(deadline) {
			return nil, ErrNoSlot
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
