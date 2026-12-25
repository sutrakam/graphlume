package hookledger

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShown(t *testing.T) {
	ctx, root, t0 := context.Background(), t.TempDir(), time.Now().Add(-time.Minute)
	if err := os.Mkdir(filepath.Join(root, ".graphlume"), 0o750); err != nil {
		t.Fatal(err)
	}
	file, text := FileKey(root, "a.go"), Hash("text")
	RecordRead(ctx, root, ReadRow{Session: "s1", Time: t0, Hash: file, Bytes: 9000, Part: Part{Offset: 5, Limit: 90, Hash: text}})
	RecordRead(ctx, root, ReadRow{Session: "s1", Time: t0, Hash: file, Bytes: 10})
	shown := func(sess string, offset, limit int, since time.Time) bool {
		t.Helper()
		l, err := Open(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = l.Close() }()
		hash, bytes, ok, err := l.Shown(ctx, sess, file, offset, limit, since)
		if err != nil || ok && (hash != text || bytes != 9000) {
			t.Fatalf("%q %d %v", hash, bytes, err)
		}
		return ok
	}
	if !shown("s1", 5, 90, t0) {
		t.Error("the Read is not known")
	}
	if shown("s1", 0, 0, t0) || shown("s2", 5, 90, t0) || shown(ConversationID("s1", "helper"), 5, 90, t0) || shown("s1", 5, 90, t0.Add(time.Second)) {
		t.Error("another range, session, agent or time has the Read")
	}
	// Told once that it has the text, an agent that asks again gets it.
	Spool(root, Row{Session: "s1", Time: t0.Add(5 * time.Second), Tool: "Read", Hash: file, Route: RouteRead})
	if shown("s1", 5, 90, t0) {
		t.Error("the Read is answered a second time")
	}
	RecordRead(ctx, root, ReadRow{Session: "s1", Time: t0.Add(10 * time.Second), Hash: file, Bytes: 9000, Part: Part{Offset: 5, Limit: 90, Hash: text}})
	if !shown("s1", 5, 90, t0) {
		t.Error("read whole again, it is not known")
	}
	ForgetShown(ctx, root, "s1")
	if shown("s1", 5, 90, t0) {
		t.Error("known after the context was compacted")
	}
}

func TestCaller(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	now := time.Now()
	NoteCaller("call-1", "s", "", now)
	if entries, _ := os.ReadDir(filepath.Join(home, ".graphlume", callerDir)); len(entries) != 0 {
		t.Errorf("the main conversation left %d notes", len(entries))
	}
	NoteCaller("call-1", "s", "helper-a", now)
	NoteCaller("call-2", "s", "helper-b", now)
	agent := func(callID string) string { a, _ := Caller(callID); return a }
	a, b := agent("call-1"), agent("call-2")
	if a != AgentKey("helper-a") || b != AgentKey("helper-b") || a == b || agent("call-3") != "" || agent("") != "" {
		t.Errorf("callers %q and %q", a, b)
	}
	dir := filepath.Join(home, ".graphlume", callerDir)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("%d notes, %v", len(entries), err)
	}
	for _, e := range entries {
		text, err := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // a test directory
		if err != nil || strings.Contains(e.Name()+string(text), "helper") || strings.Contains(e.Name(), "call") {
			t.Errorf("%s holds %q, %v", e.Name(), text, err)
		}
	}
	NoteCaller("call-4", "s", "helper-a", now.Add(callerKeep+time.Minute))
	if agent("call-1") != "" || agent("call-4") != a {
		t.Error("old notes stay, or the new one does not")
	}
}

// A narrowing by a hook that could not say which agent was reading is settled
// by the helper's own whole-file Read.
func TestAHelpersReadSettlesItsParentsNarrowing(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".graphlume"), 0o750); err != nil {
		t.Fatal(err)
	}
	l, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	h := FileKey(root, "a.go")
	for i, r := range []ReadRow{{Session: "s1", Ranged: true, Rewritten: true}, {Session: "s2"}, {Session: ConversationID("s1", "helper")}} {
		r.Hash, r.Time = h, time.Now()
		if err := l.AddRead(ctx, r); err != nil {
			t.Fatal(err)
		}
		if got, err := l.NarrowedUnread(ctx, "s1", h); err != nil || got != (i < 2) {
			t.Errorf("after row %d: unread=%v, %v", i, got, err)
		}
	}
}
