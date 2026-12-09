package config

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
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
	repo, err := gogit.PlainOpenWithOptions(dir, &gogit.PlainOpenOptions{DetectDotGit: true, EnableDotGitCommonDir: true})
	if err != nil {
		return id
	}
	id.Origin = originOf(repo)
	if head, err := repo.Head(); err == nil {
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
	repo, err := gogit.PlainOpenWithOptions(dir, &gogit.PlainOpenOptions{DetectDotGit: true, EnableDotGitCommonDir: true})
	if err != nil {
		return ""
	}
	return originOf(repo)
}

func originOf(repo *gogit.Repository) string {
	if rc, err := repo.Remote("origin"); err == nil {
		if urls := rc.Config().URLs; len(urls) > 0 {
			return NormaliseOrigin(urls[0])
		}
	}
	return ""
}

// rootCommits caches the first-parent root per HEAD: a commit's history never
// changes, so the walk runs once per HEAD per process.
var rootCommits sync.Map // plumbing.Hash -> string

// rootCommit follows first parents from head to a commit with none. In a
// shallow clone the walk stops at the boundary, so deepening the clone
// changes the identity and asks again: safe, if occasionally redundant.
func rootCommit(repo *gogit.Repository, head plumbing.Hash) string {
	if v, ok := rootCommits.Load(head); ok {
		return v.(string)
	}
	h := head
	for {
		c, err := repo.CommitObject(h)
		if err != nil || len(c.ParentHashes) == 0 {
			break
		}
		if _, err := repo.CommitObject(c.ParentHashes[0]); err != nil {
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
