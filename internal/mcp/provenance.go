package mcp

// What the index was built from, and what it cannot tell you.
//
// The trap, which another code-graph tool documented after shipping it: a boolean
// named is_stale=false reads as "this answer reflects your working tree". It
// does not. Comparing the build's commit against HEAD says nothing about
// staged, unstaged or untracked files, and an agent that believes otherwise
// will act on an answer describing code the user already changed.
//
// So HeadMatchesBuild is narrowly named — it claims exactly the commit
// comparison and nothing more — and Caveat is ALWAYS populated, including on
// the happy path, because the happy path is where the overclaim happens.

import (
	"fmt"

	"github.com/sutrakam/graphlume/internal/autorun"
	"github.com/sutrakam/graphlume/internal/indexhealth"
)

// Provenance describes the index behind an answer.
type Provenance struct {
	// BuiltAtSHA is the commit the index was built from. Empty when the
	// project is not a git repository.
	BuiltAtSHA string `json:"built_at_sha,omitempty"`

	// HeadSHA is the repository's current HEAD. Empty when unknown.
	HeadSHA string `json:"head_sha,omitempty"`

	// HeadMatchesBuild compares COMMITS ONLY. It is deliberately not called
	// "fresh" or "is_stale".
	HeadMatchesBuild bool `json:"head_matches_build"`

	// AgeSeconds is how long ago the index was built.
	AgeSeconds int64 `json:"age_seconds"`

	// LastResolvedAt is the RFC3339 timestamp when references were resolved.
	LastResolvedAt string `json:"last_resolve_at,omitempty"`

	// ExactShare is the fraction of resolved references proven by a compiler (0.0 to 1.0).
	ExactShare float64 `json:"exact_share,omitempty"`

	// LastAutoIndex is the last background re-index a git hook started, and
	// whether it succeeded. A failed one means the index may be behind the
	// code even when HeadMatchesBuild is true: the hook ran and the update
	// did not land.
	LastAutoIndex *autorun.Run `json:"last_auto_index,omitempty"`

	// IndexHealth is present only when the index is not ready: catching up
	// with recent changes, being built, or stuck. It says how much is left.
	IndexHealth *indexhealth.Health `json:"index_health,omitempty"`

	// ProofSource says where this index's compiler proof came from when it
	// was not computed on this machine (internal/proofsource): the CI run,
	// its workflow and whether the artifact was attested. Absent for proof
	// computed here.
	ProofSource string `json:"proof_source,omitempty"`

	// EditsCheckedAt is when the working tree was last compared with the
	// index, RFC3339, when the server checks edits before answering (serve's
	// default). Absent when it does not, and then Caveat says edits are
	// invisible.
	EditsCheckedAt string `json:"edits_checked_at,omitempty"`

	// RefreshedFiles are files re-indexed just before this answer because
	// they changed since the previous check; RefreshedMore counts any beyond
	// the ones named.
	RefreshedFiles []string `json:"refreshed_files,omitempty"`
	RefreshedMore  int      `json:"refreshed_more,omitempty"`

	// IndexBusy is true when another process was updating the index, so the
	// check was skipped and the latest edits may be missing.
	IndexBusy bool `json:"index_busy,omitempty"`
	// RefreshPending is how many changed files a background re-index still
	// had to do when this answer was given; absent once it is done.
	RefreshPending int `json:"refresh_pending,omitempty"`

	// ChangedOnDisk counts the files on disk that differ from the index
	// (added, edited or deleted since it was last updated, uncommitted edits
	// included), when the server compared them for this answer; ChangedFiles
	// names the first maxDiskChangedListed of them, sorted. Files GraphLume does
	// not index (excluded, or of no language it reads) never count.
	ChangedOnDisk int      `json:"changed_on_disk,omitempty"`
	ChangedFiles  []string `json:"changed_files,omitempty"`

	// Freshness is the index's standing: current (built from HEAD and, when
	// the server compared them, matching the files on disk, uncommitted
	// edits included), stale (built from HEAD, but files on disk differ from
	// it: ChangedOnDisk), behind (built from an ancestor of HEAD, or files
	// are still being re-indexed), diverged (built from a commit HEAD does
	// not descend from, as after a branch switch or rebase) or unknown (a
	// commit is missing or cannot be compared, or the files on disk could
	// not be compared for this answer).
	Freshness string `json:"freshness"`

	// Caveat is always set. It states what the comparison above does not cover.
	Caveat string `json:"caveat"`

	// commitCaveat is the part of Caveat ProvenanceFor wrote from the
	// commit comparison, which applyDisk restates once the files on disk
	// were compared; what applyRefresh put around it stays.
	commitCaveat string

	// staleCaveat is the part of Caveat that names the files changed on disk.
	staleCaveat string
}

// Freshness values.
const (
	FreshnessCurrent  = "current"
	FreshnessStale    = "stale"
	FreshnessBehind   = "behind"
	FreshnessDiverged = "diverged"
	FreshnessUnknown  = "unknown"
)

const uncommittedCaveat = "This compares commits only. Staged, unstaged and untracked changes are " +
	"invisible to the index and are NOT reflected here — a matching commit does not mean the " +
	"working tree matches."

// ProvenanceFor builds the envelope.
//
// An empty headSHA never yields a match: not knowing HEAD and HEAD being equal
// are different states, and collapsing them would report freshness GraphLume
// cannot establish.
func ProvenanceFor(builtAtSHA, headSHA string, ageSeconds int64) *Provenance {
	matches := builtAtSHA != "" && headSHA != "" && builtAtSHA == headSHA

	caveat := uncommittedCaveat
	switch {
	case headSHA == "":
		caveat = "HEAD could not be determined, so index freshness is unknown. " + uncommittedCaveat
	case builtAtSHA == "":
		caveat = "The index recorded no commit, so it cannot be compared against HEAD. " + uncommittedCaveat
	case !matches:
		caveat = fmt.Sprintf(
			"The index was built from %s but HEAD is %s. Results may describe code that has changed; "+
				"run `graphlume index` to reindex. %s",
			shortSHA(builtAtSHA), shortSHA(headSHA), uncommittedCaveat)
	}

	fresh := FreshnessBehind
	switch {
	case headSHA == "" || builtAtSHA == "":
		fresh = FreshnessUnknown
	case matches:
		fresh = FreshnessCurrent
	}

	return &Provenance{
		Freshness:        fresh,
		BuiltAtSHA:       builtAtSHA,
		HeadSHA:          headSHA,
		HeadMatchesBuild: matches,
		AgeSeconds:       ageSeconds,
		Caveat:           caveat,
		commitCaveat:     caveat,
	}
}

func shortSHA(sha string) string {
	if len(sha) > 8 && isHex(sha) {
		return sha[:8]
	}
	return sha
}

// isHex reports a string of hexadecimal digits only, as a commit id is; a
// branch name is never cut.
func isHex(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
			return false
		}
	}
	return s != ""
}
