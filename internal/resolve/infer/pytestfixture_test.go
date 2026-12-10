package infer

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func pyFixture(id int64, path, name string, fixture bool) registry.SymbolIndexEntry {
	return registry.SymbolIndexEntry{
		ID: id, Name: name, FQN: path + ":" + name, Kind: "function",
		FileID: id * 100, FilePath: path, Language: "python", Exported: true, Fixture: fixture,
	}
}

// fixtureUse is a test function `fn` (symbol 7) in path whose parameter is name.
func fixtureUse(path, name string) registry.FileRefs {
	return registry.FileRefs{
		FileID: 1, Path: path, Language: "python",
		Symbols: enclose(7, "test_it"),
		Refs: []registry.Reference{{
			ID: 42, Name: name, Kind: "reference.fixture", ReceiverKind: model.ReceiverBare, Line: 3, Col: 12,
		}},
	}
}

// TestPytestFixtureBinding: a parameter of a test function binds to the
// @pytest.fixture of the same name in the file, or in a conftest.py of the
// test's own directory or one above it, the nearest first, at medium. A plain
// function of that name, a fixture in a directory the test is not under, and a
// fixture of another language bind to nothing.
func TestPytestFixtureBinding(t *testing.T) {
	symbols := index(
		pyFixture(10, "tests/conftest.py", "db", true),
		pyFixture(11, "tests/sub/conftest.py", "db", true),
		pyFixture(12, "tests/sub/test_a.py", "local", true),
		pyFixture(13, "tests/conftest.py", "helper", false),
		pyFixture(14, "tests/elsewhere/conftest.py", "db", true),
		pyFixture(15, "tests/conftest.py", "client", true),
		pyFixture(16, "tests/sub/test_a.py", "client", true),
		pyFixture(17, "tests/sub/test_a.py", "client", true),
	)
	cases := []struct {
		name, path, param string
		want              int64 // 0: unresolved
	}{
		{"nearest conftest wins", "tests/sub/test_a.py", "db", 11},
		{"conftest up the tree", "tests/other/test_b.py", "db", 10},
		{"same file", "tests/sub/test_a.py", "local", 12},
		{"a plain function is not a fixture", "tests/sub/test_a.py", "helper", 0},
		{"a conftest of the parent directory", "tests/other/test_b.py", "client", 15},
		{"two fixtures of one name in one file stay ambiguous", "tests/sub/test_a.py", "client", -1},
		{"no fixture of the name", "tests/sub/test_a.py", "nothing", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := New(symbols, Options{})
			edges, outs, _ := resolveOne(t, r, fixtureUse(tc.path, tc.param))
			o := outs[42]
			switch {
			case tc.want > 0:
				if o.Resolution != registry.ResolutionResolved || o.SymbolID != tc.want {
					t.Fatalf("bound %+v, want symbol %d", o, tc.want)
				}
				if len(edges) != 1 || edges[0].SrcID != 7 || edges[0].DstID != tc.want {
					t.Fatalf("edges %+v, want 7 -> %d", edges, tc.want)
				}
				if edges[0].Confidence != model.ConfidenceMedium {
					t.Errorf("confidence %q, want medium", edges[0].Confidence)
				}
			case tc.want == -1:
				if o.Resolution != registry.ResolutionAmbiguous || len(edges) != 0 {
					t.Fatalf("got %+v with %d edges, want ambiguous", o, len(edges))
				}
			default:
				if o.Resolution == registry.ResolutionResolved || len(edges) != 0 {
					t.Fatalf("got %+v with %d edges, want none", o, len(edges))
				}
			}
		})
	}
}

// TestPytestFixtureOverrideBindsUp: a fixture that takes a parameter of its own
// name is an override, and the parameter is the fixture it overrides.
func TestPytestFixtureOverrideBindsUp(t *testing.T) {
	symbols := index(
		pyFixture(10, "tests/conftest.py", "db", true),
		pyFixture(7, "tests/sub/conftest.py", "db", true),
	)
	fr := fixtureUse("tests/sub/conftest.py", "db")
	fr.Symbols = enclose(7, "db")
	_, outs, _ := resolveOne(t, New(symbols, Options{}), fr)
	if outs[42].SymbolID != 10 || outs[42].Resolution != registry.ResolutionResolved {
		t.Fatalf("override bound %+v, want symbol 10", outs[42])
	}
}
