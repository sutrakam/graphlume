package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/claudeconfig"
	"github.com/sutrakam/graphlume/internal/lockfile"
)

// Audit 14c: with the index's write lock held (reindex.lock, and a write
// transaction open on index.db, as an index pass holds them), every hook call
// lets the call through (or, for the Grep guard, answers from the index) and
// finishes in under a second. On a loaded machine a
// call may be slow for reasons of its own, so a call is measured against the
// same call with the lock free: the lock may add no wait.
func TestHookCallsUnderTheIndexWriteLock(t *testing.T) {
	parallelTest(t)
	root := hookProject(t)
	big := filepath.Join(root, "billing", "settle.go")
	events := []struct{ name, sub, event string }{
		{"pre-tool Read", "pre-tool", preToolEvent(t, root, "Read", map[string]any{"file_path": big})},
		{"pre-tool Bash", "pre-tool", preToolEvent(t, root, "Bash", map[string]any{"command": "go test ./..."})},
		{"pre-tool Grep", "pre-tool", preToolEvent(t, root, "Grep", map[string]any{"pattern": "ChargeCard"})},
		{"post-tool Read", "post-tool", `{"session_id":"sess-1","cwd":"` + root + `","hook_event_name":"PostToolUse","tool_name":"Read","tool_input":{"file_path":"` + big + `"},"tool_response":"x"}`},
		{"post-tool Edit", "post-tool", `{"session_id":"sess-1","cwd":"` + root + `","hook_event_name":"PostToolUse","tool_name":"Edit","tool_input":{"file_path":"` + big + `"},"tool_response":"x"}`},
		{"freshness", "freshness", `{"hook_event_name":"SessionStart","cwd":"` + root + `"}`},
	}
	call := func(e struct{ name, sub, event string }) time.Duration {
		start := time.Now()
		out, errOut, err := runHook(t, root, strings.NewReader(e.event), "hook", e.sub)
		took := time.Since(start)
		if err != nil || errOut != "" {
			t.Fatalf("%s: %v %q", e.name, err, errOut)
		}
		// The Grep guard answers a search for an indexed name in place of
		// the search: that is its answer from the index, not a stall.
		answered := e.name == "pre-tool Grep" && strings.Contains(out, "GraphLume: ChargeCard is an indexed definition")
		if strings.Contains(out, `"permissionDecision"`) && !answered {
			t.Fatalf("%s did not let the call through: %s", e.name, out)
		}
		return took
	}
	// hold takes the lock as an index pass holds it and returns its release.
	hold := func() func() {
		lock, err := lockfile.TryLock(filepath.Join(root, IndexDir, "reindex.lock"))
		if err != nil {
			t.Fatal(err)
		}
		db, err := openWritable(context.Background(), &Global{}, filepath.Join(root, IndexDir, IndexFile))
		if err != nil {
			t.Fatal(err)
		}
		conn, err := db.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(context.Background(), `BEGIN IMMEDIATE`); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(context.Background(), `CREATE TABLE audit_write_probe (x INTEGER)`); err != nil {
			t.Fatal(err)
		}
		return func() {
			_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
			_ = conn.Close()
			_ = db.Close()
			_ = lock.Unlock()
		}
	}

	release := hold()
	// The index can still be read: the Read is answered with its outline.
	if a, ok := preToolUse(t, root, "Read", map[string]any{"file_path": big}); !ok || !strings.Contains(a.Hook.Context, "func Settle") {
		t.Errorf("under the write lock the Read was not answered from the index: %+v", a)
	}
	release()

	// Each call under the lock is paired with the same call just after it
	// is released, so both run under the same load. A pair over the bound
	// is run again (up to three times) before it counts, so one stall of a
	// loaded machine does not.
	const calls = 100
	for i := range calls {
		e := events[i%len(events)]
		var locked, free time.Duration
		for try := 0; try < 3; try++ {
			release := hold()
			locked = call(e)
			release()
			free = call(e)
			if locked < time.Second || locked-free <= 250*time.Millisecond {
				break
			}
		}
		if locked >= time.Second && locked-free > 250*time.Millisecond {
			t.Errorf("%s (call %d) took %s under the lock, %s without it", e.name, i, locked, free)
		}
	}
}

// Audit 14c: a command the user's rules decide is never rewritten, so a deny
// or ask rule still stops it and an allow rule still approves it. Claude Code
// matches its rules against the command the hook hands back; rewritten, the
// original's rule would not be found. Rules are read from the user's
// settings, the project's and the project's local ones.
func TestPreToolLeavesCommandsTheUsersRulesDecide(t *testing.T) {
	home := isolateHome(t)
	root := hookProject(t)
	// The rules below name the wrapper as "graphlume", which is how the hook
	// writes it only when the shell would find it. An installed copy is not
	// to be counted on, so one is put on PATH.
	bin := t.TempDir()
	name := "graphlume"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755); err != nil { //nolint:gosec // a stand-in on a test PATH
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	const cmd = "go test ./..."
	for _, c := range []struct {
		name, file, settings string
		wrapped              bool
	}{
		{"no rule", "", "", true},
		{"user deny", filepath.Join(home, ".claude", "settings.json"), `{"permissions":{"deny":["Bash(go test:*)"]}}`, false},
		{"user ask", filepath.Join(home, ".claude", "settings.json"), `{"permissions":{"ask":["Bash(go test ./...)"]}}`, false},
		{"user allow", filepath.Join(home, ".claude", "settings.json"), `{"permissions":{"allow":["Bash(go test:*)"]}}`, false},
		{"project deny", filepath.Join(root, ".claude", "settings.json"), `{"permissions":{"deny":["Bash(go test *)"]}}`, false},
		{"project local allow", filepath.Join(root, ".claude", "settings.local.json"), `{"permissions":{"allow":["Bash(go test:*)"]}}`, false},
		{"wrapper denied", filepath.Join(root, ".claude", "settings.local.json"), `{"permissions":{"deny":["Bash(graphlume:*)"]}}`, false},
		{"both forms allowed", filepath.Join(root, ".claude", "settings.local.json"),
			`{"permissions":{"allow":["Bash(go test:*)","Bash(graphlume hook wrap -- go test *)"]}}`, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.file != "" {
				if err := os.MkdirAll(filepath.Dir(c.file), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(c.file, []byte(c.settings), 0o600); err != nil {
					t.Fatal(err)
				}
				defer func() { _ = os.Remove(c.file) }()
			}
			a, ok := preToolUse(t, root, "Bash", map[string]any{"command": cmd})
			if ok != c.wrapped {
				t.Fatalf("wrapped=%v, want %v: %+v", ok, c.wrapped, a)
			}
			if ok && (a.Hook.Decision != "" || !strings.HasSuffix(a.Hook.Input["command"].(string), "hook wrap -- "+cmd)) {
				t.Errorf("%+v", a)
			}
		})
	}
}

// Audit 14c: every matcher `init --claude` registers covers exactly the tools
// it names: Claude Code reads a matcher of letters, digits, _ and | as a list
// of tool names and anything else as an unanchored regular expression, so a
// regular expression must be anchored.
func TestInitClaudeMatchersAreExactToolNames(t *testing.T) {
	isolateHome(t)
	root := isolate(t)
	if out, err := run(t, root, "init", "--claude"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	data, err := claudeconfig.ReadFile(filepath.Join(root, ".claude", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	tools := []string{"Bash", "BashOutput", "KillBash", "Read", "ReadFile", "NotebookRead", "mcp__fs__Read", "mcp__fs__read_file",
		"Grep", "mcp__x__Grep", "Glob", "Write", "TodoWrite", "mcp__fs__write_file", "Edit", "MultiEdit", "NotebookEdit", "mcp__fs__Edit",
		"mcp__graphlume__graphlume", "mcp__graphlume__search", "mcp__graphlumex__search", "mcp__other__graphlume", "WebFetch", "Task"}
	want := map[string][]string{
		"PreToolUse graphlume hook pre-tool":   {"Bash", "Read", "Grep", "Glob", "Write"},
		"PreToolUse graphlume hook caller":     {"mcp__graphlume__graphlume", "mcp__graphlume__search"},
		"PostToolUse graphlume hook post-tool": {"Bash", "Read", "Write", "Edit", "MultiEdit", "mcp__graphlume__graphlume", "mcp__graphlume__search"},
		"PostToolUse graphlume hook freshness": {"Bash"},
	}
	list := regexp.MustCompile(`^[A-Za-z0-9_|]+$`)
	seen := 0
	for _, event := range []string{"PreToolUse", "PostToolUse"} {
		for _, g := range s.Hooks[event] {
			for _, h := range g.Hooks {
				key := event + " " + h.Command
				names, ok := want[key]
				if !ok {
					continue
				}
				seen++
				anchored := strings.HasPrefix(g.Matcher, "^") && strings.HasSuffix(g.Matcher, "$")
				if !list.MatchString(g.Matcher) && !anchored {
					t.Errorf("%s: matcher %q is neither a list of names nor anchored", key, g.Matcher)
				}
				var got []string
				for _, tool := range tools {
					if (claudeconfig.Hook{Matcher: g.Matcher}).Covers(tool) {
						got = append(got, tool)
					}
				}
				slices.Sort(got)
				exp := slices.Clone(names)
				slices.Sort(exp)
				if !slices.Equal(got, exp) {
					t.Errorf("%s: matcher %q covers %v, want %v", key, g.Matcher, got, exp)
				}
			}
		}
	}
	if seen != len(want) {
		t.Errorf("found %d of the %d hooks:\n%s", seen, len(want), data)
	}
}
