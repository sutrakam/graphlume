package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/sharedstore"
)

// TestLockAcrossWorktrees: what one worktree locks, the other cannot, is told
// of when it edits the file, and can lock once it is released.
func TestLockAcrossWorktrees(t *testing.T) {
	isolateHome(t)
	root := hookProject(t)
	gitRepo(t, root, nil)
	other := filepath.Join(t.TempDir(), "wt")
	gitRun(t, root, "worktree", "add", "-q", "-b", "side", other)

	acquire := func(dir string, args ...string) (held, conflicts []sharedstore.Lock, code int) {
		t.Helper()
		out, err := run(t, dir, append([]string{"--json", "lock", "acquire"}, args...)...)
		var rep struct{ Held, Conflicts []sharedstore.Lock }
		if jerr := json.Unmarshal([]byte(out[:strings.LastIndex(out, "}")+1]), &rep); jerr != nil {
			t.Fatalf("%v: %v\n%s", args, jerr, out)
		}
		return rep.Held, rep.Conflicts, exitCodeOf(err)
	}
	held, _, code := acquire(other, "billing/charge.go::ChargeCard", "--note", "changing the retry")
	if code != 0 || len(held) != 1 || held[0].Path != "billing/charge.go" || held[0].Symbol != "ChargeCard" {
		t.Fatalf("exit %d, %+v", code, held)
	}
	if _, conf, code := acquire(root, filepath.Join(root, "billing")+"/"); code != exitCodeVerdict || len(conf) != 1 || conf[0].ID != held[0].ID {
		t.Errorf("a lock over it from the main tree: exit %d, %+v", code, conf)
	}
	if _, _, code := acquire(root, "billing/settle.go"); code != 0 {
		t.Errorf("another file: exit %d", code)
	}

	// The post-edit hook in the main tree names the lock, not its note; in the
	// worktree that holds it, it is silent.
	charge := filepath.Join(root, "billing", "charge.go")
	src, err := os.ReadFile(charge)
	must(t, err)
	must(t, os.WriteFile(charge, append(src, "\n// Reviewed.\n"...), 0o600))
	out := postToolEdit(t, hookUntimed(), root, "Edit", charge)
	if !strings.Contains(out, "holds a lock on billing/charge.go::ChargeCard until") || strings.Contains(out, "changing the retry") {
		t.Errorf("the edit note: %s", out)
	}
	if out, err := run(t, root, "lock", "list"); err != nil || !strings.Contains(out, "(changing the retry)") || !strings.Contains(out, "this worktree") {
		t.Errorf("%v\n%s", err, out)
	}

	if out, err := run(t, root, "--json", "lock", "release", held[0].ID); err != nil || !strings.Contains(out, `"released": 1`) {
		t.Fatalf("%v\n%s", err, out)
	}
	if out := postToolEdit(t, hookUntimed(), root, "Edit", charge); strings.Contains(out, "lock") {
		t.Errorf("a released lock is still named: %s", out)
	}
	for _, args := range [][]string{{"lock", "release", held[0].ID}, {"lock", "acquire"}, {"lock", "acquire", "../x.go"}, {"lock", "acquire", "a.go", "--ttl", "48h"}} {
		if out, err := run(t, root, args...); exitCodeOf(err) != exitCodeUsage {
			t.Errorf("%v: %v\n%s", args, err, out)
		}
	}
}

// TestLockTargetFromASubfolder: a relative path is one from the folder the
// command runs in, and names the same file as from the top.
func TestLockTargetFromASubfolder(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"pay/settle.go": "package pay\n", "top.go": "package x\n", "pay/in/x.go": "package in\n"})
	pay := filepath.Join(root, "pay")
	real, err := filepath.EvalSymlinks(pay)
	must(t, err)
	for _, c := range []struct{ cwd, arg, want string }{
		{pay, "settle.go", "sub/pay/settle.go"},
		{real, "settle.go::Settle", "sub/pay/settle.go::Settle"},
		{pay, "in/", "sub/pay/in/"},
		{pay, "../top.go", "sub/top.go"},
		{pay, "pay/settle.go", "sub/pay/settle.go"}, // named from the root
		{pay, "new.go", "sub/pay/new.go"},           // not written yet
		{root, "pay/settle.go", "sub/pay/settle.go"},
		{t.TempDir(), "pay/settle.go", "sub/pay/settle.go"},
		{pay, filepath.Join(real, "settle.go"), "sub/pay/settle.go"},
	} {
		got, err := lockTarget(root, c.cwd, sharedstore.LockScope{Prefix: "sub/"}, c.arg)
		if err != nil || got.String() != c.want {
			t.Errorf("%s in %s: %s, %v; want %s", c.arg, c.cwd, got, err, c.want)
		}
	}
	for _, arg := range []string{"../../x.go", filepath.Join(filepath.Dir(root), "x.go")} {
		if got, err := lockTarget(root, pay, sharedstore.LockScope{}, arg); err == nil {
			t.Errorf("%s is locked as %s", arg, got)
		}
	}
}
