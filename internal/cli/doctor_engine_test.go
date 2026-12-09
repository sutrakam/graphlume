package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// dbFileHash is the index file's bytes (and its write-ahead log's) hashed.
func dbFileHash(t *testing.T, dbPath string) string {
	t.Helper()
	h := sha256.New()
	for _, p := range []string{dbPath, dbPath + "-wal"} {
		b, err := os.ReadFile(p)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestDoctorEngineReportsEqualDigests(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("a.go", "package p\n\nfunc A() { B() }\n")
	write("b.go", "package p\n\nfunc B() {}\n")
	for _, step := range []string{"init", "index", "resolve"} {
		if out, err := run(t, root, step); err != nil {
			t.Fatalf("%s: %v\n%s", step, err, out)
		}
	}
	write("b.go", "package p\n\nfunc B() { _ = 1 }\n\nfunc C() {}\n")
	dbPath := filepath.Join(root, IndexDir, IndexFile)
	before := dbFileHash(t, dbPath)

	out, err := run(t, root, "doctor", "--engine", "--json")
	if err != nil {
		t.Fatalf("doctor --engine: %v\n%s", err, out)
	}
	var rep engineReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if !rep.DigestsEqual {
		t.Errorf("engines disagree: %+v", rep)
	}
	if rep.Changed != 1 {
		t.Errorf("changed files %d, want 1", rep.Changed)
	}
	if len(rep.OnlyV2) != 0 {
		t.Errorf("v2 re-resolved files v1 did not: %v", rep.OnlyV2)
	}
	if after := dbFileHash(t, dbPath); after != before {
		t.Error("doctor --engine wrote to the live index")
	}
}
