package fs

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sutrakam/graphlume/internal/gitexec"
)

// # git's own exclude files
//
// git ignores what three places say: the .gitignore files in the tree,
// .git/info/exclude, and the file core.excludesFile names (by default
// $XDG_CONFIG_HOME/git/ignore). The walk read only the first, so a file a
// user had excluded in either of the other two was indexed and searchable
// while git, and the progress line's "(.gitignore aware)", said it was not
// part of the repository.
//
// Their rules apply from the repository root, below every .gitignore in
// precedence (core.excludesFile lowest, then info/exclude), as in git. A
// tracked file they cover is kept, as for any ignore rule (tracked.go). The
// two paths are asked of git once per Walker; the files are read on every
// walk, so an edit to one is seen by the next index. Reading either is best
// effort: a missing or unreadable file is no rules, as a missing .gitignore is.
//
// Asking costs two git runs, which a no-change update felt (+0.10 s on
// gitleaks): they run side by side, in the background from NewWalker until
// the walk needs them, and an unset core.excludesFile (git's exit status 1)
// is final rather than tried again.

// startGitExcludeFiles asks git for gitExcludeFiles(root) in the background
// and returns the function that waits for the answer.
func startGitExcludeFiles(root string) func() []string {
	ch := make(chan []string, 1)
	go func() { ch <- gitExcludeFiles(root) }()
	return sync.OnceValue(func() []string { return <-ch })
}

// gitExcludeFiles names git's exclude files for the repository at root, in
// increasing precedence. It is empty when root is not the top of a git work
// tree (gitList's rule) or git is not on PATH.
func gitExcludeFiles(root string) []string {
	if _, err := os.Lstat(filepath.Join(root, ".git")); err != nil {
		return nil
	}
	var configured string
	done := make(chan struct{})
	go func() {
		defer close(done)
		configured = gitConfigPath(root, "core.excludesFile")
	}()
	out, ok, err := gitList(root, "rev-parse", "--git-path", "info/exclude")
	<-done
	if err != nil || !ok {
		return nil
	}
	info := strings.TrimSpace(string(out))
	var files []string
	global := defaultGlobalExcludes()
	if configured != "" {
		global = absFrom(root, configured)
	}
	if global != "" {
		files = append(files, global)
	}
	if info != "" {
		files = append(files, absFrom(root, info))
	}
	return files
}

// gitExcludeFiles waits for the names NewWalker asked for; a Walker not made
// by NewWalker has none.
func (w *Walker) gitExcludeFiles() []string {
	if w.gitExcludes == nil {
		return nil
	}
	return w.gitExcludes()
}

// gitConfigPath is git's value of the path setting key in root, or "" when
// it is unset or git cannot say. Exit status 1 is git's "unset", the same on
// every run, so it is not tried again; any other failure is, once.
func gitConfigPath(root, key string) string {
	for attempt := 0; attempt < 2; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), gitListTimeout)
		cmd := gitexec.Command(ctx, root, "config", "--path", "--get", key)
		cmd.WaitDelay = 2 * time.Second
		out, err := cmd.Output()
		cancel()
		if err == nil {
			return strings.TrimSpace(string(out))
		}
		var exit *exec.ExitError
		if errors.Is(err, exec.ErrNotFound) || (errors.As(err, &exit) && exit.ExitCode() == 1) {
			return ""
		}
	}
	return ""
}

// defaultGlobalExcludes is the file git reads when core.excludesFile is unset.
func defaultGlobalExcludes() string {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "git", "ignore")
	}
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return filepath.Join(h, ".config", "git", "ignore")
	}
	return ""
}

func absFrom(root, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(root, p)
}

// gitExcludeRules compiles the rules of git's exclude files, as root-level
// rules, in the order the files are listed.
func gitExcludeRules(files []string) ruleSet {
	var pats []pattern
	for _, f := range files {
		data, err := readExcludeFile(f)
		if err != nil {
			continue
		}
		pats = append(pats, parseIgnoreFile(data, "")...)
	}
	return ruleSet{}.extend(pats)
}

// readExcludeFile reads at most maxIgnoreFileBytes of a regular file. The
// file is the user's own (in .git or their home), so a link to it is
// followed, as git follows one; anything but a regular file is refused
// without blocking.
func readExcludeFile(name string) ([]byte, error) {
	fi, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	f, err := os.Open(filepath.Clean(name))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, maxIgnoreFileBytes))
}
