// Package janitor removes temporary directories that a GraphLume process made
// and then left behind because it was killed before it could clean up.
//
// A directory made with MkdirTemp holds an owner file naming the process that
// made it. That process also holds, for as long as it runs, a lock on its own
// file in a shared owners directory beside the temporary directories
// (flock on Unix, LockFileEx on Windows); the system drops the lock when the
// process exits, however it exits. Sweep removes a directory only when both
// say its owner is gone and the directory is older than an hour.
package janitor

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lockfile"
	"github.com/satyendrakumarsingh/graphlume/internal/proc"
	"github.com/satyendrakumarsingh/graphlume/internal/safefile"
)

// OwnerFile is the file in a temporary directory that names its owner's pid.
const OwnerFile = ".graphlume-owner"

// ownersDir holds one lock file per running process, <pid>.lock. It is per
// user, since a shared temporary directory (Linux /tmp) is shared by users
// whose locks the others could not create beside theirs.
var ownersDir = "graphlume-owners-" + strconv.Itoa(os.Getuid())

// MinAge is how old a directory must be before Sweep may remove it, so a
// directory caught between its creation and its owner file is never taken.
const MinAge = time.Hour

// LegacyAge is how old a directory with no owner file must be before Sweep
// removes it: such a directory was made before owner files were written, or
// its owner file was lost, so its owner cannot be checked.
const LegacyAge = 24 * time.Hour

// Prefixes are the temporary directories GraphLume's indexing makes, the ones
// Sweep removes at the start of init, index and watch.
// "graphlume-at-" holds an index built at another commit (--at, the MCP 'at'
// argument) and the git worktree it was checked out into.
var Prefixes = []string{"graphlume-scip-", "graphlume-work-", "graphlume-provision-", "graphlume-at-"}

var (
	mu   sync.Mutex
	held = map[string]*lockfile.Lock{}
)

// hold takes, once per process and parent directory, the lock that marks
// this process alive to a Sweep of that directory.
func hold(parent string) error {
	mu.Lock()
	defer mu.Unlock()
	if held[parent] != nil {
		return nil
	}
	dir := filepath.Join(parent, ownersDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("janitor: owners directory: %w", err)
	}
	if !privateDir(dir) {
		return fmt.Errorf("janitor: owners directory %s is not this user's private directory", dir)
	}
	l, err := lockfile.TryLock(filepath.Join(dir, strconv.Itoa(os.Getpid())+".lock"))
	if err != nil {
		return fmt.Errorf("janitor: owner lock: %w", err)
	}
	held[parent] = l
	return nil
}

// Claim marks dir, a directory directly under a temporary root, as owned by
// this process. When the owner lock cannot be taken the owner file still
// names this process, whose pid then keeps the directory alive on its own.
func Claim(dir string) error {
	_ = hold(filepath.Dir(dir))
	return os.WriteFile(filepath.Join(dir, OwnerFile), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o600)
}

// MkdirTemp is os.MkdirTemp that claims the new directory for this process.
// The returned function removes it.
func MkdirTemp(parent, pattern string) (string, func(), error) {
	dir, err := os.MkdirTemp(parent, pattern)
	if err != nil {
		return "", func() {}, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	if err := Claim(dir); err != nil {
		cleanup()
		return "", func() {}, err
	}
	return dir, cleanup, nil
}

// Sweep removes the abandoned directories under os.TempDir whose names start
// with one of prefixes, and returns their paths. It never fails: a directory
// that cannot be checked or removed is left for the next sweep.
func Sweep(prefixes []string) []string {
	return SweepIn(os.TempDir(), prefixes, time.Now())
}

// SweepIn is Sweep over root, judging ages against now.
func SweepIn(root string, prefixes []string, now time.Time) []string {
	var removed []string
	for _, dir := range AbandonedIn(root, prefixes, now) {
		unregisterWorktrees(dir)
		if os.RemoveAll(dir) == nil {
			removed = append(removed, dir)
		}
	}
	sweepLocks(root, now)
	return removed
}

// AbandonedIn lists, without removing anything, the directories under root
// that SweepIn would remove: this user's, named with one of prefixes, old
// enough, and owned by no live process.
func AbandonedIn(root string, prefixes []string, now time.Time) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() || !hasPrefix(e.Name(), prefixes) {
			continue
		}
		info, err := e.Info()
		if err != nil || !ownedByMe(info) {
			continue
		}
		dir := filepath.Join(root, e.Name())
		if abandoned(root, dir, now.Sub(info.ModTime())) {
			out = append(out, dir)
		}
	}
	return out
}

// LockGrace is how old a free owner lock file must be before Sweep removes
// it, so a lock file caught between its creation and its lock is never taken.
const LockGrace = time.Minute

// sweepLocks removes the owner lock files under root whose process has
// exited. A process that removed its own temporary directories leaves its
// free lock file behind; without this, one file per pid would pile up.
func sweepLocks(root string, now time.Time) {
	dir := filepath.Join(root, ownersDir)
	if !privateDir(dir) {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !strings.HasSuffix(name, ".lock") {
			continue
		}
		if _, err := strconv.Atoi(strings.TrimSuffix(name, ".lock")); err != nil {
			continue
		}
		info, err := e.Info()
		if err != nil || !ownedByMe(info) || now.Sub(info.ModTime()) < LockGrace {
			continue
		}
		path := filepath.Join(dir, name)
		l, err := lockfile.TryLockExisting(path)
		if err != nil {
			continue
		}
		_ = os.Remove(path)
		_ = l.Unlock()
	}
}

func hasPrefix(name string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// abandoned reports whether dir, age old, belongs to no live process.
func abandoned(root, dir string, age time.Duration) bool {
	if age < MinAge {
		return false
	}
	raw, err := readOwner(filepath.Join(dir, OwnerFile))
	if errors.Is(err, os.ErrNotExist) {
		return age >= LegacyAge
	}
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(string(bytes.TrimSpace(raw)))
	if err != nil || pid <= 0 || len(raw) > maxOwnerSize {
		return age >= LegacyAge
	}
	return !ownerAlive(root, pid)
}

// maxOwnerSize bounds an owner file: a pid and a newline. A larger file was
// not written by Claim.
const maxOwnerSize = 32

// readOwner reads at most maxOwnerSize+1 bytes of the owner file at path. A
// shared temporary root lets anyone put a file there, so it never follows a
// link, never blocks on a FIFO or device (it opens without blocking and
// reads only a regular file), and reads only a file this user owns.
func readOwner(path string) ([]byte, error) {
	return readSmall(path, maxOwnerSize+1)
}

// maxGitLinkSize bounds a worktree's .git file and its registration's gitdir
// file: one path and a newline.
const maxGitLinkSize = 8 << 10

// unregisterWorktrees removes the registration a git worktree directly under
// dir left in its repository (<repo>/.git/worktrees/<id>), so a killed --at
// build does not leave the repository listing a worktree that is gone. A
// registration is removed only when it points back at the worktree being
// swept; anything else is left alone.
func unregisterWorktrees(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		link := filepath.Join(dir, e.Name(), ".git")
		raw, err := readSmall(link, maxGitLinkSize)
		if err != nil {
			continue
		}
		admin, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "gitdir: ")
		if !ok || !filepath.IsAbs(admin) {
			continue
		}
		admin = filepath.Clean(admin)
		if filepath.Base(filepath.Dir(admin)) != "worktrees" {
			continue
		}
		back, err := readSmall(filepath.Join(admin, "gitdir"), maxGitLinkSize)
		if err != nil || !samePath(strings.TrimSpace(string(back)), link) {
			continue
		}
		_ = os.RemoveAll(admin)
	}
}

// samePath reports whether a and b name the same file, through links in
// their parents (a temporary root is often reached through one).
func samePath(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && ra == rb
}

// readSmall reads at most limit bytes of the regular file at path that this
// user owns, without following a link or blocking on a FIFO or device.
func readSmall(path string, limit int64) ([]byte, error) {
	f, err := safefile.OpenNoFollow(path, os.O_RDONLY|nonBlock, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || !ownedByMe(fi) {
		return nil, fmt.Errorf("janitor: %s is not this user's regular file", path)
	}
	return io.ReadAll(io.LimitReader(f, limit))
}

// privateDir reports whether dir is a real directory, not a link, that this
// user owns and only this user can enter. Another user can make the owners
// directory first in a shared temporary root; then it is not used.
func privateDir(dir string) bool {
	fi, err := os.Lstat(dir)
	return err == nil && fi.IsDir() && ownedByMe(fi) && privateMode(fi)
}

// ownerAlive reports whether pid still holds its owner lock under root, or,
// when its lock file is gone, whether a process with that pid exists. Either
// sign of life keeps the directory.
func ownerAlive(root string, pid int) bool {
	if !privateDir(filepath.Join(root, ownersDir)) {
		// No owners directory to trust: the pid alone decides, as when
		// the lock file is gone.
		return proc.Alive(pid)
	}
	lockPath := filepath.Join(root, ownersDir, strconv.Itoa(pid)+".lock")
	l, err := lockfile.TryLockExisting(lockPath)
	switch {
	case errors.Is(err, lockfile.ErrLocked):
		return true
	case err == nil:
		// The lock was free: its holder has exited. A process that now has
		// the same pid is someone else.
		_ = l.Unlock()
		_ = os.Remove(lockPath)
		return false
	case errors.Is(err, os.ErrNotExist):
		return proc.Alive(pid)
	default:
		return true
	}
}
