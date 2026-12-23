package security

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writePolicy writes body to policy.json in a fresh directory that is not
// group- or world-writable, whatever the umask.
func writePolicy(t *testing.T, body string, mode os.FileMode) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "graphlume")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "policy.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPolicyFileAbsentIsNoPolicy(t *testing.T) {
	pf := LoadPolicyFile(filepath.Join(t.TempDir(), "policy.json"))
	if pf.Found || pf.Err != nil || pf.Active() {
		t.Errorf("absent policy file = %+v, want not found and no error", pf)
	}
}

func TestPolicyFileParsesAndRefusesWhole(t *testing.T) {
	sha := strings.Repeat("a", 64)
	good := `{"allow_network_downloads": false, "allowed_model_sha256": ["` + sha + `"],
	  "allowed_model_hosts": ["mirror.corp.example"], "enforce_audit_redaction": true, "allow_repo_build": false}`
	pf := loadPolicyFile(writePolicy(t, good, 0o644), currentOwnerCheck)
	if !pf.Active() {
		t.Fatalf("a well-formed policy was refused: %v", pf.Err)
	}
	r, _ := Merge(pf.Layer)
	if !r.DownloadsForbidden() || !r.RepoBuildForbidden() || !r.AuditRedactionEnforced() ||
		!r.ModelSHA256.Allows(sha) || r.ModelSHA256.Allows(strings.Repeat("b", 64)) || !r.ModelHostAllowed("https://mirror.corp.example/x") {
		t.Errorf("policy applied as %+v", r)
	}
	if !strings.Contains(pf.Layer.Name, pf.Path) {
		t.Errorf("layer name %q does not name the file %s", pf.Layer.Name, pf.Path)
	}

	for name, body := range map[string]string{
		"unknown key":   `{"allow_network_downloads": false, "allow_everything": true}`,
		"bad digest":    `{"allow_network_downloads": false, "allowed_model_sha256": ["nope"]}`,
		"host with URL": `{"allowed_model_hosts": ["https://mirror.corp.example"]}`,
		"not JSON":      `allow_network_downloads: false`,
		"two values":    `{"allow_network_downloads": false} {"allow_repo_build": true}`,
		"wrong type":    `{"allow_network_downloads": "no"}`,
		"too large":     `{"allowed_model_hosts": ["` + strings.Repeat("a", maxPolicyBytes) + `"]}`,
	} {
		pf := loadPolicyFile(writePolicy(t, body, 0o644), currentOwnerCheck)
		if !pf.Found || pf.Err == nil || pf.Active() {
			t.Errorf("%s: policy = %+v, want it refused", name, pf)
			continue
		}
		// Never half-applied: a refused file contributes nothing.
		if r, _ := Merge(pf.Layer); r.DownloadsForbidden() || r.RepoBuildForbidden() || r.ModelHosts.Restricted || r.ModelSHA256.Restricted {
			t.Errorf("%s: a refused policy still restricts: %+v", name, r)
		}
	}
}

// TestPolicyFileWithLooseOwnershipRefused: a policy anyone but the
// administrator can write is not a lock, so it is refused with a reason and
// none of it is applied. The Unix rule is checked on real files here; the
// Windows rule is checked on security descriptors in SDDL, the form the
// Windows loader reads the file's owner and access list in (and, on Windows,
// on a real file by policyfile_windows_test.go).
func TestPolicyFileWithLooseOwnershipRefused(t *testing.T) {
	body := `{"allow_network_downloads": false}`

	t.Run("unix", func(t *testing.T) {
		if !unixOwnership {
			t.Log("not a Unix build: the Windows rule is covered below")
			return
		}
		// Not owned by root: every file a test creates, unless the test
		// runs as root, when it is handed to another account first.
		path := writePolicy(t, body, 0o644)
		if os.Getuid() == 0 {
			if err := os.Chown(path, 65534, 65534); err != nil {
				t.Fatal(err)
			}
		}
		pf := LoadPolicyFile(path)
		if pf.Err == nil || !errors.Is(pf.Err, ErrPolicyRefused) || !strings.Contains(pf.Err.Error(), "root") {
			t.Errorf("a policy not owned by root = %+v, want it refused naming root", pf)
		}
		if pf.Active() {
			t.Error("refused policy reported active")
		}

		for _, mode := range []os.FileMode{0o664, 0o646, 0o666} {
			pf := loadPolicyFile(writePolicy(t, body, mode), currentOwnerCheck)
			if pf.Err == nil || !strings.Contains(pf.Err.Error(), "writable") {
				t.Errorf("mode %o: policy = %+v, want it refused as writable by others", mode, pf)
			}
		}

		// A directory others can write lets them replace the file.
		path = writePolicy(t, body, 0o644)
		if err := os.Chmod(filepath.Dir(path), 0o777); err != nil {
			t.Fatal(err)
		}
		if pf := loadPolicyFile(path, currentOwnerCheck); pf.Err == nil || !strings.Contains(pf.Err.Error(), filepath.Dir(path)) {
			t.Errorf("policy in a world-writable directory = %+v, want it refused naming the directory", pf)
		}

		// A symbolic link is judged by what it points at.
		target := writePolicy(t, body, 0o666)
		link := filepath.Join(filepath.Dir(writePolicy(t, body, 0o644)), "link.json")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		if pf := loadPolicyFile(link, currentOwnerCheck); pf.Err == nil {
			t.Error("a link to a world-writable policy was accepted")
		}

		// The same file, tightened, is accepted.
		if pf := loadPolicyFile(writePolicy(t, body, 0o644), currentOwnerCheck); !pf.Active() {
			t.Errorf("a tight policy was refused: %v", pf.Err)
		}
	})

	t.Run("windows-acl", func(t *testing.T) {
		const ti = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
		ok := []string{
			"O:BAG:SYD:PAI(A;;FA;;;SY)(A;;FA;;;BA)(A;;0x1200a9;;;BU)",
			"O:SYG:SYD:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FR;;;WD)",
			"O:" + ti + "D:(A;;FA;;;" + ti + ")(A;;FA;;;S-1-5-32-544)(A;;GR;;;AU)",
			// Inherit-only entries do not apply to the file itself.
			"O:BAD:(A;OICIIO;GA;;;CO)(A;;FA;;;BA)",
			// A deny entry grants nothing.
			"O:BAD:(D;;FA;;;BU)(A;;FA;;;BA)",
		}
		for _, sd := range ok {
			if err := checkSDDL(sd); err != nil {
				t.Errorf("checkSDDL(%q) = %v, want accepted", sd, err)
			}
		}
		refused := map[string]string{
			"O:S-1-5-21-1-2-3-1001D:(A;;FA;;;BA)":                     "owned",
			"O:BAD:(A;;FA;;;SY)(A;;0x1301bf;;;BU)":                    "BU",
			"O:BAD:(A;;FA;;;SY)(A;;FW;;;S-1-5-21-1-2-3-1001)":         "S-1-5-21-1-2-3-1001",
			"O:BAD:(A;;FA;;;SY)(A;;GA;;;WD)":                          "WD",
			"O:BAD:(A;;FA;;;SY)(A;;WD;;;AU)":                          "AU",
			"O:BAD:(A;ID;DCLC;;;BU)":                                  "BU",
			"O:BAD:(A;;SD;;;IU)":                                      "IU",
			"O:BAD:NO_ACCESS_CONTROL":                                 "access list",
			"O:BAG:SY":                                                "access list",
			"O:BAD:(OA;;CR;00000000-0000-0000-0000-000000000000;;BU)": "BU",
			"garbage": "",
		}
		for sd, want := range refused {
			err := checkSDDL(sd)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("checkSDDL(%q) = %v, want refused naming %q", sd, err, want)
			}
		}
	})
}
