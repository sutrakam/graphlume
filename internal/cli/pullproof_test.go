package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const floorSHA = "0123456789abcdef0123456789abcdef01234567"

func goodFloor() pullFloor {
	return pullFloor{RepoID: 42, DefaultBranch: "main"}
}

func goodArtifact() ghArtifact {
	return ghArtifact{
		ID: 7, Name: indexArtifactPrefix + floorSHA, CreatedAt: "2026-01-01T00:00:00Z",
		Digest: "sha256:" + strings.Repeat("a", 64),
		WorkflowRun: ghArtifactRun{
			ID: 1007, RepositoryID: 42, HeadRepositoryID: 42, HeadBranch: "main", HeadSHA: floorSHA,
		},
	}
}

func goodRun() ghRun {
	return ghRun{
		ID: 1007, Event: "push", Status: "completed", Conclusion: "success",
		Path: ".github/workflows/graphlume.yml", HeadBranch: "main", HeadSHA: floorSHA,
	}
}

// Every way the listing alone can show an artifact is not CI's build of this
// repository's default branch is refused before a run is even fetched.
func TestArtifactFloor(t *testing.T) {
	parallelTest(t)
	for _, tc := range []struct {
		name string
		edit func(a *ghArtifact)
		want string // substring of the refusal; "" means accepted
	}{
		{"good", func(*ghArtifact) {}, ""},
		{"empty sha", func(a *ghArtifact) { a.WorkflowRun.HeadSHA = "" }, "names no commit"},
		{"other commit", func(a *ghArtifact) { a.WorkflowRun.HeadSHA = strings.Repeat("b", 40) }, "not " + shortSHA(floorSHA)},
		{"no run id", func(a *ghArtifact) { a.WorkflowRun.ID = 0 }, "names no workflow run"},
		{"other repository", func(a *ghArtifact) { a.WorkflowRun.RepositoryID = 9 }, "another repository"},
		{"fork", func(a *ghArtifact) { a.WorkflowRun.HeadRepositoryID = 99 }, "fork"},
		{"feature branch", func(a *ghArtifact) { a.WorkflowRun.HeadBranch = "feature" }, "not the default branch"},
		{"no digest", func(a *ghArtifact) { a.Digest = "" }, "no digest"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := goodArtifact()
			tc.edit(&a)
			got := artifactFloor(a, floorSHA, goodFloor())
			if tc.want == "" && got != "" {
				t.Fatalf("a good artifact was refused: %s", got)
			}
			if tc.want != "" && !strings.Contains(got, tc.want) {
				t.Fatalf("refusal = %q, want it to contain %q", got, tc.want)
			}
		})
	}
}

// The run is checked for what only the run knows: how it was triggered,
// whether it succeeded, and which workflow file ran.
func TestRunFloor(t *testing.T) {
	parallelTest(t)
	for _, tc := range []struct {
		name     string
		workflow string
		edit     func(r *ghRun)
		want     string
	}{
		{"good push", "", func(*ghRun) {}, ""},
		{"schedule", "", func(r *ghRun) { r.Event = "schedule" }, ""},
		{"dispatch", "", func(r *ghRun) { r.Event = "workflow_dispatch" }, ""},
		{"pull request", "", func(r *ghRun) { r.Event = "pull_request" }, `"pull_request"`},
		{"pull request target", "", func(r *ghRun) { r.Event = "pull_request_target" }, `"pull_request_target"`},
		{"failed", "", func(r *ghRun) { r.Conclusion = "failure" }, "did not succeed"},
		{"still running", "", func(r *ghRun) { r.Status = "in_progress"; r.Conclusion = "" }, "did not succeed"},
		{"other branch", "", func(r *ghRun) { r.HeadBranch = "feature" }, "not the default branch"},
		{"run disagrees", "", func(r *ghRun) { r.HeadSHA = strings.Repeat("c", 40) }, "disagrees"},
		{"other run", "", func(r *ghRun) { r.ID = 5 }, "different run"},
		{"pinned and matching", ".github/workflows/graphlume.yml", func(*ghRun) {}, ""},
		{"pinned, ref suffix", ".github/workflows/graphlume.yml", func(r *ghRun) { r.Path += "@refs/heads/main" }, ""},
		{"pinned, other workflow", ".github/workflows/graphlume.yml", func(r *ghRun) { r.Path = ".github/workflows/evil.yml" }, "not the pinned"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := goodRun()
			tc.edit(&r)
			f := goodFloor()
			f.Workflow = tc.workflow
			got := runFloor(r, goodArtifact(), f)
			if tc.want == "" && got != "" {
				t.Fatalf("a good run was refused: %s", got)
			}
			if tc.want != "" && !strings.Contains(got, tc.want) {
				t.Fatalf("refusal = %q, want it to contain %q", got, tc.want)
			}
		})
	}
}

func TestZipDigest(t *testing.T) {
	parallelTest(t)
	p := filepath.Join(t.TempDir(), "a.zip")
	if err := os.WriteFile(p, []byte("payload"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("payload"))
	good := "sha256:" + hex.EncodeToString(sum[:])
	if err := checkZipDigest(p, good); err != nil {
		t.Fatalf("matching digest refused: %v", err)
	}
	if err := checkZipDigest(p, "sha256:"+strings.Repeat("0", 64)); err == nil || !strings.Contains(err.Error(), "refusing the download") {
		t.Fatalf("wrong digest: err = %v", err)
	}
	if err := checkZipDigest(p, ""); err == nil {
		t.Fatal("a missing digest was accepted")
	}
}
