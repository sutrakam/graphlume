package pipeline

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// A doc file's backticked mentions are references of kind "documents". The
// full index writes them; the incremental path once did not, so an added or
// edited README lost them (found by replaying a real Java repository,
// W0 gate 1).
func TestIncrementalWritesDocMentionReferences(t *testing.T) {
	from := map[string]string{"a.go": "package p\n\nfunc A() {}\n"}
	for name, to := range map[string]map[string]string{
		"added": {"a.go": from["a.go"], "README.md": "- `A` and `TESTING.md` are documented\n"},
	} {
		t.Run(name, func(t *testing.T) {
			inc := oracleFull(t, from, false)
			inc.refreshTo(from, to, false, nil)
			full := oracleFull(t, to, false)
			if !compareOracle(t, "doc-mentions/"+name, inc, full, registry.OracleOptions{}) {
				t.Fatal("incremental refresh left a different index than a full one")
			}
			edited := map[string]string{"a.go": from["a.go"], "README.md": "- `A`\n- `Other.md`\n"}
			inc.refreshTo(to, edited, false, nil)
			fullEdited := oracleFull(t, edited, false)
			if !compareOracle(t, "doc-mentions/"+name+"-edited", inc, fullEdited, registry.OracleOptions{}) {
				t.Fatal("incremental refresh of an edited doc differs from a full index")
			}
		})
	}
}
