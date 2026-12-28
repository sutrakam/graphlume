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
	"sort"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/gitexec"
	"github.com/sutrakam/graphlume/internal/parsecache"
	"github.com/sutrakam/graphlume/internal/store"
)

// SeedDepth is how far back from HEAD Seed looks for a committed index.
const SeedDepth = 200

// Seed gives the checkout at root an index to start from. It is the one
// whose commit differs from head in the fewest files, of the committed index
// of head or its nearest ancestor within SeedDepth commits (under the store's
// settings hash) and the live indexes of other checkouts; a committed index
// wins a tie. The copy is written to .graphlume/index.db with a new stamp and
// store.json is written beside it. It never replaces an index that is there,
// and seeds nothing from an index whose stamp this machine did not make. It
// returns the commit seeded from.
//
// A live index can hold edits its checkout has not committed. They do not
// stay in the copy: the first update compares every file by content (see
// seedFrom).
func (s *Store) Seed(root string, head string, live ...LiveIndex) (seededFrom string, ok bool) {
	ctx := context.Background()
	dst := filepath.Join(root, indexDir, indexFile)
	if _, err := os.Lstat(dst); !isNotExist(err) {
		return "", false
	}
	type source struct {
		commit, checkout string
		differs          int
		copyTo           func(tmp string) error
	}
	var from []source
	for _, c := range ancestors(ctx, root, head, SeedDepth) {
		src := s.committedPath(c, s.SettingsHash)
		if _, err := os.Lstat(src); err != nil {
			continue
		}
		if n, ok := differing(ctx, root, c, head); ok {
			from = append(from, source{commit: c, differs: n, copyTo: func(tmp string) error { return copyCommitted(src, tmp) }})
		}
		break
	}
	if len(from) == 0 || from[0].differs > 0 {
		for _, l := range live {
			rev, ok := s.revision(ctx, l)
			if !ok {
				continue
			}
			if n, ok := differing(ctx, root, rev, head); ok {
				from = append(from, source{commit: rev, checkout: l.Root, differs: n,
					copyTo: func(tmp string) error { return snapshot(ctx, l.path(), tmp) }})
			}
		}
	}
	sort.SliceStable(from, func(i, j int) bool { return from[i].differs < from[j].differs })
	for _, src := range from {
		if err := s.seedFrom(ctx, src.copyTo, dst); err != nil {
			if errors.Is(err, os.ErrExist) {
				return "", false
			}
			continue
		}
		if err := s.writePointer(root, src.commit, src.checkout); err != nil {
			return "", false
		}
		return src.commit, true
	}
	return "", false
}

// copyCommitted copies the committed index src to the new file tmp.
func copyCommitted(src, tmp string) error {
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
	return copyFile(src, tmp)
}

// seedFrom has copyTo write an index beside dst, checks that this machine
// stamped it, stamps the copy anew and names it dst. Nothing is left at dst on
// a failure.
//
// The copy's record of when its files were last compared is cleared. The
// sizes and times it holds are those of the files of another checkout, and a
// file here can have the same ones and other content, so the first update
// must read every file rather than trust them.
func (s *Store) seedFrom(ctx context.Context, copyTo func(tmp string) error, dst string) (err error) {
	if s.StampKey == nil {
		return fmt.Errorf("seed the index: no machine key")
	}
	key, err := s.StampKey()
	if err != nil {
		return err
	}
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	// A repository can commit .graphlume as a link to any directory; nothing
	// is written through it.
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return errors.Join(fmt.Errorf("%s is not a directory of this checkout, so no index is put there", dir), err)
	}
	if err := ignoreDir(dir); err != nil {
		return err
	}
	// A directory of its own: two processes can seed one checkout at once.
	work, err := os.MkdirTemp(dir, ".seed-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()
	tmp := filepath.Join(work, indexFile)
	if err := copyTo(tmp); err != nil {
		return err
	}
	db, err := store.Open(ctx, store.Options{Path: tmp, SingleConn: true})
	if err != nil {
		return err
	}
	st, err := store.ReadStamp(ctx, db.DB, key)
	if err == nil && st != store.StampValid {
		err = errors.New("the index to start from was not stamped on this machine")
	}
	if err == nil {
		err = store.WriteStamp(ctx, db.DB, key)
	}
	if err == nil {
		_, err = db.ExecWrite(ctx, `UPDATE index_runs SET started_unix = 0 WHERE committed = 1`)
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
	return putInPlace(tmp, dst)
}

// ignoreDir keeps git from listing the checkout's .graphlume, as init does;
// a .gitignore that is there is left as it is.
func ignoreDir(dir string) error {
	f, err := os.OpenFile(filepath.Join(dir, ".gitignore"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: the checkout's .graphlume
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString("*\n")
	return errors.Join(err, f.Close())
}

// copyFile copies src to a new file dst, mode 0600.
func copyFile(src, dst string) error {
	in, err := os.Open(src) //nolint:gosec // G304: copyCommitted admitted only a regular file owned by this user, and the copy's stamp is checked after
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
