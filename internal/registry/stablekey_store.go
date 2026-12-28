package registry

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/sutrakam/graphlume/pkg/model"
)

// storedSymbol is one symbols row of a file, read back as the parser's
// model.Symbol so stable keys and signatures are computed from it exactly as
// from a fresh parse.
type storedSymbol struct {
	ID  int64
	Key sql.NullString
	Sym model.Symbol
}

// loadFileSymbols reads every symbol of one file, in id order.
func loadFileSymbols(ctx context.Context, q rowsQuerier, fileID int64) ([]storedSymbol, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, kind, name, fqn, start_line, start_col, end_line, end_col,
		       COALESCE(signature, ''), COALESCE(doc, ''), exported, confidence, source,
		       param_count, return_type, flags, stable_key,
		       COALESCE(sig_hash, 0), COALESCE(body_hash, 0)
		  FROM symbols WHERE file_id = ? ORDER BY id`, fileID)
	if err != nil {
		return nil, fmt.Errorf("read the file's symbols: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []storedSymbol
	for rows.Next() {
		var st storedSymbol
		var kind, conf, source string
		var exported, params, flags int
		s := &st.Sym
		if err := rows.Scan(&st.ID, &kind, &s.Name, &s.FQN,
			&s.Range.Start.Line, &s.Range.Start.Col, &s.Range.End.Line, &s.Range.End.Col,
			&s.Signature, &s.Doc, &exported, &conf, &source, &params, &s.ReturnType, &flags, &st.Key,
			&s.SigHash, &s.BodyHash); err != nil {
			return nil, err
		}
		s.ID, s.FileID = st.ID, fileID
		s.Kind, s.Confidence, s.Source = model.EntityKind(kind), model.Confidence(conf), model.SourceType(source)
		s.Exported, s.ParamCount = exported == 1, model.Arity(params)
		applySymbolFlags(s, flags)
		out = append(out, st)
	}
	return out, rows.Err()
}

// applySymbolFlags is model.Symbol.Flags read back.
func applySymbolFlags(s *model.Symbol, flags int) {
	s.Private, s.Trait = flags&model.SymbolFlagPrivate != 0, flags&model.SymbolFlagTrait != 0
	s.Singleton, s.Conditional = flags&model.SymbolFlagSingleton != 0, flags&model.SymbolFlagConditional != 0
	s.RefImpl = flags&model.SymbolFlagRefImpl != 0
	s.Fixture = flags&model.SymbolFlagFixture != 0
	s.Callable = flags&model.SymbolFlagCallable != 0
	s.Alias = flags&model.SymbolFlagAlias != 0
	s.AddsMethod = flags&model.SymbolFlagAddsMethod != 0
	s.OptIn = flags&model.SymbolFlagOptIn != 0
	s.Deprecated = flags&model.SymbolFlagDeprecated != 0
}

// BackfillStableKeys gives every symbol of a file written before stable keys
// existed the key the write path would have given it, and returns how many it
// set. A file that already holds a keyed symbol is left alone: its unkeyed
// rows are ones a resolver pass derived (file callers, mounted routes), which
// have no key by design. Cheap when there is nothing to do: one indexed probe.
func (r *Registry) BackfillStableKeys(ctx context.Context, runID int64) (int, error) {
	ids, err := r.fileIDs(ctx, `
		SELECT DISTINCT s.file_id FROM symbols s
		 WHERE s.index_run_id = ? AND s.stable_key IS NULL AND s.kind <> ?
		   AND NOT EXISTS (SELECT 1 FROM symbols k WHERE k.file_id = s.file_id AND k.stable_key IS NOT NULL)`,
		runID, FileCallerKind)
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return 0, fmt.Errorf("registry: backfill stable keys: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	upd, err := tx.PrepareContext(ctx, `UPDATE symbols SET stable_key = ? WHERE id = ?`)
	if err != nil {
		return 0, fmt.Errorf("registry: backfill stable keys: %w", err)
	}
	defer func() { _ = upd.Close() }()
	n := 0
	for _, fid := range ids {
		var path string
		if err := tx.QueryRowContext(ctx, `SELECT path FROM files WHERE id = ?`, fid).Scan(&path); err != nil {
			return 0, fmt.Errorf("registry: backfill stable keys: file %d: %w", fid, err)
		}
		stored, err := loadFileSymbols(ctx, tx, fid)
		if err != nil {
			return 0, fmt.Errorf("registry: backfill stable keys: %s: %w", path, err)
		}
		var syms []model.Symbol
		var sids []int64
		for _, s := range stored {
			if string(s.Sym.Kind) == FileCallerKind {
				continue
			}
			syms = append(syms, s.Sym)
			sids = append(sids, s.ID)
		}
		for i, k := range StableKeys(path, syms) {
			if _, err := upd.ExecContext(ctx, k, sids[i]); err != nil {
				return 0, fmt.Errorf("registry: backfill stable keys: %s: %w", path, err)
			}
			n++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("registry: backfill stable keys: commit: %w", err)
	}
	return n, nil
}
