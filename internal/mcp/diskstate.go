package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Does the index match the files on disk?
//
// "current" used to mean "built from HEAD": the commit comparison. An agent
// reads it as "this answer describes the code I am looking at", and between
// an edit and the next re-index it did not (an edit inside the edit check's
// throttle, or any edit with --check-edits=false). So "current" now also
// requires that the files on disk match the index, uncommitted edits
// included, and an answer from an index that does not match says "stale" and
// names the files that differ.
//
// The comparison is the DiskComparer's (internal/cli): the whole tree is
// walked only when something may have changed, which a stat of the files the
// last walk saw tells in about a millisecond on a few hundred files, and the
// edit check's own walk serves as the comparison when it just ran.

// DiskComparer compares the files on disk with the committed index.
type DiskComparer interface {
	// DiskState says which files on disk differ from the index now. walk
	// false never walks the tree: a call that must answer at once is told
	// "not compared" when a stat shows that something may have changed.
	DiskState(ctx context.Context, walk bool) DiskState
}

// DiskState is what one comparison of the files on disk with the index found.
type DiskState struct {
	// Compared is true when the comparison was made (or a stat of every file
	// it saw confirmed it still holds). False leaves the answer unable to
	// claim it matches the files on disk.
	Compared bool
	// Changed are the files on disk that differ from the index, sorted:
	// added, edited or deleted, staged or not. Files GraphLume does not
	// index never count.
	Changed []string
	// At is when the files were last seen to be in this state.
	At time.Time
	// Why says why no comparison was made, when Compared is false.
	Why string
}

type diskKey struct{}

func withDisk(ctx context.Context, d DiskState) context.Context {
	return context.WithValue(ctx, diskKey{}, d)
}

func diskFrom(ctx context.Context) (DiskState, bool) {
	d, ok := ctx.Value(diskKey{}).(DiskState)
	return d, ok
}

// maxDiskChangedListed bounds the files an answer names as differing from the
// index; the count says how many more.
const maxDiskChangedListed = 10

// changedList names files, at most maxDiskChangedListed of them, with how many
// more there are: "a.go, b.go and 3 more".
func changedList(files []string) string {
	shown, more := files, ""
	if len(shown) > maxDiskChangedListed {
		shown, more = shown[:maxDiskChangedListed], fmt.Sprintf(" and %d more", len(files)-maxDiskChangedListed)
	}
	return strings.Join(singleLineAll(shown), ", ") + more
}

// applyDisk writes what the comparison found into the provenance block.
// It runs after applyRefresh, and decides the freshness: current when the
// files on disk match the index, stale (with the files named) when they do
// not, unknown when they could not be compared. The commit comparison stays
// in HeadMatchesBuild and the caveat: an index whose files match HEAD's
// describes HEAD's code even when it was last stamped at an earlier commit,
// and one built at HEAD does not describe edits made since.
func applyDisk(p *Provenance, d DiskState) {
	if !d.Compared {
		if p.Freshness == FreshnessCurrent {
			p.Freshness = FreshnessUnknown
		}
		why := d.Why
		if why == "" {
			why = "the comparison did not run"
		}
		p.Caveat = "The files on disk were not compared with the index for this answer (" + why +
			"), so edits not yet indexed may be missing from it. " + p.Caveat
		return
	}
	if len(d.Changed) == 0 {
		p.Freshness = FreshnessCurrent
		// The commit comparison's caveat ("uncommitted changes are
		// invisible", "results may describe code that has changed") is
		// answered: they were compared, and nothing differs. What the edit
		// check said around it (busy, held, failed) stays.
		p.Caveat = restateCommitCaveat(p, diskMatchesCaveat+commitNote(p))
		return
	}
	n := len(d.Changed)
	p.ChangedOnDisk = n
	p.ChangedFiles = append([]string(nil), d.Changed[:min(n, maxDiskChangedListed)]...)
	p.Freshness = FreshnessStale
	rest := restateCommitCaveat(p, strings.TrimSpace(commitNote(p)))
	if strings.HasPrefix(rest, editsSavedPrefix) {
		// "Edits saved up to T are in this answer" is not so for the files
		// named here.
		rest = strings.TrimSpace(commitNote(p))
	}
	p.staleCaveat = staleCaveat(d)
	p.Caveat = strings.TrimSpace(p.staleCaveat + " " + rest)
}

// restateCommitCaveat replaces the commit comparison's part of the caveat
// with with; a caveat the edit check rewrote whole is left as it is.
func restateCommitCaveat(p *Provenance, with string) string {
	if p.commitCaveat == "" || !strings.Contains(p.Caveat, p.commitCaveat) {
		return p.Caveat
	}
	return strings.TrimSpace(strings.Replace(p.Caveat, p.commitCaveat, with, 1))
}

// commitNote says, when the index was last stamped at a commit other than
// HEAD, which two they are; "" otherwise.
func commitNote(p *Provenance) string {
	if p.BuiltAtSHA == "" || p.HeadSHA == "" || p.BuiltAtSHA == p.HeadSHA {
		return ""
	}
	return fmt.Sprintf(" The index was last stamped at commit %s; HEAD is %s.", shortSHA(p.BuiltAtSHA), shortSHA(p.HeadSHA))
}

// diskMatchesCaveat carries no time, so the same tree gives the same answer
// byte for byte (handoff's promise); the comparison ran for this answer.
const diskMatchesCaveat = "The files on disk match the index for this answer, uncommitted edits included; " +
	"unsaved editor buffers are not."

// staleCaveat names the files that differ, so the reader knows which parts of
// the answer to doubt.
func staleCaveat(d DiskState) string {
	n := len(d.Changed)
	noun, them, their, they := "files on disk differ", "them", "their", "they are"
	if n == 1 {
		noun, them, their, they = "file on disk differs", "it", "its", "it is"
	}
	return fmt.Sprintf("%d %s from the index (changed since it was last updated, uncommitted edits included): %s; "+
		"what this answer shows of %s is %s indexed version. Ask again once %s re-indexed, or run `graphlume index`.",
		n, noun, changedList(d.Changed), them, their, they)
}

// diskStaleAmong is the files among paths that differ from the index, as
// the call's comparison found them; nil when it found none or none ran.
func diskStaleAmong(ctx context.Context, paths []string) []string {
	d, ok := diskFrom(ctx)
	if !ok || !d.Compared || len(d.Changed) == 0 {
		return nil
	}
	changed := make(map[string]bool, len(d.Changed))
	for _, p := range d.Changed {
		changed[p] = true
	}
	var out []string
	for _, p := range paths {
		if changed[p] {
			out = append(out, p)
		}
	}
	return out
}
