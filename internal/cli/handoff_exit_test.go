package cli

import "testing"

// A handoff the tool refuses exits non-zero, as scope's does.
func TestHandoffCommandExitsOnARefusal(t *testing.T) {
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
