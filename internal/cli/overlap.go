package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/report"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// `graphlume overlap`: which other pull requests change the same symbols as
// this one, or their direct callers and callees.
//
// It is its own command, not a pr-impact flag, because it reads files and
// nothing else: the evidence each pull request's run already wrote. Like
// `report`, it needs no index, no git and no network, so the Action can run
// it over evidence downloaded from other runs, and a reviewer can rerun it
// anywhere the files are.
func newOverlapCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "overlap <this-evidence> [[label=]other-evidence ...]",
		Short: "Name other pull requests that change the same symbols or their direct callers and callees",
		Long: `Compares the evidence file of one pull request (pr-impact --evidence) with
the evidence files of others and names where they meet: a symbol both change,
or a symbol one changes that directly calls, or is called by, a symbol the
other changes. Only exact and high edges count. Each other file can carry a
label (label=path), which is how it is named in the output.

Evidence another schema, another command or an older GraphLume wrote is
skipped with its reason; the comparison goes on. Nothing overlapping prints
nothing. Only the files are read.

  graphlume pr-impact --base origin/main --evidence mine.json
  graphlume overlap mine.json '#123 (alice)=pr123.json' '#130 (bob)=pr130.json'
  graphlume --json overlap mine.json pr123.json`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			others := make([]overlapInput, 0, len(args)-1)
			for _, a := range args[1:] {
				others = append(others, parseOverlapArg(a))
			}
			rep, err := computeOverlapFiles(args[0], others)
			if err != nil {
				return fmt.Errorf("overlap: %w", err)
			}
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), rep)
			}
			for _, s := range rep.Skipped {
				fmt.Fprintf(cmd.ErrOrStderr(), "skipped %s: %s\n", s.Other, s.Reason)
			}
			for _, grp := range rep.Groups() {
				parts := make([]string, 0, len(grp.Overlaps))
				for _, o := range grp.Overlaps {
					parts = append(parts, o.Phrase(func(s string) string { return s }))
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Overlaps with %s: %s\n", grp.Other, strings.Join(parts, "; "))
			}
			return nil
		},
	}
	return cmd
}

// overlapInput is one other pull request's evidence and its label.
type overlapInput struct {
	label, path string
}

// parseOverlapArg reads label=path; with no label, the path is the label.
func parseOverlapArg(arg string) overlapInput {
	if i := strings.Index(arg, "="); i > 0 {
		return overlapInput{label: arg[:i], path: arg[i+1:]}
	}
	return overlapInput{label: arg, path: arg}
}

// maxEvidenceBytes bounds one evidence file; a larger one is refused.
const maxEvidenceBytes = 64 << 20

// readOverlapEvidence reads a pr-impact evidence file. Its error is the
// reason the file cannot be compared.
func readOverlapEvidence(path string) (evidenceDoc, error) {
	var doc evidenceDoc
	data, err := security.ReadRegularFile(filepath.Clean(path), maxEvidenceBytes)
	if err != nil {
		return doc, fmt.Errorf("cannot read the file: %w", err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return doc, fmt.Errorf("not JSON: %w", err)
	}
	var schema, command string
	_ = json.Unmarshal(keys["schema"], &schema)
	_ = json.Unmarshal(keys["command"], &command)
	switch {
	case schema != evidenceSchema:
		return doc, fmt.Errorf("schema %q, want %s", schema, evidenceSchema)
	case command != "pr-impact":
		return doc, fmt.Errorf("evidence of %q, want pr-impact", command)
	case keys["changed"] == nil:
		return doc, errors.New("no changed symbols recorded (written by an older GraphLume)")
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return doc, fmt.Errorf("not %s: %w", evidenceSchema, err)
	}
	return doc, nil
}

// computeOverlapFiles compares this pull request's evidence with each
// other's. This file must be readable; another that is not is skipped.
func computeOverlapFiles(thisPath string, others []overlapInput) (report.OverlapReport, error) {
	rep := report.OverlapReport{This: thisPath}
	this, err := readOverlapEvidence(thisPath)
	if err != nil {
		return rep, fmt.Errorf("%s: %w", thisPath, err)
	}
	for _, o := range others {
		doc, err := readOverlapEvidence(o.path)
		if err != nil {
			rep.Skipped = append(rep.Skipped, report.OverlapSkip{Other: o.label, Reason: err.Error()})
			continue
		}
		rep.Compared++
		rep.Overlaps = append(rep.Overlaps, overlapsWith(o.label, this, doc)...)
	}
	return rep, nil
}

// symbolKey identifies a symbol across two pull requests' indexes: its
// qualified name, or its file and name when it has none. Lines move between
// branches and are not part of it.
func symbolKey(e evidenceEnd) string {
	if e.FQN != "" {
		return e.FQN
	}
	return e.File + "\x00" + e.Symbol
}

func overlapSymbol(e evidenceEnd) report.OverlapSymbol {
	return report.OverlapSymbol{Symbol: e.Symbol, FQN: e.FQN, File: e.File, Line: e.Line}
}

// overlapsWith is where theirs meets ours: symbols both change, then edges
// at high or exact, from either file, joining a symbol one changes to a
// symbol the other changes.
func overlapsWith(label string, ours, theirs evidenceDoc) []report.Overlap {
	mine := map[string]evidenceEnd{}
	for _, e := range ours.Changed {
		mine[symbolKey(e)] = e
	}
	their := map[string]evidenceEnd{}
	for _, e := range theirs.Changed {
		their[symbolKey(e)] = e
	}
	type key struct{ kind, ours, theirs string }
	found := map[key]report.Overlap{}
	for k, t := range their {
		if m, ok := mine[k]; ok {
			found[key{report.OverlapSameSymbol, k, k}] = report.Overlap{
				Other: label, Kind: report.OverlapSameSymbol, Ours: overlapSymbol(m), Theirs: overlapSymbol(t),
			}
		}
	}
	add := func(kind string, m, t evidenceEnd, conf model.Confidence) {
		mk, tk := symbolKey(m), symbolKey(t)
		if mk == tk {
			return
		}
		if _, both := mine[tk]; both {
			return // their symbol is changed in both, and said so
		}
		k := key{kind, mk, tk}
		if prev, ok := found[k]; ok && model.Confidence(prev.Confidence).AtLeast(conf) {
			return
		}
		found[k] = report.Overlap{Other: label, Kind: kind, Ours: overlapSymbol(m), Theirs: overlapSymbol(t), Confidence: string(conf)}
	}
	for _, doc := range []evidenceDoc{ours, theirs} {
		for _, e := range doc.Edges {
			conf := model.Confidence(e.Confidence)
			if !conf.AtLeast(model.ConfidenceHigh) {
				continue
			}
			fk, tk := symbolKey(e.From), symbolKey(e.To)
			if t, ok := their[fk]; ok {
				if m, ok := mine[tk]; ok {
					add(report.OverlapChangesCaller, m, t, conf)
				}
			}
			if m, ok := mine[fk]; ok {
				if t, ok := their[tk]; ok {
					add(report.OverlapChangesCallee, m, t, conf)
				}
			}
		}
	}
	out := make([]report.Overlap, 0, len(found))
	for _, o := range found {
		out = append(out, o)
	}
	rank := map[string]int{report.OverlapSameSymbol: 0, report.OverlapChangesCaller: 1, report.OverlapChangesCallee: 2}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Kind != b.Kind {
			return rank[a.Kind] < rank[b.Kind]
		}
		if ka, kb := symbolKey(endOf(a.Ours)), symbolKey(endOf(b.Ours)); ka != kb {
			return ka < kb
		}
		return symbolKey(endOf(a.Theirs)) < symbolKey(endOf(b.Theirs))
	})
	return out
}

func endOf(s report.OverlapSymbol) evidenceEnd {
	return evidenceEnd{Symbol: s.Symbol, FQN: s.FQN, File: s.File, Line: s.Line}
}
