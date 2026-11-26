package slice

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
)

// CachePackInput is what an answer holds, split by how often it changes.
//
// A model provider caches a prompt by its prefix: the longest run of leading
// bytes that matches an earlier request is not paid for again. An answer whose
// repository-wide facts come first, in the same bytes every time, keeps that
// prefix; one that leads with what changed this turn loses it on every call.
// So the layout is fixed: tier 1 (true of the repository until its rules or
// files change), then tier 2 (true until the code changes), then tier 3
// (true of this turn only).
type CachePackInput struct {
	// Tier 1: repository-wide rules and the files not to read. Rendered as
	// "rule: " and "do_not_read: " lines, each list sorted and de-duplicated.
	Rules     []string
	DoNotRead []string

	// Tier 2: lines that describe the code and change only when it does,
	// rendered as given, sorted and de-duplicated.
	Structure []string

	// Tier 3: lines true of this turn only, rendered in the order given and
	// never part of the prefix or its hash.
	Volatile []string
}

// CachePackOutput is the laid-out text.
type CachePackOutput struct {
	// Prefix is tier 1 and tier 2: byte-identical for the same inputs in any
	// order.
	Prefix string `json:"prefix"`
	// VolatileTail is tier 3.
	VolatileTail string `json:"volatile_tail"`
	// FullText is Prefix followed by VolatileTail.
	FullText string `json:"full_text"`
	// PrefixSHA256 is the SHA-256 of Prefix, so a client can tell an
	// unchanged prefix without comparing it.
	PrefixSHA256 string `json:"prefix_sha256"`
}

// sortedUnique trims, drops empty entries and duplicates, and sorts.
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

// PackCacheAligned lays out an answer stable tiers first. Tiers 1 and 2 are
// sorted, so the prefix and its hash do not depend on the order the inputs
// arrived in, nor on any map iteration behind them.
func PackCacheAligned(in CachePackInput) CachePackOutput {
	var p strings.Builder

	rules := sortedUnique(in.Rules)
	deny := sortedUnique(in.DoNotRead)
	if len(rules) > 0 || len(deny) > 0 {
		p.WriteString("<tier1_repo_invariants>\n")
		for _, r := range rules {
			p.WriteString("rule: " + r + "\n")
		}
		for _, d := range deny {
			p.WriteString("do_not_read: " + d + "\n")
		}
		p.WriteString("</tier1_repo_invariants>\n")
	}

	if structure := sortedUnique(in.Structure); len(structure) > 0 {
		p.WriteString("<tier2_structure>\n")
		for _, s := range structure {
			p.WriteString(s + "\n")
		}
		p.WriteString("</tier2_structure>\n")
	}

	prefix := p.String()
	sum := sha256.Sum256([]byte(prefix))

	var v strings.Builder
	for _, line := range in.Volatile {
		if line = strings.TrimSpace(line); line != "" {
			v.WriteString(line + "\n")
		}
	}
	tail := v.String()

	return CachePackOutput{
		Prefix:       prefix,
		VolatileTail: tail,
		FullText:     prefix + tail,
		PrefixSHA256: hex.EncodeToString(sum[:]),
	}
}
