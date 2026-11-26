package temporal

import (
	"strings"
	"testing"
)

func TestHotspotScoreAndRedaction(t *testing.T) {
	raw := `COMMIT|abc123|Revert "fix payment timeout" contact dev@example.com
internal/pay/callback.go

COMMIT|def456|fix regression in callback
internal/pay/callback.go

COMMIT|ghi789|chore: format
internal/pay/other.go
`
	got := ParseGitLogOutput(raw, 30)
	if len(got) != 2 {
		t.Fatalf("expected 2 file hotspots, got %d", len(got))
	}
	cb := got[0]
	if cb.Path != "internal/pay/callback.go" {
		t.Fatalf("expected callback.go first, got %s", cb.Path)
	}
	// 2 edits + 3*1 revert + 2*2 bugfixes = 9
	if cb.Score != 9 {
		t.Fatalf("expected score 9, got %d", cb.Score)
	}
	if cb.Advisory == "" {
		t.Fatalf("expected non-empty hotspot advisory for score >= 6")
	}
	if strings.Contains(cb.LastSubject, "dev@example.com") {
		t.Fatalf("email PII leaked into subject: %q", cb.LastSubject)
	}
}
