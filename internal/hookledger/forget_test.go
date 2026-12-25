package hookledger

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestForgetMarks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	now := time.Now()
	if Forgot("s") != "" || !ForgotAt("s").IsZero() {
		t.Fatal("a conversation never marked has a mark")
	}
	NoteForget("", now)
	NoteForget("s", now)
	first := Forgot("s")
	if first == "" || !ForgotAt("s").Equal(now) {
		t.Errorf("mark %q at %v, want one at %v", first, ForgotAt("s"), now)
	}
	if Forgot("other") != "" || Forgot("") != "" {
		t.Error("another conversation has the mark")
	}
	NoteForget("s", now.Add(time.Nanosecond))
	if second := Forgot("s"); second == "" || second == first {
		t.Errorf("the second mark is %q, the first was %q", second, first)
	}

	// What is not a mark is no mark.
	p, _ := forgetPath("s")
	if err := os.WriteFile(p, []byte("nonsense"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := Forgot("s"); got != "" {
		t.Errorf("a damaged mark reads as %q", got)
	}

	// Marks too old to matter go when the next is made, and calls' notes too.
	NoteForget("later", now.Add(forgetKeep+time.Hour))
	if e, _ := os.ReadDir(filepath.Dir(p)); len(e) != 1 {
		t.Errorf("%d marks are left, want the new one", len(e))
	}
}

func TestCallerNoteSaysAgentAndMark(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	now := time.Now()
	NoteForget("s", now)
	mark := Forgot("s")
	helper := ConversationID("s", "a1")
	for _, c := range []struct{ call, conversation, agentID, agent, forgot string }{
		{"c1", "s", "", "", mark},
		{"c2", helper, "a1", AgentKey("a1"), ""},
		{"c3", "t", "", "", ""},
	} {
		NoteCaller(c.call, c.conversation, c.agentID, now)
		if agent, forgot := Caller(c.call); agent != c.agent || forgot != c.forgot {
			t.Errorf("%s: noted as %q %q, want %q %q", c.call, agent, forgot, c.agent, c.forgot)
		}
	}
	NoteForget(helper, now.Add(time.Second))
	NoteCaller("c4", helper, "a1", now)
	if agent, forgot := Caller("c4"); agent != AgentKey("a1") || forgot != Forgot(helper) || forgot == "" {
		t.Errorf("a compacted helper's call is noted as %q %q", agent, forgot)
	}
}
