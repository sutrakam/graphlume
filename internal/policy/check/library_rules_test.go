package check

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/capability/deprecated"
	"github.com/satyendrakumarsingh/graphlume/internal/policy"
	"github.com/satyendrakumarsingh/graphlume/internal/policy/library"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// libReg builds an index from file paths and calls between them: calls[i] is
// {from file index, to file index, line}. Each file holds one symbol.
func libReg(paths []string, calls [][3]int) fakeFanoutReg {
	var r fakeFanoutReg
	for i, p := range paths {
		id := int64(i + 1)
		r.files = append(r.files, model.File{ID: id, Path: p})
		r.symbols = append(r.symbols, model.Symbol{ID: id * 10, FileID: id, Name: "S" + itoa(i)})
	}
	for _, c := range calls {
		r.edges = append(r.edges, model.Edge{
			SrcID: int64(c[0]+1) * 10, DstID: int64(c[1]+1) * 10,
			Kind: model.EdgeCalls, Confidence: model.ConfidenceExact,
			Evidence: model.Evidence{FilePath: paths[c[0]], Range: model.Range{Start: model.Position{Line: c[2]}}},
		})
	}
	return r
}

func libRule(t *testing.T, name string) policy.Policy {
	t.Helper()
	p, err := library.Compile(name, nil)
	if err != nil {
		t.Fatalf("Compile %s: %v", name, err)
	}
	return p
}

func wantViolations(t *testing.T, res Result, n int, rule string) {
	t.Helper()
	if len(res.Violations) != n {
		t.Fatalf("%s: %d violations, want %d: %+v", rule, len(res.Violations), n, res.Violations)
	}
	if n > 0 && !res.Failed() {
		t.Fatalf("%s: violations do not fail the check", rule)
	}
}

func TestRuleSQLParameterised(t *testing.T) {
	p := libRule(t, "sql-parameterised")
	paths := []string{"internal/orders/list.go", "internal/store/rawsql/build.go", "internal/store/orders.go"}
	// the handler builds SQL by hand: fail, at the call's line
	bad := evaluate(t, libReg(paths, [][3]int{{0, 1, 14}}), p)
	wantViolations(t, bad, 1, "sql-parameterised")
	if bad.Violations[0].Path != "internal/orders/list.go" || bad.Violations[0].Line != 14 {
		t.Fatalf("location: %+v", bad.Violations[0])
	}
	// the handler calls the store, which is parameterised: pass
	wantViolations(t, evaluate(t, libReg(paths, [][3]int{{0, 2, 14}}), p), 0, "sql-parameterised")
	// the helper package's own files call each other: not "outside" code
	inner := []string{"internal/store/rawsql/a.go", "internal/store/rawsql/b.go"}
	wantViolations(t, evaluate(t, libReg(inner, [][3]int{{0, 1, 3}}), p), 0, "sql-parameterised")
}

func TestRulePIIAuditLog(t *testing.T) {
	p := libRule(t, "pii-audit-log")
	paths := []string{"internal/pii/export.go", "internal/store/users.go", "internal/audited/svc.go"}
	wantViolations(t, evaluate(t, libReg(paths, [][3]int{{0, 1, 9}}), p), 1, "pii-audit-log")
	wantViolations(t, evaluate(t, libReg(paths, [][3]int{{0, 2, 9}, {2, 1, 4}}), p), 0, "pii-audit-log")
}

func TestRulePublicEndpointAuth(t *testing.T) {
	p := libRule(t, "public-endpoint-auth")
	paths := []string{"internal/api/public/h.go", "internal/service/users.go", "internal/api/authmw/mw.go"}
	wantViolations(t, evaluate(t, libReg(paths, [][3]int{{0, 1, 5}}), p), 1, "public-endpoint-auth")
	wantViolations(t, evaluate(t, libReg(paths, [][3]int{{0, 2, 5}, {2, 1, 8}}), p), 0, "public-endpoint-auth")
}

func TestRuleNoPackageCycles(t *testing.T) {
	p := libRule(t, "no-package-cycles")
	paths := []string{"internal/a/a.go", "internal/b/b.go"}
	wantViolations(t, evaluate(t, libReg(paths, [][3]int{{0, 1, 3}, {1, 0, 4}}), p), 1, "no-package-cycles")
	wantViolations(t, evaluate(t, libReg(paths, [][3]int{{0, 1, 3}}), p), 0, "no-package-cycles")
}

// no-deprecated-callers is judged from the deprecation report and the changed
// files, which the in-memory index here does not carry, so the fixture feeds
// the compiled rule to the same function the check runs.
func TestRuleNoDeprecatedCallers(t *testing.T) {
	p := libRule(t, "no-deprecated-callers")
	if p.NoNewDeprecatedCallers == nil || p.NoNewDeprecatedCallers.Scope != "**" {
		t.Fatalf("compiled: %+v", p)
	}
	rep := deprecated.Report{Entries: []deprecated.Entry{{
		Name: "Old", Path: "lib/old.go", Line: 3,
		Callers: []deprecated.Caller{{Name: "Caller", Path: "app/a.go", Line: 10, Confidence: "high"}},
	}}}
	// fail: the changed file calls the deprecated definition
	vs := deprecatedViolations(rep, *p.NoNewDeprecatedCallers, model.ConfidenceMedium, map[string]bool{"app/a.go": true})
	if len(vs) != 1 || vs[0].Path != "app/a.go" || vs[0].Line != 10 {
		t.Fatalf("fail case: %+v", vs)
	}
	// pass: the caller is not in the change
	if vs := deprecatedViolations(rep, *p.NoNewDeprecatedCallers, model.ConfidenceMedium, map[string]bool{"app/other.go": true}); len(vs) != 0 {
		t.Fatalf("pass case: %+v", vs)
	}
	q, err := library.Compile("no-deprecated-callers", map[string]string{"scope": "internal/api/**"})
	if err != nil || q.NoNewDeprecatedCallers.Scope != "internal/api/**" {
		t.Fatalf("override: %+v %v", q, err)
	}
}

func TestLibraryParams(t *testing.T) {
	if _, err := library.Compile("sql-parameterised", map[string]string{"typo": "x"}); err == nil {
		t.Fatal("unknown parameter accepted")
	}
	if _, err := library.Compile("nope", nil); err == nil {
		t.Fatal("unknown rule accepted")
	}
	p, err := library.Compile("pii-audit-log", map[string]string{"pii": "svc/pii/**"})
	if err != nil || p.ForbidEdge[0].From != "svc/pii/**" || p.ForbidEdge[0].To != "internal/store/**" {
		t.Fatalf("override: %+v %v", p, err)
	}
	names, err := library.Names()
	if err != nil || len(names) != 5 {
		t.Fatalf("names: %v %v", names, err)
	}
}
