// Command importpr ports one commit, applied to a public export of this
// repository, back into a private worktree. scripts/import-pr.sh drives it.
//
//	go run ./scripts/importpr -private DIR -export-new DIR -changes FILE [-exclude FILE]
//
// FILE is `git diff --name-status --no-renames` of the commit. For each
// changed path, lines the commit did not touch keep the private text; added
// lines get the private module path back where a build needs it (Go import
// paths, the module line, -X/pkg= linker paths). publish.sh's rewrite maps two
// private spellings onto one public one, so it cannot be reversed by a
// substitution alone; aligning against the private file is what keeps the
// untouched lines exact.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	privateModule = "github.com/satyendrakumarsingh/graphlume"
	publicModule  = "github.com/sutrakam/graphlume"
	maxCells      = 25_000_000
)

// forwardLine is publish.sh step 3 (its two sed expressions) on one line,
// without the gofmt pass; forwardFile adds that pass for Go source.
func forwardLine(l string) string {
	l = strings.ReplaceAll(l, privateModule, publicModule)
	return strings.ReplaceAll(l, "satyendrakumarsingh/graphlume", "sutrakam/graphlume")
}

func forwardFile(s string) string {
	lines := splitLines(s)
	for i, l := range lines {
		lines[i] = forwardLine(l)
	}
	out := strings.Join(lines, "")
	// publish.sh then runs gofmt, which re-sorts the imports the rename moved.
	// Text that is not Go source is left as the rewrite made it.
	if f, err := format.Source([]byte(out)); err == nil {
		return string(f)
	}
	return out
}

// privateUse matches the public module path where a private build needs the
// private one: the module itself (followed by a quote, space or line end), or
// a package under internal/, pkg/, cmd/, tests/ or scripts/ (not followed by
// "@", so `go install …/cmd/graphlume@latest` stays public).
var privateUse = regexp.MustCompile(regexp.QuoteMeta(publicModule) +
	`((?:/(?:internal|pkg|cmd|tests|scripts)(?:/[A-Za-z0-9_.\-/]*)?)?)(["'` + "`" + `\s]|$)`)

func reverseLine(l string) string {
	return privateUse.ReplaceAllString(l, privateModule+"$1$2")
}

// splitLines splits after each "\n", keeping it.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.SplitAfter(s, "\n")
	if parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

// align returns, for each line of b, the index of the line of a it is
// copied from in a longest common subsequence, or -1 for a new line.
func align(a, b []string) ([]int, error) {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	am, bm := a[pre:len(a)-suf], b[pre:len(b)-suf]
	n, m := len(am), len(bm)
	if int64(n+1)*int64(m+1) > maxCells {
		return nil, fmt.Errorf("the change is too large to align (%d x %d lines); port this file by hand", n, m)
	}
	w := m + 1
	lcs := make([]int32, (n+1)*w)
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case am[i] == bm[j]:
				lcs[i*w+j] = lcs[(i+1)*w+j+1] + 1
			case lcs[(i+1)*w+j] >= lcs[i*w+j+1]:
				lcs[i*w+j] = lcs[(i+1)*w+j]
			default:
				lcs[i*w+j] = lcs[i*w+j+1]
			}
		}
	}
	from := make([]int, len(b))
	for k := 0; k < pre; k++ {
		from[k] = k
	}
	i, j := 0, 0
	for j < m {
		switch {
		case i < n && am[i] == bm[j]:
			from[pre+j] = pre + i
			i++
			j++
		case i < n && lcs[(i+1)*w+j] >= lcs[i*w+j+1]:
			i++
		default:
			from[pre+j] = -1
			j++
		}
	}
	for k := 0; k < suf; k++ {
		from[len(b)-suf+k] = len(a) - suf + k
	}
	return from, nil
}

// portFile computes the private file whose export is exportNew. privateOld
// is the private file before the commit (nil for a new file).
func portFile(privateOld, exportNew []byte, goFile bool) ([]byte, error) {
	p0 := splitLines(string(privateOld))
	e0 := make([]string, len(p0))
	for i, l := range p0 {
		e0[i] = forwardLine(l)
	}
	e1 := splitLines(string(exportNew))
	from, err := align(e0, e1)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	for j, l := range e1 {
		if from[j] >= 0 {
			b.WriteString(p0[from[j]])
		} else {
			b.WriteString(reverseLine(l))
		}
	}
	out := []byte(b.String())
	if goFile {
		f, err := format.Source(out)
		if err != nil {
			return nil, fmt.Errorf("gofmt: %w", err)
		}
		out = f
	}
	return out, nil
}

// readExcludes reads scripts/publish-exclude.txt's patterns.
func readExcludes(path string) ([]string, error) {
	f, err := os.Open(path) //nolint:gosec // the repository's own exclusion list
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var pats []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		if line = strings.TrimSpace(line); line != "" {
			pats = append(pats, line)
		}
	}
	return pats, sc.Err()
}

// excluded applies publish.sh's three pattern forms: "dir/", "prefix*", exact.
func excluded(pats []string, p string) bool {
	for _, pat := range pats {
		switch {
		case strings.HasSuffix(pat, "/"):
			if strings.HasPrefix(p, pat) {
				return true
			}
		case strings.HasSuffix(pat, "*"):
			if strings.HasPrefix(p, strings.TrimSuffix(pat, "*")) {
				return true
			}
		case p == pat:
			return true
		}
	}
	return false
}

// cleanRel refuses a path that is absolute, empty or leaves the root.
func cleanRel(p string) error {
	c := filepath.Clean(filepath.FromSlash(p))
	if p == "" || filepath.IsAbs(c) || c == ".." || strings.HasPrefix(c, ".."+string(filepath.Separator)) || c != filepath.FromSlash(p) {
		return fmt.Errorf("%q is not a plain path inside the repository; refusing", p)
	}
	return nil
}

// checkRegular requires every component of root/p to exist, every directory
// on the way to be a real directory and the file itself to be a regular
// file. A symlink, a gitlink (extracted as an empty directory), a device or
// a FIFO in the untrusted export is an error, never skipped.
func checkRegular(root, p string) error {
	if err := cleanRel(p); err != nil {
		return err
	}
	parts := strings.Split(filepath.FromSlash(p), string(filepath.Separator))
	cur := root
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur) //nolint:gosec // checked component by component
		if err != nil {
			return err
		}
		last := i == len(parts)-1
		switch {
		case fi.Mode()&os.ModeSymlink != 0:
			return fmt.Errorf("%s is a symbolic link in the pull request; refusing", p)
		case last && !fi.Mode().IsRegular():
			return fmt.Errorf("%s is not a regular file (symlink, submodule, device or directory); refusing", p)
		case !last && !fi.IsDir():
			return fmt.Errorf("%s has a non-directory parent; refusing", p)
		}
	}
	return nil
}

func run(privateDir, exportNew, changes, excludeFile string) error {
	var pats []string
	if excludeFile != "" {
		var err error
		if pats, err = readExcludes(excludeFile); err != nil {
			return err
		}
	}
	raw, err := os.ReadFile(changes) //nolint:gosec // a file import-pr.sh wrote
	if err != nil {
		return err
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		status, path, ok := strings.Cut(line, "\t")
		if !ok {
			return fmt.Errorf("cannot read change line %q", line)
		}
		if excluded(pats, path) {
			return fmt.Errorf("%s is a path the public tree leaves out (scripts/publish-exclude.txt); this pull request cannot be imported", path)
		}
		if err := cleanRel(path); err != nil {
			return err
		}
		dst := filepath.Join(privateDir, filepath.FromSlash(path))
		if status == "D" {
			if err := os.Remove(dst); err != nil && !errors.Is(err, os.ErrNotExist) { //nolint:gosec // paths come from import-pr.sh
				return err
			}
			continue
		}
		if err := checkRegular(exportNew, path); err != nil {
			return err
		}
		newData, err := os.ReadFile(filepath.Join(exportNew, filepath.FromSlash(path))) //nolint:gosec // the export, checked above
		if err != nil {
			return err
		}
		old, err := os.ReadFile(dst) //nolint:gosec // the private worktree
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		goFile := strings.HasSuffix(path, ".go") && !strings.Contains(path, "/testdata/")
		out, err := portFile(old, newData, goFile)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil { //nolint:gosec // as above
			return err
		}
		mode := os.FileMode(0o644)
		if fi, err := os.Lstat(filepath.Join(exportNew, filepath.FromSlash(path))); err == nil { //nolint:gosec // as above
			mode = fi.Mode().Perm()
		}
		if err := os.WriteFile(dst, out, mode); err != nil { //nolint:gosec // keeps the file's own mode
			return err
		}
	}
	return nil
}

func main() {
	fs := flag.NewFlagSet("importpr", flag.ExitOnError)
	priv := fs.String("private", "", "private worktree to write into")
	exp := fs.String("export-new", "", "export tree after the commit")
	changes := fs.String("changes", "", "git diff --name-status --no-renames of the commit")
	exclude := fs.String("exclude", "", "scripts/publish-exclude.txt")
	_ = fs.Parse(os.Args[1:])
	if *priv == "" || *exp == "" || *changes == "" {
		fs.Usage()
		os.Exit(2)
	}
	if err := run(*priv, *exp, *changes, *exclude); err != nil {
		fmt.Fprintln(os.Stderr, "importpr:", err)
		os.Exit(1)
	}
}
