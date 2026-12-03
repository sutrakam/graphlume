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

// A doc's mention of a heading binds only while the heading's name is unique.
// A second heading of that name elsewhere makes the mention ambiguous, and
// removing it makes it bind again; the DOCUMENTS edge the resolver wrote must
// follow (found replaying this repository's history: an edge to "## Rule"
// outlived a second "## Rule" added in another file).
func TestIncrementalRebindsADocMentionWhenAHeadingNameStopsBeingUnique(t *testing.T) {
	one := map[string]string{
		"docs/a.md": "# A\n\n## Rule\n\nWhat a rule is.\n",
		"docs/x.md": "# X\n\nSee `Rule` for details.\n",
	}
	two := map[string]string{
		"docs/a.md": one["docs/a.md"], "docs/x.md": one["docs/x.md"],
		"docs/b.md": "# B\n\n## Rule\n\nAnother.\n",
	}
	inc := oracleFull(t, one, false)
	inc.refreshTo(one, two, false, nil)
	if !compareOracle(t, "doc-heading/second", inc, oracleFull(t, two, false), registry.OracleOptions{}) {
		t.Fatal("a second heading of the same name left a stale DOCUMENTS edge")
	}
	inc.refreshTo(two, one, false, nil)
	if !compareOracle(t, "doc-heading/removed", inc, oracleFull(t, one, false), registry.OracleOptions{}) {
		t.Fatal("removing the second heading did not bind the mention again")
	}
}
