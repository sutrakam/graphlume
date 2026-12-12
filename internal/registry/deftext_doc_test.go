package registry

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func symAt(id int64, kind model.EntityKind, name, doc string, start, end int) model.Symbol {
	return model.Symbol{ID: id, Kind: kind, Name: name, Doc: doc,
		Range: model.Range{Start: model.Position{Line: start}, End: model.Position{Line: end}}}
}

// A definition's doc comment is indexed with its name: it is the
// definition's own account of what it is for, and a Go doc comment sits
// above the span the body is cut from.
func TestDefinitionTextHoldsTheDocComment(t *testing.T) {
	content := "// Digest proves two identical runs agree.\n//\n// It hashes rows in a total order.\nfunc Digest() string {\n\treturn hash()\n}\nconst Floor = 2\nconst Bare = 3\n"
	syms := []model.Symbol{
		symAt(1, model.KindFunction, "Digest", "Digest proves two identical runs agree.", 4, 6),
		symAt(2, model.KindConstant, "Floor", "Floor keeps unreliable edges out of the blast radius.", 7, 7),
		symAt(3, model.KindConstant, "Bare", "", 8, 8),
	}
	spans := DefinitionSpansOf(syms)
	texts := definitionTexts(content, spans)
	if len(texts) != 3 || texts[2] != "" {
		t.Fatalf("a function and a documented constant get rows, an undocumented constant none; texts = %q", texts)
	}
	if !strings.Contains(texts[0], "identical") || !strings.Contains(texts[0], "order") || !strings.Contains(texts[0], "hash") {
		t.Errorf("a function's row holds its whole leading comment and its body: %q", texts[0])
	}
	if !strings.Contains(texts[1], "unreliable") || strings.Contains(texts[1], "2") {
		t.Errorf("a constant's row holds its doc and not its body: %q", texts[1])
	}
}

func TestSpanFromRowAgreesWithDefinitionSpanOf(t *testing.T) {
	if _, ok := spanFromRow(1, "x", string(model.KindField), "", 1, 1, 0, 0); ok {
		t.Error("a field gets no row when read back either")
	}
	sp, ok := spanFromRow(2, "Stats", string(model.KindClass), "Stats counts resolutions.", 1, 9, 0, 0)
	if !ok || !sp.DocOnly {
		t.Errorf("a documented class is a doc-only row; got %+v, %v", sp, ok)
	}
}
