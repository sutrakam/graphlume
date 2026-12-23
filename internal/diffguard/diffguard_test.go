package diffguard

import (
	"context"
	"testing"
)

func TestAllEmbeddedQueriesCompile(t *testing.T) {
	eng := NewEngine()
	for _, lang := range []string{"go", "python", "javascript", "typescript", "java"} {
		if _, err := eng.getCompiled(lang); err != nil {
			t.Fatalf("compile query for %s: %v", lang, err)
		}
	}
}

func TestCheckFile_AssertionErosionAndTestWeakening(t *testing.T) {
	ctx := context.Background()
	eng := NewEngine()

	base := []byte(`package pay

import "testing"

func TestCharge(t *testing.T) {
	got := 10
	if got != 10 {
		t.Fatalf("got %d", got)
	}
	assertEqual(t, got, 10)
}
`)
	// Agent deleted t.Fatalf and added t.Skip + //nolint.
	head := []byte(`package pay

import "testing"

//nolint:all
func TestCharge(t *testing.T) {
	t.Skip("flaky")
	got := 10
	_ = got
}
`)
	findings, err := eng.CheckFile(ctx, "go", "pay/charge_test.go", base, head)
	if err != nil {
		t.Fatalf("CheckFile: %v", err)
	}
	has := map[string]bool{}
	for _, f := range findings {
		has[f.RuleID] = true
		if f.Severity != SeverityBlock {
			t.Errorf("finding %s severity = %q, want block", f.RuleID, f.Severity)
		}
	}
	if !has[RuleAssertionErosion] {
		t.Errorf("expected %s finding, got %+v", RuleAssertionErosion, findings)
	}
	if !has[RuleTestWeakening] {
		t.Errorf("expected %s finding, got %+v", RuleTestWeakening, findings)
	}
}

func TestCheckFile_SilentErrorSwallowingAcrossLanguages(t *testing.T) {
	ctx := context.Background()
	eng := NewEngine()

	t.Run("go_return_nil_and_discard", func(t *testing.T) {
		base := []byte("package p\nfunc f() error { return nil }\n")
		head := []byte("package p\nfunc f() error {\n\t_ = doThing()\n\tif err != nil {\n\t\treturn nil\n\t}\n\treturn nil\n}\n")
		got, err := eng.CheckFile(ctx, "go", "p/p.go", base, head)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) < 2 {
			t.Fatalf("expected 2 AST003 findings, got %+v", got)
		}
	})

	t.Run("python_except_pass", func(t *testing.T) {
		base := []byte("def run():\n    pass\n")
		head := []byte("def run():\n    try:\n        work()\n    except Exception:\n        pass\n")
		got, err := eng.CheckFile(ctx, "python", "app.py", base, head)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].RuleID != RuleSilentErrorSwallow {
			t.Fatalf("expected AST003, got %+v", got)
		}
	})

	t.Run("js_empty_catch", func(t *testing.T) {
		base := []byte("function f() {}\n")
		head := []byte("function f() { try { go(); } catch (e) {} }\n")
		got, err := eng.CheckFile(ctx, "javascript", "app.js", base, head)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].RuleID != RuleSilentErrorSwallow {
			t.Fatalf("expected AST003, got %+v", got)
		}
	})
}

func TestCheckBlastRadiusAndBoundary(t *testing.T) {
	ctx := context.Background()
	eng := NewEngine()

	blast := CheckBlastRadius([]SymbolBlast{
		{
			FilePath:        "internal/pay/pack.go",
			SymbolKey:       "internal/pay/pack.go::PackMessage",
			Line:            10,
			InDegree:        7,
			LinkedTestFiles: []string{"internal/pay/pack_test.go"},
		},
	}, map[string]bool{"internal/pay/pack.go": true}, 5)
	if len(blast) != 1 || blast[0].RuleID != RuleUncoveredBlastRadius || blast[0].Severity != SeverityWarn {
		t.Fatalf("CheckBlastRadius = %+v, want 1 warn AST004", blast)
	}

	base := []byte("package domain\nimport \"fmt\"\n")
	head := []byte("package domain\nimport (\n\t\"fmt\"\n\t\"app/internal/infra/db\"\n)\n")
	bound, err := eng.CheckBoundary(ctx, "go", "internal/domain/order.go", base, head, []BoundaryRule{
		{Name: "domain-no-infra", FromPrefix: "internal/domain/*", ForbidImport: "infra/"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bound) != 1 || bound[0].RuleID != RuleBoundaryViolation || bound[0].Severity != SeverityBlock {
		t.Fatalf("CheckBoundary = %+v, want 1 block AST005", bound)
	}
}

// A file in a language with no queries is not checked and is not an error;
// the caller reports it as skipped.
func TestCheckFileSkipsUnsupportedLanguages(t *testing.T) {
	eng := NewEngine()
	for _, c := range []struct{ lang, path string }{
		{"", "lib/app.rb"},
		{"ruby", "lib/app.rb"},
		{"", "README.md"},
		{"", "Makefile"},
	} {
		got, err := eng.CheckFile(context.Background(), c.lang, c.path, []byte("old\n"), []byte("new\n"))
		if err != nil || got != nil {
			t.Errorf("CheckFile(%q, %q) = %v, %v; want nil, nil", c.lang, c.path, got, err)
		}
	}
	if DetectLanguage("lib/app.rb") != "" {
		t.Error("DetectLanguage claims Ruby; the skip test above no longer covers an unsupported language")
	}
	if _, err := eng.getCompiled("ruby"); err == nil {
		t.Error("getCompiled(ruby) compiled; CheckFile must keep it from being asked")
	}
}
