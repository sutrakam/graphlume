package analyze

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/analyze/openapi"
	"github.com/sutrakam/graphlume/pkg/model"
)

func TestSpecOperationsAreNodes(t *testing.T) {
	src := []byte(`openapi: 3.0.0
paths:
  /users/{id}:
    get:
      operationId: getUser
      responses:
        "200":
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/User'
`)
	if !Wants("api/openapi.yaml") {
		t.Fatal("a spec with no grammar must still be analysed")
	}
	res := File("api/openapi.yaml", src, nil)
	var ops []model.Symbol
	for _, s := range res.Symbols {
		if s.Kind == model.KindOperation {
			ops = append(ops, s)
		}
	}
	if len(ops) != 1 {
		t.Fatalf("operations: %+v", res.Symbols)
	}
	op := ops[0]
	if op.Name != "GET /users/{id}" || op.FQN != OperationFQN("api/openapi.yaml", "GET /users/{id}") ||
		op.Signature != "getUser" || op.Range.Start.Line != 4 || op.Range.End.Line != 11 ||
		op.Confidence != model.ConfidenceHigh || !op.Exported {
		t.Errorf("operation node = %+v", op)
	}
	if _, schemas := openapi.DecodeDoc(op.Doc); len(schemas) != 1 || schemas[0].Name != "User" {
		t.Errorf("doc %q does not carry the schema", op.Doc)
	}
	for _, s := range File("docs/openapi.yaml", []byte("name: not a spec\n"), nil).Symbols {
		if s.Kind == model.KindOperation {
			t.Errorf("a file named like a spec that is not one yields no operation: %+v", s)
		}
	}
}

func TestADRIsADecisionNode(t *testing.T) {
	src := []byte("# 1. Use Flask for orders\n\nDate: 2024-01-02\n\n## Status\n\nAccepted\n\n## Context\n\nUse `create_order`.\n")
	res := File("docs/adr/0001-use-flask.md", src, nil)
	var got []model.Symbol
	for _, s := range res.Symbols {
		if s.Kind == model.KindDecision {
			got = append(got, s)
		}
	}
	if len(got) != 1 {
		t.Fatalf("decisions: %+v", res.Symbols)
	}
	d := got[0]
	if d.Name != "Use Flask for orders" || d.Signature != "accepted" || d.Doc != "2024-01-02" ||
		d.FQN != DecisionFQN("docs/adr/0001-use-flask.md") || d.Range.Start.Line != 1 || d.Range.End.Line != 11 {
		t.Errorf("decision node = %+v", d)
	}
	if res := File("docs/guide.md", src, nil); len(res.Symbols) != 0 {
		t.Errorf("a doc outside an ADR directory is no decision: %+v", res.Symbols)
	}
}
