package cli

import (
	"strings"
	"testing"
)

// The race-test shards of ci.yml pick their tests with awk's NR % n, where n
// is "$OF". A step that passes "$OF" to awk must set OF in its env: unset,
// awk computes NR % 0, and the shard runs nothing or fails.
func TestCIShardStepsSetTheShardCount(t *testing.T) {
	parallelTest(t)
	wf := repoFile(t, ".github/workflows/ci.yml")
	for _, job := range []string{"test-sharded", "test-cli"} {
		text := workflowJob(t, wf, job)
		if !strings.Contains(text, `awk -v n="$OF"`) {
			t.Errorf("ci.yml %s no longer splits its tests with awk -v n=\"$OF\"; change this test with it", job)
			continue
		}
		env := ""
		for _, l := range strings.Split(text, "\n") {
			if strings.Contains(l, "env: {") && strings.Contains(l, "SHARD:") {
				env = strings.TrimSpace(l)
			}
		}
		if !strings.Contains(env, " OF: ") {
			t.Errorf("ci.yml %s passes $OF to awk, but its step env %q sets no OF: awk computes NR %% 0 and the shard runs nothing", job, env)
		}
	}
}
