package sharedstore

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/gitexec"
	"github.com/sutrakam/graphlume/internal/parsecache"
	"github.com/sutrakam/graphlume/internal/store"
)

// SeedDepth is how far back from HEAD Seed looks for a committed index.
const SeedDepth = 200

// Seed gives the checkout at root an index to start from: the committed index
// of head, or of its nearest ancestor within SeedDepth commits, under the
// store's settings hash. The copy is written to .graphlume/index.db with a
// new stamp and store.json is written beside it. It never replaces an index
// that is there, and seeds nothing from a committed index whose stamp this
// machine did not make. It returns the commit seeded from.
func (s *Store) Seed(root string, head string) (seededFrom string, ok bool) {
	ctx := context.Background()
	dst := filepath.Join(root, indexDir, indexFile)
	if _, err := os.Lstat(dst); !isNotExist(err) {
		return "", false
	}
	for _, c := range ancestors(ctx, root, head, SeedDepth) {
		src := s.committedPath(c, s.SettingsHash)
		if _, err := os.Lstat(src); err != nil {
			continue
		}
		if err := s.seedFrom(ctx, src, dst); err != nil {
			return "", false
		}
		if err := s.WritePointer(root, c); err != nil {
			return "", false
		}
		return c, true
	}
	return "", false
}

// seedFrom copies the committed index src to dst, checks that this machine
// stamped it and stamps the copy anew. Nothing is left at dst on a failure.
func (s *Store) seedFrom(ctx context.Context, src, dst string) (err error) {
	fi, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("the committed index %s is not a regular file", src)
	}
	if err := checkOwner(src, fi); err != nil {
		return err
	}
	if s.StampKey == nil {
		return fmt.Errorf("seed the index: no machine key")
	}
	key, err := s.StampKey()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	tmp := dst + ".seed"
	_ = os.Remove(tmp)
	defer func() {
		if err != nil {
			_ = os.Remove(tmp)
			_ = os.Remove(tmp + "-wal")
			_ = os.Remove(tmp + "-shm")
		}
	}()
	if err := copyFile(src, tmp); err != nil {
		return err
	}
	db, err := store.Open(ctx, store.Options{Path: tmp, SingleConn: true})
	if err != nil {
		return err
	}
	st, err := store.ReadStamp(ctx, db.DB, key)
	if err == nil && st != store.StampValid {
		err = fmt.Errorf("the committed index %s was not stamped on this machine", src)
	}
	if err == nil {
		err = store.WriteStamp(ctx, db.DB, key)
	}
	if err == nil {
		_, _ = db.ExecWrite(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	}
	if cerr := db.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	_ = os.Remove(tmp + "-wal")
	_ = os.Remove(tmp + "-shm")
	return os.Rename(tmp, dst)
}

// copyFile copies src to a new file dst, mode 0600.
func copyFile(src, dst string) error {
	in, err := os.Open(src) //nolint:gosec // G304: seedFrom admitted only a regular file owned by this user, and the copy's stamp is checked after
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: the checkout's .graphlume
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// ancestors lists head and its ancestors, newest first, at most n of them.
// A head git does not know gives nothing.
func ancestors(ctx context.Context, root, head string, n int) []string {
	if !hexName.MatchString(head) {
		return nil
	}
	out, err := gitexec.Command(ctx, root, "rev-list", fmt.Sprintf("--max-count=%d", n), head, "--").Output()
	if err != nil {
		return nil
	}
	return strings.Fields(string(out))
}

// HeadIfClean is the commit the checkout at root is on when its working tree
// matches it (no change to a tracked file and no untracked file that is not
// ignored): only then is its index the index of that commit.
func HeadIfClean(ctx context.Context, root string) (string, bool) {
	head, ok := Head(ctx, root)
	if !ok {
		return "", false
	}
	st, err := gitexec.Command(ctx, root, "status", "--porcelain", "--untracked-files=normal").Output()
	if err != nil || len(bytes.TrimSpace(st)) > 0 {
		return "", false
	}
	return head, true
}

// Head is the commit the checkout at root is on.
func Head(ctx context.Context, root string) (string, bool) {
	out, err := gitexec.Command(ctx, root, "rev-parse", "--verify", "-q", "HEAD").Output()
	if err != nil {
		return "", false
	}
	head := strings.TrimSpace(string(out))
	return head, hexName.MatchString(head)
}

// Default pruning: the newest PruneKeepPerTip committed indexes on each
// branch tip's history, and every one committed in the last PruneMaxAge.
const (
	PruneKeepPerTip = 3
	PruneMaxAge     = 30 * 24 * time.Hour
)

// pruneStamp, in the store, records the last prune.
const pruneStamp = ".last-prune"

// PruneIfDue runs Prune with the defaults at most once a day per store, and
// keeps the store's parse cache in bounds: the caches of parser identities
// nothing wrote to for parsecache.DefaultStaleAge are removed, and this
// build's oldest packs past parsecache.DefaultMaxBytes are evicted.
func (s *Store) PruneIfDue(root string, now time.Time) (int, error) {
	stamp := filepath.Join(s.Dir, pruneStamp)
	if fi, err := os.Stat(stamp); err == nil && now.Sub(fi.ModTime()) < 24*time.Hour {
		return 0, nil
	}
	n, err := s.Prune(root, PruneKeepPerTip, PruneMaxAge, now)
	err = errors.Join(err, parsecache.Prune(s.ParseCacheDir(), parsecache.DefaultMaxBytes, parsecache.DefaultStaleAge, now))
	if err == nil {
		_ = os.WriteFile(stamp, nil, 0o600)
		_ = os.Chtimes(stamp, now, now)
	}
	return n, err
}

// Prune removes committed indexes nothing needs any longer. One is kept when
// it is among the keepPerTip newest committed commits on the history of a
// branch tip (local or remote) of the repository at root, or when it was
// committed within maxAge of now. It returns how many it removed.
func (s *Store) Prune(root string, keepPerTip int, maxAge time.Duration, now time.Time) (int, error) {
	ctx := context.Background()
	dir := filepath.Join(s.Dir, commitsDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if isNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	have := map[string][]string{} // commit -> entry names
	for _, e := range entries {
		c, _, ok := strings.Cut(e.Name(), "-")
		if !e.IsDir() || !ok || !hexName.MatchString(c) {
			continue
		}
		have[c] = append(have[c], e.Name())
	}
	tips, err := branchTips(ctx, root)
	if err != nil {
		return 0, err
	}
	keep := map[string]bool{}
	for _, tip := range tips {
		kept := 0
		for _, c := range ancestors(ctx, root, tip, SeedDepth) {
			if kept >= keepPerTip {
				break
			}
			if len(have[c]) > 0 {
				keep[c] = true
				kept++
			}
		}
	}
	cutoff := now.Add(-maxAge)
	removed := 0
	for c, names := range have {
		if keep[c] {
			continue
		}
		for _, name := range names {
			p := filepath.Join(dir, name)
			fi, err := os.Lstat(p)
			if err != nil || fi.ModTime().After(cutoff) {
				continue
			}
			if err := makeWritable(p); err == nil && os.RemoveAll(p) == nil {
				removed++
			}
		}
	}
	return removed, nil
}

// RemoveDir deletes the whole store at dir, whose committed indexes are
// read-only.
func RemoveDir(dir string) error {
	entries, err := os.ReadDir(filepath.Join(dir, commitsDir))
	if err != nil && !isNotExist(err) {
		return err
	}
	for _, e := range entries {
		if e.IsDir() {
			_ = makeWritable(filepath.Join(dir, commitsDir, e.Name()))
		}
	}
	return os.RemoveAll(dir)
}

// makeWritable lets RemoveAll delete a committed index, which is read-only.
func makeWritable(dir string) error {
	_ = os.Chmod(filepath.Join(dir, indexFile), 0o600) //nolint:gosec // G302: the file is removed next
	return os.Chmod(dir, 0o700)                        //nolint:gosec // G302: a directory, which needs its search bit; 0700 is private
}

// branchTips lists the commits of the repository's local and remote
// branches.
func branchTips(ctx context.Context, root string) ([]string, error) {
	out, err := gitexec.Command(ctx, root, "for-each-ref", "--format=%(objectname)", "refs/heads", "refs/remotes").Output()
	if err != nil {
		return nil, fmt.Errorf("list the branches of %s: %w", root, err)
	}
	var tips []string
	seen := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		if t := strings.TrimSpace(sc.Text()); hexName.MatchString(t) && !seen[t] {
			seen[t] = true
			tips = append(tips, t)
		}
	}
	return tips, nil
}
