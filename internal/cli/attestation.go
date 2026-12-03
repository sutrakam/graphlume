package cli

// Attestation of pulled CI artifacts. The run checks (W1: fork, event,
// branch, workflow, conclusion, digest) are the floor and work on every
// plan. An attestation adds an unforgeable link between the artifact's
// digest, the workflow that built it and the commit, but GitHub offers it
// only on public repositories and on GitHub Enterprise Cloud. So it is
// checked in "auto" mode by default (verified when it can be, a note when it
// cannot), and "required" is the user's opt-in.

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type attestMode string

const (
	attestAuto     attestMode = "auto"
	attestRequired attestMode = "required"
	attestOff      attestMode = "off"
)

func parseAttestMode(s string) (attestMode, error) {
	switch strings.TrimSpace(s) {
	case "", "auto":
		return attestAuto, nil
	case "required":
		return attestRequired, nil
	case "off":
		return attestOff, nil
	}
	return "", fmt.Errorf("%w: --attestation %q: want auto, required or off", errInvalidArgument, s)
}

// minGH is the oldest gh trusted to verify attestations: the command arrived
// in 2.49.0, and CVE-2025-25204 affects it up to (not including) 2.67.0.
const minGHMajor, minGHMinor = 2, 67

// ghRunner runs one gh command and returns its stdout and stderr.
type ghRunner func(ctx context.Context, args ...string) (stdout, stderr string, err error)

// runner adapts the pull commands' gh client.
func (c *ghClient) runner() ghRunner {
	return func(ctx context.Context, args ...string) (string, string, error) {
		return c.run(ctx, "", args...)
	}
}

type attestInput struct {
	Mode         attestMode
	File         string // the downloaded artifact zip
	Repo         string // OWNER/NAME
	WorkflowPath string // the run's workflow file, ".github/workflows/ci.yml"
	Branch       string // the run's head branch
	Commit       string // the run's head commit
}

type attestResult struct {
	Attested  bool
	GHVersion string
	// Note says what an auto check could not establish; empty when attested.
	Note string
}

var ghVersionLine = regexp.MustCompile(`gh version (\d+)\.(\d+)\.(\d+)`)

func parseGHVersion(out string) (major, minor int, ver string, ok bool) {
	m := ghVersionLine.FindStringSubmatch(out)
	if m == nil {
		return 0, 0, "", false
	}
	major, _ = strconv.Atoi(m[1])
	minor, _ = strconv.Atoi(m[2])
	return major, minor, m[1] + "." + m[2] + "." + m[3], true
}

// verifyAttestation checks the artifact's build-provenance attestation. It
// returns an error only in required mode; auto mode reports what it could
// not check in Note.
func verifyAttestation(ctx context.Context, gh ghRunner, in attestInput) (attestResult, error) {
	if in.Mode == attestOff {
		return attestResult{Note: "attestation check off (--attestation off)"}, nil
	}
	refuse := func(res attestResult, why string) (attestResult, error) {
		if in.Mode == attestRequired {
			return res, errors.New("refusing the download: --attestation required, and " + why)
		}
		res.Note = why
		return res, nil
	}
	if in.WorkflowPath == "" {
		return refuse(attestResult{}, "no attestation was checked: the artifact names no workflow run to bind the signer to")
	}
	out, _, err := gh(ctx, "--version")
	major, minor, ver, ok := parseGHVersion(out)
	if err != nil || !ok || major < minGHMajor || (major == minGHMajor && minor < minGHMinor) {
		found := ver
		if found == "" {
			found = "an unknown version"
		}
		return refuse(attestResult{GHVersion: ver},
			fmt.Sprintf("no attestation was checked: gh %d.%d or later is needed (found %s); run 'gh upgrade' or update gh", minGHMajor, minGHMinor, found))
	}
	args := []string{"attestation", "verify", in.File, "-R", in.Repo,
		"--signer-workflow", in.Repo + "/" + strings.TrimPrefix(in.WorkflowPath, "/"),
		"--deny-self-hosted-runners", "--format", "json"}
	if in.Branch != "" {
		args = append(args, "--source-ref", "refs/heads/"+in.Branch)
	}
	if in.Commit != "" {
		args = append(args, "--source-digest", in.Commit)
	}
	_, stderr, err := gh(ctx, args...)
	res := attestResult{GHVersion: ver}
	if err == nil {
		res.Attested = true
		return res, nil
	}
	first := firstLine(strings.TrimSpace(stderr))
	lower := strings.ToLower(stderr)
	if strings.Contains(lower, "no attestations found") || strings.Contains(lower, "http 404") ||
		strings.Contains(lower, "feature not available") {
		return refuse(res, "no attestation exists for this artifact (attestations need a public repository or "+
			"GitHub Enterprise Cloud, and the GraphLume action's attest step): "+first)
	}
	return refuse(res, "the attestation did not verify: "+first)
}
