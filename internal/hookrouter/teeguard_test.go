package hookrouter

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadGuardDeniesTeeDir(t *testing.T) {
	r := router(t, &fakeIndex{}, Rules{})
	r.Config.ReadGuard = false // the tee guard holds whatever the outline guard is set to
	tee := filepath.Join(r.Root, ".graphlume", "tee")
	if err := os.MkdirAll(filepath.Join(tee, "raw"), 0o750); err != nil {
		t.Fatal(err)
	}
	write := func(rel, s string) string {
		p := filepath.Join(tee, filepath.FromSlash(rel))
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	clean := write("20261209-120000-0123abcd.log", "FAIL: x\nGITHUB_TOKEN=[REDACTED:github-token]\n")
	secret := "GITHUB_TOKEN=ghp_0123456789abcdefghijklmnopqrstuvwxyzAB\n"
	other := filepath.Join(t.TempDir(), ".graphlume", "tee", "raw", "x.log")
	for name, p := range map[string]string{
		"raw copy":        write("raw/20261209-120000-0123abcd.log", secret),
		"spill file":      write("123-abc.partial", "anything"),
		"unredacted log":  write("20261209-120000-0123abce.log", "FAIL\n"+secret),
		"relative":        ".graphlume/tee/raw/20261209-120000-0123abcd.log",
		"through dot-dot": "src/../.graphlume/tee/raw/20261209-120000-0123abcd.log",
		"another project": other,
		"missing":         filepath.Join(tee, "nothing.log"),
		"the directory":   tee,
		"with a range":    write("raw/y.log", secret),
	} {
		in := Input{SessionID: "s1", ToolName: "Read", CWD: r.Root, ToolInput: map[string]any{"file_path": p}}
		if name == "with a range" {
			in.ToolInput["offset"], in.ToolInput["limit"] = 1, 5
		}
		out, _, _ := r.Dispatch(context.Background(), in)
		if out == nil || out.Hook.Decision != "deny" || !strings.Contains(out.Hook.Reason, ".graphlume/tee") {
			t.Errorf("%s: %s was not denied: %+v", name, p, out)
		}
	}
	// A log tee wrote, with its credentials already redacted, is the one the
	// agent was pointed to: it passes.
	in := Input{SessionID: "s1", ToolName: "Read", CWD: r.Root, ToolInput: map[string]any{"file_path": clean}}
	if out, _, _ := r.Dispatch(context.Background(), in); out != nil {
		t.Errorf("the redacted log was denied: %+v", out.Hook)
	}
}
