package governor

// Admission: one memory budget for every GraphLume process on the machine.
//
// A memory-heavy stage (parsing, type checking, the semantic model) reserves
// the bytes it expects to use before it starts and releases them when it ends.
// The budget is 60% of the effective RAM, the smaller of the machine's memory
// and the memory limit of the cgroup this process runs in.
//
// Reservations are shared between processes through a directory: each one is
// a file whose name carries its size, locked by its holder for as long as it
// is held. Counting the budget takes the directory's guard lock, lists the
// reservation files and probes each one's lock: a file nobody holds belongs
// to a process that died, so it is removed and its bytes come back. Nothing
// has to clean up after a crash.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/lockfile"
	"github.com/satyendrakumarsingh/graphlume/internal/safefile"
)

// ErrOverBudget is returned when a reservation would take the shared memory
// budget past its limit.
var ErrOverBudget = errors.New("memory budget exceeded")

// budgetShare is the part of the effective RAM the process family may reserve,
// in percent.
const budgetShare = 60

// guardWait bounds how long Admit waits for another process to finish
// counting the budget.
const guardWait = 5 * time.Second

// reservationPrefix starts every reservation file's name.
const reservationPrefix = "r-"

// Budget is a memory budget shared by every process that uses the same Dir.
// Bytes is its size; 0 means unbounded (the machine's memory is unknown).
type Budget struct {
	Dir   string
	Bytes uint64
}

var reservationSeq atomic.Uint64

var (
	defaultOnce   sync.Once
	defaultBudget Budget
	defaultErr    error
)

// DefaultBudget is the machine-wide budget: 60% of EffectiveRAM, shared
// through ~/.graphlume/governor.
func DefaultBudget() (Budget, error) {
	defaultOnce.Do(func() {
		home, err := os.UserHomeDir()
		if err != nil {
			defaultErr = fmt.Errorf("governor: %w", err)
			return
		}
		defaultBudget = Budget{
			Dir:   filepath.Join(home, ".graphlume", "governor"),
			Bytes: EffectiveRAM() / 100 * budgetShare,
		}
	})
	return defaultBudget, defaultErr
}

// SetDefaultBudgetDir points the machine-wide budget at dir for the rest of
// the process, keeping its size. Test binaries call it from TestMain, before
// any test runs, so their reservations stay out of the developer's home and
// apart from any GraphLume running on the machine; it replaces a default
// already read.
func SetDefaultBudgetDir(dir string) {
	defaultOnce.Do(func() {})
	defaultBudget = Budget{Dir: dir, Bytes: EffectiveRAM() / 100 * budgetShare}
	defaultErr = nil
}

// Admit reserves bytes of the machine-wide budget for a stage of kind kind
// ("parse", "gotypes", "semantic", ...). It returns ErrOverBudget, without
// waiting, when the reservation does not fit; the caller may wait and retry
// or do the work in smaller pieces. release gives the bytes back; calling it
// more than once is harmless.
func Admit(kind string, bytes uint64) (release func(), err error) {
	b, err := DefaultBudget()
	if err != nil {
		return nil, err
	}
	return b.Admit(kind, bytes)
}

// Admit reserves bytes of b; see the package-level Admit.
func (b Budget) Admit(kind string, bytes uint64) (release func(), err error) {
	if err := safefile.MkdirPrivate(filepath.Clean(b.Dir)); err != nil {
		return nil, fmt.Errorf("governor: %w", err)
	}
	guard, err := lockfile.Within(context.Background(), filepath.Join(b.Dir, "budget.lock"), guardWait)
	if err != nil {
		return nil, fmt.Errorf("governor: budget lock: %w", err)
	}
	defer func() { _ = guard.Unlock() }()
	used, err := b.count()
	if err != nil {
		return nil, err
	}
	if b.Bytes > 0 && (bytes > b.Bytes || used > b.Bytes-bytes) {
		return nil, fmt.Errorf("%w: %s wants %d bytes, %d of %d already reserved", ErrOverBudget, kind, bytes, used, b.Bytes)
	}
	name := fmt.Sprintf("%s%d-%d-%d-%s", reservationPrefix, bytes, os.Getpid(), reservationSeq.Add(1), kindLabel(kind))
	p := filepath.Join(b.Dir, name)
	l, err := lockfile.TryLock(p)
	if err != nil {
		return nil, fmt.Errorf("governor: reserve: %w", err)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = l.Unlock()
			// Another process probing it may have removed it first, or (on
			// Windows) still have it open; it then sees the file unheld and
			// removes it itself.
			_ = os.Remove(p)
		})
	}, nil
}

// Used is how many bytes of b are reserved now, by every process.
func (b Budget) Used() (uint64, error) {
	if err := safefile.MkdirPrivate(filepath.Clean(b.Dir)); err != nil {
		return 0, fmt.Errorf("governor: %w", err)
	}
	guard, err := lockfile.Within(context.Background(), filepath.Join(b.Dir, "budget.lock"), guardWait)
	if err != nil {
		return 0, fmt.Errorf("governor: budget lock: %w", err)
	}
	defer func() { _ = guard.Unlock() }()
	return b.count()
}

// count adds up the held reservations in b.Dir and removes the ones whose
// holder died. The caller holds the guard lock.
func (b Budget) count() (uint64, error) {
	entries, err := os.ReadDir(b.Dir)
	if err != nil {
		return 0, fmt.Errorf("governor: %w", err)
	}
	var used uint64
	for _, e := range entries {
		n, ok := reservationBytes(e.Name())
		if !ok {
			continue
		}
		p := filepath.Join(b.Dir, e.Name())
		l, err := lockfile.TryLockExisting(p)
		switch {
		case err == nil:
			// Nobody holds it: its holder is gone.
			_ = l.Unlock()
			_ = os.Remove(p)
		case errors.Is(err, lockfile.ErrLocked):
			used += n
		case errors.Is(err, os.ErrNotExist):
			// Released while we listed.
		default:
			return 0, fmt.Errorf("governor: %w", err)
		}
	}
	return used, nil
}

// reservationBytes reads the size out of a reservation file's name.
func reservationBytes(name string) (uint64, bool) {
	rest, ok := strings.CutPrefix(name, reservationPrefix)
	if !ok {
		return 0, false
	}
	field, _, _ := strings.Cut(rest, "-")
	n, err := strconv.ParseUint(field, 10, 64)
	return n, err == nil
}

// kindLabel keeps a kind safe to put in a file name.
func kindLabel(kind string) string {
	var sb strings.Builder
	for _, r := range kind {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' {
			sb.WriteRune(r)
		}
	}
	if sb.Len() == 0 {
		return "any"
	}
	return sb.String()
}

// EffectiveRAM is the memory this process may use: the machine's memory, or
// the memory limit of its cgroup (v1 or v2) when that is smaller. 0 means
// unknown.
func EffectiveRAM() uint64 {
	return effectiveRAM(cgroupRoot, physicalRAM())
}

// effectiveRAM is EffectiveRAM with the file system root the cgroup files are
// read under ("" reads none) and the machine's memory given.
func effectiveRAM(root string, phys uint64) uint64 {
	limit := cgroupLimit(root)
	if limit > 0 && (phys == 0 || limit < phys) {
		return limit
	}
	return phys
}

// unlimitedV1 is the smallest value cgroup v1 uses to mean "no limit" (the
// largest int64 rounded down to a page).
const unlimitedV1 = 1 << 62

// cgroupLimit is the tightest memory limit on this process's cgroups, or 0.
func cgroupLimit(root string) uint64 {
	if root == "" {
		return 0
	}
	at := func(rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }
	lines := readLines(at("proc/self/cgroup"))
	var best uint64
	take := func(n uint64) {
		if n > 0 && n < unlimitedV1 && (best == 0 || n < best) {
			best = n
		}
	}
	for _, line := range lines {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			continue
		}
		group := path.Clean("/" + parts[2])
		switch {
		case parts[0] == "0" && parts[1] == "":
			// v2: every group from the process's up to the root may limit it.
			base := "sys/fs/cgroup"
			for g := group; ; g = path.Dir(g) {
				take(readLimit(at(path.Join(base, g, "memory.max"))))
				if g == "/" {
					break
				}
			}
		case hasController(parts[1], "memory"):
			// v1: the group's own limit, or the mount root's when the group
			// path is the host's (inside a container namespace).
			base := "sys/fs/cgroup/memory"
			n := readLimit(at(path.Join(base, group, "memory.limit_in_bytes")))
			if n == 0 {
				n = readLimit(at(path.Join(base, "memory.limit_in_bytes")))
			}
			take(n)
		}
	}
	return best
}

func hasController(list, name string) bool {
	for _, c := range strings.Split(list, ",") {
		if c == name {
			return true
		}
	}
	return false
}

// readLimit reads a cgroup memory limit file: a byte count, or "max" (0).
func readLimit(p string) uint64 {
	lines := readLines(p)
	if len(lines) == 0 {
		return 0
	}
	n, err := strconv.ParseUint(strings.TrimSpace(lines[0]), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// readLines reads the first lines of a small kernel file, bounded; nil when
// it cannot be read.
func readLines(p string) []string {
	f, err := os.Open(p) //nolint:gosec // G304: a fixed cgroup or proc path under cgroupRoot
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	var out []string
	sc := bufio.NewScanner(io.LimitReader(f, 64<<10))
	for sc.Scan() && len(out) < 256 {
		out = append(out, sc.Text())
	}
	return out
}
