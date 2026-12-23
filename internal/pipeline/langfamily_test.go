package pipeline

import "testing"

func TestLanguageFamilyExportsTheIndexersFileLanguages(t *testing.T) {
	if f := LanguageFamily("java"); !f["java"] || !f["kotlin"] || f["go"] {
		t.Fatalf("java family = %v", f)
	}
	if f := LanguageFamily("go"); !f["go"] || len(f) != 1 {
		t.Fatalf("go family = %v", f)
	}
}
