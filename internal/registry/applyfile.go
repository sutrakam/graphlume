package registry

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// FileTx is one file's write transaction inside ApplyFile. Its methods have
// the signatures of the Registry methods of the same name, so a caller can
// write through either; each refuses rows for any run or file but its own.
type FileTx struct {
	tx     *sql.Tx
	r      *Registry
	runID  int64
	fileID int64
}

func (w *FileTx) check(runID, fileID int64) error {
	if runID != w.runID || fileID != w.fileID {
		return fmt.Errorf("registry: FileTx for run %d file %d asked to write run %d file %d",
			w.runID, w.fileID, runID, fileID)
	}
	return nil
}

func (w *FileTx) ReplaceFileAnalysis(ctx context.Context, runID, fileID int64, accesses []TableAccess, usages []ConfigUsage) error {
	if err := w.check(runID, fileID); err != nil {
		return err
	}
	return replaceFileAnalysisTx(ctx, w.tx, runID, fileID, accesses, usages)
}

func (w *FileTx) ReplaceFileCalls(ctx context.Context, runID, fileID int64, calls []ClientCall) error {
	if err := w.check(runID, fileID); err != nil {
		return err
	}
	return replaceFileCallsTx(ctx, w.tx, runID, fileID, calls)
}

func (w *FileTx) ReplaceFileInfra(ctx context.Context, runID, fileID int64, units []InfraUnitRecord, keySets []InfraKeySetRecord, problems []InfraProblem) error {
	if err := w.check(runID, fileID); err != nil {
		return err
	}
	return replaceFileInfraTx(ctx, w.tx, runID, fileID, units, keySets, problems)
}

func (w *FileTx) ReplaceFileReferences(ctx context.Context, runID, fileID int64, refs []Reference, imports []Import) error {
	if err := w.check(runID, fileID); err != nil {
		return err
	}
	return replaceFileReferencesTx(ctx, w.tx, runID, fileID, refs, imports)
}

func (w *FileTx) AddGeneratedFrom(ctx context.Context, runID, fileID int64, rows []GeneratedFrom) error {
	if err := w.check(runID, fileID); err != nil {
		return err
	}
	return addGeneratedFromTx(ctx, w.tx, runID, fileID, rows)
}

func (w *FileTx) AddSchemaColumns(ctx context.Context, runID, fileID int64, rows []SchemaColumn) error {
	if err := w.check(runID, fileID); err != nil {
		return err
	}
	return addSchemaColumnsTx(ctx, w.tx, runID, fileID, rows)
}

// AddResolvedEdges adds edges produced while analysing this file. They may
// point anywhere in the run, so only the run is checked.
func (w *FileTx) AddResolvedEdges(ctx context.Context, runID int64, edges []model.Edge) (int, error) {
	if runID != w.runID {
		return 0, fmt.Errorf("registry: FileTx for run %d asked to write run %d", w.runID, runID)
	}
	return addResolvedEdgesTx(ctx, w.tx, runID, edges)
}

// ApplyFile replaces one file's contribution to a run and writes every
// further row of that file, all in one write transaction. After the file row
// is written (file.ID set, symbols' IDs set), rest is called with a FileTx;
// if rest returns an error nothing of the file's new state lands and the old
// rows, old content hash included, stay as they were.
func (r *Registry) ApplyFile(
	ctx context.Context,
	runID int64,
	file *model.File,
	symbols []model.Symbol,
	edges []model.Edge,
	rest func(*FileTx) error,
	opts ...ReplaceOption,
) error {
	o, placeholders, err := prepareReplace(file, symbols, edges, opts)
	if err != nil {
		return err
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return fmt.Errorf("registry: ApplyFile %q: begin: %w", file.Path, err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := r.replaceFileTx(ctx, tx, runID, file, symbols, edges, o, placeholders); err != nil {
		return err
	}
	if rest != nil {
		if err := rest(&FileTx{tx: tx, r: r, runID: runID, fileID: file.ID}); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("registry: ApplyFile %q: commit: %w", file.Path, err)
	}
	return nil
}
