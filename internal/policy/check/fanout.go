package check

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func maxOutDegree(ctx context.Context, reg Registry, runID int64, r policy.MaxOutDegree) ([]Violation, error) {
	floor := model.ConfidenceMedium
	if r.MinConfidence != "" {
		floor = model.Confidence(r.MinConfidence)
	}
	files, err := reg.Files(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("read files: %w", err)
	}
	symbols, err := reg.Symbols(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("read symbols: %w", err)
	}
	edges, err := reg.Edges(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("read edges: %w", err)
	}

	filePath := make(map[int64]string, len(files))
	for _, f := range files {
		filePath[f.ID] = filepath.ToSlash(f.Path)
	}
	symByID := make(map[int64]model.Symbol, len(symbols))
	for _, s := range symbols {
		symByID[s.ID] = s
	}

	scope := strings.TrimSuffix(filepath.ToSlash(strings.TrimSpace(r.Scope)), "**")
	outTargets := make(map[int64]map[int64]bool)
	for _, e := range edges {
		if !e.Confidence.AtLeast(floor) {
			continue
		}
		src, ok := symByID[e.SrcID]
		if !ok {
			continue
		}
		p := filePath[src.FileID]
		if scope != "" && !strings.HasPrefix(p, scope) {
			continue
		}
		m := outTargets[e.SrcID]
		if m == nil {
			m = make(map[int64]bool)
			outTargets[e.SrcID] = m
		}
		m[e.DstID] = true
	}

	sev := r.Severity
	if sev == "" {
		sev = policy.SeverityError
	}
	var vs []Violation
	for srcID, dsts := range outTargets {
		if len(dsts) <= r.Limit {
			continue
		}
		src := symByID[srcID]
		p := filePath[src.FileID]
		vs = append(vs, Violation{
			Rule:       policy.RuleMaxOutDegree,
			RuleID:     "graphlume.policy.max-out-degree",
			Severity:   sev,
			Confidence: string(floor),
			Path:       p,
			Line:       src.Range.Start.Line,
			Message:    fmt.Sprintf("%s has %d outgoing dependencies (limit %d)", src.Name, len(dsts), r.Limit),
		})
	}
	sort.Slice(vs, func(i, j int) bool {
		if vs[i].Path != vs[j].Path {
			return vs[i].Path < vs[j].Path
		}
		return vs[i].Line < vs[j].Line
	})
	return vs, nil
}

// SARIF returns a SARIF 2.1.0 JSON representation of the policy check result.
func (r Result) SARIF() ([]byte, error) {
	type region struct {
		StartLine int `json:"startLine,omitempty"`
	}
	type artifactLocation struct {
		URI string `json:"uri"`
	}
	type physicalLocation struct {
		ArtifactLocation artifactLocation `json:"artifactLocation"`
		Region           *region          `json:"region,omitempty"`
	}
	type location struct {
		PhysicalLocation physicalLocation `json:"physicalLocation"`
	}
	type message struct {
		Text string `json:"text"`
	}
	type sarifResult struct {
		RuleID    string     `json:"ruleId"`
		Level     string     `json:"level"`
		Message   message    `json:"message"`
		Locations []location `json:"locations,omitempty"`
	}
	type driver struct {
		Name string `json:"name"`
	}
	type tool struct {
		Driver driver `json:"driver"`
	}
	type run struct {
		Tool    tool          `json:"tool"`
		Results []sarifResult `json:"results"`
	}
	type sarifDoc struct {
		Version string `json:"version"`
		Schema  string `json:"$schema"`
		Runs    []run  `json:"runs"`
	}

	results := make([]sarifResult, 0, len(r.Violations))
	for _, v := range r.Violations {
		lvl := "warning"
		if v.Severity == policy.SeverityError {
			lvl = "error"
		}
		sr := sarifResult{
			RuleID:  v.RuleID,
			Level:   lvl,
			Message: message{Text: v.Message},
		}
		if v.Path != "" {
			loc := location{
				PhysicalLocation: physicalLocation{
					ArtifactLocation: artifactLocation{URI: v.Path},
				},
			}
			if v.Line > 0 {
				loc.PhysicalLocation.Region = &region{StartLine: v.Line}
			}
			sr.Locations = []location{loc}
		}
		results = append(results, sr)
	}
	doc := sarifDoc{
		Version: "2.1.0",
		Schema:  "https://json.schemastore.org/sarif-2.1.0.json",
		Runs: []run{{
			Tool:    tool{Driver: driver{Name: "graphlume"}},
			Results: results,
		}},
	}
	return json.MarshalIndent(doc, "", "  ")
}
