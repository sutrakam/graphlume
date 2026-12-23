package callableflow

import (
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/parse"
)

// A shorter clock than the indexing parse's drops a file's sites whenever the
// machine stalls, so the same tree gives different indexes.
func TestParseCeilingIsTheIndexingParsers(t *testing.T) {
	if got := parseCeilingMicros * time.Microsecond; got < parse.DefaultParseCeiling {
		t.Errorf("one file's parse is stopped after %s; the indexing parse of the same file may take %s", got, parse.DefaultParseCeiling)
	}
}
