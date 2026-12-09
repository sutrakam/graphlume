package cli

import (
	"os/exec"
	"strings"
	"testing"
)

// workflowJob is the text of one top-level job of a workflow file: from its
// "  name:" line to the next job's.
func workflowJob(t *testing.T, wf, name string) string {
	t.Helper()
	start := strings.Index(wf, "\n  "+name+":\n")
	if start < 0 {
		t.Fatalf("workflow has no %s job", name)
	}
	job := wf[start+1:]
	lines := strings.Split(job, "\n")
	end := len(lines)
	for i, l := range lines[1:] {
		// A job key is indented two spaces; a comment at that depth starts the
		// next job's lead-in, and the next key ends this one.
		if len(l) > 2 && l[:2] == "  " && l[2] != ' ' && l[2] != '#' {
			end = i + 1
			break
		}
	}
	return strings.Join(lines[:end], "\n")
}

func TestReleaseSubmitsWingetWithAPinnedKomac(t *testing.T) {
	parallelTest(t)
	job := workflowJob(t, repoFile(t, ".github/workflows/release.yml"), "winget")
	for _, want := range []string{
		`KOMAC_VERSION: "2.17.2"`,
		"b03b020eec98acfb0b53e284a6e21815b884be33de6785b97e7a120f0e748966",
		"sha256sum -c -",
		"secrets.WINGET_TOKEN",
		"manifests/s/Sutrakam/GraphLume",
		"update Sutrakam.GraphLume",
		"--submit",
		"--dry-run",
		"permissions: {}",
		"is_prerelease == 'false'",
	} {
		if !strings.Contains(job, want) {
			t.Errorf("winget job lacks %q", want)
		}
	}
	// The job holds the maintainer's token: it must not check out or run
	// anything from the repository.
	for _, bad := range []string{"actions/checkout", "go run", "./scripts/"} {
		if strings.Contains(job, bad) {
			t.Errorf("winget job holds WINGET_TOKEN and must not use %q", bad)
		}
	}
	// A package not yet in winget-pkgs, or no token, is a notice and not a
	// failed release.
	if strings.Count(job, "exit 0") < 2 {
		t.Error("winget job must succeed with a notice when the package is not in winget-pkgs or the token is unset")
	}
}

func TestWingetDocsNameTheManualSteps(t *testing.T) {
	parallelTest(t)
	dist := repoFile(t, "docs/operations/distribution.md")
	for _, want := range []string{"## Winget", "WINGET_TOKEN", "public_repo", "classic", "wingetcreate", "komac new", "update-manifests.sh"} {
		if !strings.Contains(dist, want) {
			t.Errorf("distribution.md lacks %q in its Winget section", want)
		}
	}
	chk := repoFile(t, "docs/operations/release-checklist.md")
	if !strings.Contains(chk, "`winget` job") || !strings.Contains(chk, "WINGET_TOKEN") {
		t.Error("release-checklist.md does not name the winget job and WINGET_TOKEN")
	}
}

// Every workflow file passes actionlint, where it is installed (CI installs
// it; a laptop without it skips).
func TestWorkflowsPassActionlint(t *testing.T) {
	parallelTest(t)
	bin, err := exec.LookPath("actionlint")
	if err != nil {
		t.Skip("actionlint is not installed")
	}
	out, err := exec.Command(bin, "-no-color", "-ignore", "SC2016").CombinedOutput() // #nosec G204 -- fixed binary, no input
	if err != nil {
		t.Errorf("actionlint:\n%s", out)
	}
}

// TestReleaseImageSmokeTestedBeforePush: the container image is built into the
// local daemon and run as an arbitrary uid (version, then init --index on a
// fixture) in a step that comes before the one that pushes it, so a broken
// image never reaches the registry.
func TestReleaseImageSmokeTestedBeforePush(t *testing.T) {
	wf := repoFile(t, ".github/workflows/release.yml")
	for _, name := range []string{"image", "image-full"} {
		job := workflowJob(t, wf, name)
		smoke := strings.Index(job, "docker run --rm --user 12345:12345")
		push := strings.Index(job, "push: true")
		if smoke < 0 {
			t.Errorf("%s job has no smoke test running the image as an arbitrary uid", name)
			continue
		}
		if push < 0 || smoke > push {
			t.Errorf("%s job must smoke-test the image before the step that pushes it", name)
		}
		for _, want := range []string{"load: true", " version", "init --index"} {
			if !strings.Contains(job[:push], want) {
				t.Errorf("%s job: smoke test before the push lacks %q", name, want)
			}
		}
	}
}
