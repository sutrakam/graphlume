package dryrun

import (
	"context"
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/internal/graph"
	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/pkg/model"
)

// PatchChangeKind indicates how a symbol was altered by the speculative patch.
type PatchChangeKind string

const (
	ChangeSymbolAdded     PatchChangeKind = "added"
	ChangeSymbolDeleted   PatchChangeKind = "deleted"
	ChangeSymbolModified  PatchChangeKind = "signature_changed"
	ChangeSymbolUnchanged PatchChangeKind = "unchanged"
)

// SymbolDiff describes the delta on one symbol definition.
type SymbolDiff struct {
	Name         string          `json:"name"`
	FQN          string          `json:"fqn"`
	Kind         string          `json:"kind"`
	Change       PatchChangeKind `json:"change"`
	OldSignature string          `json:"old_signature,omitempty"`
	NewSignature string          `json:"new_signature,omitempty"`
	Line         int             `json:"line"`
}

// CallerImpact describes an upstream caller that reaches a modified or deleted symbol.
type CallerImpact struct {
	CallerName string `json:"caller_name"`
	CallerPath string `json:"caller_path"`
	CallerLine int    `json:"caller_line"`
	TargetName string `json:"target_name"`
	TargetFQN  string `json:"target_fqn"`
	Reason     string `json:"reason"`
}

// Report holds the in-memory speculative dry-run analysis.
type Report struct {
	Path          string         `json:"path"`
	Language      string         `json:"language"`
	Safe          bool           `json:"safe"`
	RiskScore     int            `json:"risk_score"`
	ChangedCount  int            `json:"changed_symbols"`
	BrokenCount   int            `json:"broken_caller_count"`
	SymbolDiffs   []SymbolDiff   `json:"symbol_diffs"`
	BrokenCallers []CallerImpact `json:"broken_callers,omitempty"`
	Summary       string         `json:"summary"`
	// Incomplete is non-empty when a caller scan was capped, in which case
	// Safe is false even with no broken callers found.
	Incomplete string `json:"incomplete,omitempty"`
}

// AnalyzePatch performs an in-memory speculative dry-run of proposed file content.
// It parses the content in memory, compares extracted definitions against the
// indexed graph, and identifies all upstream callers impacted by signature changes
// or deletions in milliseconds, without writing to disk.
func AnalyzePatch(
	ctx context.Context,
	reg *registry.Registry,
	g *graph.Graph,
	runID int64,
	path string,
	newContent string,
) (*Report, error) {
	return analyzePatch(ctx, reg, g, runID, path, newContent)
}

// patchSource is the part of the registry a dry run reads. It is read per
// patched file, never per run: a run holds every symbol of the repository.
type patchSource interface {
	DefinitionsInFiles(ctx context.Context, runID int64, paths []string) (map[string]*registry.FileDefinitions, error)
	SymbolsByIDs(ctx context.Context, runID int64, ids []int64) (map[int64]registry.SymbolHit, error)
	FileContent(ctx context.Context, runID int64, path string) (string, error)
}

// pendingCallers are the callers found for one changed or deleted symbol,
// resolved to names and paths together with all the others.
type pendingCallers struct {
	sym     model.Symbol
	reason  string
	callers []graph.Neighbour
}

func analyzePatch(
	ctx context.Context,
	reg patchSource,
	g *graph.Graph,
	runID int64,
	path string,
	newContent string,
) (*Report, error) {
	normPath := strings.TrimPrefix(path, "./")
	parser := parse.NewRegistry().ForFile(normPath)
	if parser == nil {
		return nil, fmt.Errorf("no parser available for file %s", normPath)
	}

	parseRes, err := parser.Parse(ctx, normPath, []byte(newContent))
	if err != nil {
		return nil, fmt.Errorf("in-memory parse failed: %w", err)
	}

	// A definition is matched by its qualified name. The bare name is a
	// fallback only when one definition carries it on each side: methods of
	// one name on different types (Sq.Area, Circ.Area) are different
	// definitions and are never compared with each other.
	newSymsByFQN := make(map[string]model.Symbol, len(parseRes.Symbols))
	newSymsByName := make(map[string]model.Symbol, len(parseRes.Symbols))
	newNameCount := make(map[string]int, len(parseRes.Symbols))
	// Signatures are read from the new content as the index holds the old:
	// masked (security.RedactFile). A value changed in a .tf is then not a
	// signature change, and no proposed value reaches the report.
	served, _ := security.RedactFile(normPath, newContent)
	contentLines := strings.Split(served, "\n")

	sigByFQN := make(map[string]string, len(parseRes.Symbols))
	sigByName := make(map[string]string, len(parseRes.Symbols))
	for _, s := range parseRes.Symbols {
		sig := s.Signature
		if sig == "" {
			sig = DeclarationSignature(contentLines, s.Range)
		}
		if s.FQN != "" {
			newSymsByFQN[s.FQN] = s
			sigByFQN[s.FQN] = sig
		}
		newSymsByName[s.Name] = s
		sigByName[s.Name] = sig
		newNameCount[s.Name]++
	}

	defs, err := reg.DefinitionsInFiles(ctx, runID, []string{normPath})
	if err != nil {
		return nil, fmt.Errorf("read definitions: %w", err)
	}
	var existingSyms []model.Symbol
	existingFile := false
	if fd := defs[normPath]; fd != nil {
		existingFile = true
		existingSyms = fd.Symbols
	}

	var oldLines []string
	if existingFile {
		if old, err := reg.FileContent(ctx, runID, normPath); err == nil {
			oldLines = strings.Split(old, "\n")
		}
	}

	var diffs []SymbolDiff
	var impactedCallers []CallerImpact
	var incomplete string
	var pending []pendingCallers

	// Check existing symbols against new AST
	oldNameCount := make(map[string]int, len(existingSyms))
	for _, oldSym := range existingSyms {
		oldNameCount[oldSym.Name]++
	}
	for _, oldSym := range existingSyms {
		newSym, exists := newSymsByFQN[oldSym.FQN]
		newSig := sigByFQN[oldSym.FQN]
		if !exists && newNameCount[oldSym.Name] > 0 {
			if newNameCount[oldSym.Name] > 1 || oldNameCount[oldSym.Name] > 1 {
				// The name is still defined, but which definition this one
				// became is not known: it is neither deleted nor compared.
				continue
			}
			newSym, exists = newSymsByName[oldSym.Name], true
			newSig = sigByName[oldSym.Name]
		}

		if !exists {
			diffs = append(diffs, SymbolDiff{
				Name:         oldSym.Name,
				FQN:          oldSym.FQN,
				Kind:         string(oldSym.Kind),
				Change:       ChangeSymbolDeleted,
				OldSignature: oldSym.Signature,
				Line:         oldSym.Range.Start.Line,
			})
			callers, cerr := callersOf(ctx, g, oldSym.ID, &incomplete)
			if cerr != nil {
				return nil, fmt.Errorf("dryrun: callers of %s: %w", oldSym.FQN, cerr)
			}
			pending = append(pending, pendingCallers{oldSym, "symbol deleted in proposed edit", callers})
		} else {
			oldSig := oldSym.Signature
			if oldSig == "" {
				// Most parsers store no signature. Read the declaration
				// the same way the new content's is read, from the
				// indexed text, so the two lines can be compared.
				oldSig = DeclarationSignature(oldLines, oldSym.Range)
			}
			modified, reason := SignatureChanged(oldSym.ParamCount, newSym.ParamCount, oldSig, newSig)
			if modified {
				diffs = append(diffs, SymbolDiff{
					Name:         oldSym.Name,
					FQN:          oldSym.FQN,
					Kind:         string(oldSym.Kind),
					Change:       ChangeSymbolModified,
					OldSignature: oldSym.Signature,
					NewSignature: newSig,
					Line:         newSym.Range.Start.Line,
				})
				callers, cerr := callersOf(ctx, g, oldSym.ID, &incomplete)
				if cerr != nil {
					return nil, fmt.Errorf("dryrun: callers of %s: %w", oldSym.FQN, cerr)
				}
				pending = append(pending, pendingCallers{oldSym, reason, callers})
			}
		}
	}

	// One batched read names every caller of every changed symbol.
	var ids []int64
	for _, p := range pending {
		for _, n := range p.callers {
			ids = append(ids, n.SymbolID)
		}
	}
	var hits map[int64]registry.SymbolHit
	if len(ids) > 0 {
		if hits, err = reg.SymbolsByIDs(ctx, runID, ids); err != nil {
			return nil, fmt.Errorf("dryrun: read callers: %w", err)
		}
	}
	visitedCallers := make(map[string]bool)
	for _, p := range pending {
		for _, n := range p.callers {
			h, ok := hits[n.SymbolID]
			// A file's synthetic top-level caller is not a named caller.
			if !ok || h.Kind == string(model.KindFile) {
				continue
			}
			key := fmt.Sprintf("%s:%d->%s", h.FilePath, h.StartLine, p.sym.FQN)
			if visitedCallers[key] {
				continue
			}
			visitedCallers[key] = true
			impactedCallers = append(impactedCallers, CallerImpact{
				CallerName: h.Name,
				CallerPath: h.FilePath,
				CallerLine: h.StartLine,
				TargetName: p.sym.Name,
				TargetFQN:  p.sym.FQN,
				Reason:     p.reason,
			})
		}
	}

	// Check for newly added symbols
	for _, newSym := range parseRes.Symbols {
		found := false
		for _, oldSym := range existingSyms {
			if oldSym.FQN == newSym.FQN || oldSym.Name == newSym.Name {
				found = true
				break
			}
		}
		if !found {
			diffs = append(diffs, SymbolDiff{
				Name:         newSym.Name,
				FQN:          newSym.FQN,
				Kind:         string(newSym.Kind),
				Change:       ChangeSymbolAdded,
				NewSignature: newSym.Signature,
				Line:         newSym.Range.Start.Line,
			})
		}
	}

	riskScore := len(impactedCallers)*10 + len(diffs)*2
	// A capped caller scan cannot prove "no broken callers".
	safe := len(impactedCallers) == 0 && incomplete == ""

	var b strings.Builder
	// The verdict shares the first line, which is the answer's summary.
	fmt.Fprintf(&b, "Speculative Dry-Run for %s (%s): ", normPath, parser.Language())
	if safe {
		fmt.Fprintf(&b, "✓ SAFE: 0 broken callers. %d symbol changes detected.\n", len(diffs))
	} else if len(impactedCallers) == 0 {
		fmt.Fprintf(&b, "? UNKNOWN: no broken callers found, but the caller scan was incomplete (%s).\n", incomplete)
	} else {
		fmt.Fprintf(&b, "⚠ BREAKING CHANGE: %d broken caller(s) detected across graph!\n", len(impactedCallers))
		b.WriteString("Broken Callers:\n")
		for _, c := range impactedCallers {
			fmt.Fprintf(&b, "  - %s (%s:%d) -> %s: %s\n", c.CallerName, c.CallerPath, c.CallerLine, c.TargetName, c.Reason)
		}
	}

	return &Report{
		Path:          normPath,
		Language:      parser.Language(),
		Safe:          safe,
		RiskScore:     riskScore,
		ChangedCount:  len(diffs),
		BrokenCount:   len(impactedCallers),
		SymbolDiffs:   diffs,
		BrokenCallers: impactedCallers,
		Summary:       b.String(),
		Incomplete:    incomplete,
	}, nil
}

// callersOf returns a symbol's medium-or-better callers and records in
// incomplete when the graph capped the scan.
func callersOf(ctx context.Context, g *graph.Graph, id int64, incomplete *string) ([]graph.Neighbour, error) {
	res, err := g.NeighboursDetailed(ctx, id, graph.Incoming, []model.EdgeKind{model.EdgeCalls}, model.ConfidenceMedium)
	if err != nil {
		return nil, err
	}
	if res.Truncated && *incomplete == "" {
		*incomplete = res.TruncatedReason
	}
	return res.Neighbours, nil
}

// DeclarationSignature is a definition's declaration as written: its first
// line, trimmed, cut before any opening brace. It is what most parsers leave
// out of model.Symbol.Signature, read from the text instead so two versions
// of one definition can be compared.
func DeclarationSignature(contentLines []string, rng model.Range) string {
	lineIdx := rng.Start.Line - 1
	if lineIdx < 0 || lineIdx >= len(contentLines) {
		return ""
	}
	line := strings.TrimSpace(contentLines[lineIdx])
	if idx := strings.Index(line, "{"); idx != -1 {
		line = strings.TrimSpace(line[:idx])
	}
	return line
}

// SignatureChanged reports whether a definition's signature differs between
// two versions, and how: a known parameter count that changed, or a
// declaration that differs other than in whitespace. Either side unknown is
// not a change.
func SignatureChanged(oldParams, newParams model.Arity, oldSig, newSig string) (bool, string) {
	if oldParams.Known() && newParams.Known() && oldParams != newParams {
		return true, fmt.Sprintf("parameter count changed from %d to %d", oldParams.Count(), newParams.Count())
	}
	if oldSig != "" && newSig != "" && strings.Join(strings.Fields(oldSig), " ") != strings.Join(strings.Fields(newSig), " ") {
		return true, fmt.Sprintf("signature changed from %q to %q", oldSig, newSig)
	}
	return false, ""
}
