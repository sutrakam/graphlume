package cli

import (
	"regexp"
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

// Each shard lists its tests with the build flags it then runs them with
// (-race and -covermode=atomic for internal/mcp and internal/pipeline, -race
// and -tags slow for internal/cli), so the run reuses the compiled packages
// instead of building a second test binary. scripts/ci-local.sh mirrors ci.yml.
func TestCIShardListsUseTheRunBuildFlags(t *testing.T) {
	parallelTest(t)
	list := regexp.MustCompile(`go test ([^|]*)-list `)
	for _, rel := range []string{".github/workflows/ci.yml", "scripts/ci-local.sh"} {
		n := 0
		for _, l := range strings.Split(repoFile(t, rel), "\n") {
			m := list.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			n++
			want := []string{"-race", "-covermode=atomic"}
			if strings.Contains(l, "internal/cli") {
				want = []string{"-race", "-tags slow"}
			}
			for _, w := range want {
				if !strings.Contains(m[1], w+" ") {
					t.Errorf("%s lists tests without %s, so the run after it builds the test binary again:\n%s", rel, w, strings.TrimSpace(l))
				}
			}
		}
		if n != 2 {
			t.Errorf("%s has %d `go test ... -list` lines, want 2 (the mcp/pipeline shards and the cli shards)", rel, n)
		}
	}
}
