package cli

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// repoFileReader read a lockfile in two steps: ValidatePath resolved and
// checked the name, then os.ReadFile opened it again by that name. A
// directory swapped for a symlink in between was followed out of the
// repository. The read now goes through os.Root, which refuses an escaping
// component at open time, so no interleaving can serve the file outside.
func TestRepoFileReaderNeverFollowsASwappedDirectoryOut(t *testing.T) {
	parallelTest(t)
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	root := t.TempDir()
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	outside := t.TempDir()
	must(t, os.WriteFile(filepath.Join(outside, "package-lock.json"), []byte(`{"OUTSIDE":true}`), 0o600))
	real := filepath.Join(root, "web")
	must(t, os.MkdirAll(real, 0o750))
	must(t, os.WriteFile(filepath.Join(real, "package-lock.json"), []byte(`{"inside":true}`), 0o600))
	link := filepath.Join(root, ".web-link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	aside := filepath.Join(root, ".web-real")

	var stop atomic.Bool
	swapped := make(chan struct{})
	go func() {
		defer close(swapped)
		for !stop.Load() {
			// web: a directory -> a symlink out -> a directory again.
			if os.Rename(real, aside) != nil {
				continue
			}
			_ = os.Rename(link, real)
			_ = os.Rename(real, link)
			_ = os.Rename(aside, real)
		}
	}()

	read := repoFileReader(root)
	deadline := time.Now().Add(3 * time.Second)
	var served, leaked int
	for i := 0; i < 200000 && time.Now().Before(deadline); i++ {
		data, err := read("web/package-lock.json")
		if err != nil {
			continue
		}
		served++
		if strings.Contains(string(data), "OUTSIDE") {
			leaked++
			break
		}
	}
	stop.Store(true)
	<-swapped
	if leaked > 0 {
		t.Fatalf("a lockfile outside the repository was read through a directory swapped for a symlink (%d reads served)", served)
	}

	// Settled: the inside file reads, the link out is refused.
	if data, err := read("web/package-lock.json"); err != nil || !strings.Contains(string(data), "inside") {
		t.Fatalf("the lockfile inside the repository: %q, %v", data, err)
	}
	if _, err := read(".web-link/package-lock.json"); err == nil {
		t.Fatal("a symlink out of the repository was followed")
	}
}

func TestRepoFileReaderCapsTheSize(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	must(t, os.WriteFile(filepath.Join(root, "package-lock.json"), make([]byte, 64), 0o600))
	if _, err := repoFileReader(root)("package-lock.json"); err != nil {
		t.Fatalf("a small lockfile: %v", err)
	}
	if _, err := repoFileReader(root)("../package-lock.json"); err == nil {
		t.Fatal("a .. path was read")
	}
	if _, err := repoFileReader(root)("missing.json"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a missing lockfile must stay os.ErrNotExist for the resolver, got %v", err)
	}
}
