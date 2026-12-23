package cli

// JSONDocuments names the --json documents that have a published JSON Schema
// in docs/reference/schemas, each with the Go value its command encodes. The
// schema generator (scripts/schemas) and TestSchemasMatchStructs both read it.
func JSONDocuments() map[string]any {
	return map[string]any{
		"error":      jsonError{},
		"ci-check":   ciCheckJSON{},
		"guard-diff": guardDiffOutput{},
		"vulns":      vulnsReport{},
		"evidence":   evidenceDoc{},
	}
}
