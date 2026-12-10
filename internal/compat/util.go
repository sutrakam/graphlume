package compat

import (
	"cmp"
	"slices"
	"strings"
)

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func sortedInts[V any](m map[int]V) []int {
	keys := make([]int, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// unionKeys is the sorted union of the paths in both maps with the suffix.
func unionKeys(a, b map[string]string, suffix string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range []map[string]string{a, b} {
		for k := range m {
			if strings.HasSuffix(k, suffix) && !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	slices.SortFunc(out, cmp.Compare[string])
	return out
}

func sortSymKeys(ks []symKey) {
	slices.SortFunc(ks, func(a, b symKey) int {
		return cmp.Or(cmp.Compare(a.path, b.path), cmp.Compare(a.fqn, b.fqn), cmp.Compare(string(a.kind), string(b.kind)))
	})
}
