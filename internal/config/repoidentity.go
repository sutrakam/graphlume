package config

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/go-git/go-billy/v5/osfs"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/storage/filesystem"
	"github.com/go-git/go-git/v5/storage/filesystem/dotgit"
)

// RepoIdentity says which repository a consent to run its build was given
// for. A path alone is not enough: a directory can be deleted and a different
// repository cloned or created at the same path, and the yes given to the
// first must not run the second's build.
//
// RootCommit is the first-parent root of HEAD's history, Origin the origin
// remote's URL in a normalised form (see NormaliseOrigin), and Inode the
// repository root directory's inode. A repository with no commits or no
// origin (a fresh `git init`) is identified by what it has: inode plus path,
// and any later change (a first commit, an origin added) asks again.
//
// Inode is 0 where the system has none to read (Windows): there the identity
// rests on the root commit and origin.
type RepoIdentity struct {
	RootCommit string `yaml:"root_commit,omitempty"`
	Origin     string `yaml:"origin,omitempty"`
	Inode      uint64 `yaml:"inode,omitempty"`
}

// RepoIdentityOf reads the identity of the repository at root. A directory
// that is not a repository, or one GraphLume cannot open, yields an identity
// with only the inode set.
func RepoIdentityOf(root string) RepoIdentity {
	dir := canonicalDir(root)
	if dir == "" {
		return RepoIdentity{}
	}
	id := RepoIdentity{Inode: dirInode(dir)}
	repo, ok := openRepoStorage(dir)
	if !ok {
		return id
	}
	id.Origin = originOf(repo)
	if head, err := storer.ResolveReference(repo, plumbing.HEAD); err == nil {
		id.RootCommit = rootCommit(repo, head.Hash())
	}
	return id
}

// RepoOriginOf is the normalised origin URL of the repository at root, or ""
// when it has none or is not a repository. Unlike RepoIdentityOf it never
// walks the history, so it stays cheap on a long one.
func RepoOriginOf(root string) string {
	dir := canonicalDir(root)
	if dir == "" {
		return ""
	}
	repo, ok := openRepoStorage(dir)
	if !ok {
		return ""
	}
	return originOf(repo)
}

// openRepoStorage opens the object and reference storage of the repository
// containing dir: the nearest .git at or above it, followed through a .git
// file (a linked worktree or submodule) and its commondir.
//
// It reads storage directly rather than through go-git's top-level package,
// because that package links every transport, HTTP and TLS included. This
// package is imported by the hook and by the deps index, which must never
// reach a network client (tests/architecture: TestTheHookStaysLocal,
// TestDepsIndexCannotDownload); an identity needs only refs, the config and
// commits.
func openRepoStorage(dir string) (*filesystem.Storage, bool) {
	dot := findDotGit(dir)
	if dot == "" {
		return nil, false
	}
	fs := osfs.New(dot)
	if b, err := readGitPointer(filepath.Join(dot, "commondir")); err == nil {
		if c := strings.TrimSpace(string(b)); c != "" {
			if !filepath.IsAbs(c) {
				c = filepath.Join(dot, c)
			}
			if fi, err := os.Stat(c); err != nil || !fi.IsDir() { //nolint:gosec // G703: the common directory the repository's own git directory names; only stat'ed
				return nil, false
			}
			return filesystem.NewStorage(dotgit.NewRepositoryFilesystem(fs, osfs.New(c)), cache.NewObjectLRUDefault()), true
		}
	}
	return filesystem.NewStorage(fs, cache.NewObjectLRUDefault()), true
}

// findDotGit is the git directory of the nearest .git at or above dir, or ""
// when there is none. A .git file ("gitdir: <path>") names the directory, a
// relative path counting from the file's own directory.
func findDotGit(dir string) string {
	for {
		p := filepath.Join(dir, ".git")
		if fi, err := os.Stat(p); err == nil {
			if fi.IsDir() {
				return p
			}
			b, err := readGitPointer(p)
			if err != nil {
				return ""
			}
			line, _, _ := strings.Cut(string(b), "\n")
			gd, ok := strings.CutPrefix(line, "gitdir: ")
			if !ok {
				return ""
			}
			gd = strings.TrimSpace(gd)
			if !filepath.IsAbs(gd) {
				gd = filepath.Join(dir, gd)
			}
			if fi, err := os.Stat(gd); err != nil || !fi.IsDir() { //nolint:gosec // G703: the git directory the repository's own .git file names; only stat'ed
				return ""
			}
			return gd
		} else if !os.IsNotExist(err) {
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func originOf(repo *filesystem.Storage) string {
	cfg, err := repo.Config()
	if err != nil {
		return ""
	}
	if rc, ok := cfg.Remotes["origin"]; ok && len(rc.URLs) > 0 {
		return NormaliseOrigin(rc.URLs[0])
	}
	return ""
}

// rootCommits caches the first-parent root per HEAD: a commit's history never
// changes, so the walk runs once per HEAD per process.
var rootCommits sync.Map // plumbing.Hash -> string

// rootCommit follows first parents from head to a commit with none. In a
// shallow clone the walk stops at the boundary, so deepening the clone
// changes the identity and asks again: safe, if occasionally redundant.
func rootCommit(repo *filesystem.Storage, head plumbing.Hash) string {
	if v, ok := rootCommits.Load(head); ok {
		return v.(string)
	}
	h := head
	for {
		c, err := object.GetCommit(repo, h)
		if err != nil || len(c.ParentHashes) == 0 {
			break
		}
		if _, err := object.GetCommit(repo, c.ParentHashes[0]); err != nil {
			break
		}
		h = c.ParentHashes[0]
	}
	s := h.String()
	rootCommits.Store(head, s)
	return s
}

// NormaliseOrigin reduces a remote URL to host/path, so the https and ssh
// spellings of one repository compare equal: the scheme, user, port, a
// trailing ".git" and slashes are dropped, and the host is lower-cased.
func NormaliseOrigin(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	var host, path string
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return s
		}
		host, path = u.Hostname(), u.Path
	} else if at := strings.Index(s, ":"); at > 0 && !strings.ContainsAny(s[:at], `/\`) {
		// scp-like: [user@]host:path
		host, path = s[:at], s[at+1:]
		if i := strings.LastIndex(host, "@"); i >= 0 {
			host = host[i+1:]
		}
	} else {
		// A local path used as a remote.
		path = s
	}
	path = strings.Trim(path, "/")
	path = strings.TrimSuffix(path, ".git")
	path = strings.TrimRight(path, "/")
	if host == "" {
		return path
	}
	return strings.ToLower(host) + "/" + path
}

// String describes the identity for messages.
func (id RepoIdentity) String() string {
	var parts []string
	if id.RootCommit != "" {
		parts = append(parts, "root commit "+shortHash(id.RootCommit))
	}
	if id.Origin != "" {
		parts = append(parts, "origin "+id.Origin)
	}
	if id.Inode != 0 {
		parts = append(parts, fmt.Sprintf("inode %d", id.Inode))
	}
	if len(parts) == 0 {
		return "no identity"
	}
	return strings.Join(parts, ", ")
}

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

// NewRepoBuild is the consent to run the build of the repository at root for
// langs, carrying that repository's identity as it is now.
func NewRepoBuild(root string, langs ...string) RepoBuild {
	id := RepoIdentityOf(root)
	return RepoBuild{Path: root, Languages: langs, Identity: &id}
}

// errNoIdentity marks a consent recorded before identities were kept.
var errNoIdentity = errors.New("recorded without a repository identity (by an older GraphLume)")

// identityMismatch says why a recorded identity does not match the
// repository now at the path, or nil when it does.
func identityMismatch(recorded *RepoIdentity, now RepoIdentity) error {
	if recorded == nil {
		return errNoIdentity
	}
	if *recorded == now {
		return nil
	}
	var diff []string
	if recorded.RootCommit != now.RootCommit {
		diff = append(diff, "root commit")
	}
	if recorded.Origin != now.Origin {
		diff = append(diff, "origin")
	}
	if recorded.Inode != now.Inode {
		diff = append(diff, "directory inode")
	}
	return fmt.Errorf("the repository at this path is not the one agreed to (%s changed: was %s, now %s)",
		strings.Join(diff, ", "), recorded, now)
}

// RepoBuildConsentProblems lists, per language, the consents recorded for
// cfg.RepoRoot's path that no longer apply because the repository there is
// not the one agreed to, or because the consent carries no identity. A
// language with any consent that still applies is not listed. GraphLume asks
// again for these (and refuses them in a run that cannot ask).
func (c Config) RepoBuildConsentProblems() []string {
	root := canonicalDir(c.RepoRoot)
	if root == "" {
		return nil
	}
	var now *RepoIdentity
	bad := map[string]error{}
	var order []string
	for _, rb := range c.IndexerRepoBuilds {
		if canonicalDir(rb.Path) != root {
			continue
		}
		if now == nil {
			id := RepoIdentityOf(root)
			now = &id
		}
		err := identityMismatch(rb.Identity, *now)
		for _, l := range rb.Languages {
			l = strings.ToLower(strings.TrimSpace(l))
			if l == "" {
				continue
			}
			if err == nil {
				bad[l] = nil
				continue
			}
			if prev, seen := bad[l]; seen && prev == nil {
				continue
			}
			if _, seen := bad[l]; !seen {
				order = append(order, l)
			}
			bad[l] = err
		}
	}
	var out []string
	for _, l := range order {
		if err := bad[l]; err != nil {
			out = append(out, l+": "+err.Error())
		}
	}
	return out
}

// readGitPointer reads a small git pointer file (a ".git" file or
// "commondir"): a regular file only, and at most 4 KiB, since a path line is
// all either holds.
func readGitPointer(path string) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // G304: a git pointer file under the repository being identified
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", path)
	}
	return io.ReadAll(io.LimitReader(f, 4<<10))
}
