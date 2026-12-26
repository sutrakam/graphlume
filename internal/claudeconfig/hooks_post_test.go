package claudeconfig

import (
	"encoding/json"
	"strings"
	"testing"
)

const postEntry = `{"matcher": "^(Bash|Read|Edit|Write|MultiEdit|mcp__graphlume__.*)$", "hooks": [{"type": "command", "command": "graphlume hook post-tool", "timeout": 5}]}`

func TestSetHooksAddsBoth(t *testing.T) {
	got, err := SetHooks([]byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(got) || !strings.Contains(string(got), `"PreToolUse"`) || !strings.Contains(string(got), `"PostToolUse": [`+postEntry+`, `) {
		t.Fatalf("got %s", got)
	}
	again, err := SetHooks(got)
	if err != nil || string(again) != string(got) {
		t.Fatalf("not idempotent:\n%s\n%s", got, again)
	}
}

// An install from before the Write interlock keeps its entry and gains one for
// Write alone; nothing of the user's is rewritten.
func TestSetHookAddsWriteToAnOldInstall(t *testing.T) {
	old := `{"hooks": {"PreToolUse": [{"matcher": "Bash|Read|Grep", "hooks": [{"type": "command", "command": "graphlume hook pre-tool", "timeout": 5}]}]}}`
	got, err := SetHook([]byte(old))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"hooks": {"PreToolUse": [{"matcher": "Bash|Read|Grep", "hooks": [{"type": "command", "command": "graphlume hook pre-tool", "timeout": 5}]}, {"matcher": "Write", "hooks": [{"type": "command", "command": "graphlume hook pre-tool", "timeout": 5}]}]}}`
	if string(got) != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if again, _ := SetHook(got); string(again) != string(got) {
		t.Fatalf("a second run changed it again: %s", again)
	}
}

// An install from before the edit check keeps its PostToolUse entry and
// gains one for the edit tools alone, and the matchers cover what they name.
func TestSetPostHookAddsEditsToAnOldInstall(t *testing.T) {
	old := `{"hooks": {"PostToolUse": [{"matcher": "^(Read|mcp__graphlume__.*)$", "hooks": [{"type": "command", "command": "graphlume hook post-tool", "timeout": 5}]}]}}`
	got, err := SetPostHook([]byte(old))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"hooks": {"PostToolUse": [{"matcher": "^(Read|mcp__graphlume__.*)$", "hooks": [{"type": "command", "command": "graphlume hook post-tool", "timeout": 5}]}, {"matcher": "^(Edit|Write|MultiEdit)$", "hooks": [{"type": "command", "command": "graphlume hook post-tool", "timeout": 5}]}, {"matcher": "^Bash$", "hooks": [{"type": "command", "command": "graphlume hook post-tool", "timeout": 5}]}]}}`
	if string(got) != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if again, _ := SetPostHook(got); string(again) != string(got) {
		t.Fatalf("a second run changed it again: %s", again)
	}
	for _, m := range []string{PostHookMatcher, PostEditMatcher} {
		h := Hook{Matcher: m}
		if !h.Covers("Edit") || !h.Covers("Write") || !h.Covers("MultiEdit") || h.Covers("mcp__x__EditFile") || h.Covers("NotebookEdit") {
			t.Errorf("%s covers the wrong tools", m)
		}
	}
}

func TestRemoveHookRemovesBoth(t *testing.T) {
	both, err := SetHooks([]byte(others))
	if err != nil {
		t.Fatal(err)
	}
	got, err := RemoveHook(both)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "graphlume hook") || !strings.Contains(string(got), "fmt.sh") || !strings.Contains(string(got), "guard.sh") {
		t.Fatalf("got %s", got)
	}
}

// The SessionStart hook `setup --hooks` writes is GraphLume's too, so
// RemoveHook takes it out, leaving another SessionStart hook alone; it was
// left behind to run a removed graphlume at every session start.
func TestRemoveHookRemovesTheSessionStartHook(t *testing.T) {
	ours := `{"hooks": [{"type": "command", "command": "graphlume --project '/repo' agent --guidance", "timeout": 10}]}`
	theirs := `{"hooks": [{"type": "command", "command": "welcome.sh"}]}`
	got, err := RemoveHook([]byte(`{"hooks": {"SessionStart": [` + theirs + `, ` + ours + `]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(got) || strings.Contains(string(got), "agent --guidance") || !strings.Contains(string(got), "welcome.sh") {
		t.Fatalf("got %s", got)
	}
	got, err = RemoveHook([]byte(`{"model": "x", "hooks": {"SessionStart": [` + ours + `]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(got) || strings.Contains(string(got), "hooks") || !strings.Contains(string(got), `"model": "x"`) {
		t.Fatalf("got %s", got)
	}
	if !(Hook{Command: `/usr/local/bin/graphlume --project "/a b" agent --guidance`}).OursSession() ||
		(Hook{Command: "other agent --guidance"}).OursSession() {
		t.Fatal("OursSession")
	}
}

func TestOursPost(t *testing.T) {
	if !(Hook{Command: "graphlume hook post-tool"}).OursPost() || (Hook{Command: "graphlume hook pre-tool"}).OursPost() {
		t.Fatal("OursPost")
	}
	if !(Hook{Matcher: PostHookMatcher}).Covers("mcp__graphlume__explore") || (Hook{Matcher: PostHookMatcher}).Covers("mcp__x__ReadFile") {
		t.Fatal("the post matcher must be anchored")
	}
}

// The freshness hook is added once to SessionStart and to PostToolUse for
// Bash, and RemoveHook takes both out and nothing else.
func TestSetFreshnessHookIsIdempotentAndRemovable(t *testing.T) {
	theirs := `{"hooks": [{"type": "command", "command": "welcome.sh"}]}`
	got, err := SetFreshnessHook([]byte(`{"hooks": {"SessionStart": [` + theirs + `]}}`))
	if err != nil {
		t.Fatal(err)
	}
	again, err := SetFreshnessHook(got)
	if err != nil || string(again) != string(got) {
		t.Fatalf("not idempotent:\n%s\n%s", got, again)
	}
	starts, _ := SessionStartHooks(got)
	posts, _ := PostToolHooks(got)
	if len(starts) != 2 || !starts[1].OursFreshness() || len(posts) != 1 || posts[0].Matcher != FreshnessHookMatcher || !posts[0].OursFreshness() {
		t.Fatalf("starts %+v posts %+v", starts, posts)
	}
	gone, err := RemoveHook(got)
	if err != nil || !json.Valid(gone) || strings.Contains(string(gone), "freshness") || !strings.Contains(string(gone), "welcome.sh") {
		t.Fatalf("%s %v", gone, err)
	}
}

// A hook or status line written as gl, the short link to the same binary, is
// GraphLume's too: a second setup must not add it again.
func TestOursAcceptsGL(t *testing.T) {
	if !(Hook{Command: "/opt/homebrew/bin/gl hook freshness"}).OursFreshness() {
		t.Error("gl freshness hook not ours")
	}
	if !(Hook{Command: "gl agent --guidance"}).OursSession() {
		t.Error("gl session hook not ours")
	}
	if !(Hook{Command: "gl hook post-tool"}).OursPost() {
		t.Error("gl post hook not ours")
	}
	if !(StatusLine{Command: "gl statusline"}).Ours() {
		t.Error("gl status line not ours")
	}
	if (Hook{Command: "glow hook freshness"}).OursFreshness() || (StatusLine{Command: "glow statusline"}).Ours() {
		t.Error("glow taken for ours")
	}
}
