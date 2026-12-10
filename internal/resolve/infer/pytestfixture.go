package infer

import (
	"path"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// # pytest fixtures: a parameter names the fixture it asks for
//
// A pytest test function does not call its fixtures. It declares a parameter of
// the fixture's name and the runner supplies the value, so no call site
// exists for any rule here to bind. The parser writes the parameter as a
// reference of kind model.RefKindFixture (parse/pytestfixture.go) and marks
// every definition decorated `@pytest.fixture`: its symbol's Fixture is set
// (stored as the flag model.SymbolFlagFixture).
//
// A fixture is in scope for a test where pytest looks for it: in the test's own
// module, or in the `conftest.py` of the test's directory or of any directory
// above it. The nearest one wins, as pytest's override rule has it, and a
// fixture that asks for its own name (`def db(db)`) is an override that asks for
// the one it replaces, so the definition the reference sits in is never its own
// target. Two fixtures of one name at the same distance (a module defining it
// twice) are ambiguous, which is what they are.
//
// What the rule cannot see is a fixture a plugin supplies, a name rebound by
// `@pytest.mark.parametrize`, and a class-scoped fixture of another class of the
// same module: all three leave the reference unresolved or bound to the module's
// own, and that is why the binding is medium and not high.

func isFixtureUse(refKind string) bool { return strings.HasSuffix(refKind, model.RefKindFixture) }

// fixtureDistance is how far up from the test's own file a fixture's file is
// in scope: 0 for the same file, 1 for the conftest.py of its directory, 2 for
// the one above, and -1 where it is not in scope at all.
func fixtureDistance(testPath, defPath string) int {
	if testPath == defPath {
		return 0
	}
	if path.Base(defPath) != "conftest.py" {
		return -1
	}
	dir, conf := path.Dir(testPath), path.Dir(defPath)
	for d := 1; ; d++ {
		if dir == conf {
			return d
		}
		if dir == "." || dir == "/" || dir == "" {
			return -1
		}
		dir = path.Dir(dir)
	}
}

// resolveFixture binds one fixture parameter. self is the symbol the reference
// sits in, 0 when none is known.
func resolveFixture(fr registry.FileRefs, ref registry.Reference, cands []registry.SymbolIndexEntry) decision {
	self, _ := callerOf(fr, ref.Line)
	best, bestDist, n := registry.SymbolIndexEntry{}, -1, 0
	for _, c := range cands {
		if !c.Fixture || c.Language != "python" || c.ID == self || !isCallableKind(c.Kind) {
			continue
		}
		d := fixtureDistance(fr.Path, c.FilePath)
		switch {
		case d < 0:
		case bestDist < 0 || d < bestDist:
			best, bestDist, n = c, d, 1
		case d == bestDist:
			n++
		}
	}
	switch {
	case n == 0:
		return unresolvedCall
	case n > 1:
		return ambiguousCall
	}
	return bound(candidate{
		entry: best, confidence: model.ConfidenceMedium,
		reason: "pytest fixture " + ref.Name + " in " + best.FilePath,
	})
}
