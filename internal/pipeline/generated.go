package pipeline

import (
	"github.com/satyendrakumarsingh/graphlume/internal/analyze"
	"github.com/satyendrakumarsingh/graphlume/internal/analyze/generated"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// generatedRows is a file's generated-code header as migration 0003 stores
// it: one row per source the header names, or one row with no source when it
// names none. Nil for a hand-written file.
func generatedRows(h generated.Header) []registry.GeneratedFrom {
	if !h.Generated() {
		return nil
	}
	if len(h.Sources) == 0 {
		return []registry.GeneratedFrom{{Generator: h.Generator, MarkerLine: h.Line}}
	}
	rows := make([]registry.GeneratedFrom, 0, len(h.Sources))
	for _, s := range h.Sources {
		rows = append(rows, registry.GeneratedFrom{
			Generator: h.Generator, SourcePath: s.Path, MarkerLine: h.Line, SourceLine: s.Line,
		})
	}
	return rows
}

// schemaColumnRows are a file's column facts as migration 0004 stores them.
func schemaColumnRows(facts []analyze.ColumnFact) []registry.SchemaColumn {
	if len(facts) == 0 {
		return nil
	}
	rows := make([]registry.SchemaColumn, 0, len(facts))
	for _, f := range facts {
		rows = append(rows, registry.SchemaColumn{
			Table: f.Table, Column: f.Column, DataType: f.Type,
			Origin: string(f.Origin), Operation: string(f.Op), Framework: f.Framework,
			Confidence: string(f.Confidence), Caveat: f.Caveat, Line: f.Line,
		})
	}
	return rows
}
