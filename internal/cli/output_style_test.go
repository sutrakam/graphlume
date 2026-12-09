package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/spf13/cobra"
)

func TestInvocationErrorsShowUsageAndHelp(t *testing.T) {
	parallelTest(t)
	isolate(t)
	root := NewRoot()
	root.SetArgs([]string{"owners"})
	var stdout, stderr bytes.Buffer
	if code := executeRoot(context.Background(), root, &stdout, &stderr); code == 0 {
		t.Fatal("owners with no argument succeeded")
	}
	want := "error: accepts 1 arg(s), received 0\n" +
		"  Usage:              graphlume owners <symbol> [flags]\n" +
		"  Help:               graphlume owners --help\n"
	if got := stderr.String(); got != want {
		t.Errorf("stderr:\n%s\nwant:\n%s", got, want)
	}
}

func TestOtherErrorsGetNoUsageHint(t *testing.T) {
	parallelTest(t)
	var b bytes.Buffer
	usageHint(&b, &cobra.Command{Use: "x"}, errors.New("no event topic \"orders\" found"))
	if b.Len() != 0 {
		t.Errorf("a failure that is not an invocation mistake got a usage hint:\n%s", b.String())
	}
	usageHint(&b, &cobra.Command{Use: "x"}, errors.New("unknown flag: --bogus"))
	if !strings.Contains(b.String(), "Usage:") {
		t.Errorf("an unknown flag got no usage hint:\n%s", b.String())
	}
}

// Off a terminal every helper keeps the plain wording scripts match on.
func TestOutputHelpersArePlainOffATerminal(t *testing.T) {
	parallelTest(t)
	var b bytes.Buffer
	warnLine(&b, "graphlume: warning: ", "x")
	errorLine(&b, "y")
	nextStepLine(&b, "Start over:", "graphlume init --force")
	b.WriteString(donePrefix(&b) + successMark(&b) + " " + warnLabel(&b) + "\n")
	want := "graphlume: warning: x\nerror: y\n  Start over:         graphlume init --force\n✔ WARNING\n"
	if b.String() != want {
		t.Errorf("got:\n%q\nwant:\n%q", b.String(), want)
	}
}

// A dry run lists what it would do, not what it did, and process ids read as
// a list rather than a Go slice.
func TestCleanReportWording(t *testing.T) {
	parallelTest(t)
	if got := actionText("Removed .graphlume directory", true); got != "Remove .graphlume directory" {
		t.Errorf("dry run: %q", got)
	}
	if got := actionText("Removed .graphlume directory", false); got != "Removed .graphlume directory" {
		t.Errorf("real run: %q", got)
	}
	if got := joinPIDs([]int{86516, 12}); got != "86516, 12" {
		t.Errorf("pids: %q", got)
	}
	var b bytes.Buffer
	b.WriteString(infoMark(&b) + " " + warnTitle(&b, "[DRY RUN]"))
	if b.String() != "• [DRY RUN]" {
		t.Errorf("plain marks: %q", b.String())
	}
}

// The graded-languages warning names the indexers those languages wait on,
// and offers --allow-repo-build only when a step waits on that opt-in.
func TestGradedIndexersNamesWhatIsMissing(t *testing.T) {
	parallelTest(t)
	plan := indexer.Plan{Steps: []indexer.Step{
		{Project: indexer.Project{Language: indexer.LangPython}, Indexer: "scip-python", NeedsProvision: true},
		{Project: indexer.Project{Language: indexer.LangGo}, Indexer: "scip-go", NeedsProvision: true},
		{Project: indexer.Project{Language: indexer.LangTypeScript}, Indexer: "scip-typescript"},
	}}
	names, repoBuild := gradedIndexers(plan)
	if strings.Join(names, ",") != "scip-python" || repoBuild {
		t.Errorf("python missing: names %v, repoBuild %v", names, repoBuild)
	}
	plan.Steps = append(plan.Steps, indexer.Step{Project: indexer.Project{Language: indexer.LangJava},
		Indexer: "scip-java", Blocked: true, NeedsBuildConsent: true})
	names, repoBuild = gradedIndexers(plan)
	if strings.Join(names, ",") != "scip-java,scip-python" || !repoBuild {
		t.Errorf("java blocked on consent: names %v, repoBuild %v", names, repoBuild)
	}
}
