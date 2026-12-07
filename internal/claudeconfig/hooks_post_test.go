package claudeconfig

import (
	"encoding/json"
	"strings"
	"testing"
)

const postEntry = `{"matcher": "^(Read|mcp__graphlume__.*)$", "hooks": [{"type": "command", "command": "graphlume hook post-tool", "timeout": 5}]}`

func TestSetHooksAddsBoth(t *testing.T) {
	got, err := SetHooks([]byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(got) || !strings.Contains(string(got), `"PreToolUse"`) || !strings.Contains(string(got), `"PostToolUse": [`+postEntry+`]`) {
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
