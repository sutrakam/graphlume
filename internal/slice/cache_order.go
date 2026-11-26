package slice

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// SkeletonEntry is a Tier-2 semi-stable structural item.
type SkeletonEntry struct {
	FilePath  string `json:"file_path"`
	StartLine int    `json:"start_line"`
	Name      string `json:"name"`
	Content   string `json:"content"`
}

// CachePackInput holds the three stability tiers for prompt-cache alignment.
type CachePackInput struct {
	// Tier 1 (Immutable / Repo-Wide)
	Conventions []string
	ArchRules   []string
	DoNotRead   []string

	// Tier 2 (Semi-Stable / Structural)
	Skeletons []SkeletonEntry
	Edges     []string

	// Tier 3 (Volatile / Per-Turn)
	StaleBanner string
	DiffHunks   []string
	UserPrompt  string
}

// CachePackOutput contains the packed text and the SHA-256 digest of the
// immutable+semi-stable prefix (Tier 1 + Tier 2).
type CachePackOutput struct {
	Prefix       string `json:"prefix"`
	VolatileTail string `json:"volatile_tail"`
	FullText     string `json:"full_text"`
	PrefixSHA256 string `json:"prefix_sha256"`
}

func sortedUnique(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// PackCacheAligned produces a deterministic three-tier prompt layout where
// Tier 1 and Tier 2 are byte-identical across runs for identical repo states.
func PackCacheAligned(in CachePackInput) CachePackOutput {
	var p strings.Builder

	// Tier 1: Immutable repo-wide conventions, rules, denylist
	convs := sortedUnique(in.Conventions)
	rules := sortedUnique(in.ArchRules)
	deny := sortedUnique(in.DoNotRead)
	if len(convs) > 0 || len(rules) > 0 || len(deny) > 0 {
		p.WriteString("<tier1_repo_invariants>\n")
		for _, c := range convs {
			p.WriteString("convention: " + c + "\n")
		}
		for _, r := range rules {
			p.WriteString("rule: " + r + "\n")
		}
		for _, d := range deny {
			p.WriteString("do_not_read: " + d + "\n")
		}
		p.WriteString("</tier1_repo_invariants>\n")
	}

	// Tier 2: Semi-stable structural skeletons & edges sorted by (file_path, start_line)
	skels := append([]SkeletonEntry(nil), in.Skeletons...)
	sort.Slice(skels, func(i, j int) bool {
		if skels[i].FilePath != skels[j].FilePath {
			return skels[i].FilePath < skels[j].FilePath
		}
		if skels[i].StartLine != skels[j].StartLine {
			return skels[i].StartLine < skels[j].StartLine
		}
		return skels[i].Name < skels[j].Name
	})
	edges := sortedUnique(in.Edges)
	if len(skels) > 0 || len(edges) > 0 {
		p.WriteString("<tier2_structure>\n")
		for _, sk := range skels {
			fmt.Fprintf(&p, "## %s:%d (%s)\n%s\n", sk.FilePath, sk.StartLine, sk.Name, strings.TrimSpace(sk.Content))
		}
		for _, e := range edges {
			p.WriteString("edge: " + e + "\n")
		}
		p.WriteString("</tier2_structure>\n")
	}

	prefix := p.String()
	sum := sha256.Sum256([]byte(prefix))

	// Tier 3: Volatile per-turn context
	var v strings.Builder
	if in.StaleBanner != "" {
		v.WriteString(strings.TrimSpace(in.StaleBanner) + "\n")
	}
	for _, h := range in.DiffHunks {
		if h = strings.TrimSpace(h); h != "" {
			v.WriteString(h + "\n")
		}
	}
	if in.UserPrompt != "" {
		v.WriteString(in.UserPrompt)
	}
	tail := v.String()

	return CachePackOutput{
		Prefix:       prefix,
		VolatileTail: tail,
		FullText:     prefix + tail,
		PrefixSHA256: hex.EncodeToString(sum[:]),
	}
}
