package sharedstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sutrakam/graphlume/internal/gitexec"
	"github.com/sutrakam/graphlume/internal/store"
)

// LiveIndex is another checkout of the repository that has an index: its
// project root. The caller answers for its settings being those of the
// checkout to seed.
//
// Committed indexes are published only from a clean checkout, which one that
// is always being worked in never is, so they fall behind; its live index
// does not.
type LiveIndex struct{ Root string }

func (l LiveIndex) path() string { return filepath.Join(l.Root, indexDir, indexFile) }

// revision is the commit the live index was last brought up to. ok is false
// when it is not one to seed from: a link, a file or directory of another
// user or that others can write, an index this machine did not stamp, or one
// with no finished run.
func (s *Store) revision(ctx context.Context, l LiveIndex) (rev string, ok bool) {
	dir, err := os.Lstat(filepath.Dir(l.path()))
	if err != nil || !dir.IsDir() || checkOwner(filepath.Dir(l.path()), dir) != nil {
		return "", false
	}
	fi, err := os.Lstat(l.path())
	if err != nil || !fi.Mode().IsRegular() || checkOwner(l.path(), fi) != nil || s.StampKey == nil {
		return "", false
	}
	key, err := s.StampKey()
	if err != nil {
		return "", false
	}
	db, err := store.Open(ctx, store.Options{Path: l.path(), ReadOnly: true, SingleConn: true})
	if err != nil {
		return "", false
	}
	defer func() { _ = db.Close() }()
	if st, err := store.ReadStamp(ctx, db.DB, key); err != nil || st != store.StampValid {
		return "", false
	}
	if err := db.QueryRowContext(ctx,
		`SELECT COALESCE(git_revision, '') FROM index_runs WHERE committed = 1 ORDER BY id DESC LIMIT 1`).Scan(&rev); err != nil {
		return "", false
	}
	return rev, hexName.MatchString(rev)
}

// snapshot writes a consistent copy of the index at src, which other
// processes may be writing, to the new file dst.
func snapshot(ctx context.Context, src, dst string) error {
	db, err := store.Open(ctx, store.Options{Path: src, ReadOnly: true, SingleConn: true})
	if err != nil {
		return fmt.Errorf("open %s: %w", src, err)
	}
	_, err = db.ExecContext(ctx, `VACUUM INTO ?`, dst)
	if cerr := db.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("copy %s: %w", src, err)
	}
	return os.Chmod(dst, 0o600)
}

// differing counts the files that differ between two commits of the
// repository at root; ok is false when git cannot compare them.
func differing(ctx context.Context, root, from, to string) (n int, ok bool) {
	if from == to {
		return 0, true
	}
	out, err := gitexec.Command(ctx, root, "diff", "--name-only", "-z", "--no-renames", "--no-ext-diff",
		"--end-of-options", from, to, "--").Output()
	if err != nil {
		return 0, false
	}
	return bytes.Count(out, []byte{0}), true
}

// putInPlace gives the finished index tmp the name dst unless something has
// it already: another process may have made the checkout's index meanwhile.
func putInPlace(tmp, dst string) error {
	err := os.Link(tmp, dst)
	if err == nil {
		_ = os.Remove(tmp)
		return nil
	}
	if errors.Is(err, os.ErrExist) {
		return err
	}
	// A file system without hard links.
	if _, serr := os.Lstat(dst); !isNotExist(serr) {
		return fmt.Errorf("%s was made meanwhile: %w", dst, os.ErrExist)
	}
	return os.Rename(tmp, dst)
}
