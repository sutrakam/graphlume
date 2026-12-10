package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/auditfile"
)

// TestAuditVerifyCommandReportsBreak: `audit verify --dir` walks a chained
// log written with this machine's key, exits 1 naming a deleted rotated file,
// and exits 0 calling an old log unchained.
func TestAuditVerifyCommandReportsBreak(t *testing.T) {
	root := isolate(t)
	dir := t.TempDir()
	key, err := auditChainKey()
	if err != nil {
		t.Fatal(err)
	}
	w, err := auditfile.Open(filepath.Join(dir, auditLogName), auditfile.Options{MaxBytes: 500, Chain: true, ChainKey: key})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if _, err := w.Write([]byte(fmt.Sprintf(`{"tool":"search","n":%d}`+"\n", i))); err != nil {
			t.Fatal(err)
		}
	}

	out, err := run(t, root, "audit", "verify", "--dir", dir)
	if err != nil || !strings.Contains(out, "audit log: ok") {
		t.Fatalf("an intact chain: err %v\n%s", err, out)
	}

	rotated, _ := filepath.Glob(filepath.Join(dir, "audit-*.jsonl"))
	if len(rotated) < 3 {
		t.Fatalf("rotated files = %v, want at least three", rotated)
	}
	if err := os.Remove(rotated[1]); err != nil {
		t.Fatal(err)
	}
	out, err = run(t, root, "audit", "verify", "--dir", dir)
	var ec *ExitCodeError
	if !errors.As(err, &ec) || ec.Code != 1 {
		t.Fatalf("a missing rotated file: err %v, want exit code 1\n%s", err, out)
	}
	if !strings.Contains(out, filepath.Base(rotated[1])+" is missing") {
		t.Errorf("the report does not name the missing file %s:\n%s", filepath.Base(rotated[1]), out)
	}

	old := t.TempDir()
	if err := os.WriteFile(filepath.Join(old, auditLogName), []byte(`{"tool":"search"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err = run(t, root, "audit", "verify", "--dir", old); err != nil || !strings.Contains(out, "audit log: unchained") {
		t.Errorf("an old log: err %v\n%s", err, out)
	}
}
