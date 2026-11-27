package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// testPolicy is an accepted OS policy file holding l, as
// security.LoadPolicyFile returns one for a root-owned file, which a test
// cannot create.
func testPolicy(l security.Layer) security.PolicyFile {
	const path = "/etc/graphlume/policy.json"
	l.Name = "policy " + path
	return security.PolicyFile{Path: path, Found: true, Layer: l}
}

func falsePtr() *bool { f := false; return &f }

// runWithPolicy runs the CLI as runHook does, under the OS policy pf.
func runWithPolicy(t *testing.T, pf security.PolicyFile, projectRoot string, stdin io.Reader, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	root := newRoot(&Global{osPolicy: func() security.PolicyFile { return pf }})
	var out, errb bytes.Buffer
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	root.SetIn(stdin)
	root.SetOut(&out)
	root.SetErr(&errb)
	root.SetArgs(append([]string{"--project", projectRoot, "--quiet"}, args...))
	err = root.ExecuteContext(context.Background())
	return out.String(), errb.String(), err
}

// TestPolicyForbidsSemanticDownloadEvenWithYes: under a policy that forbids
// downloads, no consent the person can give (--yes, `semantic enable`,
// init --semantic, init --all --yes) fetches the model. The command that
// asked for it explicitly fails and names the policy; init --all warns and
// carries on; nothing is requested and no consent is recorded.
func TestPolicyForbidsSemanticDownloadEvenWithYes(t *testing.T) {
	f := newSemFixture(t, false)
	pf := testPolicy(security.Layer{AllowNetworkDownloads: falsePtr()})

	root := f.indexed()
	_, _, err := runWithPolicy(t, pf, root, nil, "semantic", "enable", "--yes")
	if !errors.Is(err, security.ErrRestricted) || !strings.Contains(err.Error(), pf.Path) {
		t.Errorf("semantic enable --yes under the policy: err = %v, want a restriction naming %s", err, pf.Path)
	}

	_, _, err = runWithPolicy(t, pf, f.project(), nil, "init", "--semantic", "--local")
	if err == nil || !strings.Contains(err.Error(), pf.Path) {
		t.Errorf("init --semantic under the policy: err = %v, want it to fail naming %s", err, pf.Path)
	}

	out, errOut, err := runWithPolicy(t, pf, f.project(), nil, "init", "--all", "--yes", "--local")
	if err != nil {
		t.Fatalf("init --all --yes under the policy must still set everything else up: %v\n%s%s", err, out, errOut)
	}
	if !strings.Contains(out+errOut, pf.Path) {
		t.Errorf("init --all --yes does not say the policy kept the model out:\n%s%s", out, errOut)
	}

	if n := f.requestCount(); n != 0 {
		t.Errorf("%d request(s) made under a policy that forbids downloads", n)
	}
	if c := f.consent(); c.Enabled {
		t.Errorf("consent recorded under the policy: %+v", c)
	}
}

// TestAllowRepoBuildFlagYieldsToPolicy: --allow-repo-build is turned off,
// out loud, on every command that has it, when the policy forbids
// repository builds.
func TestAllowRepoBuildFlagYieldsToPolicy(t *testing.T) {
	root := isolate(t)
	pf := testPolicy(security.Layer{AllowRepoBuild: falsePtr()})
	for _, args := range [][]string{
		{"enrich", "--allow-repo-build"},
		{"resolve", "--allow-repo-build"},
		{"indexers", "install", "--allow-repo-build"},
	} {
		_, errOut, _ := runWithPolicy(t, pf, root, nil, args...)
		if !strings.Contains(errOut, "--allow-repo-build is ignored") || !strings.Contains(errOut, pf.Path) {
			t.Errorf("%v under the policy: stderr does not say the flag was ignored:\n%s", args, errOut)
		}
	}
	_, errOut, _ := runWithPolicy(t, security.PolicyFile{}, root, nil, "enrich", "--allow-repo-build")
	if strings.Contains(errOut, "is ignored") {
		t.Errorf("the flag was ignored with no policy:\n%s", errOut)
	}
}
