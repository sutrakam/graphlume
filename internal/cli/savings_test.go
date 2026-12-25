package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/claudeconfig"
	"github.com/sutrakam/graphlume/internal/hookledger"
)

func gapCodes(r savingsReport) string {
	var c []string
	for _, g := range r.Gaps {
		c = append(c, g.Code)
	}
	return strings.Join(c, " ")
}

// TestSavingsSayWhatHoldsThemBack: a project that saves nothing is told why.
func TestSavingsSayWhatHoldsThemBack(t *testing.T) {
	home := isolateHome(t)
	root := isolate(t)
	ctx := context.Background()
	report := func() savingsReport {
		t.Helper()
		v, err := newSavingsSource(root).report(ctx, 7)
		if err != nil {
			t.Fatal(err)
		}
		return v.(savingsReport)
	}
	if got := report(); gapCodes(got) != "no_hook no_index" || got.Hook || got.Index || got.Recent == nil {
		t.Errorf("nothing set up: %+v", got)
	}
	settings := filepath.Join(root, ".claude", "settings.json")
	must(t, os.MkdirAll(filepath.Dir(settings), 0o700))
	data, err := claudeconfig.SetHook(nil)
	must(t, err)
	must(t, os.WriteFile(settings, data, 0o600))
	must(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o700))
	must(t, os.WriteFile(filepath.Join(home, ".claude", "settings.json"),
		[]byte(`{"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "squeeze hook TOKEN_IN_ARGS"}, {"type": "command", "command": "sh check.sh"}]}]}}`), 0o600))
	got := report()
	if gapCodes(got) != "no_calls no_index no_recorder other_hook" || !strings.Contains(got.Gaps[3].What, "(squeeze)") {
		t.Errorf("a hook with no index: %+v", got.Gaps)
	}

	now, code := time.Now(), 0
	for range 60 {
		hookledger.Record(ctx, root, hookledger.Row{Time: now.Add(-time.Minute), Tool: "Bash", Hash: hookledger.Hash("x"), Route: hookledger.RoutePassthrough})
	}
	hookledger.Record(ctx, root, hookledger.Row{Time: now.Add(-time.Second), Tool: "Bash", Hash: hookledger.Hash("a"), Route: hookledger.RouteWrap, Raw: 40000, Compressed: 4000, ExitCode: &code})
	data, err = claudeconfig.SetHooks(data)
	must(t, err)
	must(t, os.WriteFile(settings, data, 0o600))
	must(t, os.MkdirAll(filepath.Dir(projectIndexPath(root)), 0o700))
	must(t, os.WriteFile(projectIndexPath(root), nil, 0o600))
	got = report()
	if gapCodes(got) != "other_hook mostly_passed" {
		t.Errorf("all set up: %+v", got.Gaps)
	}
	const saved = (hookledger.WrapMaxBytes - 4000) / 4 // of 40,000 bytes, those Claude Code would have shown
	if len(got.Recent) != 1 || got.Recent[0].Saved != saved || got.TotalSaved != saved || got.ByDay[len(got.ByDay)-1].Saved != saved {
		t.Errorf("recent %+v, total %d", got.Recent, got.TotalSaved)
	}
	out, err := run(t, root, "gain")
	if err != nil || !strings.Contains(out, "Held back: another hook also handles shell commands (squeeze)") || strings.Contains(out, "TOKEN_IN_ARGS") {
		t.Errorf("%v\n%s", err, out)
	}
}

// TestSavingsCountADayThatOnlyReadBack: on a day whose only entry is a read of
// kept output, what that read cost is the day's figure, not a missing day.
func TestSavingsCountADayThatOnlyReadBack(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	ctx := context.Background()
	now, code := time.Now(), 0
	yesterday := now.AddDate(0, 0, -1)
	hookledger.Record(ctx, root, hookledger.Row{Time: yesterday, Tool: "Bash", Hash: hookledger.Hash("a"), Route: hookledger.RouteWrap, Raw: 40000, Compressed: 4000, ExitCode: &code})
	must(t, hookledger.RecordEvent(ctx, root, hookledger.Event{Time: now, Source: hookledger.SourceSandboxQuery, Shown: 8000}))
	v, err := newSavingsSource(root).report(ctx, 7)
	must(t, err)
	got := v.(savingsReport)
	var sum int64
	for _, d := range got.ByDay {
		sum += d.Saved
	}
	if got.Today != -2000 || sum != got.TotalSaved || got.TotalSaved != 4500 {
		t.Errorf("today %d, days %+v add up to %d, total %d", got.Today, got.ByDay, sum, got.TotalSaved)
	}
}
