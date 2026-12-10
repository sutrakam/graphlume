// Package estate turns one change that spans several repositories into a
// local branch and patch per repository, and tracks them.
//
// A change set only ever touches the repository's object database and its
// local branch list: it builds a commit from the repository's HEAD without
// checking anything out, so the working tree and the index of the person's
// checkout are left alone, and it never contacts a remote. What happens to a
// branch next (review, push, merge) is the repository owner's decision.
package estate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/edit"
	"github.com/satyendrakumarsingh/graphlume/internal/gitexec"
)

// maxFileBytes bounds one file a change set rewrites, as the editor does.
const maxFileBytes = edit.DefaultMaxFileBytes

// ledgerName is the file in a change set directory that lists every entry.
const ledgerName = "changesets.json"

// Site is one line of one file that holds the old name.
type Site struct {
	Path string `json:"path"`
	Line int    `json:"line"`
}

// RepoPlan is the edits one repository needs.
type RepoPlan struct {
	Repo  string `json:"repo"`
	Root  string `json:"root"`
	Sites []Site `json:"sites"`
}

// Entry is one repository's recorded change set.
type Entry struct {
	ID      string    `json:"id"`
	Repo    string    `json:"repo"`
	Root    string    `json:"root"`
	Branch  string    `json:"branch"`
	Commit  string    `json:"commit"`
	Patch   string    `json:"patch"`
	Old     string    `json:"old"`
	New     string    `json:"new"`
	Files   int       `json:"files"`
	Sites   int       `json:"sites"`
	Created time.Time `json:"created"`
	// Skipped lists sites that could not be edited safely and were left alone.
	Skipped []string `json:"skipped,omitempty"`
}

// Status is an Entry with where its branch stands now.
type Status struct {
	Entry
	// State is "pending" (the branch exists and is not in HEAD's history),
	// "merged" (HEAD contains it) or "discarded" (the branch is gone).
	State string `json:"state"`
}

// Changesets is a directory of recorded change sets.
type Changesets struct {
	dir string
	now func() time.Time
}

// Open returns the change set directory dir; it is created on first write.
func Open(dir string) *Changesets { return &Changesets{dir: dir, now: time.Now} }

var unsafeRef = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

// BranchName is the local branch a rename's change set is written to.
func BranchName(old, replacement string) string {
	return "graphlume/rename-" + unsafeRef.ReplaceAllString(old, "_") + "-to-" + unsafeRef.ReplaceAllString(replacement, "_")
}

func git(ctx context.Context, root string, env []string, stdin []byte, args ...string) ([]byte, error) {
	cmd := gitexec.Command(ctx, root, args...)
	cmd.Env = append(cmd.Env, env...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) || errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(errb.String()))
		}
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return out.Bytes(), nil
}

// Create writes plan's edits (old renamed to replacement) as a branch and a
// patch, records the entry and returns it. Nothing is checked out and nothing
// is pushed.
func (c *Changesets) Create(ctx context.Context, plan RepoPlan, old, replacement string) (Entry, error) {
	if old == "" || replacement == "" || old == replacement {
		return Entry{}, fmt.Errorf("estate: cannot rename %q to %q", old, replacement)
	}
	if len(plan.Sites) == 0 {
		return Entry{}, fmt.Errorf("estate: %s has no sites to change", plan.Repo)
	}
	if _, err := git(ctx, plan.Root, nil, nil, "rev-parse", "--git-dir"); err != nil {
		return Entry{}, fmt.Errorf("estate: %s is not a git repository at %s: %w", plan.Repo, plan.Root, err)
	}
	head, err := git(ctx, plan.Root, nil, nil, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return Entry{}, fmt.Errorf("estate: %s has no commit to branch from: %w", plan.Repo, err)
	}
	headSHA := strings.TrimSpace(string(head))
	branch := BranchName(old, replacement)
	if _, err := git(ctx, plan.Root, nil, nil, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
		return Entry{}, fmt.Errorf("estate: %s already has a branch %s; delete or merge it first", plan.Repo, branch)
	}

	byFile := map[string][]int{}
	for _, s := range plan.Sites {
		if !filepath.IsLocal(filepath.FromSlash(s.Path)) {
			return Entry{}, fmt.Errorf("estate: %s: path %q leaves the repository", plan.Repo, s.Path)
		}
		byFile[s.Path] = append(byFile[s.Path], s.Line)
	}
	paths := make([]string, 0, len(byFile))
	for p := range byFile {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	tmp, err := os.MkdirTemp("", "graphlume-changeset-")
	if err != nil {
		return Entry{}, fmt.Errorf("estate: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(tmp, "index")}
	if _, err := git(ctx, plan.Root, env, nil, "read-tree", headSHA); err != nil {
		return Entry{}, fmt.Errorf("estate: %w", err)
	}

	var skipped []string
	files := 0
	sites := 0
	for _, p := range paths {
		szOut, err := git(ctx, plan.Root, nil, nil, "cat-file", "-s", headSHA+":"+p)
		if err != nil {
			skipped = append(skipped, p+": not in the committed tree")
			continue
		}
		size, perr := strconv.ParseInt(strings.TrimSpace(string(szOut)), 10, 64)
		if perr != nil || size > maxFileBytes {
			skipped = append(skipped, p+": over the size limit")
			continue
		}
		src, err := git(ctx, plan.Root, nil, nil, "cat-file", "blob", headSHA+":"+p)
		if err != nil {
			skipped = append(skipped, p+": not in the committed tree")
			continue
		}
		var offsets []int
		lines := byFile[p]
		sort.Ints(lines)
		seen := map[int]bool{}
		for _, ln := range lines {
			if seen[ln] {
				continue
			}
			seen[ln] = true
			at, lerr := edit.Locate(src, ln, old, nil)
			if lerr != nil {
				skipped = append(skipped, fmt.Sprintf("%s:%d: %v", p, ln, lerr))
				continue
			}
			offsets = append(offsets, at...)
			sites++
		}
		if len(offsets) == 0 {
			continue
		}
		after, err := edit.Splice(src, old, replacement, offsets)
		if err != nil {
			skipped = append(skipped, p+": "+err.Error())
			continue
		}
		mode, err := treeMode(ctx, plan.Root, headSHA, p)
		if err != nil {
			skipped = append(skipped, p+": "+err.Error())
			continue
		}
		sha, err := git(ctx, plan.Root, nil, after, "hash-object", "-w", "--stdin")
		if err != nil {
			return Entry{}, fmt.Errorf("estate: %w", err)
		}
		if _, err := git(ctx, plan.Root, env, nil, "update-index", "--cacheinfo",
			mode+","+strings.TrimSpace(string(sha))+","+p); err != nil {
			return Entry{}, fmt.Errorf("estate: %w", err)
		}
		files++
	}
	if files == 0 {
		return Entry{}, fmt.Errorf("estate: %s: no site could be edited safely: %s", plan.Repo, strings.Join(skipped, "; "))
	}
	tree, err := git(ctx, plan.Root, env, nil, "write-tree")
	if err != nil {
		return Entry{}, fmt.Errorf("estate: %w", err)
	}
	msg := fmt.Sprintf("rename %s to %s\n\nWritten by graphlume as a local change set; not pushed.\n", old, replacement)
	commit, err := git(ctx, plan.Root, nil, nil, "-c", "user.name=graphlume", "-c", "user.email=graphlume@localhost",
		"commit-tree", strings.TrimSpace(string(tree)), "-p", headSHA, "-m", msg)
	if err != nil {
		return Entry{}, fmt.Errorf("estate: %w", err)
	}
	commitSHA := strings.TrimSpace(string(commit))
	if _, err := git(ctx, plan.Root, nil, nil, "branch", branch, commitSHA); err != nil {
		return Entry{}, fmt.Errorf("estate: %w", err)
	}
	patch, err := git(ctx, plan.Root, nil, nil, "diff", "--no-color", headSHA, commitSHA)
	if err != nil {
		return Entry{}, fmt.Errorf("estate: %w", err)
	}
	if err := os.MkdirAll(c.dir, 0o750); err != nil {
		return Entry{}, fmt.Errorf("estate: %w", err)
	}
	id := fmt.Sprintf("%s-%s", plan.Repo, commitSHA[:12])
	patchPath := filepath.Join(c.dir, unsafeRef.ReplaceAllString(id, "_")+".patch")
	if err := writeAtomic(patchPath, patch); err != nil {
		return Entry{}, err
	}
	e := Entry{ID: id, Repo: plan.Repo, Root: plan.Root, Branch: branch, Commit: commitSHA, Patch: patchPath,
		Old: old, New: replacement, Files: files, Sites: sites, Created: c.now().UTC(), Skipped: skipped}
	all, err := c.List()
	if err != nil {
		return Entry{}, err
	}
	data, err := json.MarshalIndent(append(all, e), "", "  ")
	if err != nil {
		return Entry{}, fmt.Errorf("estate: %w", err)
	}
	if err := writeAtomic(filepath.Join(c.dir, ledgerName), data); err != nil {
		return Entry{}, err
	}
	return e, nil
}

func treeMode(ctx context.Context, root, rev, path string) (string, error) {
	out, err := git(ctx, root, nil, nil, "ls-tree", rev, "--", path)
	if err != nil {
		return "", err
	}
	f := strings.Fields(string(out))
	if len(f) < 3 || f[1] != "blob" || (f[0] != "100644" && f[0] != "100755") {
		return "", errors.New("not a regular file")
	}
	return f[0], nil
}

func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".graphlume-changeset-")
	if err != nil {
		return fmt.Errorf("estate: %w", err)
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(name)
		return fmt.Errorf("estate: write %s: %w", path, errors.Join(werr, cerr))
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("estate: %w", err)
	}
	return nil
}

// List returns every recorded entry, oldest first. A directory with no ledger
// has none.
func (c *Changesets) List() ([]Entry, error) {
	data, err := os.ReadFile(filepath.Join(c.dir, ledgerName)) //nolint:gosec // G304: GraphLume's own ledger
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("estate: %w", err)
	}
	var all []Entry
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, fmt.Errorf("estate: the change set ledger is unreadable: %w", err)
	}
	return all, nil
}

// Status reports where each recorded branch stands now.
func (c *Changesets) Status(ctx context.Context) ([]Status, error) {
	all, err := c.List()
	if err != nil {
		return nil, err
	}
	out := make([]Status, 0, len(all))
	for _, e := range all {
		st := Status{Entry: e, State: "pending"}
		if _, err := git(ctx, e.Root, nil, nil, "rev-parse", "--verify", "--quiet", "refs/heads/"+e.Branch); err != nil {
			st.State = "discarded"
		} else if _, err := git(ctx, e.Root, nil, nil, "merge-base", "--is-ancestor", e.Commit, "HEAD"); err == nil {
			st.State = "merged"
		}
		out = append(out, st)
	}
	return out, nil
}
