// Package sharedstore keeps the indexes one machine has already built for a
// repository where every checkout of it can reuse them.
//
// A repository's worktrees, and its clones with the same origin, share one
// store under ~/.graphlume/stores/<key>/. It holds one immutable committed
// index per (commit, settings hash). A checkout keeps its own writable
// .graphlume/index.db: a new one is seeded from the committed index of HEAD,
// or of its nearest ancestor, or from the live index of another worktree when
// that is nearer, and is updated from there as usual. The checkout's .graphlume/store.json says which store it uses.
//
// An index is only ever seeded from if this machine stamped it
// (store/stamp.go), and the copy gets a stamp of its own. A store directory
// another user owns, or one others can write, is refused.
package sharedstore

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/sutrakam/graphlume/internal/config"
)

// keyDomain separates the store key's hash from any other use of the same
// identity.
const keyDomain = "graphlume shared store v1\x00"

// ErrNoStore is Key's (and Open's) answer for a directory that has no store:
// not a git repository, or one with no commit and no origin. It is not a
// failure, only a project the store does not serve.
var ErrNoStore = errors.New("no shared store")

// repoIdentityOf reads the full identity, root commit included; a test
// counts the calls.
var repoIdentityOf = config.RepoIdentityOf

// Key is the store directory name for the repository at root: a hash of its
// normalised origin URL, so the https and ssh spellings of one remote share
// a store, or of its root commit when it has no origin. A directory that is
// not a repository, or a repository with no commit and no origin, has none
// (ErrNoStore). The history is walked to the root commit only when there is
// no origin: the walk costs seconds on a long history, and Key runs on every
// refresh.
func Key(root string) (string, error) {
	var ident string
	if origin := config.RepoOriginOf(root); origin != "" {
		ident = "origin:" + origin
	} else if id := repoIdentityOf(root); id.Origin != "" {
		ident = "origin:" + id.Origin
	} else if id.RootCommit != "" {
		ident = "root:" + id.RootCommit
	} else {
		return "", fmt.Errorf("%w: %s is not a git repository with an origin or a commit", ErrNoStore, root)
	}
	sum := sha256.Sum256([]byte(keyDomain + ident))
	return hex.EncodeToString(sum[:16]), nil
}

// SettingsHash is the part of a committed index's name that says which
// settings built it: the hash of everything that changes what an index holds
// (the project's .graphlume.yml, the workspace scope, the extractor and
// schema versions), so a checkout whose settings differ never seeds from it.
func SettingsHash(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		_, _ = fmt.Fprintf(h, "%d:%s\x00", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}
