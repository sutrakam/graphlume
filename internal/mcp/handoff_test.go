package mcp

import (
	"strings"
	"testing"

	devctx "github.com/satyendrakumarsingh/graphlume/internal/context"
)

func TestHandoffParseUnifiedDiffHunks(t *testing.T) {
	diff := `diff --git a/pkg/auth/login.go b/pkg/auth/login.go
index 111..222 100644
--- a/pkg/auth/login.go
+++ b/pkg/auth/login.go
@@ -42,3 +42,5 @@ func Login() {
@@ -80,0 +82,4 @@ func NewHelper() {
diff --git a/pkg/auth/old.go b/pkg/auth/old.go
deleted file mode 100644
--- a/pkg/auth/old.go
+++ /dev/null
@@ -1,10 +0,0 @@
`
	hunks := parseUnifiedDiffHunks(diff)
	if len(hunks) != 2 {
		t.Fatalf("expected 2 hunks (deleted file skipped), got %d: %+v", len(hunks), hunks)
	}
	if hunks[0].File != "pkg/auth/login.go" || hunks[0].OldStart != 42 || hunks[0].OldCount != 3 || hunks[0].NewStart != 42 || hunks[0].NewCount != 5 {
		t.Fatalf("unexpected hunk 0: %+v", hunks[0])
	}
	if hunks[1].OldStart != 80 || hunks[1].OldCount != 0 || hunks[1].NewStart != 82 || hunks[1].NewCount != 4 {
		t.Fatalf("unexpected hunk 1 (pure insertion): %+v", hunks[1])
	}
}

func TestHandoffBudgetTruncation(t *testing.T) {
	c := HandoffCapsule{
		BaseRef:    "abc123456789",
		IndexStale: true,
		Caveats:    []string{"Index built at abc1234; HEAD is def5678."},
		ModifiedSymbols: []devctx.GroundedSymbol{
			{Name: "Login", File: "pkg/auth/login.go", StartLine: 10, EndLine: 30, Confidence: "exact"},
		},
		TruncatedCounts: make(map[string]int),
	}
	for i := 0; i < 40; i++ {
		c.ExactCallers = append(c.ExactCallers, devctx.GroundedSymbol{
			Name: "CallerVeryLongSymbolName", File: "pkg/api/handler_very_long_path.go", StartLine: 100 + i,
		})
		c.InferredCallers = append(c.InferredCallers, devctx.GroundedSymbol{
			Name: "InferredSymbolName", File: "pkg/worker/job.go", StartLine: 10 + i, Confidence: "medium",
		})
	}

	out := formatHandoffCapsule(&c, 180)
	if !strings.Contains(out, "Index built at abc1234") {
		t.Fatalf("staleness caveat must never be dropped: %s", out)
	}
	if !strings.Contains(out, "Login (pkg/auth/login.go:10-30, exact)") {
		t.Fatalf("modified symbol must never be dropped: %s", out)
	}
	if len(c.TruncatedCounts) == 0 {
		t.Fatalf("expected lower-priority lists to record truncation counts")
	}
	if !strings.Contains(out, "more)") {
		t.Fatalf("expected (+N more) marker in truncated output: %s", out)
	}
}
