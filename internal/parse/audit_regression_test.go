package parse

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/langdetect"
)

func TestMakeEmptySubstitutionTruncatedNoPanic(t *testing.T) {
	// Previously panicked with slice bounds out of range at src[k+1].
	src := []byte("$(FOO:=")
	colon, eq, ok := makeEmptySubstitution(src, 0)
	if ok || colon != 0 || eq != 0 {
		t.Fatalf("expected (0, 0, false), got (%d, %d, %v)", colon, eq, ok)
	}
}

func TestLangdetectBOMShebang(t *testing.T) {
	src := []byte("\xEF\xBB\xBF#!/usr/bin/env python3\nprint('hi')\n")
	res := (&langdetect.Detector{}).Detect("script_no_ext", src, nil)
	if res.Language != "python" {
		t.Fatalf("expected python for BOM+shebang extensionless file, got %+v", res)
	}
}

func TestRustNestedMacroRulesExtracted(t *testing.T) {
	p := NewRegistry().ForLanguage("rust")
	if p == nil {
		t.Fatal("expected rust parser")
	}
	src := []byte(`
macro_rules! __ensure {
    ($ensure:item) => {
        #[macro_export]
        macro_rules! ensure {
            ($cond:expr) => {};
        }
    };
}
fn caller() {
    ensure!(true);
}
`)
	res, err := p.Parse(t.Context(), "src/macros.rs", src)
	if err != nil || res.Status == StatusFailed {
		t.Fatalf("unexpected parse failure: err=%v status=%s reason=%s", err, res.Status, res.Reason)
	}
	found := false
	for _, s := range res.Symbols {
		if s.Name == "ensure" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected nested macro_rules! ensure to be extracted, got symbols: %+v", res.Symbols)
	}
}
