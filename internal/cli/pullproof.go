package cli

import (
	"fmt"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

// The floor every pulled artifact must clear before it is downloaded.
//
// A pulled index or compiler index is installed as proof: its edges are
// marked exact. Anyone who can upload an Actions artifact can choose its name,
// so the name proves nothing. What GitHub itself records about the run that
// uploaded it is what is checked here.
//
//   - The run built the commit being looked up (not "some commit").
//   - It ran in this repository on this repository's code: not a fork's pull
//     request, whose code anyone can write.
//   - It was a push, schedule or manual run on the default branch, the three
//     triggers only people with write access can cause on that branch.
//   - It finished successfully.
//   - When the user pinned a workflow (pull.workflow, or --workflow), it is
//     that workflow file.
//   - The zip downloaded is the zip GitHub recorded (digest).
//
// The zip's digest is checked once, here. What carries it forward is the
// SHA-256 of each index recorded in its sidecar (inside the checked zip when
// the Action is current; recorded at import, right after extraction, when it
// is older): pipeline.ImportPulled and resolve's adoption check the index
// against it before every import and discard one that does not match.
//
// Attestation (W7) builds on this floor; it does not replace it.

// ghRun is the part of GET repos/{repo}/actions/runs/{id} the floor reads.
type ghRun struct {
	ID         int64  `json:"id"`
	Event      string `json:"event"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	Path       string `json:"path"`
	HeadBranch string `json:"head_branch"`
	HeadSHA    string `json:"head_sha"`
}

// pullFloor is what a pulled artifact's run must match.
type pullFloor struct {
	// RepoID is the id of the repository asked for (GET repos/{repo}).
	RepoID int64
	// DefaultBranch is that repository's default branch.
	DefaultBranch string
	// Workflow is the pinned workflow path, such as
	// ".github/workflows/graphlume.yml". Empty accepts any workflow and the
	// report names the one that ran.
	Workflow string
}

// pulledRun records which run a pulled artifact came from. It is reported
// with every pull so the source is never anonymous; W7 attaches it to the
// edges it imports.
type pulledRun struct {
	RunID    int64  `json:"run_id"`
	Workflow string `json:"workflow"`
	Event    string `json:"event"`
	Branch   string `json:"branch"`
	Digest   string `json:"digest"`
}

// floorEvents are the triggers that only someone with write access to the
// default branch can cause there.
var floorEvents = map[string]bool{"push": true, "schedule": true, "workflow_dispatch": true}

// artifactFloor checks what the artifact listing itself states about the run
// for commit sha. It returns why the artifact is refused, or "" when it passes.
func artifactFloor(a ghArtifact, sha string, f pullFloor) string {
	w := a.WorkflowRun
	switch {
	case w.HeadSHA == "":
		return "its run names no commit"
	case !strings.EqualFold(w.HeadSHA, sha):
		return "its run built " + shortSHA(w.HeadSHA) + ", not " + shortSHA(sha)
	case w.ID == 0:
		return "it names no workflow run"
	case w.RepositoryID == 0 || w.RepositoryID != f.RepoID:
		return "its run belongs to another repository"
	case w.HeadRepositoryID != w.RepositoryID:
		return "its run built a fork's code"
	case w.HeadBranch != f.DefaultBranch:
		return fmt.Sprintf("its run is on branch %q, not the default branch %q", w.HeadBranch, f.DefaultBranch)
	case !strings.HasPrefix(a.Digest, "sha256:"):
		return "GitHub records no digest for it (upload it with actions/upload-artifact v4 or later)"
	}
	return ""
}

// runFloor checks the run the artifact names. It returns why the artifact is
// refused, or "" when it passes.
func runFloor(run ghRun, a ghArtifact, f pullFloor) string {
	path := run.Path
	if i := strings.IndexByte(path, '@'); i >= 0 {
		path = path[:i] // "<file>@<ref>" for a reusable or dynamic workflow
	}
	switch {
	case run.ID != a.WorkflowRun.ID:
		return "GitHub returned a different run"
	case !floorEvents[run.Event]:
		return fmt.Sprintf("its run was triggered by %q; only push, schedule and workflow_dispatch runs are trusted", run.Event)
	case run.Status != "completed" || run.Conclusion != "success":
		return fmt.Sprintf("its run did not succeed (status %q, conclusion %q)", run.Status, run.Conclusion)
	case run.HeadBranch != f.DefaultBranch:
		return fmt.Sprintf("its run is on branch %q, not the default branch %q", run.HeadBranch, f.DefaultBranch)
	case !strings.EqualFold(run.HeadSHA, a.WorkflowRun.HeadSHA):
		return "its run's commit disagrees with the artifact listing"
	case f.Workflow != "" && path != f.Workflow:
		return fmt.Sprintf("its run is from workflow %s, not the pinned %s", path, f.Workflow)
	}
	return ""
}

// describeRun is the record of a run that passed the floor.
func describeRun(run ghRun, a ghArtifact) pulledRun {
	path := run.Path
	if i := strings.IndexByte(path, '@'); i >= 0 {
		path = path[:i]
	}
	return pulledRun{RunID: run.ID, Workflow: path, Event: run.Event, Branch: run.HeadBranch, Digest: a.Digest}
}

// checkZipDigest compares the downloaded zip with the digest GitHub recorded
// when the artifact was uploaded.
func checkZipDigest(zipPath, digest string) error {
	want, ok := strings.CutPrefix(digest, "sha256:")
	if !ok || want == "" {
		return fmt.Errorf("refusing the download: GitHub records no sha256 digest for it")
	}
	got, err := download.SHA256File(zipPath)
	if err != nil {
		return fmt.Errorf("hash the download: %w", err)
	}
	if !download.EqualHex(got, want) {
		return fmt.Errorf("refusing the download: its SHA-256 %s is not the %s GitHub recorded for the artifact", got, want)
	}
	return nil
}
