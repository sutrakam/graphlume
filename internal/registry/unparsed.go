package registry

import (
	"context"
	"fmt"
	"sort"

	"github.com/sutrakam/graphlume/pkg/model"
)

// UnparsedFile is a file of a run that was not parsed to the end: skipped
// for its size or stopped by a parse limit, so what it calls is not in the
// index.
type UnparsedFile struct {
	Path     string
	Language string
	Size     int64
}

// UnparsedFiles lists the run's files over the size limit or stopped by a
// parse limit, largest first. These are the files ParseSummary counts as
// TooLarge and Incomplete, with the language of each, so an answer about one
// language can ask whether any of them could hold its rows.
func (r *Registry) UnparsedFiles(ctx context.Context, runID int64) ([]UnparsedFile, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT path, language, size_bytes, parse_status, COALESCE(parse_error,'')
		  FROM files WHERE index_run_id = ? AND parse_status IN (?, ?)`,
		runID, model.ParseStatusSkipped, model.ParseStatusPartial)
	if err != nil {
		return nil, fmt.Errorf("registry: unparsed files of run %d: %w", runID, err)
	}
	defer func() { _ = rows.Close() }()
	var out []UnparsedFile
	for rows.Next() {
		var f UnparsedFile
		var status, perr string
		if err := rows.Scan(&f.Path, &f.Language, &f.Size, &status, &perr); err != nil {
			return nil, fmt.Errorf("registry: unparsed files of run %d: %w", runID, err)
		}
		switch model.ParseReasonOf(status, perr) {
		case model.ParseReasonTooLarge, model.ParseReasonOversized:
			if status != model.ParseStatusPartial {
				out = append(out, f)
			}
		case model.ParseReasonBudgetExceeded, model.ParseReasonStoppedEarly:
			if status == model.ParseStatusPartial {
				out = append(out, f)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("registry: unparsed files of run %d: %w", runID, err)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Size != out[j].Size {
			return out[i].Size > out[j].Size
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}
