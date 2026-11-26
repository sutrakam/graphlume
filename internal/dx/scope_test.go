package dx

import (
	"strings"
	"testing"
)

func TestScopeTaskDeterministicBrief(t *testing.T) {
	opts := ScopeOptions{
		Task: "refactor payment service gateway error handling",
		CandidateFiles: []string{
			"internal/payment/service.go",
			"internal/payment/service.pb.go", // generated -> do_not_read
			"package-lock.json",              // lockfile -> do_not_read
			"internal/auth/handler.go",
			"internal/payment/gateway.go",
		},
		RepoConventions: []string{
			`error_wrap: fmt.Errorf("%w") (100.0%)`,
			`logger: slog.InfoContext (80.0%)`,
		},
		RiskScore: 0.82, // Critical
	}

	brief := ScopeTask(opts)

	if brief.RiskTier != "critical" {
		t.Errorf("expected critical risk tier, got %s", brief.RiskTier)
	}

	// Check entry files: payment/service.go and payment/gateway.go should be picked
	if len(brief.EntryFiles) != 2 {
		t.Fatalf("expected 2 entry files, got %d: %v", len(brief.EntryFiles), brief.EntryFiles)
	}
	if brief.EntryFiles[0] != "internal/payment/gateway.go" || brief.EntryFiles[1] != "internal/payment/service.go" {
		t.Errorf("unexpected entry files order: %v", brief.EntryFiles)
	}

	// Check do_not_read
	if len(brief.DoNotRead) != 2 {
		t.Fatalf("expected 2 do_not_read files, got %d: %v", len(brief.DoNotRead), brief.DoNotRead)
	}

	foundPb := false
	for _, dnr := range brief.DoNotRead {
		if strings.Contains(dnr, "service.pb.go") {
			foundPb = true
		}
	}
	if !foundPb {
		t.Errorf("service.pb.go should be in do_not_read")
	}

	// Check recommended tests
	if len(brief.RecommendedTests) != 2 {
		t.Errorf("expected 2 recommended tests, got %d: %v", len(brief.RecommendedTests), brief.RecommendedTests)
	}
}
