package mcp

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/capability/impact"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// The review view of changes (view=review) answers "what do I read to review
// this change?" in one budgeted answer: the changed symbols with the lines the
// change touched, the code that calls them (flagging a caller the change left
// behind), and the tests that reach them. Every part is something changes
// already computes; this file only orders it, attaches the hunks and bounds it.

const (
	reviewDefaultBudget = 4000
	reviewMinBudget     = 200
	reviewMaxBudget     = 20000

	// reviewMaxHunks and reviewMaxHunkLines bound the lines shown per symbol.
	reviewMaxHunks     = 3
	reviewMaxHunkLines = 12
	reviewMaxLineRunes = 160
)

// changeBudget validates the token budget of changes. Without one the review
// view takes its default and the plain list has none (zero): it is bounded by
// its page and the server's size limit.
func changeBudget(n int, review bool) (int, error) {
	switch {
	case n == 0 && review:
		return reviewDefaultBudget, nil
	case n == 0:
		return 0, nil
	case n < reviewMinBudget || n > reviewMaxBudget:
		return 0, fmt.Errorf("budget %d is out of range; pass %d to %d", n, reviewMinBudget, reviewMaxBudget)
	}
	return n, nil
}

// defaultReviewBase is the merge-base of HEAD and the repository's default
// branch, the revision a pull request would be reviewed against.
func defaultReviewBase(ctx context.Context, root string) (string, bool) {
	for _, cand := range []string{"origin/HEAD", "origin/main", "origin/master", "main", "master"} {
		if rev, err := acquiregit.MergeBase(ctx, root, "HEAD", cand); err == nil && rev != "" {
			return rev, true
		}
	}
	return "", false
}

// reviewHunk is one zero-context hunk of a file's patch.
type reviewHunk struct {
	newStart, newEnd int
	header           string
	lines            []string
}

// declarationChanged reports whether the change touched a symbol's
// declaration: the symbol's file was deleted, or a hunk covers its first line.
// A rename is a fact about the file, not the symbol: a file moved with its
// contents intact leaves every declaration in it as its callers know it.
func declarationChanged(kind acquiregit.ChangeKind, rng registry.SymbolHit, hunks []reviewHunk) bool {
	if kind == acquiregit.ChangeDeleted {
		return true
	}
	if rng.StartLine <= 0 {
		return false
	}
	for _, h := range hunks {
		if h.newStart <= rng.StartLine && h.newEnd >= rng.StartLine {
			return true
		}
	}
	return false
}

// callerVerdict is the row text for a direct caller of a changed symbol, and
// whether it is a BROKEN CALLER: one whose callee's declaration changed, in a
// file the range leaves alone, on an edge exact or high. A medium or low edge
// is a guess at the call, so its caller is listed to verify, never as broken.
func callerVerdict(callee, path string, conf model.Confidence, declChanged, fileChanged bool) (bool, string) {
	why := fmt.Sprintf("calls %s", callee)
	switch {
	case declChanged && !fileChanged && (conf == model.ConfidenceExact || conf == model.ConfidenceHigh):
		return true, fmt.Sprintf("BROKEN CALLER: calls %s, whose declaration changed in this range, and %s is not changed in it",
			callee, path)
	case declChanged && !fileChanged:
		return false, fmt.Sprintf("verify: may call %s (%s edge), whose declaration changed in this range, and %s is not changed in it",
			callee, conf, path)
	case !fileChanged:
		why += "; this file is not changed in the range"
	}
	return false, why
}

// parseReviewPatch groups a `git diff --unified=0` patch into hunks by the
// file's post-change path (the pre-change path for a deletion).
func parseReviewPatch(patch string) map[string][]reviewHunk {
	out := map[string][]reviewHunk{}
	var oldPath, cur string
	var h *reviewHunk
	remOld, remNew := 0, 0
	flush := func() {
		if h != nil && cur != "" {
			out[cur] = append(out[cur], *h)
		}
		h = nil
	}
	for _, line := range strings.Split(patch, "\n") {
		if h != nil && (remOld > 0 || remNew > 0) {
			switch {
			case strings.HasPrefix(line, "-"):
				remOld--
			case strings.HasPrefix(line, "+"):
				remNew--
			case strings.HasPrefix(line, "\\"):
			default:
				flush()
			}
			if h != nil {
				h.lines = append(h.lines, line)
				continue
			}
		}
		switch {
		case strings.HasPrefix(line, "diff --git "):
			flush()
			oldPath, cur = "", ""
		case strings.HasPrefix(line, "--- "):
			flush()
			oldPath = strings.TrimPrefix(strings.TrimPrefix(line, "--- "), "a/")
		case strings.HasPrefix(line, "+++ "):
			p := strings.TrimPrefix(line, "+++ ")
			if p == "/dev/null" {
				cur = oldPath
			} else {
				cur = strings.TrimPrefix(p, "b/")
			}
		case strings.HasPrefix(line, "@@ "):
			flush()
			oc, nc, ns, ok := parseHunkRange(line)
			if !ok {
				continue
			}
			remOld, remNew = oc, nc
			h = &reviewHunk{newStart: ns, newEnd: ns + max(nc, 1) - 1, header: line}
		}
	}
	flush()
	return out
}

// parseHunkRange reads "@@ -a,b +c,d @@" into b, d and c.
func parseHunkRange(line string) (oldCount, newCount, newStart int, ok bool) {
	f := strings.Fields(line)
	if len(f) < 3 || !strings.HasPrefix(f[1], "-") || !strings.HasPrefix(f[2], "+") {
		return 0, 0, 0, false
	}
	count := func(s string) (start, n int, ok bool) {
		a, b, has := strings.Cut(s, ",")
		start, err := strconv.Atoi(a)
		if err != nil {
			return 0, 0, false
		}
		n = 1
		if has {
			if n, err = strconv.Atoi(b); err != nil {
				return 0, 0, false
			}
		}
		return start, n, true
	}
	_, oc, ok1 := count(f[1][1:])
	ns, nc, ok2 := count(f[2][1:])
	return oc, nc, ns, ok1 && ok2
}

// hunkExcerpt renders the hunks of one symbol, bounded in hunks and lines.
func hunkExcerpt(hunks []reviewHunk) string {
	var b strings.Builder
	shown := 0
	for i, h := range hunks {
		if i >= reviewMaxHunks {
			fmt.Fprintf(&b, "... %d more hunk(s)\n", len(hunks)-i)
			break
		}
		b.WriteString(h.header + "\n")
		for j, l := range h.lines {
			if j >= reviewMaxHunkLines {
				fmt.Fprintf(&b, "... %d more line(s)\n", len(h.lines)-j)
				break
			}
			if r := []rune(l); len(r) > reviewMaxLineRunes {
				l = string(r[:reviewMaxLineRunes]) + "..."
			}
			b.WriteString(l + "\n")
		}
		shown++
	}
	return strings.TrimRight(b.String(), "\n")
}

// reviewItems builds the review view's rows in the order a reviewer reads
// them, which is also the order a budget cuts from the end: changed symbols
// with their hunks, then callers (a broken one first), then covering tests.
func (s *Server) reviewItems(ctx context.Context, runID int64, rep impact.DiffReport, head string) ([]Item, []string) {
	var notes []string
	hunks := map[string][]reviewHunk{}
	if patch, err := acquiregit.RangeDiff(ctx, s.headRepo.Root(), rep.BaseRev, head); err != nil {
		notes = append(notes, fmt.Sprintf("The changed lines could not be read (%v), so the changed symbols are listed without them.", err))
	} else {
		hunks = parseReviewPatch(string(patch))
	}

	ids := make([]int64, 0, len(rep.Seeds))
	for _, seed := range rep.Seeds {
		ids = append(ids, seed.ID)
	}
	ranges := map[int64]registry.SymbolHit{}
	if s.deps.Registry != nil {
		if got, err := s.deps.Registry.SymbolsByIDs(ctx, runID, ids); err == nil {
			ranges = got
		}
	}

	changedFile := map[string]bool{}
	for _, f := range rep.ChangedFiles {
		changedFile[strings.TrimPrefix(f, rep.IndexRootPrefix)] = true
	}

	seeds := append([]impact.Seed(nil), rep.Seeds...)
	sort.SliceStable(seeds, func(i, j int) bool {
		ri := len(seeds[i].Report.Direct) + len(seeds[i].Report.Indirect)
		rj := len(seeds[j].Report.Direct) + len(seeds[j].Report.Indirect)
		return ri > rj
	})

	var changed, broken, callers, tests []Item
	seenCaller := map[string]bool{}
	for _, seed := range seeds {
		rng := ranges[seed.ID]
		var mine []reviewHunk
		for _, h := range hunks[rep.IndexRootPrefix+seed.FilePath] {
			if seed.ChangeKind == acquiregit.ChangeDeleted || (rng.StartLine > 0 && h.newStart <= rng.EndLine && h.newEnd >= rng.StartLine) {
				mine = append(mine, h)
			}
		}
		declChanged := declarationChanged(seed.ChangeKind, rng, mine)
		changed = append(changed, Item{
			Kind: "changed", Name: seed.Name, FQN: seed.FQN, Path: seed.FilePath, Line: rng.StartLine,
			Why: fmt.Sprintf("%s in this range; %d direct, %d further", seed.ChangeKind,
				len(seed.Report.Direct), len(seed.Report.Indirect)),
			Excerpt: hunkExcerpt(mine),
		})
		for _, c := range seed.Report.Direct {
			if c.IsTest {
				continue
			}
			key := c.FQN + "\x00" + c.FilePath
			if seenCaller[key] {
				continue
			}
			seenCaller[key] = true
			isBroken, why := callerVerdict(seed.Name, c.FilePath, c.Confidence, declChanged, changedFile[c.FilePath])
			it := Item{Kind: "caller", Name: c.Name, FQN: c.FQN, Path: c.FilePath, Confidence: string(c.Confidence), Why: why}
			if isBroken {
				broken = append(broken, it)
				continue
			}
			callers = append(callers, it)
		}
	}
	for _, im := range rep.Impacted {
		if im.IsTest {
			tests = append(tests, Item{Kind: "test", Name: im.Name, FQN: im.FQN, Path: im.FilePath,
				Confidence: string(im.Confidence), Why: fmt.Sprintf("%d hop(s) from a changed symbol", im.Depth)})
		}
	}
	items := append(changed, broken...)
	items = append(items, callers...)
	return append(items, tests...), notes
}
