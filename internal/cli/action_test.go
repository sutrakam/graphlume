package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/satyendrakumarsingh/graphlume/internal/report"
)

// TestActionCommentIncludesVerifyFindings renders the sticky pull-request
// comment the Action posts from fixture impact, verify and hotspots output,
// byte for byte against a golden file (GRAPHLUME_UPDATE_GOLDEN=1 rewrites
// it). The comment carries verify's results as raw factors: broken callers
// counted by the confidence of the call, new table writes and configuration
// key names, untested changed symbols beside their file's commit count, the
// changed hotspots, policy and credential findings, and the commands that run
// the tests found. Rendering reads only the three files, so the same inputs
// give the same bytes.
func TestActionCommentIncludesVerifyFindings(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	fixture := func(name string) string { return filepath.Join("testdata", "pr-comment", name) }
	args := []string{"report", "pr",
		"--impact", fixture("impact.json"), "--verify", fixture("verify.json"), "--hotspots", fixture("hotspots.json")}

	got, err := run(t, root, args...)
	if err != nil {
		t.Fatalf("report pr: %v\n%s", err, got)
	}
	again, err := run(t, root, args...)
	if err != nil || again != got {
		t.Fatalf("report pr is not deterministic (err %v)", err)
	}

	golden := filepath.Join("testdata", "pr-comment", "comment.golden")
	if os.Getenv("GRAPHLUME_UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (GRAPHLUME_UPDATE_GOLDEN=1 writes it): %v", err)
	}
	if got != string(want) {
		t.Errorf("comment differs from %s (GRAPHLUME_UPDATE_GOLDEN=1 rewrites it):\n%s", golden, got)
	}

	// The golden is reviewed once; these say what it must keep saying.
	for _, must := range []string{
		report.PRMarker,
		"| Change checks | **fail**: 3 fact(s), 6 lead(s), 1 unknown(s) |",
		"#### Broken callers",
		"exact (compiler-proven) 1, high 1, medium 1",
		"#### New database writes", "writes payments",
		"#### New configuration keys", "| SAVE\\_MODE |",
		"#### Untested changed symbols", "| Refund | store.go | 14 |",
		"#### Changed hotspots", "| store.go | 14 | 5321 | 9 | 22 |",
		"#### Policy violations and credential files", "secret\\_path",
		"#### Other findings", "unreached\\_test",
		"#### Tests to run", "go test -race . -run '^(TestPlace)$'", "(cd web && go test -race ./cart",
		"#### Not checked",
	} {
		if !strings.Contains(got, must) {
			t.Errorf("comment lacks %q", must)
		}
	}
	// Raw factors, not a verdict of the comment's own: the hotspot score is
	// relative to one repository and one window, and is not printed.
	if strings.Contains(got, "| 61 |") || strings.Contains(strings.ToLower(got), "hotspot score") {
		t.Error("comment prints the hotspot score")
	}
	// Repository text stays inert: no mention, no HTML, no link.
	for _, bad := range []string{"@maintainers", "<img", "](https://example.invalid)"} {
		if strings.Contains(got, bad) {
			t.Errorf("untrusted text %q reached the comment raw", bad)
		}
	}
	if len(got) > report.MaxPRCommentChars {
		t.Errorf("comment is %d characters, over the %d cap", len(got), report.MaxPRCommentChars)
	}
}

// prHeadRef matches an expression that checks out, or fetches, the pull
// request's own commits. head.repo (the fork guard) is not a checkout.
var prHeadRef = regexp.MustCompile(`github\.event\.pull_request\.head\.(sha|ref)\b|github\.head_ref\b|refs/pull/`)

// gateGrants is every permission a workflow running GraphLume may grant:
// read the code, write the one comment, upload SARIF, read run metadata.
var gateGrants = map[string]string{
	"contents": "read", "pull-requests": "write", "security-events": "write", "actions": "read",
}

// attestGrants are what a workflow that uploads and attests the index adds.
// Only a workflow that never runs on a pull request may grant them: an
// attestation from a pull request's code would vouch for that code.
var attestGrants = map[string]string{"id-token": "write", "attestations": "write"}

// workflowTriggers lists the events a workflow's on: names, in any of its
// three spellings.
func workflowTriggers(on *yaml.Node) []string {
	if on == nil {
		return nil
	}
	switch on.Kind {
	case yaml.ScalarNode:
		return []string{on.Value}
	case yaml.SequenceNode:
		var out []string
		for _, n := range on.Content {
			out = append(out, n.Value)
		}
		return out
	case yaml.MappingNode:
		var out []string
		for i := 0; i+1 < len(on.Content); i += 2 {
			out = append(out, on.Content[i].Value)
		}
		return out
	}
	return nil
}

func mapValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// permissionProblems checks one permissions: block against gateGrants.
func permissionProblems(where string, p *yaml.Node, allowAttest bool) []string {
	if p.Kind != yaml.MappingNode {
		return []string{fmt.Sprintf("%s grants %q; grant each permission by name", where, p.Value)}
	}
	var out []string
	for i := 0; i+1 < len(p.Content); i += 2 {
		k, v := p.Content[i].Value, p.Content[i+1].Value
		if v != "none" && gateGrants[k] != v && (!allowAttest || attestGrants[k] != v) {
			out = append(out, fmt.Sprintf("%s grants %s: %s, beyond what the gate needs", where, k, v))
		}
	}
	return out
}

// runsTheGate matches a workflow that runs the GraphLume gate: the Action, or
// the sticky comment it posts.
var runsTheGate = regexp.MustCompile(`uses:\s*sutrakam/graphlume@|graphlume:pr-report`)

// workflowProblems is what makes one workflow unsafe: a pull_request_target
// trigger with the pull request's head checked out (its code would run with
// the base repository's token and secrets), and, for a workflow that runs the
// GraphLume gate, pull_request_target at all or a grant beyond least
// privilege.
func workflowProblems(src string, text []byte) []string {
	var doc yaml.Node
	if err := yaml.Unmarshal(text, &doc); err != nil || len(doc.Content) == 0 {
		if strings.Contains(string(text), "pull_request_target") {
			return []string{src + ": names pull_request_target and does not parse as YAML, so it cannot be checked"}
		}
		return nil
	}
	root := doc.Content[0]
	jobs := mapValue(root, "jobs")
	if jobs == nil {
		return nil // a configuration snippet, not a workflow
	}
	triggers := workflowTriggers(mapValue(root, "on"))
	var out []string
	target := false
	for _, tr := range triggers {
		target = target || tr == "pull_request_target"
	}
	onPR := target
	for _, tr := range triggers {
		onPR = onPR || tr == "pull_request"
	}
	if target && prHeadRef.Match(text) {
		out = append(out, src+": runs on pull_request_target and checks out the pull request's head")
	}
	if !runsTheGate.Match(text) {
		return out
	}
	if target {
		out = append(out, src+": runs GraphLume on pull_request_target; use pull_request")
	}
	top := mapValue(root, "permissions")
	if top != nil {
		out = append(out, permissionProblems(src+" (workflow)", top, !onPR)...)
	}
	for i := 0; i+1 < len(jobs.Content); i += 2 {
		name, job := jobs.Content[i].Value, jobs.Content[i+1]
		p := mapValue(job, "permissions")
		switch {
		case p != nil:
			out = append(out, permissionProblems(fmt.Sprintf("%s (job %s)", src, name), p, !onPR)...)
		case top == nil:
			out = append(out, fmt.Sprintf("%s: job %s runs with the default token permissions; declare permissions:", src, name))
		}
	}
	return out
}

// shippedWorkflows is every workflow the repository ships or tells people to
// copy: .github/workflows, docs/examples and the YAML blocks of the docs.
func shippedWorkflows(t *testing.T) map[string][]byte {
	t.Helper()
	repo := filepath.Join("..", "..")
	out := map[string][]byte{}
	for _, pattern := range []string{".github/workflows/*.yml", ".github/workflows/*.yaml", "docs/examples/*.yml", "docs/examples/*.yaml"} {
		files, err := filepath.Glob(filepath.Join(repo, filepath.FromSlash(pattern)))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			rel, _ := filepath.Rel(repo, f)
			out[filepath.ToSlash(rel)] = b
		}
	}
	fence := regexp.MustCompile("(?ms)^```ya?ml[^\\n]*\\n(.*?)^```")
	blocks := func(p string) error {
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(repo, p)
		for i, m := range fence.FindAllSubmatch(b, -1) {
			out[fmt.Sprintf("%s (yaml block %d)", filepath.ToSlash(rel), i+1)] = m[1]
		}
		return nil
	}
	err := filepath.WalkDir(filepath.Join(repo, "docs"), func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// Planning and review notes quote workflows that are not shipped
			// or recommended to users, so they are not checked.
			if rel, rerr := filepath.Rel(repo, p); rerr == nil {
				switch filepath.ToSlash(rel) {
				case "docs/superpowers", "docs/rfc-review": // publish: private path
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(p, ".md") {
			return nil
		}
		return blocks(p)
	})
	if err != nil {
		t.Fatal(err)
	}
	rootFiles := []string{filepath.Join(repo, "README.md")}
	if llms, err := filepath.Glob(filepath.Join(repo, "llms*")); err == nil {
		rootFiles = append(rootFiles, llms...)
	}
	for _, p := range rootFiles {
		if err := blocks(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
	return out
}

// stripYAMLComments drops comment lines, so prose about a trigger is not
// mistaken for one.
func stripYAMLComments(s string) string {
	var keep []string
	for _, line := range strings.Split(s, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			keep = append(keep, line)
		}
	}
	return strings.Join(keep, "\n")
}

// TestActionNeverUsesPullRequestTargetWithPRCheckout: the Action and every
// workflow the repository ships or documents run on pull_request, never on
// pull_request_target with the pull request's head checked out; a workflow
// running GraphLume grants only contents: read, pull-requests: write,
// security-events: write (and actions: read); and the Action reads its token
// in one step, the sticky comment, which is skipped for a fork's pull request.
func TestActionNeverUsesPullRequestTargetWithPRCheckout(t *testing.T) {
	parallelTest(t)
	// The checker itself: it must reject what it is here to reject.
	bad := map[string]string{
		"attest grants on a pull request": "on: pull_request\npermissions:\n  contents: read\n  id-token: write\n  attestations: write\njobs:\n  j:\n    steps:\n      - uses: sutrakam/graphlume@v1\n",
		"target with head checkout":       "on: pull_request_target\njobs:\n  j:\n    steps:\n      - uses: actions/checkout@v7\n        with:\n          ref: ${{ github.event.pull_request.head.sha }}\n",
		"graphlume on target":             "on:\n  pull_request_target:\npermissions:\n  contents: read\njobs:\n  j:\n    steps:\n      - uses: sutrakam/graphlume@v1\n",
		"write-all":                       "on: [pull_request]\npermissions: write-all\njobs:\n  j:\n    steps:\n      - uses: sutrakam/graphlume@v1\n",
		"contents write":                  "on: pull_request\njobs:\n  j:\n    permissions:\n      contents: write\n    steps:\n      - uses: sutrakam/graphlume@v1\n",
		"default token":                   "on: pull_request\njobs:\n  j:\n    steps:\n      - run: gh api -F body=@c.md # graphlume:pr-report\n",
	}
	for name, wf := range bad {
		if len(workflowProblems(name, []byte(wf))) == 0 {
			t.Errorf("the checker accepts %s:\n%s", name, wf)
		}
	}

	workflows := shippedWorkflows(t)
	if _, ok := workflows["docs/examples/graphlume-gate.yml"]; !ok {
		t.Fatal("docs/examples/graphlume-gate.yml was not found")
	}
	for src, text := range workflows {
		for _, p := range workflowProblems(src, text) {
			t.Error(p)
		}
	}
	example := string(workflows["docs/examples/graphlume-gate.yml"])
	if !strings.Contains(example, "\n  pull_request:\n") {
		t.Error("the example workflow does not run on pull_request")
	}

	raw, err := os.ReadFile(filepath.Join("..", "..", "action.yml"))
	if err != nil {
		t.Fatal(err)
	}
	action := string(raw)
	if code := stripYAMLComments(action); strings.Contains(code, "pull_request_target") || prHeadRef.MatchString(code) {
		t.Error("action.yml refers to pull_request_target or checks out the pull request's head")
	}
	if !strings.Contains(action, "pull_request_target") {
		t.Error("action.yml does not document that it must not run on pull_request_target")
	}
	steps := action[strings.Index(action, "\nruns:"):]
	// Two steps read the token: the sticky comment, and the cross-PR overlap,
	// which runs only when its input is on. Both are skipped for a fork.
	reads := func(s string) int { return strings.Count(s, "inputs.github-token") + strings.Count(s, "github.token") }
	crossPR := stepBody(t, steps, "Find Overlapping Pull Requests")
	if n := reads(steps) - reads(crossPR); n != 1 {
		t.Errorf("the token is read %d times outside the cross-PR step; only the sticky comment may read it", n)
	}
	if reads(crossPR) != 1 || !strings.Contains(crossPR, "inputs.cross-pr == 'true'") ||
		!strings.Contains(crossPR, "github.event.pull_request.head.repo.full_name == github.repository") {
		t.Errorf("the cross-PR step reads the token without being gated on its input and a same-repository pull request:\n%s", crossPR)
	}
	comment := stepBody(t, steps, "Post or Update Sticky PR Comment")
	for _, want := range []string{
		"inputs.github-token",
		"github.event_name == 'pull_request'",
		"github.event.pull_request.head.repo.full_name == github.repository",
	} {
		if !strings.Contains(comment, want) {
			t.Errorf("the sticky comment step lacks %q", want)
		}
	}
}

// TestImpactJSONForPRCommentIsUncapped: `impact --json` caps `impacted` at
// 200 rows by default (an agent's context is the reason), but the PR comment
// counts "symbols reached" and its confidence shares from those rows. Every
// workflow that writes impact.json for `report pr` must ask for all of them.
func TestImpactJSONForPRCommentIsUncapped(t *testing.T) {
	parallelTest(t)
	for _, src := range []string{"action.yml", ".github/workflows/graphlume-gate.yml", "docs/examples/graphlume-gate.yml"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", src))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for i, line := range strings.Split(string(raw), "\n") {
			if !strings.Contains(line, " impact ") || !strings.Contains(line, "impact.json") {
				continue
			}
			found = true
			if !strings.Contains(line, "--limit 0") {
				t.Errorf("%s:%d writes impact.json for the PR comment without --limit 0, so the comment counts only the first 200 symbols reached", src, i+1)
			}
		}
		if src == "action.yml" && !found {
			t.Error("action.yml no longer writes impact.json; update this test")
		}
	}
}

// The Action attests each artifact it uploads: actions/attest over the
// digest upload-artifact reports, so `graphlume index pull` can check the
// download with `gh attestation verify`. It is best-effort (continue-on-error):
// private repositories without GitHub Enterprise Cloud cannot attest, and the
// upload must still work there.
func TestActionAttestsWhatItUploads(t *testing.T) {
	parallelTest(t)
	raw := repoFile(t, "action.yml")
	for _, want := range []string{
		"id: upload-index",
		"id: upload-scip",
		"subject-name: graphlume-index-${{ github.sha }}.zip",
		"subject-digest: sha256:${{ steps.upload-index.outputs.artifact-digest }}",
		"subject-name: graphlume-scip-${{ github.sha }}.zip",
		"subject-digest: sha256:${{ steps.upload-scip.outputs.artifact-digest }}",
		"GRAPHLUME_REQUIRE_PROVENANCE:",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("action.yml lacks %q", want)
		}
	}
	for _, name := range []string{"Attest Index Artifact", "Attest Compiler Index Artifact"} {
		body := stepBody(t, raw[strings.Index(raw, "\nruns:"):], name)
		for _, want := range []string{"uses: actions/attest@v4", "continue-on-error: true", "inputs.attest != 'off'"} {
			if !strings.Contains(body, want) {
				t.Errorf("step %q lacks %q", name, want)
			}
		}
	}
	// A pull_request workflow may not grant the attestation permissions; a
	// push workflow that uploads may.
	push := "on:\n  push:\n    branches: [main]\npermissions:\n  contents: read\n  id-token: write\n  attestations: write\njobs:\n  j:\n    steps:\n      - uses: sutrakam/graphlume@v1\n"
	if p := workflowProblems("push", []byte(push)); len(p) != 0 {
		t.Errorf("a push workflow that attests was refused: %v", p)
	}
}

// TestActionFetchKeepsFullClone runs the Action's base-fetch script against a
// local origin. A full clone stays full (no --depth=1 turning it shallow), a
// shallow clone is deepened, and either way origin/<base> resolves.
func TestActionFetchKeepsFullClone(t *testing.T) {
	parallelTest(t)
	script, err := filepath.Abs(filepath.Join("..", "..", "scripts", "action", "fetch-base.sh"))
	if err != nil {
		t.Fatal(err)
	}
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	origin := t.TempDir()
	git(origin, "init", "-q", "-b", "main")
	for i := 0; i < 3; i++ {
		if err := os.WriteFile(filepath.Join(origin, "f"), []byte(fmt.Sprint(i)), 0o644); err != nil {
			t.Fatal(err)
		}
		git(origin, "add", "f")
		git(origin, "commit", "-q", "-m", fmt.Sprint("c", i))
	}
	for _, shallow := range []bool{false, true} {
		clone := filepath.Join(t.TempDir(), "clone")
		args := []string{"clone", "-q"}
		if shallow {
			args = append(args, "--depth=1")
		}
		args = append(args, "file://"+origin, clone)
		git(t.TempDir(), args...)
		cmd := exec.Command("sh", script, "main")
		cmd.Dir = clone
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("shallow=%v: fetch-base: %v\n%s", shallow, err, out)
		}
		got := git(clone, "rev-parse", "--is-shallow-repository")
		if !shallow && got != "false" {
			t.Errorf("a full clone became shallow after the fetch")
		}
		if shallow && git(clone, "rev-list", "--count", "origin/main") == "1" {
			t.Errorf("a shallow clone was not deepened")
		}
		git(clone, "rev-parse", "--verify", "origin/main")
	}
}

// TestActionInstallsRequestedVersionAndSupportsWindows holds the Action's
// binary step to the requested version and gives Windows runners a pwsh path.
func TestActionInstallsRequestedVersionAndSupportsWindows(t *testing.T) {
	raw := repoFile(t, "action.yml")
	if strings.Contains(raw, "--depth=1") {
		t.Error("action.yml fetches with --depth=1")
	}
	if !strings.Contains(raw, "shell: pwsh") || !strings.Contains(raw, "install.ps1") {
		t.Error("action.yml has no pwsh install branch for Windows")
	}
	if !strings.Contains(raw, "runner.os != 'Windows'") || !strings.Contains(raw, "runner.os == 'Windows'") {
		t.Error("the install steps are not split by runner.os")
	}
	// A release binary prints its tag, "graphlume v1.1.0 (commit ...)", so the
	// pattern takes an optional v; dots are literal.
	const bashCheck = `grep -Eq "^graphlume v?${want//./\\.}[ -]"`
	if !strings.Contains(raw, bashCheck) {
		t.Error("an existing binary is used without comparing its version to the requested one")
	}
	if !strings.Contains(raw, `-match "^graphlume v?$([regex]::Escape($want))[ -]"`) {
		t.Error("the pwsh branch does not accept the v a release binary prints")
	}
	if _, err := exec.LookPath("bash"); err == nil {
		for _, c := range []struct {
			printed string
			reuse   bool
		}{
			{"graphlume v1.1.0 (commit abc, built x)", true},
			{"graphlume 1.1.0-dev (commit abc)", true},
			{"graphlume v1.1.01 (commit abc)", false},
			{"graphlume v1x1x0 (commit abc)", false},
		} {
			script := `want="${VERSION#v}"; printf '%s\n' "$PRINTED" | ` + bashCheck
			cmd := exec.Command("bash", "-c", script)
			cmd.Env = append(os.Environ(), "VERSION=v1.1.0", "PRINTED="+c.printed)
			if got := cmd.Run() == nil; got != c.reuse {
				t.Errorf("%q: reuse = %v, want %v", c.printed, got, c.reuse)
			}
		}
	}
}

// TestActionCrossPRIsOffByDefault: the cross-pr input defaults to false; the
// overlap step runs only under it, cannot fail the job, and is the only
// producer of overlap.json; the other steps it touches change only when it
// is on. The workflows the repository ships do not turn it on, so they grant
// no permission for it.
func TestActionCrossPRIsOffByDefault(t *testing.T) {
	parallelTest(t)
	raw := repoFile(t, "action.yml")
	var doc struct {
		Inputs map[string]struct {
			Default string `yaml:"default"`
		} `yaml:"inputs"`
	}
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	if in, ok := doc.Inputs["cross-pr"]; !ok || in.Default != "false" {
		t.Fatalf("the cross-pr input is missing or not off by default: %+v", in)
	}
	steps := raw[strings.Index(raw, "\nruns:"):]
	step := stepBody(t, steps, "Find Overlapping Pull Requests")
	for _, want := range []string{
		"if: inputs.cross-pr == 'true' && github.event_name == 'pull_request'",
		"continue-on-error: true",
		"scripts/action/cross-pr.sh",
	} {
		if !strings.Contains(step, want) {
			t.Errorf("the cross-PR step lacks %q", want)
		}
	}
	if n := strings.Count(steps, "overlap.json"); n != 1 || !strings.Contains(step, "overlap.json") {
		t.Errorf("overlap.json is named %d times; only the cross-PR step writes it", n)
	}
	// Elsewhere the input only widens what upload-evidence already does.
	for _, line := range strings.Split(steps, "\n") {
		if !strings.Contains(line, "cross-pr") || strings.Contains(step, line) {
			continue
		}
		ok := strings.Contains(line, "CROSS_PR: ${{ inputs.cross-pr }}") ||
			strings.Contains(line, "(inputs.upload-evidence == 'true' || inputs.cross-pr == 'true')") ||
			strings.Contains(line, "# cross-pr ")
		if !ok {
			t.Errorf("action.yml uses cross-pr outside its step: %s", strings.TrimSpace(line))
		}
	}
	verdict := stepBody(t, steps, "Compute the Verdict")
	if !strings.Contains(verdict, `[ "$UPLOAD_EVIDENCE" = "true" ] || [ "$CROSS_PR" = "true" ]`) {
		t.Error("the verdict step does not write evidence under cross-pr only alongside upload-evidence")
	}
	for src, text := range shippedWorkflows(t) {
		if strings.Contains(stripYAMLComments(string(text)), "cross-pr: true") && !strings.Contains(string(text), "actions: read") {
			t.Errorf("%s turns cross-pr on without granting actions: read", src)
		}
	}
	for _, src := range []string{"docs/examples/graphlume-gate.yml", ".github/workflows/graphlume-gate.yml"} {
		text, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(src)))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(text), "cross-pr") || strings.Contains(string(text), "actions: read") {
			t.Errorf("%s turns on cross-pr or grants its permission; it is off by default", src)
		}
	}
}

// TestActionCrossPRScriptReadsOnlyEvidence runs the cross-PR script with a
// fake gh and a fake graphlume: it skips this pull request and those with no
// evidence, labels the others "#N (login)", keeps to MAX_PRS, hands only the
// downloaded JSON to graphlume overlap with the token unset, and on any
// failure prints one notice, writes nothing and exits 0.
func TestActionCrossPRScriptReadsOnlyEvidence(t *testing.T) {
	parallelTest(t)
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "scripts", "action", "cross-pr.sh"))
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := filepath.Abs(filepath.Join("testdata", "overlap", "same.json"))
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	fakeGH := `#!/bin/sh
echo "gh token=${GH_TOKEN:-} $*" >> "$LOG"
[ -n "${GH_FAIL:-}" ] && exit 1
case "$*" in
  "api repos/o/r/pulls?"*) printf '7 me aaa1\n123 alice bbb2\n130 bob ccc3\n140 dependabot[bot] ddd4\n' ;;
  *"head_sha=bbb2"*) echo 1001 ;;
  *"head_sha=ccc3"*) echo 1002 ;;
  *"head_sha=ddd4"*) echo 1004 ;;
  *"runs/1001/artifacts"*) echo graphlume-evidence-x1 ;;
  *"runs/1002/artifacts"*) echo graphlume-evidence-x2 ;;
  *"runs/1004/artifacts"*) echo graphlume-index-x4 ;;
  "run download "*)
    dir=""; prev=""
    for a in "$@"; do [ "$prev" = "--dir" ] && dir="$a"; prev="$a"; done
    cp "$FIXTURE" "$dir/evidence-pr-impact.json" ;;
esac
`
	fakeGraphlume := `#!/bin/sh
echo "graphlume token=${GH_TOKEN:-}" >> "$LOG"
for a in "$@"; do echo "arg $a" >> "$LOG"; done
echo '{"overlaps":[]}'
`
	for name, body := range map[string]string{"gh": fakeGH, "graphlume": fakeGraphlume} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil { //nolint:gosec // test fake on PATH
			t.Fatal(err)
		}
	}
	runScript := func(extra ...string) (log, stdout, outFile string) {
		t.Helper()
		dir := t.TempDir()
		this := filepath.Join(dir, "this.json")
		if err := os.WriteFile(this, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		outFile = filepath.Join(dir, "overlap.json")
		logFile := filepath.Join(dir, "log")
		cmd := exec.Command("sh", script, this, outFile)
		cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
			"GH_TOKEN=tok", "REPO=o/r", "PR=7", "LOG="+logFile, "FIXTURE="+fixture,
			"WORK_DIR="+filepath.Join(dir, "work"))
		cmd.Env = append(cmd.Env, extra...)
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("cross-pr.sh exited with %v; it must exit 0:\n%s", err, b)
		}
		l, _ := os.ReadFile(logFile) //nolint:gosec // test temp file
		return string(l), string(b), outFile
	}

	log, _, out := runScript()
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("no overlap output: %v\n%s", err, log)
	}
	if !strings.Contains(log, "arg overlap") || !strings.Contains(log, "arg #123 (alice)=") || !strings.Contains(log, "arg #130 (bob)=") {
		t.Errorf("graphlume overlap was not given both pull requests with evidence:\n%s", log)
	}
	if strings.Contains(log, "arg #7 ") || strings.Contains(log, "arg #140") {
		t.Errorf("this pull request, or one without evidence, was compared:\n%s", log)
	}
	if !strings.Contains(log, "graphlume token=\n") {
		t.Errorf("graphlume ran with the token set:\n%s", log)
	}
	if strings.Contains(log, "runs/1004") && strings.Contains(log, "run download 1004") {
		t.Errorf("an artifact that is not evidence was downloaded:\n%s", log)
	}

	log, _, _ = runScript("MAX_PRS=1")
	if !strings.Contains(log, "arg #123 (alice)=") || strings.Contains(log, "arg #130") {
		t.Errorf("MAX_PRS=1 did not stop after the newest other pull request:\n%s", log)
	}

	_, stdout, out := runScript("GH_FAIL=1")
	if _, err := os.Stat(out); err == nil {
		t.Error("a failed listing still wrote overlap output")
	}
	if strings.Count(stdout, "::notice::") != 1 {
		t.Errorf("a failed listing did not print exactly one notice:\n%s", stdout)
	}
}
