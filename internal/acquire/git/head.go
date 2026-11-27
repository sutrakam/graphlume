package git

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// maxSymrefDepth is how many symbolic refs are followed from HEAD before the
// files are given up on: git's own limit.
const maxSymrefDepth = 5

// ResolveHeadSHA returns the commit HEAD names in the repository containing
// dir, read from the files git keeps it in: HEAD in the git directory, then the
// branch it names as a loose ref or in packed-refs. A linked worktree's .git
// file is followed to its git directory, and its branches are read from the
// common directory that directory names. This costs a few small reads, opens
// no object store and needs no git executable.
//
// Only when the files cannot settle the answer (the reftable format, a ref
// layout the reader does not know, too deep a chain of symbolic refs) is
// `git rev-parse` asked, and without a git executable that is an error saying
// so, never a guess.
//
// A directory outside any repository and a repository with no commits yet both
// give "" and a nil error: unknown, not a failure.
func ResolveHeadSHA(ctx context.Context, dir string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("git: resolve %q: %w", dir, err)
	}
	gitDir, ok := gitDirFor(abs)
	if !ok {
		return "", nil
	}
	if sha, settled := readHead(gitDir); settled {
		return sha, nil
	}
	return revParseHead(ctx, abs)
}

// revParseHead asks the git binary for HEAD. A variable so a test can stand in
// for the binary.
var revParseHead = func(ctx context.Context, root string) (string, error) {
	if gitBinary() == "" {
		return "", errors.New("git: HEAD is not readable from the repository's files, and there is no git executable on PATH to ask")
	}
	out, err := readOnlyGit(ctx, root, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		return "", fmt.Errorf("git: resolve HEAD: %w", err)
	}
	sha := strings.TrimSpace(string(out))
	if !isObjectName(sha) {
		return "", fmt.Errorf("git: rev-parse HEAD printed %q, not an object name", firstLineOf(sha))
	}
	return sha, nil
}

// readHead resolves HEAD from the files under gitDir. settled is false when
// the files cannot answer and git itself must be asked; a settled "" is a
// branch with no commits yet.
//
// Every read goes through an os.Root on the git directory or the common
// directory, so a name taken from a file in the repository cannot reach a
// file outside them.
func readHead(gitDir string) (sha string, settled bool) {
	if gitDir == "" {
		return "", false
	}
	own, err := os.OpenRoot(gitDir)
	if err != nil {
		return "", false
	}
	defer func() { _ = own.Close() }()
	common := own
	if dir := commonDir(own, gitDir); dir != gitDir {
		if common, err = os.OpenRoot(dir); err != nil {
			return "", false
		}
		defer func() { _ = common.Close() }()
	}
	if fi, err := common.Stat("reftable"); err == nil && fi.IsDir() {
		return "", false
	}
	b, err := own.ReadFile("HEAD")
	if err != nil {
		return "", false
	}
	target := strings.TrimSpace(string(b))
	var packed map[string]string
	for range maxSymrefDepth + 1 {
		ref, symbolic := strings.CutPrefix(target, "ref:")
		if !symbolic {
			if isObjectName(target) {
				return target, true
			}
			return "", false
		}
		ref = strings.TrimSpace(ref)
		if !isRefName(ref) {
			return "", false
		}
		next, found := readLooseRef(own, common, ref)
		if !found {
			if packed == nil {
				packed = readPackedRefs(common)
			}
			if next, found = packed[ref]; !found {
				// HEAD names a branch that has no commit yet.
				return "", true
			}
		}
		target = next
	}
	return "", false
}

// commonDir is the directory holding the refs every worktree shares: the one
// the git directory's commondir file names, or the git directory itself for a
// main checkout.
func commonDir(own *os.Root, gitDir string) string {
	b, err := own.ReadFile("commondir")
	if err != nil {
		return gitDir
	}
	dir := filepath.FromSlash(strings.TrimSpace(string(b)))
	if dir == "" {
		return gitDir
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(gitDir, dir)
	}
	return dir
}

// readLooseRef reads a loose ref file: from the worktree's own git directory
// for the refs git keeps per worktree, from the common directory for the rest.
func readLooseRef(own, common *os.Root, ref string) (string, bool) {
	dir := common
	for _, p := range []string{"refs/bisect/", "refs/worktree/", "refs/rewritten/"} {
		if strings.HasPrefix(ref, p) {
			dir = own
		}
	}
	b, err := dir.ReadFile(ref)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(b)), true
}

// readPackedRefs reads the common directory's packed-refs file into a map
// from ref name to object name. A missing file is an empty map.
func readPackedRefs(common *os.Root) map[string]string {
	out := map[string]string{}
	b, err := common.ReadFile("packed-refs")
	if err != nil {
		return out
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == '^' {
			continue
		}
		sha, name, ok := strings.Cut(line, " ")
		if ok && isObjectName(sha) {
			out[strings.TrimSpace(name)] = sha
		}
	}
	return out
}

// isRefName reports whether a symbolic ref's target is a well-formed name
// under refs/. HEAD is a file in the repository being read, so its target is
// checked before it names a file.
func isRefName(ref string) bool {
	if !strings.HasPrefix(ref, "refs/") || strings.ContainsAny(ref, "\\:\x00") {
		return false
	}
	for _, part := range strings.Split(ref, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// isObjectName reports whether s is a full object name: 40 hex digits for
// SHA-1, 64 for SHA-256.
func isObjectName(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}
