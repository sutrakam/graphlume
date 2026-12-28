package mcp

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	fsx "github.com/sutrakam/graphlume/internal/acquire/fs"
)

// Answer freshness: is what an answer rests on still what is on disk?
//
// An answer is built from the index. When a file the answer uses has changed
// since it was indexed and the check that re-indexes it could not catch up,
// the answer describes code that is no longer there. The check below hashes
// only the files the answer used, inside a fixed budget, and names the ones
// that no longer match, so the answer can open with UNRELIABLE instead of
// presenting old facts as current. It runs from fileStateNotes, the one owner
// of "a file this answer uses changed", and only when the call's edit check
// may not have caught up (indexMayBeBehind).

// The budget of one freshness check.
const (
	answerFreshMaxFiles = 200
	answerFreshMaxBytes = 8 << 20
)

// answerFreshBudget is the time bound of one check. A variable so the tests of
// what a check finds can raise it (TestMain).
var answerFreshBudget = 250 * time.Millisecond

// answerFreshLimits bounds one check. The zero value means the defaults.
type answerFreshLimits struct {
	MaxFiles int
	MaxBytes int64
	Budget   time.Duration
}

func (l answerFreshLimits) withDefaults() answerFreshLimits {
	if l.MaxFiles <= 0 {
		l.MaxFiles = answerFreshMaxFiles
	}
	if l.MaxBytes <= 0 {
		l.MaxBytes = answerFreshMaxBytes
	}
	if l.Budget <= 0 {
		l.Budget = answerFreshBudget
	}
	return l
}

// answerFile is a file an answer used and the content hash the index holds.
type answerFile struct {
	Path string // slash-separated, relative to the project root
	Hash string
}

// answerFreshness is the outcome of one check.
type answerFreshness struct {
	// Stale are the files whose content differs from the index, or that are
	// gone, sorted.
	Stale []string
	// Checked is how many files were hashed.
	Checked int
	// Unchecked is how many were left out because a limit was reached.
	Unchecked int
}

// checkAnswerFreshness hashes the answer's files under root and compares them
// with the index. It stops at the first limit it reaches and counts the files
// it did not look at; a file it never hashed is never called stale.
func checkAnswerFreshness(ctx context.Context, root string, files []answerFile, lim answerFreshLimits) answerFreshness {
	lim = lim.withDefaults()
	var out answerFreshness
	if len(files) == 0 {
		return out
	}
	files = uniqueAnswerFiles(files)
	deadline := time.Now().Add(lim.Budget)
	rt, err := os.OpenRoot(root)
	if err != nil {
		out.Unchecked = len(files)
		return out
	}
	defer func() { _ = rt.Close() }()

	remaining := lim.MaxBytes
	for i, f := range files {
		if i >= lim.MaxFiles || remaining <= 0 || ctx.Err() != nil || time.Now().After(deadline) {
			out.Unchecked = len(files) - i
			break
		}
		fh, err := rt.Open(f.Path)
		if err != nil {
			out.Stale = append(out.Stale, f.Path) // deleted, or no longer a regular path
			out.Checked++
			continue
		}
		b, err := io.ReadAll(io.LimitReader(fh, remaining+1))
		_ = fh.Close() // a read: the bytes are already in hand
		if err != nil || int64(len(b)) > remaining {
			out.Unchecked = len(files) - i
			break
		}
		remaining -= int64(len(b))
		out.Checked++
		if fsx.HashBytes(b) != f.Hash {
			out.Stale = append(out.Stale, f.Path)
		}
	}
	sort.Strings(out.Stale)
	return out
}

func uniqueAnswerFiles(files []answerFile) []answerFile {
	seen := make(map[string]bool, len(files))
	out := make([]answerFile, 0, len(files))
	for _, f := range files {
		if f.Path == "" || seen[f.Path] {
			continue
		}
		seen[f.Path] = true
		out = append(out, f)
	}
	return out
}

// Clause names the stale files for the first line of the answer
// (Response.staleClause), or is "" when none was found stale.
func (a answerFreshness) Clause() string {
	if len(a.Stale) == 0 {
		return ""
	}
	shown, more := a.Stale, ""
	if len(shown) > 5 {
		shown, more = shown[:5], fmt.Sprintf(" and %d more", len(a.Stale)-5)
	}
	return fmt.Sprintf("%d file(s) this answer uses changed on disk since they were indexed and are not "+
		"re-indexed yet: %s%s; ask again once the index has caught up",
		len(a.Stale), strings.Join(shown, ", "), more)
}

// Lead is the whole first line Clause opens, or "" when nothing is stale.
func (a answerFreshness) Lead() string {
	c := a.Clause()
	if c == "" {
		return ""
	}
	return leadUnreliable + " — " + c + "."
}

// Note says how much of the answer's files the check could not look at.
func (a answerFreshness) Note() string {
	if a.Unchecked == 0 {
		return ""
	}
	return fmt.Sprintf("Freshness: %d of %d file(s) this answer uses were not compared with the working tree "+
		"(the check is limited to %d files, %d MB and %d ms).",
		a.Unchecked, a.Checked+a.Unchecked, answerFreshMaxFiles, answerFreshMaxBytes>>20, answerFreshBudget.Milliseconds())
}
