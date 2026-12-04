package indexer

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// copyJavaTree copies the repository at src to dst for a Maven build.
//
// scip-java drives Maven with `clean verify`, and clean is not optional: an
// incremental compile skips up-to-date classes, and a class that is not
// compiled produces no SemanticDB, so the index would be empty. Run in place,
// clean deletes the user's target/ — their IDE's build, their packaged jars.
// The copy takes the hit instead.
//
// Left out: .git and .graphlume (at any depth for .git, only at the root for
// .graphlume); target/ beside a pom.xml; build/ and .gradle/ beside a Gradle
// build file; node_modules. Symlinks are copied as links, never followed.
// Sockets, devices and pipes are skipped.
func copyJavaTree(src, dst string) error {
	src, dst = filepath.Clean(src), filepath.Clean(dst)
	skipCreated := firstMissingAncestorUnder(src, dst)
	// Symbolic links are created through a root on dst, so a name cannot
	// resolve outside it. The root is opened at the first link, when the
	// walk has already created dst.
	var dstRoot *os.Root
	defer func() {
		if dstRoot != nil {
			_ = dstRoot.Close()
		}
	}()
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dst || (skipCreated != "" && p == skipCreated) {
			return filepath.SkipDir
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			if rel != "." && skipJavaCopyDir(p, rel, d.Name()) {
				return filepath.SkipDir
			}
			return os.MkdirAll(target, info.Mode().Perm()|0o700)
		case info.Mode()&fs.ModeSymlink != 0:
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			if dstRoot == nil {
				if dstRoot, err = os.OpenRoot(dst); err != nil {
					return err
				}
			}
			return dstRoot.Symlink(link, rel)
		case info.Mode().IsRegular():
			return copyRegularFile(p, target, info.Mode().Perm())
		}
		return nil
	})
}

func skipJavaCopyDir(p, rel, name string) bool {
	parent := filepath.Dir(p)
	switch name {
	case ".git", "node_modules":
		return true
	case ".graphlume":
		return filepath.Dir(rel) == "."
	case "target":
		return javaCopyIsFile(filepath.Join(parent, "pom.xml"))
	case "build", ".gradle":
		return javaCopyIsFile(filepath.Join(parent, "build.gradle")) ||
			javaCopyIsFile(filepath.Join(parent, "build.gradle.kts"))
	}
	return false
}

func javaCopyIsFile(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode().IsRegular()
}

func copyRegularFile(from, to string, perm fs.FileMode) (err error) {
	in, err := os.Open(from) //nolint:gosec // a file of the repository being indexed, walked above
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm|0o600) //nolint:gosec // inside the run's own output directory
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()
	if _, err = io.Copy(out, in); err != nil {
		return fmt.Errorf("copy %s: %w", from, err)
	}
	return nil
}

// firstMissingAncestorUnder returns the highest ancestor of dst strictly
// below src that does not yet exist on disk, or "" if dst is not inside src
// or already exists. MkdirAll(dst) creates this directory during the walk of
// src before WalkDir reads src's entries, so skipping it keeps the copy from
// copying its own newly created parent directory.
func firstMissingAncestorUnder(src, dst string) string {
	rel, err := filepath.Rel(src, dst)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	cur := src
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		if _, err := os.Lstat(cur); os.IsNotExist(err) {
			return cur
		}
	}
	return ""
}

// errNoJavaCopy is returned when the copy cannot be made; the run fails
// rather than falling back to cleaning the user's tree.
var errNoJavaCopy = errors.New("could not copy the repository for the Maven build, so it was not run on the original")
