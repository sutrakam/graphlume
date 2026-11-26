package dx

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/slice"
)

// ScopeBrief describes the pre-coding scoping summary for a given task.
type ScopeBrief struct {
	Summary          string   `json:"summary"`
	RiskTier         string   `json:"risk_tier"` // "normal" | "elevated" | "critical"
	EntryFiles       []string `json:"entry_files"`
	Conventions      []string `json:"conventions"`
	DoNotRead        []string `json:"do_not_read"`
	RecommendedTests []string `json:"recommended_tests"`
}

// ScopeOptions configures scoping parameters.
type ScopeOptions struct {
	Task                string
	CandidateFiles      []string
	RepoConventions     []string
	RiskScore           float64
	TestRecommendations []string
}

// ScopeTask builds a deterministic, bounded pre-coding brief for the specified task.
func ScopeTask(opts ScopeOptions) ScopeBrief {
	riskTier := "normal"
	if opts.RiskScore >= 0.75 {
		riskTier = "critical"
	} else if opts.RiskScore >= 0.4 {
		riskTier = "elevated"
	}

	taskWords := extractTokens(opts.Task)

	var entryFiles []string
	var doNotRead []string

	for _, path := range opts.CandidateFiles {
		cls := slice.ClassifyFile(path, 0, nil)
		if cls.IsNegativeContext() {
			doNotRead = append(doNotRead, fmt.Sprintf("%s (%s)", path, cls.Reason))
			continue
		}

		// Check if file matches any task token
		lowerPath := strings.ToLower(path)
		for _, w := range taskWords {
			if strings.Contains(lowerPath, w) {
				entryFiles = append(entryFiles, path)
				break
			}
		}
	}

	// Deterministic sorting
	sort.Strings(entryFiles)
	sort.Strings(doNotRead)

	tests := append([]string(nil), opts.TestRecommendations...)
	if len(tests) == 0 {
		for _, ef := range entryFiles {
			ext := filepath.Ext(ef)
			base := strings.TrimSuffix(ef, ext)
			if ext == ".go" {
				tests = append(tests, base+"_test.go")
			}
		}
	}
	sort.Strings(tests)

	summary := fmt.Sprintf("Scoping for task: %s (Risk: %s, %d entry files, %d tests)",
		opts.Task, riskTier, len(entryFiles), len(tests))

	return ScopeBrief{
		Summary:          summary,
		RiskTier:         riskTier,
		EntryFiles:       entryFiles,
		Conventions:      opts.RepoConventions,
		DoNotRead:        doNotRead,
		RecommendedTests: tests,
	}
}

func extractTokens(task string) []string {
	words := strings.Fields(strings.ToLower(task))
	var tokens []string
	for _, w := range words {
		w = strings.Trim(w, `",.'():;!?-`)
		if len(w) >= 3 {
			tokens = append(tokens, w)
		}
	}
	return tokens
}
