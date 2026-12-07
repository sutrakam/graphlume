package registry

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// readerPoolWrite matches a transaction or a statement opened on the store's
// embedded reader pool: r.db.BeginTx, r.db.Begin, r.db.ExecContext, r.db.Exec,
// and the same through r.db.DB. Whatever the context is named and whatever
// options are passed.
var readerPoolWrite = regexp.MustCompile(`\.db\.(DB\.)?(BeginTx|Begin|ExecContext|Exec)\(`)

// readOnlyTx is the one form the readers may open: an explicitly read-only
// transaction.
var readOnlyTx = regexp.MustCompile(`\.db\.(DB\.)?BeginTx\([^,]+,\s*&sql\.TxOptions\{[^}]*ReadOnly:\s*true`)

// writesOnReaderPool reports whether a source line opens a write on the
// reader pool.
func writesOnReaderPool(line string) bool {
	return readerPoolWrite.MatchString(line) && !readOnlyTx.MatchString(line)
}

func TestWriterDisciplineGuardCatchesEveryReaderPoolWrite(t *testing.T) {
	for _, line := range []string{
		`tx, err := r.db.BeginTx(ctx, nil)`,
		`tx, err := r.db.BeginTx(c, nil)`,
		`tx, err := r.db.BeginTx(ctx, &sql.TxOptions{})`,
		`tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})`,
		`tx, err := r.db.Begin()`,
		`tx, err := r.db.DB.BeginTx(ctx, nil)`,
		`tx, err := w.reg.db.BeginTx(ctx, nil)`,
		`res, err := r.db.ExecContext(ctx, ` + "`UPDATE edges SET confidence = ?`",
		`_, err := r.db.Exec("DELETE FROM symbols")`,
		`_, err := r.db.DB.ExecContext(ctx, q)`,
	} {
		if !writesOnReaderPool(line) {
			t.Errorf("guard misses a reader-pool write: %s", line)
		}
	}
	for _, line := range []string{
		`tx, err := r.db.BeginWrite(ctx)`,
		`res, err := r.db.Writer().ExecContext(ctx, q)`,
		`tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})`,
		`rows, err := r.db.QueryContext(ctx, q)`,
	} {
		if writesOnReaderPool(line) {
			t.Errorf("guard flags a line that is not a reader-pool write: %s", line)
		}
	}
}

// Every write in the registry, a transaction or a single statement, runs on
// the writer connection (r.db.BeginWrite, r.db.Writer()). Only a read-only
// transaction (sql.TxOptions{ReadOnly: true}) may use the readers.
//
// The other packages that write through a *store.DB (dependency facts and the
// workspace federation) are held to the same rule.
func TestRegistryWriteTransactionsUseTheWriter(t *testing.T) {
	var files []string
	for _, pattern := range []string{"*.go", "../deps/*.go", "../multirepo/*.go"} {
		m, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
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
			if writesOnReaderPool(line) {
				t.Errorf("%s:%d writes on the reader pool; use r.db.BeginWrite(ctx) or r.db.Writer()", f, i+1)
			}
		}
	}
}
