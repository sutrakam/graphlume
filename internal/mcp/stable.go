package mcp

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sutrakam/graphlume/internal/capability/hotspots"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/slice"
)

// StableContext is the part of an answer that holds until the repository's
// files or history change: the files not to read, and the change hotspots
// among the files the answer is about. It is laid out by
// slice.PackCacheAligned, sorted, so its text and PrefixSHA256 are the same
// bytes on every call against the same index whatever order the lookups
// returned; a client that caches it can compare the hash instead of the text.
type StableContext struct {
	// DoNotRead are files not to open in full, each with why: generated,
	// vendored, lock or oversized. Sorted by path, at most
	// stableDoNotReadLimit of them; DoNotReadTotal says how many there are.
	DoNotRead      []string `json:"do_not_read"`
	DoNotReadTotal int      `json:"do_not_read_total"`
	// Hotspots are advisories for the files this answer names that rank
	// among the repository's change hotspots (capability/hotspots).
	Hotspots []string `json:"hotspots,omitempty"`
	// PrefixSHA256 is the SHA-256 of Text.
	PrefixSHA256 string `json:"prefix_sha256"`
	// Text is the block as rendered.
	Text string `json:"text"`
}

const (
	// stableDoNotReadLimit bounds the do_not_read lines an answer carries.
	stableDoNotReadLimit = 20
	// hotspotAdvisoryWindow is how many recent commits an advisory reads:
	// fewer than the hotspots tool's default, since it rides on another
	// answer.
	hotspotAdvisoryWindow = 200
	// hotspotAdvisoryRank is how far down the repository's ranking a file
	// may be and still be called a hotspot.
	hotspotAdvisoryRank = hotspots.DefaultLimit
)

// newStableContext lays the block out. Nil when there is nothing in it.
func newStableContext(dnr []slice.FileClassification, total int, advisories []string) *StableContext {
	if total == 0 && len(advisories) == 0 {
		return nil
	}
	sc := &StableContext{DoNotRead: make([]string, 0, len(dnr)), DoNotReadTotal: total, Hotspots: advisories}
	for _, c := range dnr {
		sc.DoNotRead = append(sc.DoNotRead, singleLine(c.String()))
	}
	advisories = singleLineAll(advisories)
	sc.Hotspots = advisories
	in := slice.CachePackInput{DoNotRead: sc.DoNotRead, Structure: advisories}
	if total > len(dnr) {
		in.Rules = append(in.Rules, fmt.Sprintf("%d more file(s) not to read are not listed", total-len(dnr)))
	}
	out := slice.PackCacheAligned(in)
	sc.Text, sc.PrefixSHA256 = out.Prefix, out.PrefixSHA256
	return sc
}

// render is the block as it appears in an answer's text. held are the lines
// of it this conversation was already sent (sessionLedger.deliverStable):
// they are counted, not repeated. The hash is of the whole block either way.
func (sc *StableContext) render(held map[string]bool) string {
	if sc == nil || sc.Text == "" {
		return ""
	}
	head := "stable_context: prefix_sha256=" + sc.PrefixSHA256
	if len(held) == 0 {
		return head + "\n" + sc.Text
	}
	var b strings.Builder
	open, n := "", 0
	for _, ln := range strings.Split(strings.TrimSuffix(sc.Text, "\n"), "\n") {
		switch {
		case strings.HasPrefix(ln, "</"):
			// A tier with nothing new in it is not opened, so not closed.
			if open == "" {
				b.WriteString(ln + "\n")
			}
			open = ""
		case strings.HasPrefix(ln, "<"):
			open = ln
		case held[ln]:
			n++
		default:
			if open != "" {
				b.WriteString(open + "\n")
				open = ""
			}
			b.WriteString(ln + "\n")
		}
	}
	return head + "\n" + b.String() + stableHeldLine(n)
}

// stableHeldLine says what the block left out and how to get it back: an
// agent whose conversation was compacted no longer holds the earlier copy.
func stableHeldLine(n int) string {
	return fmt.Sprintf("stable_context_held: %d line(s) of this block were sent earlier in this session and still hold; "+
		"they are not repeated (fresh: true resends them)\n", n)
}

// stableLines are the statements of a block: its lines without the tier tags.
func stableLines(sc *StableContext) []string {
	if sc == nil {
		return nil
	}
	var out []string
	for _, ln := range strings.Split(sc.Text, "\n") {
		if ln != "" && !strings.HasPrefix(ln, "<") {
			out = append(out, ln)
		}
	}
	return out
}

// stableCache keeps the repository-wide do_not_read files per index state,
// so a context call does not re-read every file row. Only the negatives are
// kept, not the file list. Bounded: it holds at
// most stableCacheSize states and evicts the oldest.
type stableCache struct {
	mu      sync.Mutex
	order   []string
	entries map[string][]slice.FileInfo
}

const stableCacheSize = 4

func (c *stableCache) get(key string, build func() ([]slice.FileInfo, error)) ([]slice.FileInfo, error) {
	if key == "" {
		return build()
	}
	c.mu.Lock()
	if v, ok := c.entries[key]; ok {
		c.mu.Unlock()
		return v, nil
	}
	c.mu.Unlock()
	v, err := build()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string][]slice.FileInfo{}
	}
	if _, ok := c.entries[key]; !ok {
		c.order = append(c.order, key)
	}
	c.entries[key] = v
	for len(c.order) > stableCacheSize {
		delete(c.entries, c.order[0])
		c.order = c.order[1:]
	}
	return v, nil
}

// doNotRead classifies the run's indexed files by path and size, and the
// focus files (the ones this answer names) by their first bytes too, and
// returns the negatives sorted by path with the total.
func (s *Server) doNotRead(ctx context.Context, runID int64, focus []string) ([]slice.FileClassification, int, error) {
	key := ""
	if fp, err := s.deps.Registry.CatalogueFingerprint(ctx, runID); err == nil {
		key = fmt.Sprintf("%d|%v", runID, fp)
	}
	repo, err := s.stable.get(key, func() ([]slice.FileInfo, error) {
		files, err := s.deps.Registry.Files(ctx, runID)
		if err != nil {
			return nil, err
		}
		all := make([]slice.FileInfo, 0, len(files))
		for _, f := range files {
			all = append(all, slice.FileInfo{Path: f.Path, Size: f.SizeBytes})
		}
		neg, _ := slice.DoNotRead(all, 0)
		out := make([]slice.FileInfo, 0, len(neg))
		for _, c := range neg {
			out = append(out, slice.FileInfo{Path: c.FilePath, Size: c.ByteSize})
		}
		return out, nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("read the index's files: %w", err)
	}
	infos := append([]slice.FileInfo(nil), repo...)
	if root := s.deps.Config.RepoRoot; root != "" {
		seen := map[string]bool{}
		for _, p := range focus {
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			if head, size, err := security.ReadHeadContained(root, p, 512); err == nil {
				infos = append(infos, slice.FileInfo{Path: p, Size: size, Head: head})
			}
		}
	}
	// Under a path scope the list and its total are of the files the caller
	// may read: the rest are not named, and not counted.
	infos = keepIn(s.deps.PathScope, infos, func(f slice.FileInfo) string { return f.Path })
	shown, total := slice.DoNotRead(infos, stableDoNotReadLimit)
	return shown, total, nil
}

// hotspotAdvisories names the files among paths that rank in the
// repository's top change hotspots, with what they change together with, and
// returns those files too. Both sorted by path. The note, when not empty, says
// why there are none to give.
//
// The ranking comes from the cache (see hotspotCache); wait bounds how long
// to wait for one not yet computed, and zero waits for it.
func (s *Server) hotspotAdvisories(ctx context.Context, runID int64, paths []string, wait time.Duration) ([]string, []string, string) {
	if len(paths) == 0 {
		return nil, nil, ""
	}
	if s.deps.History == nil {
		return nil, nil, "No commit history is available, so no hotspot advisory was computed."
	}
	rep, ready, err := s.rankHotspots(ctx, runID, wait)
	if err != nil {
		return nil, nil, fmt.Sprintf("Hotspot advisories are unresolved: %v.", err)
	}
	if !ready {
		return nil, nil, fmt.Sprintf("Hotspot advisories are still being computed from the commit history and are left out "+
			"of this answer, which did not wait more than %v for them; a later call at the same HEAD carries them.", wait)
	}
	want := make(map[string]bool, len(paths))
	for _, p := range paths {
		want[p] = true
	}
	// Under a path scope a hotspot outside it is not named, nor ranked
	// against: the rank would count files the caller may not read.
	scope := s.deps.PathScope
	var out, files []string
	for i, h := range rep.Hotspots {
		if !want[h.Path] || !inPathScope(scope, h.Path) {
			continue
		}
		files = append(files, h.Path)
		line := fmt.Sprintf("hotspot: %s changed in %d of the last %d commit(s), rank %d of the top %d",
			h.Path, h.Commits, rep.CommitsRead, i+1, len(rep.Hotspots))
		if len(scope) > 0 {
			line = fmt.Sprintf("hotspot: %s changed in %d of the last %d commit(s)", h.Path, h.Commits, rep.CommitsRead)
		}
		if len(h.ChangesWith) > 0 {
			var with []string
			for _, p := range h.ChangesWith {
				if inPathScope(scope, p.Path) {
					with = append(with, path.Base(p.Path))
				}
			}
			if len(with) > 0 {
				line += "; changes with " + strings.Join(with, ", ")
			}
		}
		out = append(out, line)
	}
	sort.Strings(out)
	sort.Strings(files)
	return out, files, ""
}
