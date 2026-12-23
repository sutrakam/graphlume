package store

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// A read-only open of an index that does not exist creates nothing, not even
// the index directory, and says the index is missing.
func TestReadOnlyOpenOfAMissingIndexCreatesNothing(t *testing.T) {
	for _, opts := range []Options{{ReadOnly: true}, {ReadOnly: true, SingleConn: true}, {FastReadOnly: true}} {
		dir := filepath.Join(t.TempDir(), ".graphlume")
		opts.Path = filepath.Join(dir, "index.db")
		db, err := Open(context.Background(), opts)
		if err == nil {
			_ = db.Close()
			t.Fatalf("%+v: opened a missing index", opts)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%+v: error %v does not say the index is missing", opts, err)
		}
		if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%+v: a read-only open created %s", opts, dir)
		}
	}
}
