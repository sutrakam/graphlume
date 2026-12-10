package cli

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/report"
)

func TestVerdictExitCodes(t *testing.T) {
	var ec *ExitCodeError
	err := verdictExit(report.Verdict{Verdict: report.VerdictBlock, Reasons: []string{"policy"}})
	if !errors.As(err, &ec) || ec.Code != 1 || !ec.Silent {
		t.Fatalf("BLOCK: got %v", err)
	}
	for _, v := range []string{report.VerdictReview, report.VerdictApprove} {
		if err := verdictExit(report.Verdict{Verdict: v}); err != nil {
			t.Fatalf("%s must exit 0, got %v", v, err)
		}
	}
}

func TestReviewConfigFile(t *testing.T) {
	dir := t.TempDir()
	cfg, err := loadReviewConfig(dir)
	if err != nil || cfg != report.DefaultReviewConfig() {
		t.Fatalf("missing file: %+v %v", cfg, err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".graphlume"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".graphlume", "review.yml"), []byte("block_verify_facts: 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = loadReviewConfig(dir)
	if err != nil || cfg.BlockVerifyFacts != 3 || !cfg.BlockOnGuard {
		t.Fatalf("got %+v %v", cfg, err)
	}
}
