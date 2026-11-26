package patterns

import "testing"

func TestConventionDominanceThreshold(t *testing.T) {
	files := map[string]string{
		"a.go": `fmt.Errorf("a: %w", err)
fmt.Errorf("b: %w", err)
fmt.Errorf("c: %w", err)
fmt.Errorf("d: %w", err)
fmt.Errorf("e: %w", err)
errors.Wrap(err, "low")
slog.Info("1")
slog.Info("2")`,
	}
	got := MineConventions(".", files)
	if len(got) != 1 {
		t.Fatalf("expected 1 dominant convention (>=65%% and >=5 samples), got %+v", got)
	}
	if got[0].Category != "error_wrap" || got[0].SampleCount != 5 {
		t.Fatalf("unexpected convention: %+v", got[0])
	}
}
