package cli

import (
	"fmt"
	"strings"
	"testing"
)

// A handoff the tool refuses exits non-zero, as scope's does.
func TestHandoffCommandExitsOnARefusal(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeHookProject(t, root)
	for _, args := range [][]string{{"init"}, {"index", "--full"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	if out, err := run(t, root, "handoff", "--budget", "5"); err == nil {
		t.Fatalf("--budget 5 was accepted:\n%s", out)
	}
}

// TestHandoffCommandRefusesEveryOutOfRangeBudget: the CLI forwarded --budget
// only when it was above 0, so --budget -5 and --budget 0 silently became the
// default 800 while --budget 50 was refused. And a --base git cannot resolve
// exited 0 with a git_unavailable caveat, though git worked and the argument
// was wrong.
func TestHandoffCommandRefusesEveryOutOfRangeBudget(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	gitRepo(t, root, map[string]string{"go.mod": "module example.com/m\n\ngo 1.22\n", "a.go": "package m\n\nfunc A() {}\n"})
	for _, args := range [][]string{{"init"}, {"index", "--full"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	for _, budget := range []string{"-5", "0", "50", "20001"} {
		out, err := run(t, root, "handoff", "--json", "--budget", budget)
		if err == nil {
			t.Errorf("--budget %s was accepted:\n%s", budget, out)
		}
		if strings.Contains(out, `"budget_tokens": 800`) {
			t.Errorf("--budget %s became the default:\n%s", budget, out)
		}
	}
	if out, err := run(t, root, "handoff", "--budget", "100"); err != nil {
		t.Fatalf("--budget 100 is in range: %v\n%s", err, out)
	}
	out, err := run(t, root, "handoff", "--base", "no-such-branch")
	if err == nil {
		t.Fatalf("--base no-such-branch exited 0:\n%s", out)
	}
	if strings.Contains(out, "git_unavailable") || strings.Contains(out, "Base: no-such-") {
		t.Fatalf("an unresolvable base was reported as git being unavailable:\n%s", out)
	}
}

// P-4: the help says deterministic, and two runs differed in
// provenance.age_seconds alone. last_resolve_at already says when the index
// was built and does not move with the clock.
func TestHandoffJSONIsByteDeterministic(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	gitRepo(t, root, map[string]string{"go.mod": "module example.com/m\n\ngo 1.22\n", "a.go": "package m\n\nfunc A() {}\n"})
	for _, args := range [][]string{{"init"}, {"index", "--full"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	first, err := run(t, root, "handoff", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(first, "age_seconds") {
		t.Errorf("handoff --json carries a clock-dependent age_seconds:\n%s", first)
	}
	second, err := run(t, root, "handoff", "--json")
	if err != nil || second != first {
		t.Errorf("two runs differ (err %v):\n%s", err, firstDifference(first, second))
	}
}

// firstDifference names the first line two outputs disagree on.
func firstDifference(a, b string) string {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := 0; i < len(al) || i < len(bl); i++ {
		var x, y string
		if i < len(al) {
			x = al[i]
		}
		if i < len(bl) {
			y = bl[i]
		}
		if x != y {
			return fmt.Sprintf("line %d:\n- %s\n+ %s", i+1, x, y)
		}
	}
	return "(identical)"
}
