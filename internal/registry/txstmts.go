package registry

import (
	"context"
	"database/sql"
	"fmt"
	"sync/atomic"
)

// stmtPrepares counts PrepareContext calls made by txStmts; tests read it.
var stmtPrepares atomic.Int64

// txStmts prepares each distinct statement once per transaction and reuses it
// for every row; the statements close with the transaction.
type txStmts struct {
	tx *sql.Tx
	m  map[string]*sql.Stmt
}

func newTxStmts(tx *sql.Tx) *txStmts {
	return &txStmts{tx: tx, m: map[string]*sql.Stmt{}}
}

func (s *txStmts) prepare(ctx context.Context, q string) (*sql.Stmt, error) {
	if st, ok := s.m[q]; ok {
		return st, nil
	}
	st, err := s.tx.PrepareContext(ctx, q)
	if err != nil {
		return nil, err
	}
	stmtPrepares.Add(1)
	s.m[q] = st
	return st, nil
}

func (s *txStmts) exec(ctx context.Context, q string, args ...any) (sql.Result, error) {
	st, err := s.prepare(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("registry: prepare: %w", err)
	}
	return st.ExecContext(ctx, args...)
}

// queryRow runs q on its prepared statement; a prepare error surfaces from Scan.
func (s *txStmts) queryRow(ctx context.Context, q string, args ...any) *sql.Row {
	st, err := s.prepare(ctx, q)
	if err != nil {
		return s.tx.QueryRowContext(ctx, q, args...)
	}
	return st.QueryRowContext(ctx, args...)
}
