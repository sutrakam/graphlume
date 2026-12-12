package analyze

import (
	"bytes"

	"github.com/sutrakam/graphlume/internal/analyze/openapi"
	"github.com/sutrakam/graphlume/internal/arch/adr"
	"github.com/sutrakam/graphlume/pkg/model"
)

// OperationFQN names an OpenAPI operation node: the spec's path and the
// operation's signature ("GET /users/{id}"), the way an endpoint is named
// after its file. Two specs declaring one operation remain two nodes.
func OperationFQN(path, signature string) string { return path + "#" + signature }

// DecisionFQN names an architecture decision record's node. One per file.
func DecisionFQN(path string) string { return "adr:" + path }

// specAndDecisionNodes returns the nodes a spec or an ADR file declares: an
// operation per OpenAPI operation, or one decision for the record. Their
// links to code are made once the whole run is indexed
// (pipeline.LinkSpecsAndDecisions), since a handler or a type may be in any
// file. ordinal is the count of symbols already in the result, for the
// placeholder ids.
func specAndDecisionNodes(path string, src []byte, ordinal int) []model.Symbol {
	var out []model.Symbol
	if openapi.IsSpecFile(path) {
		// A file named like a spec that is not one, or is malformed, yields
		// no nodes: Parse refuses it.
		ops, _ := openapi.Parse(src)
		for _, op := range ops {
			sig := op.Method + " " + op.Path
			out = append(out, model.Symbol{
				ID:   placeholderID(ordinal + len(out)),
				Kind: model.KindOperation,
				Name: sig,
				FQN:  OperationFQN(path, sig),
				Range: model.Range{
					Start: model.Position{Line: op.Line},
					End:   model.Position{Line: max(op.EndLine, op.Line)},
				},
				Signature:  op.OperationID,
				Doc:        openapi.EncodeDoc(op),
				Exported:   true,
				Confidence: op.Confidence,
				Source:     model.SourceSourceCode,
			})
		}
	}
	if adr.IsADRPath(path) {
		if rec, ok := adr.Parse(path, src); ok {
			lines := bytes.Count(bytes.TrimRight(src, "\n"), []byte("\n")) + 1
			name := rec.Title
			if name == "" {
				name = rec.Path
			}
			out = append(out, model.Symbol{
				ID:   placeholderID(ordinal + len(out)),
				Kind: model.KindDecision,
				Name: name,
				FQN:  DecisionFQN(path),
				Range: model.Range{
					Start: model.Position{Line: 1},
					End:   model.Position{Line: lines},
				},
				// The record's own words, kept as the parser normalised them:
				// status in the signature, date in the doc.
				Signature:  rec.Status,
				Doc:        rec.Date,
				Exported:   true,
				Confidence: model.ConfidenceHigh,
				Source:     model.SourceSourceCode,
			})
		}
	}
	return out
}
