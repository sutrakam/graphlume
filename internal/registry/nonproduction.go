package registry

import (
	"regexp"
	"strings"
)

// Non-production definitions: tests, test fakes and mocks, fixtures and test
// data. A lookup by name lists them after the production definitions of the
// same name, because an agent asking for FindSymbolsByName means the real one,
// not the dozen fakes that implement it in test files.
//
// It is an ordering, never a filter: every definition is still returned.
//
// The rules are written once, as SQLite GLOB patterns, and used both in SQL
// (nonProductionSQL, for ORDER BY in the store, so paging stays consistent)
// and in Go (IsNonProductionDefinition, for lists sorted in memory). In GLOB
// `*` crosses `/`, so a pattern is tested against the whole path.

// npRule is one pattern: col is "path" or "fqn", lower folds the column to
// lower case first, and a match of not (when set) cancels the rule.
type npRule struct {
	col   string
	lower bool
	glob  string
	not   string
}

// npTestFileSuffixes are test file name endings, case-sensitive, as
// capability.IsTestPath lists them.
var npTestFileSuffixes = []string{
	"_test.go",
	"_test.py", "_test.rb", "_test.rs", "_test.ts", "_test.js",
	"_spec.rb",
	".test.ts", ".test.tsx", ".test.js", ".test.jsx", ".test.mjs",
	".spec.ts", ".spec.tsx", ".spec.js", ".spec.jsx", ".spec.mjs",
	"Test.java", "Tests.java", "IT.java", "Test.kt", "Tests.kt",
	"Test.cs", "Tests.cs",
	"Test.php",
}

// npDirSegments are directories whose contents are not production code,
// compared without regard to case.
var npDirSegments = []string{
	"__tests__", "__test__", "testdata", "tests", "test",
	"e2e", "integration-tests", "acceptance", "benches",
	"fixtures", "fixture", "mocks", "mock", "fakes", "stubs",
}

var npRules = func() []npRule {
	var rules []npRule
	for _, suf := range npTestFileSuffixes {
		rules = append(rules, npRule{col: "path", glob: "*" + suf})
	}
	// A file name starting test_, mock_ or fake_ (the base name, so the
	// pattern is cancelled when a directory follows).
	for _, pre := range []string{"test_", "mock_", "fake_"} {
		rules = append(rules,
			npRule{col: "path", lower: true, glob: pre + "*", not: "*/*"},
			npRule{col: "path", lower: true, glob: "*/" + pre + "*", not: "*/" + pre + "*/*"})
	}
	for _, suf := range []string{"_mock.", "_mocks.", "_fake."} {
		rules = append(rules, npRule{col: "path", lower: true, glob: "*" + suf + "*", not: "*" + suf + "*/*"})
	}
	for _, seg := range npDirSegments {
		rules = append(rules,
			npRule{col: "path", lower: true, glob: seg + "/*"},
			npRule{col: "path", lower: true, glob: "*/" + seg + "/*"})
	}
	// An owner or name that says it is a fake: fakeRegistry, FakeClock,
	// mockIndex, StubServer. The capital after the word keeps Faker and
	// Mockingbird out.
	for _, w := range []string{"[fF]ake", "[mM]ock", "[sS]tub"} {
		rules = append(rules, npRule{col: "fqn", glob: "*:" + w + "[A-Z]*"})
	}
	return rules
}()

// nonProductionSQL is an SQL expression that is 1 for a non-production
// definition and 0 otherwise, given SQL expressions for the file path and
// the FQN. The patterns are constants of this file, never caller input.
func nonProductionSQL(pathExpr, fqnExpr string) string {
	var conds []string
	for _, r := range npRules {
		col := pathExpr
		if r.col == "fqn" {
			col = fqnExpr
		}
		if r.lower {
			col = "lower(" + col + ")"
		}
		c := col + " GLOB '" + r.glob + "'"
		if r.not != "" {
			c = "(" + c + " AND " + col + " NOT GLOB '" + r.not + "')"
		}
		conds = append(conds, c)
	}
	return "(CASE WHEN " + strings.Join(conds, " OR ") + " THEN 1 ELSE 0 END)"
}

// npMatcher is an npRule as regular expressions.
type npMatcher struct {
	rule npRule
	glob *regexp.Regexp
	not  *regexp.Regexp
}

// npCompiled are npRules compiled, for IsNonProductionDefinition.
var npCompiled = func() []npMatcher {
	out := make([]npMatcher, 0, len(npRules))
	for _, r := range npRules {
		m := npMatcher{rule: r, glob: globRegexp(r.glob)}
		if r.not != "" {
			m.not = globRegexp(r.not)
		}
		out = append(out, m)
	}
	return out
}()

// globRegexp turns a GLOB pattern of this file (`*` and `[...]` classes only)
// into an anchored regular expression with GLOB's meaning.
func globRegexp(glob string) *regexp.Regexp {
	var b strings.Builder
	b.WriteString(`^`)
	for i := 0; i < len(glob); i++ {
		switch c := glob[i]; c {
		case '*':
			b.WriteString(`.*`)
		case '[':
			j := strings.IndexByte(glob[i:], ']')
			b.WriteString(glob[i : i+j+1])
			i += j
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString(`$`)
	return regexp.MustCompile(b.String())
}

// IsNonProductionDefinition reports whether a definition at path with this
// FQN is test code, a test fake or mock, or a fixture: the definitions a
// lookup by name lists after production ones.
func IsNonProductionDefinition(path, fqn string) bool {
	lowerPath := strings.ToLower(path)
	for _, e := range npCompiled {
		s := path
		switch {
		case e.rule.col == "fqn":
			s = fqn
		case e.rule.lower:
			s = lowerPath
		}
		if e.glob.MatchString(s) && (e.not == nil || !e.not.MatchString(s)) {
			return true
		}
	}
	return false
}
