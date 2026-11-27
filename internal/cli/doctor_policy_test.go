package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// doctorCode is the process exit status doctor's error stands for.
func doctorCode(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var ec *ExitCodeError
	if !errors.As(err, &ec) {
		t.Fatalf("doctor returned %v, which carries no exit code", err)
	}
	return ec.Code
}

// doctorJSON runs doctor --json under pf and returns its exit status and
// checks by name.
func doctorJSON(t *testing.T, pf security.PolicyFile, root string) (int, map[string]check, map[string]any) {
	t.Helper()
	out, errOut, err := runWithPolicy(t, pf, root, nil, "--json", "doctor")
	code := doctorCode(t, err)
	var doc map[string]any
	if jerr := json.Unmarshal([]byte(out), &doc); jerr != nil {
		t.Fatalf("doctor --json is not JSON: %v\n%s\n%s", jerr, out, errOut)
	}
	var parsed struct {
		Checks []check `json:"checks"`
	}
	_ = json.Unmarshal([]byte(out), &parsed)
	byName := map[string]check{}
	for _, c := range parsed.Checks {
		byName[c.Name] = c
	}
	return code, byName, doc
}

// TestDoctorExitCodes: 0 when every check is ok, 1 when one is degraded
// (a warning, which says what to do), 2 when one is blocking (a failure).
// The policy checks drive each: a policy with nothing to complain about, a
// weaker layer that tried to relax it, and a policy file that was refused.
func TestDoctorExitCodes(t *testing.T) {
	root := isolate(t)
	writeHookProject(t, root)
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}

	locked := testPolicy(security.Layer{AllowNetworkDownloads: falsePtr()})
	code, checks, doc := doctorJSON(t, locked, root)
	if code != 0 {
		t.Fatalf("healthy: exit %d, want 0; checks %+v", code, checks)
	}
	if c := checks["os policy"]; c.Status != "ok" || !strings.Contains(c.Detail, locked.Path) {
		t.Errorf("os policy check = %+v, want ok naming %s", c, locked.Path)
	}
	if c := checks["restrictions"]; !strings.Contains(c.Detail, "allow_network_downloads: false") || !strings.Contains(c.Detail, locked.Path) {
		t.Errorf("restrictions check = %+v, want the restriction and its source", c)
	}
	if got, _ := doc["exit_code"].(float64); got != 0 {
		t.Errorf("JSON exit_code = %v, want 0", doc["exit_code"])
	}

	// Degraded: the user config tries to allow what the policy forbids.
	home := os.Getenv("GRAPHLUME_CONFIG_HOME")
	if err := os.WriteFile(filepath.Join(home, "config.yml"), []byte("restrictions:\n  allow_network_downloads: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, checks, doc = doctorJSON(t, locked, root)
	if code != 1 {
		t.Errorf("a rejected override: exit %d, want 1", code)
	}
	c := checks["rejected overrides"]
	if c.Status != "warn" || c.Remedy == "" || len(c.Examples) != 1 || !strings.Contains(c.Examples[0], "allow_network_downloads") {
		t.Errorf("rejected overrides check = %+v, want one warning with a remedy", c)
	}
	if got, _ := doc["exit_code"].(float64); got != 1 {
		t.Errorf("JSON exit_code = %v, want 1", doc["exit_code"])
	}
	if err := os.Remove(filepath.Join(home, "config.yml")); err != nil {
		t.Fatal(err)
	}

	// Blocking: the policy file is there and was refused.
	refused := security.PolicyFile{Path: locked.Path, Found: true,
		Err: errors.New("policy file refused: " + locked.Path + ": owned by uid 501, not root")}
	code, checks, _ = doctorJSON(t, refused, root)
	if code != 2 {
		t.Errorf("a refused policy file: exit %d, want 2", code)
	}
	if c := checks["os policy"]; c.Status != "fail" || !strings.Contains(c.Detail, "uid 501") || c.Remedy == "" {
		t.Errorf("os policy check = %+v, want a failure that says why and what to do", c)
	}

	// The text report exits the same way.
	_, _, err := runWithPolicy(t, refused, root, nil, "doctor")
	if doctorCode(t, err) != 2 {
		t.Errorf("text doctor with a refused policy: %v, want exit 2", err)
	}
	if _, _, err := runWithPolicy(t, security.PolicyFile{Path: locked.Path}, root, nil, "doctor"); err != nil {
		t.Errorf("text doctor with no policy file: %v, want exit 0", err)
	}
}

// TestDoctorModelIntegrityOffline: doctor checks the cached semantic model
// against its pin and the policy's allow-list from the file alone. It makes
// no request even with a mirror configured and nothing forbidding one.
func TestDoctorModelIntegrityOffline(t *testing.T) {
	f := newSemFixture(t, false)
	root := f.indexed()
	none := security.PolicyFile{Path: "/etc/graphlume/policy.json"}

	if _, out, err := runHook(t, root, strings.NewReader(""), "semantic", "enable"); err != nil {
		t.Fatalf("semantic enable: %v\n%s", err, out)
	}
	before := f.requestCount()

	code, checks, _ := doctorJSON(t, none, root)
	c := checks["semantic model"]
	if code != 0 || c.Status != "ok" || !strings.Contains(c.Detail, f.pin.SHA256) {
		t.Errorf("verified model: exit %d, check %+v; want ok naming the pinned SHA-256", code, c)
	}

	// Not on the policy's allow-list: degraded, and says who to ask.
	other := testPolicy(security.Layer{AllowedModelSHA256: []string{strings.Repeat("0", 64)}})
	code, checks, _ = doctorJSON(t, other, root)
	if c := checks["semantic model"]; code != 1 || c.Status != "warn" || !strings.Contains(c.Detail, "allowed_model_sha256") || c.Remedy == "" {
		t.Errorf("model outside the allow-list: exit %d, check %+v; want a warning with a remedy", code, c)
	}

	// One flipped byte in the cache: blocking.
	data, err := os.ReadFile(f.cacheFile())
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)/2] ^= 0xff
	if err := os.WriteFile(f.cacheFile(), data, 0o600); err != nil {
		t.Fatal(err)
	}
	code, checks, _ = doctorJSON(t, none, root)
	if c := checks["semantic model"]; code != 2 || c.Status != "fail" || !strings.Contains(c.Detail, "sha256") || c.Remedy == "" {
		t.Errorf("corrupt model: exit %d, check %+v; want a failure naming the digest, with a remedy", code, c)
	}

	// Consented, and gone from the cache: degraded.
	if err := os.Remove(f.cacheFile()); err != nil {
		t.Fatal(err)
	}
	code, checks, _ = doctorJSON(t, none, root)
	if c := checks["semantic model"]; code != 1 || c.Status != "warn" || !strings.Contains(c.Remedy, "semantic enable") {
		t.Errorf("missing model: exit %d, check %+v; want a warning naming semantic enable", code, c)
	}

	if n := f.requestCount() - before; n != 0 {
		t.Errorf("doctor made %d request(s); the integrity check is offline", n)
	}
}

// TestDoctorEnforcedAuditRedaction: under enforce_audit_redaction, a project
// audit log that still holds a call's arguments (written before 1.0.1) is a
// failed check naming the purge; one without them passes. With nothing
// enforcing redaction, doctor says nothing about the log.
func TestDoctorEnforcedAuditRedaction(t *testing.T) {
	root := isolate(t)
	writeHookProject(t, root)
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	t.Setenv(auditLogEnv, "")
	log := filepath.Join(root, IndexDir, "audit.jsonl")
	line := `{"time":"2026-11-01T10:00:00Z","transport":"mcp","tool":"search","duration_ms":3,"outcome":"ok","result_bytes":10`
	if err := os.WriteFile(log, []byte(line+`,"arguments":{"query":"the secret plan"}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	enforced := testPolicy(security.Layer{EnforceAuditRedaction: func() *bool { b := true; return &b }()})

	code, checks, _ := doctorJSON(t, enforced, root)
	c := checks["audit redaction"]
	if code != 2 || c.Status != "fail" || !strings.Contains(c.Remedy, "--purge-args") {
		t.Errorf("legacy arguments under enforcement: exit %d, check %+v; want a failure naming the purge", code, c)
	}

	if err := os.WriteFile(log, []byte(line+"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, checks, _ = doctorJSON(t, enforced, root)
	if c := checks["audit redaction"]; code != 0 || c.Status != "ok" || !strings.Contains(c.Detail, enforced.Path) {
		t.Errorf("redacted log under enforcement: exit %d, check %+v; want ok naming the policy", code, c)
	}

	if _, checks, _ := doctorJSON(t, security.PolicyFile{}, root); checks["audit redaction"].Name != "" {
		t.Errorf("audit redaction reported with nothing enforcing it: %+v", checks["audit redaction"])
	}
}
