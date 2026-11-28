package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestInvocationErrorsShowUsageAndHelp(t *testing.T) {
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
