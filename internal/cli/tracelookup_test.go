package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/stacktrace"
)

// billing/charge.go in writeHookProject holds ChargeCard at lines 4-6.
const chargePanic = `panic: declined

goroutine 1 [running]:
example.com/shop/billing.ChargeCard(0x64)
	/home/runner/work/shop/shop/billing/charge.go:5 +0x1d
runtime.main()
	/usr/local/go/src/runtime/proc.go:283 +0x28
`

// trace-lookup reads the trace from standard input or a file and prints the
// stacktrace tool's answer; --json carries every frame under stack_trace.
func TestTraceLookupReadsStdinAndFile(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeHookProject(t, root)
	for _, args := range [][]string{{"init"}, {"index", "--full"}, {"resolve", "--accuracy", "fast"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}

	out, err := runWithStdin(t, root, chargePanic, "--json", "trace-lookup")
	if err != nil {
		t.Fatalf("trace-lookup --json: %v\n%s", err, out)
	}
	var resp struct {
		StackTrace struct {
			Primary struct {
				Path   string `json:"path"`
				Symbol string `json:"symbol"`
			} `json:"primary"`
			External int `json:"external"`
		} `json:"stack_trace"`
	}
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		t.Fatalf("trace-lookup --json is not JSON: %v\n%s", err, out)
	}
	if p := resp.StackTrace.Primary; p.Path != "billing/charge.go" || p.Symbol != "ChargeCard" {
		t.Fatalf("primary suspect = %+v, want ChargeCard in billing/charge.go:\n%s", p, out)
	}
	if resp.StackTrace.External != 1 {
		t.Errorf("the runtime frame is listed as external:\n%s", out)
	}

	file := filepath.Join(t.TempDir(), "panic.log")
	if err := os.WriteFile(file, []byte(chargePanic), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, root, "trace-lookup", file)
	if err != nil {
		t.Fatalf("trace-lookup %s: %v\n%s", file, err, out)
	}
	if !strings.Contains(out, "Primary suspect: ChargeCard at billing/charge.go:5") {
		t.Errorf("the text answer names the suspect:\n%s", out)
	}
}

// A trace over the cap is refused before anything is opened, and so is an
// empty one.
func TestTraceLookupRefusesOversizeAndEmpty(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	big := strings.Repeat("x", stacktrace.MaxInputBytes+1)
	if out, err := runWithStdin(t, root, big, "trace-lookup"); err == nil || !strings.Contains(err.Error(), "first exception line") {
		t.Errorf("an oversize trace must be refused with a remedy: %v\n%s", err, out)
	}
	if _, err := runWithStdin(t, root, "\n \n", "trace-lookup"); err == nil {
		t.Error("an empty trace must be refused")
	}
}
