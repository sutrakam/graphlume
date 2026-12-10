package cli

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// An index written under older redaction rules still holds a token the
// current rules catch: doctor --secrets names the file (never the secret) and
// changes nothing; --fix redacts it.
func TestDoctorSecretsFindsOldLeak(t *testing.T) {
	parallelTest(t)
	root, db := staleRedactionIndex(t)
	_ = db.Close()
	readDB := func() *store.DB {
		d, err := store.Open(context.Background(), store.Options{Path: filepath.Join(root, IndexDir, IndexFile), ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		return d
	}

	out, err := run(t, root, "doctor", "--secrets")
	if err == nil {
		t.Fatalf("a leak must exit non-zero\n%s", out)
	}
	if !strings.Contains(out, "a.go") || strings.Contains(out, staleToken) {
		t.Fatalf("report must name a.go and never the secret:\n%s", out)
	}
	d := readDB()
	if !strings.Contains(storedText(t, d, "a.go"), staleToken) {
		t.Fatal("without --fix the index must not change")
	}
	_ = d.Close()

	out, err = run(t, root, "doctor", "--secrets", "--fix", "--json")
	if err != nil {
		t.Fatalf("fix: %v\n%s", err, out)
	}
	var rep struct {
		Files []string `json:"files"`
		Fixed bool     `json:"fixed"`
	}
	if jerr := json.Unmarshal([]byte(out), &rep); jerr != nil || !rep.Fixed || len(rep.Files) != 1 {
		t.Fatalf("json report %q: %v %+v", out, jerr, rep)
	}
	d = readDB()
	if strings.Contains(storedText(t, d, "a.go"), staleToken) {
		t.Fatal("--fix left the token searchable")
	}
	if v := committedRedactorVersion(t, d); v != security.RedactorVersion {
		t.Fatalf("redactor_version = %d, want %d", v, security.RedactorVersion)
	}
	if out, err = run(t, root, "doctor", "--secrets"); err != nil {
		t.Fatalf("clean index must exit 0: %v\n%s", err, out)
	}
}
