package report

import (
	"fmt"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/hotspots"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/tests"
	"github.com/satyendrakumarsingh/graphlume/internal/verify"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func plan(cmds ...tests.RunCommand) *tests.TestPlan { return &tests.TestPlan{Commands: cmds} }

// A test name can hold backticks; the block's fence must outlast them, or
// the name closes the block and the rest renders as Markdown.
func TestRenderPRVerifyFenceOutlastsBackticks(t *testing.T) {
	v := &VerifyInput{Report: verify.Report{Disposition: verify.DispositionPass}, TestPlan: plan(tests.RunCommand{
		Dir: ".", Command: "npx jest 'a````b.test.ts'\n## Injected", Tests: []string{"x"}, Signal: tests.SignalGraph, Confidence: model.ConfidenceHigh,
	})}
	got := RenderPR(PRInput{Verify: v})
	if !strings.Contains(got, "`````sh\n") || strings.Contains(got, "\n## Injected") {
		t.Errorf("fence does not outlast the command's backticks, or a line break survived:\n%s", got)
	}
}

// The cap cuts the body; a cut inside the test block must still close it,
// and the whole stays within the cap plus the note.
func TestRenderPRVerifyTruncationClosesCodeBlock(t *testing.T) {
	var cmds []tests.RunCommand
	for i := 0; i < 400; i++ {
		cmds = append(cmds, tests.RunCommand{
			Dir: ".", Command: fmt.Sprintf("go test ./p%03d -run '^(%s)$'", i, strings.Repeat("T", 150)),
			Tests: []string{"T"}, Signal: tests.SignalGraph, Confidence: model.ConfidenceExact,
		})
	}
	got := RenderPR(PRInput{MaxRows: 1000, Verify: &VerifyInput{TestPlan: plan(cmds...)}})
	if !strings.HasSuffix(got, prTruncatedNote) {
		t.Fatalf("body was not truncated (%d chars)", len(got))
	}
	if len(got) > MaxPRCommentChars+len(prTruncatedNote) {
		t.Errorf("body %d chars exceeds the cap", len(got))
	}
	if fence := openFence(strings.TrimSuffix(got, prTruncatedNote)); fence != "" {
		t.Errorf("truncation left a %q block open:\n%s", fence, got[len(got)-400:])
	}
}

// A command too long to show is left out and counted, never cut.
func TestRenderPRVerifyLongCommandIsCountedNotCut(t *testing.T) {
	long := "go test . -run '^(" + strings.Repeat("A", maxCommandChars) + ")$'"
	got := RenderPR(PRInput{Verify: &VerifyInput{TestPlan: plan(
		tests.RunCommand{Dir: ".", Command: long, Signal: tests.SignalGraph, Confidence: model.ConfidenceExact},
		tests.RunCommand{Dir: ".", Command: "go test ./b", Signal: tests.SignalNaming, Confidence: model.ConfidenceMedium},
	)}})
	if strings.Contains(got, "AAAA") || !strings.Contains(got, "go test ./b") || !strings.Contains(got, "1 command(s) longer than") {
		t.Errorf("long command not left out and counted:\n%s", got)
	}
}

// Missing pieces say what is missing, never zero.
func TestRenderPRVerifyAbsentInputsAreStated(t *testing.T) {
	got := RenderPR(PRInput{Impact: &impact.DiffReport{RevisionMatchesRange: true}})
	if !strings.Contains(got, "| Change checks | not run |") {
		t.Errorf("an absent verify is not 'not run':\n%s", got)
	}
	got = RenderPR(PRInput{Verify: &VerifyInput{Report: verify.Report{Disposition: verify.DispositionAdvisory}}})
	if !strings.Contains(got, "Not computed: this verify output carries no test plan") {
		t.Errorf("a verify output without a plan reads as no tests:\n%s", got)
	}
	got = RenderPR(PRInput{Verify: &VerifyInput{TestPlan: &tests.TestPlan{}}})
	if !strings.Contains(got, "unresolved, not proof that none does") {
		t.Errorf("an empty plan is not stated as unresolved:\n%s", got)
	}
}

// A confidence or standing that is not one of the known values is counted as
// unlabelled and never echoed into the count line.
func TestRenderPRVerifyUnknownConfidenceIsNotEchoed(t *testing.T) {
	got := RenderPR(PRInput{Verify: &VerifyInput{Report: verify.Report{Findings: []verify.Finding{
		{Kind: verify.KindBrokenCaller, Symbol: "A", Confidence: "certain**", Standing: "proven"},
		{Kind: verify.KindBrokenCaller, Symbol: "B", Confidence: model.ConfidenceExact, Standing: verify.StandingFact},
	}}}})
	if !strings.Contains(got, "exact (compiler-proven) 1, high 0, medium 0, unlabelled 1") {
		t.Errorf("unknown confidence not counted as unlabelled:\n%s", got)
	}
	if strings.Contains(got, "proven |") || strings.Contains(got, "certain**") {
		t.Errorf("an unknown standing or confidence reached the comment raw:\n%s", got)
	}
}

// Without verify, the changed hotspots come from impact's change set, in the
// index's path space.
func TestRenderPRHotspotsFromImpactChangeSet(t *testing.T) {
	hot := &hotspots.Report{CommitsRead: 50, ShallowClone: true, Hotspots: []hotspots.Hotspot{
		{Path: "svc/a.go", Commits: 9, Size: 100, Symbols: 2, Dependents: 1, Score: 77},
		{Path: "svc/b.go", Commits: 3, Size: 10, Symbols: 1, Dependents: 0, Score: 5},
	}}
	got := RenderPR(PRInput{Hotspots: hot, Impact: &impact.DiffReport{
		RevisionMatchesRange: true, IndexRootPrefix: "sub", ChangedFiles: []string{"sub/svc/a.go", "other/svc/b.go"},
	}})
	if !strings.Contains(got, "| svc/a.go | 9 | 100 | 2 | 1 |") || strings.Contains(got, "| svc/b.go |") {
		t.Errorf("changed hotspots not matched in the index's path space:\n%s", got)
	}
	if !strings.Contains(got, "the clone is shallow") || strings.Contains(got, "77") {
		t.Errorf("shallow note missing or score printed:\n%s", got)
	}
}
