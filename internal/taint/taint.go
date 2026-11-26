package taint

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Rule defines a taint source-to-sink policy.
type Rule struct {
	ID         string   `json:"id"`
	Severity   string   `json:"severity"` // "critical" | "high" | "medium"
	Sources    []string `json:"sources"`
	Sanitizers []string `json:"sanitizers"`
	Sinks      []string `json:"sinks"`
}

// DefaultRules returns built-in security taint rules.
func DefaultRules() []Rule {
	return []Rule{
		{
			ID:         "sql-injection",
			Severity:   "critical",
			Sources:    []string{"Handler", "Controller", "Request", "ServeHTTP", "Input"},
			Sanitizers: []string{"Sanitize", "Escape", "Validate", "Parameterized", "Bind"},
			Sinks:      []string{"ExecSQL", "RawQuery", "QueryRaw", "ExecuteSQL"},
		},
		{
			ID:         "cmd-injection",
			Severity:   "critical",
			Sources:    []string{"Handler", "Controller", "Request", "ServeHTTP"},
			Sanitizers: []string{"Sanitize", "Validate", "Allowlist"},
			Sinks:      []string{"ExecCommand", "ShellExec", "RunShell"},
		},
		{
			ID:         "pii-log",
			Severity:   "high",
			Sources:    []string{"Token", "Password", "Secret", "Credential"},
			Sanitizers: []string{"Redact", "Mask", "Hash"},
			Sinks:      []string{"LogInfo", "LogError", "PrintLog"},
		},
	}
}

// FlowStep is one hop along a tainted call path.
type FlowStep struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Symbol string `json:"symbol"`
	Kind   string `json:"kind"` // "source" | "propagate" | "sink"
}

// Finding is a detected source-to-sink path without an intervening sanitizer.
type Finding struct {
	RuleID     string     `json:"rule_id"`
	Severity   string     `json:"severity"`
	Confidence string     `json:"confidence"`
	Path       []FlowStep `json:"path"`
	Summary    string     `json:"summary"`
}

// Options bounds the inter-procedural taint solver.
type Options struct {
	MaxCallDepth     int
	MaxVisitedStates int
}

// Report holds taint findings and explicit blindspots where caps were hit.
type Report struct {
	Findings      []Finding `json:"findings"`
	Blindspots    []string  `json:"blindspots,omitempty"`
	VisitedStates int       `json:"visited_states"`
}

func matchesAny(name string, patterns []string) bool {
	low := strings.ToLower(name)
	for _, p := range patterns {
		if strings.Contains(low, strings.ToLower(p)) {
			return true
		}
	}
	return false
}

func minConf(a, b model.Confidence) model.Confidence {
	rank := map[model.Confidence]int{
		model.ConfidenceLow:    0,
		model.ConfidenceMedium: 1,
		model.ConfidenceHigh:   2,
		model.ConfidenceExact:  3,
	}
	if rank[a] <= rank[b] {
		return a
	}
	return b
}

// Analyze runs a bounded worklist taint analysis over the symbol/edge graph.
func Analyze(ctx context.Context, symbols []model.Symbol, edges []model.Edge, filePath map[int64]string, rules []Rule, opts Options) Report {
	if opts.MaxCallDepth <= 0 {
		opts.MaxCallDepth = 8
	}
	if opts.MaxVisitedStates <= 0 {
		opts.MaxVisitedStates = 10000
	}
	if len(rules) == 0 {
		rules = DefaultRules()
	}

	symByID := make(map[int64]model.Symbol, len(symbols))
	for _, s := range symbols {
		symByID[s.ID] = s
	}
	adj := make(map[int64][]model.Edge)
	for _, e := range edges {
		adj[e.SrcID] = append(adj[e.SrcID], e)
	}

	var rep Report
	var depthCapHits int
	type workItem struct {
		id   int64
		path []FlowStep
		conf model.Confidence
	}

	for _, rule := range rules {
		for _, s := range symbols {
			if ctx.Err() != nil {
				rep.Blindspots = append(rep.Blindspots, "taint_check: context cancelled before completion")
				return rep
			}
			if !matchesAny(s.Name, rule.Sources) || matchesAny(s.Name, rule.Sanitizers) {
				continue
			}

			visited := make(map[int64]bool)
			q := []workItem{{
				id: s.ID,
				path: []FlowStep{{
					File:   filepath.ToSlash(filePath[s.FileID]),
					Line:   s.Range.Start.Line,
					Symbol: s.Name,
					Kind:   "source",
				}},
				conf: model.ConfidenceExact,
			}}
			visited[s.ID] = true

			for len(q) > 0 {
				if rep.VisitedStates >= opts.MaxVisitedStates {
					rep.Blindspots = append(rep.Blindspots, fmt.Sprintf("taint_check (%s): hit max_visited_states=%d; remaining paths unverified", rule.ID, opts.MaxVisitedStates))
					return rep
				}
				cur := q[0]
				q = q[1:]
				rep.VisitedStates++

				if len(cur.path)-1 >= opts.MaxCallDepth {
					depthCapHits++
					if depthCapHits <= 5 {
						rep.Blindspots = append(rep.Blindspots, fmt.Sprintf("taint_check (%s): depth cap %d reached at %s", rule.ID, opts.MaxCallDepth, cur.path[len(cur.path)-1].Symbol))
					}
					continue
				}

				for _, e := range adj[cur.id] {
					dst, ok := symByID[e.DstID]
					if !ok {
						continue
					}
					if matchesAny(dst.Name, rule.Sanitizers) {
						continue
					}
					nextConf := minConf(cur.conf, e.Confidence)
					if nextConf == "" {
						nextConf = model.ConfidenceLow
					}
					step := FlowStep{
						File:   filepath.ToSlash(filePath[dst.FileID]),
						Line:   dst.Range.Start.Line,
						Symbol: dst.Name,
						Kind:   "propagate",
					}
					if matchesAny(dst.Name, rule.Sinks) {
						step.Kind = "sink"
						p := append(append([]FlowStep(nil), cur.path...), step)
						rep.Findings = append(rep.Findings, Finding{
							RuleID:     rule.ID,
							Severity:   rule.Severity,
							Confidence: string(nextConf),
							Path:       p,
							Summary:    fmt.Sprintf("%s: unsanitized flow from %s to %s", rule.ID, p[0].Symbol, dst.Name),
						})
						continue
					}
					if !visited[dst.ID] {
						visited[dst.ID] = true
						p := append(append([]FlowStep(nil), cur.path...), step)
						q = append(q, workItem{id: dst.ID, path: p, conf: nextConf})
					}
				}
			}
		}
	}
	if depthCapHits > 5 {
		rep.Blindspots = append(rep.Blindspots, fmt.Sprintf("taint_check: %d total branch(es) hit depth cap %d (showing first 5)", depthCapHits, opts.MaxCallDepth))
	}
	return rep
}
