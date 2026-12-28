package sharedstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/store"
)

// EnvShared turns the shared store off for one run when it is 0, false, no
// or off, whatever the user config says.
const EnvShared = "GRAPHLUME_SHARED_STORE"

// PointerFile is the checkout's pointer to its store, in .graphlume/.
const PointerFile = "store.json"

// indexDir and indexFile are the checkout's .graphlume/index.db.
const (
	indexDir  = ".graphlume"
	indexFile = "index.db"
)

// BaseDir is the directory every store lives under; a test points it
// elsewhere.
var BaseDir = func() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".graphlume", "stores")
}

// currentUID is this process's user; a test pretends to be another.
var currentUID = os.Getuid

// Enabled reports whether the shared store is used: shared is the user
// config's storage.shared (nil when unset, which means on), and
// GRAPHLUME_SHARED_STORE wins over it.
func Enabled(shared *bool) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvShared))) {
	case "0", "false", "no", "off":
		return false
	case "1", "true", "yes", "on":
		return true
	}
	return shared == nil || *shared
}

// Store is one repository's shared store.
type Store struct {
	// Dir is ~/.graphlume/stores/<Key>.
	Dir string
	Key string
	// SettingsHash names the committed indexes this checkout may seed from.
	SettingsHash string
	// StampKey is this machine's index key (the one store.SetStampKey is
	// given): a committed index is seeded only if it verifies under it.
	StampKey func() ([]byte, error)
}

// Open finds, or makes, the store of the repository at root. A store
// directory another user owns, or that others can write, is refused.
func Open(root, settingsHash string, stampKey func() ([]byte, error)) (*Store, error) {
	key, err := Key(root)
	if err != nil {
		return nil, err
	}
	base := BaseDir()
	if base == "" {
		return nil, errors.New("no shared store: GraphLume has no home directory (set HOME)")
	}
	dir := filepath.Join(base, key)
	if err := os.MkdirAll(filepath.Join(dir, commitsDir), 0o700); err != nil {
		return nil, fmt.Errorf("create the shared store %s: %w", dir, err)
	}
	for _, p := range []string{base, dir, filepath.Join(dir, commitsDir)} {
		if err := checkDir(p); err != nil {
			return nil, err
		}
	}
	return &Store{Dir: dir, Key: key, SettingsHash: settingsHash, StampKey: stampKey}, nil
}

// checkDir refuses p unless it is a real directory this user owns and only
// this user can write.
func checkDir(p string) error {
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("the shared store %s is not a directory, so GraphLume does not use it", p)
	}
	return checkOwner(p, fi)
}

// commitsDir holds the committed indexes, one directory each.
const commitsDir = "commits"

// parseCacheDir holds the repository's parse cache (internal/parsecache),
// shared by every checkout that uses the store.
const parseCacheDir = "parse"

// ParseCacheDir is where the store keeps its parse cache.
func (s *Store) ParseCacheDir() string { return filepath.Join(s.Dir, parseCacheDir) }

// hexName is a commit id or a settings hash: nothing that can name a path.
var hexName = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// entryName is the directory name of the committed index of commit under
// settingsHash.
func entryName(commit, settingsHash string) string { return commit + "-" + settingsHash }

// committedPath is the committed index of commit under settingsHash.
func (s *Store) committedPath(commit, settingsHash string) string {
	return filepath.Join(s.Dir, commitsDir, entryName(commit, settingsHash), indexFile)
}

// CommitIndex publishes a copy of the index at db as the committed index of
// commit under settingsHash. The copy is written with VACUUM INTO, so it is a
// consistent snapshot even while db is open, and made read-only; an index
// already committed for the pair is left as it is.
func (s *Store) CommitIndex(commit, settingsHash string, db string) error {
	if !hexName.MatchString(commit) {
		return fmt.Errorf("commit the index: %q is not a commit id", commit)
	}
	if !safeName(settingsHash) {
		return fmt.Errorf("commit the index: %q is not a settings hash", settingsHash)
	}
	final := filepath.Dir(s.committedPath(commit, settingsHash))
	if _, err := os.Lstat(final); err == nil {
		return nil
	}
	tmp, err := os.MkdirTemp(filepath.Join(s.Dir, commitsDir), ".publish-")
	if err != nil {
		return fmt.Errorf("commit the index: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	out := filepath.Join(tmp, indexFile)
	ctx := context.Background()
	src, err := store.Open(ctx, store.Options{Path: db, ReadOnly: true, SingleConn: true})
	if err != nil {
		return fmt.Errorf("commit the index: open %s: %w", db, err)
	}
	_, err = src.ExecContext(ctx, `VACUUM INTO ?`, out)
	_ = src.Close()
	if err != nil {
		return fmt.Errorf("commit the index: copy %s: %w", db, err)
	}
	if err := os.Chmod(out, 0o400); err != nil {
		return fmt.Errorf("commit the index: %w", err)
	}
	if err := os.Rename(tmp, final); err != nil {
		if _, serr := os.Lstat(final); serr == nil {
			return nil // another checkout published it first
		}
		return fmt.Errorf("commit the index: %w", err)
	}
	return nil
}

// safeName reports whether a settings hash is a plain name: letters, digits,
// '-' and '_' only, so it cannot name another path.
func safeName(s string) bool {
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return s != ""
}

// Pointer is the content of a checkout's .graphlume/store.json.
type Pointer struct {
	Key          string `json:"key"`
	Dir          string `json:"dir"`
	SettingsHash string `json:"settings_hash,omitempty"`
	SeededFrom   string `json:"seeded_from,omitempty"`
	// SeededCheckout is the checkout whose live index it was seeded from; ""
	// when it was a committed index.
	SeededCheckout string `json:"seeded_checkout,omitempty"`
	Updated        string `json:"updated"`
}

// WritePointer records in root's .graphlume/store.json that the checkout uses
// s; seededFrom is the commit its index was seeded from, or "".
func (s *Store) WritePointer(root, seededFrom string) error {
	return s.writePointer(root, seededFrom, "")
}

func (s *Store) writePointer(root, seededFrom, checkout string) error {
	p := Pointer{Key: s.Key, Dir: s.Dir, SettingsHash: s.SettingsHash, SeededFrom: seededFrom, SeededCheckout: checkout,
		Updated: time.Now().UTC().Format(time.RFC3339)}
	if old, ok := ReadPointer(root); ok && seededFrom == "" && old.Key == s.Key {
		p.SeededFrom, p.SeededCheckout = old.SeededFrom, old.SeededCheckout
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Join(root, indexDir)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+PointerFile+"-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(append(data, '\n'))
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		return errors.Join(werr, cerr)
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, PointerFile)); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// maxPointerBytes bounds .graphlume/store.json: a key, a path, a hash and a
// time, far under it. A larger file is not one WritePointer wrote.
const maxPointerBytes = 4 << 10

// ReadPointer reads root's .graphlume/store.json. The file sits in the
// checkout, which a repository can ship, so only a small regular file is
// read: a symlink, a device or a file over maxPointerBytes reads as no
// pointer.
func ReadPointer(root string) (Pointer, bool) {
	var p Pointer
	path := filepath.Join(root, indexDir, PointerFile)
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Size() > maxPointerBytes {
		return p, false
	}
	f, err := os.Open(path) //nolint:gosec // G304: Lstat above admitted only a small regular file, and SameFile below refuses a swap
	if err != nil {
		return p, false
	}
	defer func() { _ = f.Close() }()
	// The file opened is the one checked, not one swapped in since.
	if after, err := f.Stat(); err != nil || !os.SameFile(before, after) {
		return p, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxPointerBytes+1))
	if err != nil || len(data) > maxPointerBytes {
		return p, false
	}
	if json.Unmarshal(data, &p) != nil || p.Dir == "" {
		return p, false
	}
	return p, true
}

// isNotExist reports a missing path.
func isNotExist(err error) bool { return errors.Is(err, fs.ErrNotExist) }

// ForeignCheckout reports whether the checkout at root is shared between
// users: its directory is owned by another uid, or this user cannot write it.
// A directory that cannot be read at all is not reported as foreign.
func ForeignCheckout(root string) bool {
	fi, err := os.Stat(root)
	if err != nil || !fi.IsDir() {
		return false
	}
	return foreignOrReadOnly(root, fi)
}

// UserIndexPath is where the index of the checkout at root lives under
// index.location: user: ~/.graphlume/stores/<key>/index.db. ok is false when
// the project has no store key or there is no home directory.
func UserIndexPath(root string) (string, bool) {
	base := BaseDir()
	if base == "" {
		return "", false
	}
	key, err := Key(root)
	if err != nil {
		return "", false
	}
	return filepath.Join(base, key, indexFile), true
}

// ErrNoSnapshot is returned by FindCommitted when the store holds no committed
// index for the commit asked about.
var ErrNoSnapshot = errors.New("no committed index for that commit")

// FindCommitted returns the path of the committed index of commit (a full id or
// a unique prefix of at least 7 hex digits) in the shared store of the
// repository at root. It only reads: it never creates the store, and a store
// directory another user owns, or others can write, is refused like Open does.
//
// When one commit was indexed under several settings hashes, the most recently
// published copy is returned. A prefix that names two different commits is an
// error rather than a guess.
func FindCommitted(root, commit string) (string, error) {
	commit = strings.ToLower(strings.TrimSpace(commit))
	if !hexName.MatchString(commit) {
		return "", fmt.Errorf("%q is not a commit id: give 7 to 40 hex digits", commit)
	}
	key, err := Key(root)
	if err != nil {
		return "", err
	}
	base := BaseDir()
	if base == "" {
		return "", errors.New("no shared store: GraphLume has no home directory (set HOME)")
	}
	commits := filepath.Join(base, key, commitsDir)
	if err := checkDir(commits); err != nil {
		if isNotExist(err) {
			return "", fmt.Errorf("%w %s: this checkout has no shared store yet", ErrNoSnapshot, commit)
		}
		return "", err
	}
	entries, err := os.ReadDir(commits)
	if err != nil {
		return "", fmt.Errorf("read the shared store %s: %w", commits, err)
	}
	var (
		bestPath string
		bestTime time.Time
		full     string
	)
	for _, e := range entries {
		id, _, ok := strings.Cut(e.Name(), "-")
		if !ok || !e.IsDir() || !strings.HasPrefix(id, commit) {
			continue
		}
		if full != "" && full != id {
			return "", fmt.Errorf("commit prefix %q matches more than one indexed commit (%s, %s): give more digits", commit, full, id)
		}
		full = id
		p := filepath.Join(commits, e.Name(), indexFile)
		fi, err := os.Stat(p)
		if err != nil {
			continue
		}
		if bestPath == "" || fi.ModTime().After(bestTime) {
			bestPath, bestTime = p, fi.ModTime()
		}
	}
	if bestPath == "" {
		return "", fmt.Errorf("%w %s: index that commit first ('graphlume index' there commits its index to the shared store)", ErrNoSnapshot, commit)
	}
	return bestPath, nil
}
