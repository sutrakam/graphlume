package mcp

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/tests"
	devctx "github.com/satyendrakumarsingh/graphlume/internal/context"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type handoffArgs struct {
	Base   string `json:"base,omitempty" jsonschema:"Git revision to compare working tree against. Defaults to built_at_sha when index is stale, otherwise HEAD."`
	Budget int    `json:"budget,omitempty" jsonschema:"Estimated token budget (bytes/4). Default 800."`
	Goal   string `json:"goal,omitempty" jsonschema:"Optional short description of the session goal to include in the capsule header."`
}

// HandoffCapsule is the deterministic structured session handoff output.
type HandoffCapsule struct {
	BaseRef          string                  `json:"base_ref"`
	HeadRef          string                  `json:"head_ref"`
	Goal             string                  `json:"goal,omitempty"`
	IndexStale       bool                    `json:"index_stale"`
	Caveats          []string                `json:"caveats,omitempty"`
	ModifiedSymbols  []devctx.GroundedSymbol `json:"modified_symbols"`
	UnindexedChanges []string                `json:"unindexed_changes,omitempty"`
	ExactCallers     []devctx.GroundedSymbol `json:"exact_callers,omitempty"`
	InferredCallers  []devctx.GroundedSymbol `json:"inferred_callers,omitempty"`
	RecommendedTests []string                `json:"recommended_tests,omitempty"`
	TruncatedCounts  map[string]int          `json:"truncated_counts,omitempty"`
	EstimatedTokens  int                     `json:"estimated_tokens"`
}

func (s *Server) registerHandoff(allowed map[string]bool) {
	if s.deps.Graph == nil {
		return
	}
	addTool(s, allowed, &sdk.Tool{
		Name:        "handoff",
		Description: toolDescriptions()["handoff"],
	}, s.buildHandoff)
}

type diffHunk struct {
	File     string
	OldStart int
	OldCount int
	NewStart int
	NewCount int
}

var hunkHeaderRe = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

func parseUnifiedDiffHunks(diffText string) []diffHunk {
	var hunks []diffHunk
	var curFile string
	for _, line := range strings.Split(diffText, "\n") {
		if strings.HasPrefix(line, "+++ b/") {
			curFile = filepath.ToSlash(strings.TrimPrefix(line, "+++ b/"))
			continue
		}
		if strings.HasPrefix(line, "+++ /dev/null") {
			curFile = ""
			continue
		}
		if curFile != "" && strings.HasPrefix(line, "@@ ") {
			m := hunkHeaderRe.FindStringSubmatch(line)
			if len(m) >= 5 {
				os, _ := strconv.Atoi(m[1])
				oc := 1
				if m[2] != "" {
					oc, _ = strconv.Atoi(m[2])
				}
				ns, _ := strconv.Atoi(m[3])
				nc := 1
				if m[4] != "" {
					nc, _ = strconv.Atoi(m[4])
				}
				hunks = append(hunks, diffHunk{
					File: curFile, OldStart: os, OldCount: oc, NewStart: ns, NewCount: nc,
				})
			}
		}
	}
	return hunks
}

func (s *Server) buildHandoff(ctx context.Context, call *sdk.CallToolRequest, args handoffArgs) (*sdk.CallToolResult, *Response, error) {
	runID, _, err := s.currentRun(ctx)
	if err != nil {
		return s.noRun(ctx, nil, err)
	}
	budget := args.Budget
	if budget <= 0 {
		budget = 800
	}

	run, _ := s.deps.Registry.CurrentRun(ctx)
	builtAtSHA := ""
	if run != nil {
		builtAtSHA = run.GitRevision
		if run.ParseFailures > 0 || run.IndexState == model.IndexStatePartial {
			// Recorded in caveats below.
		}
	}

	capsule := HandoffCapsule{
		Goal:            strings.TrimSpace(args.Goal),
		TruncatedCounts: make(map[string]int),
	}
	if run != nil && run.ParseFailures > 0 {
		capsule.Caveats = append(capsule.Caveats, fmt.Sprintf("Index has %d parse failures.", run.ParseFailures))
	}
	if run != nil && run.IndexState == model.IndexStatePartial {
		capsule.Caveats = append(capsule.Caveats, "Index completeness is partial.")
	}

	repoRoot := s.deps.Config.RepoRoot
	baseRef := strings.TrimSpace(args.Base)
	if repoRoot != "" {
		gitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		if out, gerr := exec.CommandContext(gitCtx, "git", "-C", repoRoot, "rev-parse", "HEAD").Output(); gerr == nil {
			capsule.HeadRef = strings.TrimSpace(string(out))
		}
		if builtAtSHA != "" && capsule.HeadRef != "" && builtAtSHA != capsule.HeadRef {
			capsule.IndexStale = true
			capsule.Caveats = append(capsule.Caveats, fmt.Sprintf("Index built at %s; HEAD is %s. Diffing against built_at_sha for AST alignment.", shortSHA(builtAtSHA), shortSHA(capsule.HeadRef)))
			if baseRef == "" {
				baseRef = builtAtSHA
			}
		}
		if baseRef == "" {
			baseRef = "HEAD"
		}
		capsule.BaseRef = baseRef

		diffOut, derr := exec.CommandContext(gitCtx, "git", "-C", repoRoot, "diff", "--unified=0", "-M", baseRef).Output()
		if derr != nil && baseRef != "HEAD" {
			// Fallback to HEAD if built_at_sha is not reachable (e.g. shallow clone or rebased).
			diffOut, derr = exec.CommandContext(gitCtx, "git", "-C", repoRoot, "diff", "--unified=0", "-M", "HEAD").Output()
			if derr == nil {
				capsule.BaseRef = "HEAD"
			}
		}
		if statusOut, serr := exec.CommandContext(gitCtx, "git", "-C", repoRoot, "status", "--porcelain=v1").Output(); serr == nil {
			for _, ln := range strings.Split(strings.TrimSpace(string(statusOut)), "\n") {
				if strings.HasPrefix(ln, "?? ") {
					p := filepath.ToSlash(strings.TrimSpace(ln[3:]))
					if p != "" {
						capsule.UnindexedChanges = append(capsule.UnindexedChanges, fmt.Sprintf("untracked new file: %s (run graphlume index)", p))
					}
				}
			}
		}
		if derr != nil {
			capsule.Caveats = append(capsule.Caveats, "git_unavailable: could not run git diff; showing index caveats only.")
		} else {
			hunks := parseUnifiedDiffHunks(string(diffOut))
			syms, _ := s.deps.Registry.Symbols(ctx, runID)
			files, _ := s.deps.Registry.Files(ctx, runID)
			fileByID := make(map[int64]string, len(files))
			for _, f := range files {
				fileByID[f.ID] = filepath.ToSlash(f.Path)
			}
			symsByFile := make(map[string][]model.Symbol)
			for _, sym := range syms {
				p := fileByID[sym.FileID]
				if p != "" {
					symsByFile[p] = append(symsByFile[p], sym)
				}
			}

			seenMod := make(map[string]bool)
			var modIDs []model.Symbol
			for _, h := range hunks {
				fileSyms := symsByFile[h.File]
				if h.OldCount == 0 {
					matched := false
					for _, sym := range fileSyms {
						if sym.Range.Start.Line <= h.OldStart && h.OldStart <= sym.Range.End.Line {
							key := fmt.Sprintf("%s:%s:%d", sym.Name, h.File, sym.Range.Start.Line)
							if !seenMod[key] {
								seenMod[key] = true
								modIDs = append(modIDs, sym)
								capsule.ModifiedSymbols = append(capsule.ModifiedSymbols, devctx.GroundedSymbol{
									Name: sym.Name, File: h.File, StartLine: sym.Range.Start.Line, EndLine: sym.Range.End.Line, Confidence: string(sym.Confidence),
								})
							}
							matched = true
						}
					}
					if !matched {
						end := h.NewStart + max(0, h.NewCount-1)
						capsule.UnindexedChanges = append(capsule.UnindexedChanges, fmt.Sprintf("unindexed new code in %s:%d-%d (run graphlume index to resolve callers)", h.File, h.NewStart, end))
					}
					continue
				}

				oldEnd := h.OldStart + h.OldCount - 1
				matchedAny := false
				for _, sym := range fileSyms {
					if sym.Range.Start.Line <= oldEnd && h.OldStart <= sym.Range.End.Line {
						key := fmt.Sprintf("%s:%s:%d", sym.Name, h.File, sym.Range.Start.Line)
						if !seenMod[key] {
							seenMod[key] = true
							modIDs = append(modIDs, sym)
							capsule.ModifiedSymbols = append(capsule.ModifiedSymbols, devctx.GroundedSymbol{
								Name: sym.Name, File: h.File, StartLine: sym.Range.Start.Line, EndLine: sym.Range.End.Line, Confidence: string(sym.Confidence),
							})
						}
						matchedAny = true
					}
				}
				if !matchedAny {
					capsule.UnindexedChanges = append(capsule.UnindexedChanges, fmt.Sprintf("unindexed change in %s:%d-%d", h.File, h.OldStart, oldEnd))
				}
			}

			seenExact := make(map[string]bool)
			seenInferred := make(map[string]bool)
			seenTests := make(map[string]bool)
			for i, sym := range modIDs {
				if i >= 12 {
					break
				}
				if imp, ierr := impact.Analyze(ctx, s.capDeps, runID, sym.FQN); ierr == nil {
					for _, hit := range imp.Direct {
						evLine := 0
						if len(hit.Evidence) > 0 {
							evLine = hit.Evidence[0].Range.Start.Line
						}
						gs := devctx.GroundedSymbol{
							Name: hit.Symbol.Name, File: filepath.ToSlash(hit.FilePath), StartLine: evLine, Confidence: string(hit.Confidence),
						}
						k := fmt.Sprintf("%s:%s:%d", gs.Name, gs.File, gs.StartLine)
						if hit.Confidence == model.ConfidenceExact {
							if !seenExact[k] {
								seenExact[k] = true
								capsule.ExactCallers = append(capsule.ExactCallers, gs)
							}
						} else if !seenInferred[k] {
							seenInferred[k] = true
							capsule.InferredCallers = append(capsule.InferredCallers, gs)
						}
					}
				}
				if tr, terr := tests.FindTests(ctx, s.capDeps, runID, sym.FQN); terr == nil {
					for _, t := range tr.Tests {
						p := filepath.ToSlash(t.FilePath)
						if p != "" && !seenTests[p] {
							seenTests[p] = true
							capsule.RecommendedTests = append(capsule.RecommendedTests, p)
						}
					}
				}
			}
			sort.Strings(capsule.RecommendedTests)
		}
		cancel()
	}

	text := formatHandoffCapsule(&capsule, budget)
	capsule.EstimatedTokens = (len(text) + 3) / 4
	items := make([]Item, 0, len(capsule.ModifiedSymbols))
	for _, ms := range capsule.ModifiedSymbols {
		items = append(items, Item{
			Name:       ms.Name,
			Path:       ms.File,
			Line:       ms.StartLine,
			Confidence: ms.Confidence,
			Why:        "modified in working tree",
		})
	}
	return s.reply(ctx, call, &Response{
		Summary: text,
		Items:   items,
		Notes:   capsule.Caveats,
	})
}

func formatHandoffCapsule(c *HandoffCapsule, budgetTokens int) string {
	maxBytes := budgetTokens * 4
	var b strings.Builder
	b.WriteString("# Deterministic Session Handoff\n")
	if c.Goal != "" {
		b.WriteString("Goal: " + c.Goal + "\n")
	}
	if c.BaseRef != "" {
		b.WriteString("Base: " + shortSHA(c.BaseRef) + "\n")
	}
	for _, cav := range c.Caveats {
		b.WriteString("Caveat: " + cav + "\n")
	}
	b.WriteString("\n## Modified Symbols\n")
	if len(c.ModifiedSymbols) == 0 && len(c.UnindexedChanges) == 0 {
		b.WriteString("- No uncommitted diff changes detected.\n")
	}
	writtenMod := 0
	for _, ms := range c.ModifiedSymbols {
		ln := fmt.Sprintf("- %s (%s:%d-%d, %s)\n", ms.Name, ms.File, ms.StartLine, ms.EndLine, ms.Confidence)
		if b.Len()+len(ln)+64 > maxBytes && writtenMod >= 5 {
			rem := len(c.ModifiedSymbols) - writtenMod
			c.TruncatedCounts["modified_symbols"] = rem
			fmt.Fprintf(&b, "- (+%d more modified symbols)\n", rem)
			break
		}
		b.WriteString(ln)
		writtenMod++
	}
	writtenUnidx := 0
	for _, uc := range c.UnindexedChanges {
		ln := "- " + uc + "\n"
		if b.Len()+len(ln)+64 > maxBytes && writtenUnidx >= 3 {
			rem := len(c.UnindexedChanges) - writtenUnidx
			c.TruncatedCounts["unindexed_changes"] = rem
			fmt.Fprintf(&b, "- (+%d more unindexed changes)\n", rem)
			break
		}
		b.WriteString(ln)
		writtenUnidx++
	}

	appendList := func(title string, lines []string, key string) {
		if len(lines) == 0 || b.Len() >= maxBytes {
			if len(lines) > 0 {
				c.TruncatedCounts[key] = len(lines)
			}
			return
		}
		b.WriteString("\n## " + title + "\n")
		written := 0
		for _, ln := range lines {
			if b.Len()+len(ln)+32 > maxBytes {
				rem := len(lines) - written
				c.TruncatedCounts[key] = rem
				fmt.Fprintf(&b, "- (+%d more)\n", rem)
				return
			}
			b.WriteString("- " + ln + "\n")
			written++
		}
	}

	exactLines := make([]string, 0, len(c.ExactCallers))
	for _, ec := range c.ExactCallers {
		exactLines = append(exactLines, fmt.Sprintf("%s (%s:%d)", ec.Name, ec.File, ec.StartLine))
	}
	appendList("Compiler-Proven (exact) Impacted Callers", exactLines, "exact_callers")
	appendList("Recommended Verification Tests", c.RecommendedTests, "recommended_tests")

	infLines := make([]string, 0, len(c.InferredCallers))
	for _, ic := range c.InferredCallers {
		infLines = append(infLines, fmt.Sprintf("%s (%s:%d, %s)", ic.Name, ic.File, ic.StartLine, ic.Confidence))
	}
	appendList("Inferred Callers (leads to verify)", infLines, "inferred_callers")
	return b.String()
}

var _ = capability.Deps{}
