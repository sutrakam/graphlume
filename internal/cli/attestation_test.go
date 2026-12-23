package cli

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeGHRunner answers --version with ver and attestation verify with
// verifyErr (nil = verified), recording the verify arguments.
func fakeGHRunner(ver string, verifyErr string, got *[]string) ghRunner {
	return func(_ context.Context, args ...string) (string, string, error) {
		if len(args) > 0 && args[0] == "--version" {
			return "gh version " + ver + " (2026-07-31)\nhttps://github.com/cli/cli/releases/tag/v" + ver + "\n", "", nil
		}
		if len(args) > 1 && args[0] == "attestation" && args[1] == "verify" {
			*got = args
			if verifyErr != "" {
				return "", verifyErr + "\n", errors.New("exit status 1")
			}
			return "[]", "", nil
		}
		return "", "unexpected", errors.New("exit status 1")
	}
}

func TestParseAttestMode(t *testing.T) {
	parallelTest(t)
	for in, want := range map[string]attestMode{"": attestAuto, "auto": attestAuto, "required": attestRequired, "off": attestOff} {
		if got, err := parseAttestMode(in); err != nil || got != want {
			t.Errorf("parseAttestMode(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := parseAttestMode("always"); err == nil {
		t.Error("parseAttestMode accepted always")
	}
}

func TestVerifyAttestation(t *testing.T) {
	parallelTest(t)
	in := attestInput{File: "/tmp/a.zip", Repo: "acme/shop", WorkflowPath: ".github/workflows/ci.yml",
		Branch: "main", Commit: "0123456789abcdef0123456789abcdef01234567"}
	ctx := context.Background()

	var args []string
	in.Mode = attestAuto
	res, err := verifyAttestation(ctx, fakeGHRunner("2.97.0", "", &args), in)
	if err != nil || !res.Attested || res.GHVersion != "2.97.0" {
		t.Fatalf("verified: %+v, %v", res, err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"verify /tmp/a.zip -R acme/shop", "--signer-workflow acme/shop/.github/workflows/ci.yml",
		"--source-ref refs/heads/main", "--source-digest 0123456789abcdef0123456789abcdef01234567", "--deny-self-hosted-runners", "--format json"} {
		if !strings.Contains(joined, want) {
			t.Errorf("verify args %q lack %q", joined, want)
		}
	}

	// No attestation (a private repository without GHEC, or an Action
	// without the attest step): auto continues with a note, required refuses.
	res, err = verifyAttestation(ctx, fakeGHRunner("2.97.0", "Error: no attestations found for subject", &args), in)
	if err != nil || res.Attested || !strings.Contains(res.Note, "no attestation") {
		t.Errorf("auto, none found: %+v, %v", res, err)
	}
	req := in
	req.Mode = attestRequired
	if _, err := verifyAttestation(ctx, fakeGHRunner("2.97.0", "Error: no attestations found for subject", &args), req); err == nil ||
		!strings.Contains(err.Error(), "refusing the download") {
		t.Errorf("required, none found: %v", err)
	}

	// A wrong signer verifies as a failure, with gh's own first line.
	res, err = verifyAttestation(ctx, fakeGHRunner("2.97.0", "Error: verifying with issuer: certificate identity does not match", &args), in)
	if err != nil || res.Attested || !strings.Contains(res.Note, "did not verify") || !strings.Contains(res.Note, "certificate identity") {
		t.Errorf("auto, mismatch: %+v, %v", res, err)
	}

	// gh too old: auto notes once, required refuses naming the version.
	res, err = verifyAttestation(ctx, fakeGHRunner("2.60.1", "", &args), in)
	if err != nil || res.Attested || !strings.Contains(res.Note, "2.67") {
		t.Errorf("auto, old gh: %+v, %v", res, err)
	}
	if _, err := verifyAttestation(ctx, fakeGHRunner("2.60.1", "", &args), req); err == nil || !strings.Contains(err.Error(), "2.67") {
		t.Errorf("required, old gh: %v", err)
	}

	// No workflow run recorded for the artifact: nothing to bind the signer to.
	noRun := in
	noRun.WorkflowPath = ""
	if res, err := verifyAttestation(ctx, fakeGHRunner("2.97.0", "", &args), noRun); err != nil || res.Attested || res.Note == "" {
		t.Errorf("auto, no run: %+v, %v", res, err)
	}
	noRun.Mode = attestRequired
	if _, err := verifyAttestation(ctx, fakeGHRunner("2.97.0", "", &args), noRun); err == nil {
		t.Error("required, no run: accepted")
	}

	// off runs nothing.
	off := in
	off.Mode = attestOff
	called := false
	res, err = verifyAttestation(ctx, func(context.Context, ...string) (string, string, error) {
		called = true
		return "", "", nil
	}, off)
	if err != nil || called || res.Attested {
		t.Errorf("off: %+v, %v, called=%v", res, err, called)
	}
}
