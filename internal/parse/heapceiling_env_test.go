package parse

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestHeapCeilingIsOnlySetWhenAsked(t *testing.T) {
	t.Setenv(heapCeilingEnv, "")
	_ = os.Unsetenv(heapCeilingEnv)
	DisableHeapCeilingUnlessSet()
	if v, _ := os.LookupEnv(heapCeilingEnv); v != "0" {
		t.Fatalf("%s = %q, want 0", heapCeilingEnv, v)
	}
	t.Setenv(heapCeilingEnv, "4096")
	DisableHeapCeilingUnlessSet()
	if v := os.Getenv(heapCeilingEnv); v != "4096" {
		t.Fatalf("a value the user set was overwritten: %q", v)
	}
}

func TestHeapCeilingDefaultOn(t *testing.T) {
	t.Setenv(heapCeilingEnv, "")
	_ = os.Unsetenv(heapCeilingEnv)
	EnableHeapCeilingUnlessSet()
	if v := os.Getenv(heapCeilingEnv); v != strconv.Itoa(defaultHeapCeilingMB) || defaultHeapCeilingMB <= 0 {
		t.Fatalf("%s = %q, want the default %d", heapCeilingEnv, v, defaultHeapCeilingMB)
	}
	t.Setenv(heapCeilingEnv, "0")
	EnableHeapCeilingUnlessSet()
	if v := os.Getenv(heapCeilingEnv); v != "0" {
		t.Fatalf("a value the user set was overwritten: %q", v)
	}
}

// TestOversizedParseFallsBackToText runs in a child process because the
// library reads the ceiling once, at its first parse.
func TestOversizedParseFallsBackToText(t *testing.T) {
	if os.Getenv("GRAPHLUME_CEILING_CHILD") == "1" {
		var b strings.Builder
		b.WriteString("package big\n\n")
		for i := 0; b.Len() < 512<<10; i++ {
			fmt.Fprintf(&b, "func F%d(a, b int) int {\n\tif a > b {\n\t\treturn a - b + %d\n\t}\n\treturn b - a\n}\n\n", i, i)
		}
		p := NewRegistry().ForLanguage("go")
		res, err := p.Parse(context.Background(), "big.go", []byte(b.String()))
		if err != nil || res == nil {
			t.Fatalf("parse: %v", err)
		}
		// The ceiling measures the whole process heap, so the stop depends on
		// the run, not the bytes: it is reported as out of budget (never cached),
		// not as a text-only file.
		if res.Status != StatusPartial || res.Reason != model.ParseReasonBudgetExceeded {
			t.Fatalf("status %v reason %v err %v, want a partial, out-of-budget file", res.Status, res.Reason, res.Err)
		}
		if len(res.Symbols) != 0 {
			t.Errorf("%d symbols from a file stopped by the ceiling", len(res.Symbols))
		}
		if res.Err == nil || !strings.Contains(res.Err.Error(), "heap ceiling") {
			t.Errorf("no note naming the ceiling: %v", res.Err)
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestOversizedParseFallsBackToText$")
	cmd.Env = append(os.Environ(), "GRAPHLUME_CEILING_CHILD=1", heapCeilingEnv+"=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}
}
