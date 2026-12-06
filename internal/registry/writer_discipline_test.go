package registry

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every write transaction in the registry begins on the writer connection.
// A read-only transaction (sql.TxOptions{ReadOnly: true}) may use the readers.
func TestRegistryWriteTransactionsUseTheWriter(t *testing.T) {
	re := regexp.MustCompile(`\.db\.BeginTx\(ctx, nil\)`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if re.MatchString(line) {
				t.Errorf("%s:%d opens a write transaction on the reader pool; use r.db.BeginWrite(ctx)", f, i+1)
			}
		}
	}
}
