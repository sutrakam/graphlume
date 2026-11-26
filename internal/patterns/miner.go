package patterns

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// Convention represents a dominant coding idiom mined from the repository.
type Convention struct {
	ScopePath    string  `json:"scope_path"`
	Category     string  `json:"category"` // "error_wrap" | "logger" | "http_router" | "test_assert" | "db_tx"
	PatternKey   string  `json:"pattern_key"`
	SampleCount  int     `json:"sample_count"`
	DominancePct float64 `json:"dominance_pct"`
	ExampleRef   string  `json:"example_ref"`
}

type patternSpec struct {
	category string
	key      string
	needle   string
}

var knownIdioms = []patternSpec{
	{category: "error_wrap", key: `fmt.Errorf("%w")`, needle: `fmt.Errorf(`},
	{category: "error_wrap", key: `errors.Wrap`, needle: `errors.Wrap(`},
	{category: "logger", key: `slog`, needle: `slog.`},
	{category: "logger", key: `zap`, needle: `zap.`},
	{category: "test_assert", key: `t.Fatalf`, needle: `t.Fatalf(`},
	{category: "test_assert", key: `require.`, needle: `require.`},
	{category: "db_tx", key: `BeginTx`, needle: `BeginTx(`},
}

// MineConventions counts idiom frequencies across files and returns only those
// with dominance_pct >= 65.0 and sample_count >= 5.
func MineConventions(scopePath string, files map[string]string) []Convention {
	if scopePath == "" {
		scopePath = "."
	}
	type stat struct {
		count   int
		example string
	}
	counts := make(map[string]map[string]*stat) // category -> patternKey -> stat
	catTotals := make(map[string]int)

	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	for _, p := range paths {
		norm := filepath.ToSlash(p)
		lines := strings.Split(files[p], "\n")
		for idx, ln := range lines {
			for _, id := range knownIdioms {
				if strings.Contains(ln, id.needle) {
					catTotals[id.category]++
					m := counts[id.category]
					if m == nil {
						m = make(map[string]*stat)
						counts[id.category] = m
					}
					st := m[id.key]
					if st == nil {
						st = &stat{example: fmt.Sprintf("%s:%d", norm, idx+1)}
						m[id.key] = st
					}
					st.count++
				}
			}
		}
	}

	var out []Convention
	for cat, m := range counts {
		tot := catTotals[cat]
		if tot == 0 {
			continue
		}
		for key, st := range m {
			pct := float64(st.count) * 100.0 / float64(tot)
			if st.count >= 5 && pct >= 65.0 {
				out = append(out, Convention{
					ScopePath:    scopePath,
					Category:     cat,
					PatternKey:   key,
					SampleCount:  st.count,
					DominancePct: pct,
					ExampleRef:   st.example,
				})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Category != out[j].Category {
			return out[i].Category < out[j].Category
		}
		return out[i].PatternKey < out[j].PatternKey
	})
	return out
}
