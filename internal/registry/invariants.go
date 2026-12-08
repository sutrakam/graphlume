package registry

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Invariant target kinds, severities, and statuses.
const (
	TargetRepo   = "repo"
	TargetModule = "module"
	TargetFile   = "file"
	TargetSymbol = "symbol"

	SeverityInfo  = "info"
	SeverityWarn  = "warn"
	SeverityBlock = "block"

	StatusPending  = "pending"
	StatusApproved = "approved"
	StatusRejected = "rejected"
	StatusStale    = "stale"

	MaxInvariantTitleLen = 120
	MaxInvariantBodyLen  = 500
	DefaultMCPMaxItems   = 5
	DefaultMCPMaxBytes   = 1536
)

// Invariant is a human-approved architectural constraint anchored to a stable
// graph key (repo, module glob, file path, or file::symbol).
type Invariant struct {
	ID              string `json:"id"`
	TargetKind      string `json:"target_kind"`
	TargetKey       string `json:"target_key"`
	Title           string `json:"title"`
	Body            string `json:"body"`
	Severity        string `json:"severity"`
	Status          string `json:"status"`
	ProposedBy      string `json:"proposed_by"`
	ApprovedBy      string `json:"approved_by,omitempty"`
	SourceCommit    string `json:"source_commit,omitempty"`
	AnchoredASTHash string `json:"anchored_ast_hash,omitempty"`
	CreatedAt       int64  `json:"created_at"`
	UpdatedAt       int64  `json:"updated_at"`
	ApprovedAt      int64  `json:"approved_at,omitempty"`
}

func newInvariantID(nowUnix int64) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("inv_%011x%s", nowUnix, hex.EncodeToString(b[:]))
}

func validateInvariantInput(inv *Invariant) error {
	switch inv.TargetKind {
	case TargetRepo, TargetModule, TargetFile, TargetSymbol:
	default:
		return fmt.Errorf("invariant: invalid target_kind %q (want repo, module, file, or symbol)", inv.TargetKind)
	}
	inv.TargetKey = strings.TrimSpace(inv.TargetKey)
	if inv.TargetKey == "" {
		return errors.New("invariant: target_key must not be empty")
	}
	inv.Title = strings.TrimSpace(inv.Title)
	if inv.Title == "" || len([]rune(inv.Title)) > MaxInvariantTitleLen {
		return fmt.Errorf("invariant: title must be 1..%d chars", MaxInvariantTitleLen)
	}
	inv.Body = strings.TrimSpace(inv.Body)
	if inv.Body == "" || len([]rune(inv.Body)) > MaxInvariantBodyLen {
		return fmt.Errorf("invariant: body must be 1..%d chars", MaxInvariantBodyLen)
	}
	if inv.Severity == "" {
		inv.Severity = SeverityWarn
	}
	switch inv.Severity {
	case SeverityInfo, SeverityWarn, SeverityBlock:
	default:
		return fmt.Errorf("invariant: invalid severity %q (want info, warn, or block)", inv.Severity)
	}
	if inv.Status == "" {
		inv.Status = StatusPending
	}
	switch inv.Status {
	case StatusPending, StatusApproved, StatusRejected, StatusStale:
	default:
		return fmt.Errorf("invariant: invalid status %q", inv.Status)
	}
	inv.ProposedBy = strings.TrimSpace(inv.ProposedBy)
	if inv.ProposedBy == "" {
		return errors.New("invariant: proposed_by must not be empty")
	}
	if inv.Status == StatusApproved && strings.TrimSpace(inv.ApprovedBy) == "" {
		return errors.New("invariant: approved invariant requires approved_by")
	}
	return nil
}

// AddInvariant validates and inserts a new invariant.
func (r *Registry) AddInvariant(ctx context.Context, inv Invariant) (Invariant, error) {
	if err := validateInvariantInput(&inv); err != nil {
		return Invariant{}, err
	}
	now := r.now()
	if inv.ID == "" {
		inv.ID = newInvariantID(now)
	}
	if inv.CreatedAt == 0 {
		inv.CreatedAt = now
	}
	if inv.UpdatedAt == 0 {
		inv.UpdatedAt = inv.CreatedAt
	}
	var approvedBy, sourceCommit, astHash sql.NullString
	var approvedAt sql.NullInt64
	if inv.ApprovedBy != "" {
		approvedBy = sql.NullString{String: inv.ApprovedBy, Valid: true}
	}
	if inv.SourceCommit != "" {
		sourceCommit = sql.NullString{String: inv.SourceCommit, Valid: true}
	}
	if inv.AnchoredASTHash != "" {
		astHash = sql.NullString{String: inv.AnchoredASTHash, Valid: true}
	}
	if inv.Status == StatusApproved {
		if inv.ApprovedAt == 0 {
			inv.ApprovedAt = now
		}
		approvedAt = sql.NullInt64{Int64: inv.ApprovedAt, Valid: true}
	}

	_, err := r.db.Writer().ExecContext(ctx, `
		INSERT INTO invariants (
			id, target_kind, target_key, title, body, severity, status,
			proposed_by, approved_by, source_commit, anchored_ast_hash,
			created_at, updated_at, approved_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		inv.ID, inv.TargetKind, inv.TargetKey, inv.Title, inv.Body, inv.Severity, inv.Status,
		inv.ProposedBy, approvedBy, sourceCommit, astHash,
		inv.CreatedAt, inv.UpdatedAt, approvedAt,
	)
	if err != nil {
		return Invariant{}, fmt.Errorf("insert invariant: %w", err)
	}
	return inv, nil
}

// ApproveInvariant promotes an invariant to 'approved', setting approved_by,
// approved_at, and optionally updating anchored_ast_hash.
func (r *Registry) ApproveInvariant(ctx context.Context, id, approvedBy, astHash string) error {
	if strings.TrimSpace(approvedBy) == "" {
		return errors.New("invariant: approved_by must not be empty")
	}
	now := r.now()
	var res sql.Result
	var err error
	if astHash != "" {
		res, err = r.db.Writer().ExecContext(ctx, `
			UPDATE invariants
			SET status = 'approved', approved_by = ?, approved_at = ?, updated_at = ?, anchored_ast_hash = ?
			WHERE id = ?`,
			approvedBy, now, now, astHash, id,
		)
	} else {
		res, err = r.db.Writer().ExecContext(ctx, `
			UPDATE invariants
			SET status = 'approved', approved_by = ?, approved_at = ?, updated_at = ?
			WHERE id = ?`,
			approvedBy, now, now, id,
		)
	}
	if err != nil {
		return fmt.Errorf("approve invariant: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// RejectInvariant marks an invariant as 'rejected'.
func (r *Registry) RejectInvariant(ctx context.Context, id string) error {
	now := r.now()
	res, err := r.db.Writer().ExecContext(ctx, `
		UPDATE invariants SET status = 'rejected', updated_at = ? WHERE id = ?`,
		now, id,
	)
	if err != nil {
		return fmt.Errorf("reject invariant: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// RemoveInvariant deletes an invariant. It returns ErrNotFound when there is
// no invariant with that ID.
func (r *Registry) RemoveInvariant(ctx context.Context, id string) error {
	res, err := r.db.Writer().ExecContext(ctx, `DELETE FROM invariants WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("remove invariant: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// GetInvariant returns a single invariant by ID.
func (r *Registry) GetInvariant(ctx context.Context, id string) (Invariant, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT id, target_kind, target_key, title, body, severity, status,
		       proposed_by, COALESCE(approved_by, ''), COALESCE(source_commit, ''),
		       COALESCE(anchored_ast_hash, ''), created_at, updated_at, COALESCE(approved_at, 0)
		FROM invariants WHERE id = ?`, id)
	var inv Invariant
	err := row.Scan(
		&inv.ID, &inv.TargetKind, &inv.TargetKey, &inv.Title, &inv.Body, &inv.Severity, &inv.Status,
		&inv.ProposedBy, &inv.ApprovedBy, &inv.SourceCommit, &inv.AnchoredASTHash,
		&inv.CreatedAt, &inv.UpdatedAt, &inv.ApprovedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Invariant{}, ErrNotFound
	}
	if err != nil {
		return Invariant{}, fmt.Errorf("get invariant: %w", err)
	}
	return inv, nil
}

// ListInvariants lists invariants filtered by optional status ("all" or "" for any)
// and optional targetKey prefix/exact match.
func (r *Registry) ListInvariants(ctx context.Context, status, targetKey string) ([]Invariant, error) {
	var conds []string
	var args []any
	if status != "" && status != "all" {
		conds = append(conds, "status = ?")
		args = append(args, status)
	}
	if targetKey != "" {
		conds = append(conds, "target_key = ?")
		args = append(args, targetKey)
	}
	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}
	q := fmt.Sprintf(`
		SELECT id, target_kind, target_key, title, body, severity, status,
		       proposed_by, COALESCE(approved_by, ''), COALESCE(source_commit, ''),
		       COALESCE(anchored_ast_hash, ''), created_at, updated_at, COALESCE(approved_at, 0)
		FROM invariants %s
		ORDER BY CASE severity WHEN 'block' THEN 3 WHEN 'warn' THEN 2 ELSE 1 END DESC, created_at ASC`, where)
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list invariants: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Invariant
	for rows.Next() {
		var inv Invariant
		if err := rows.Scan(
			&inv.ID, &inv.TargetKind, &inv.TargetKey, &inv.Title, &inv.Body, &inv.Severity, &inv.Status,
			&inv.ProposedBy, &inv.ApprovedBy, &inv.SourceCommit, &inv.AnchoredASTHash,
			&inv.CreatedAt, &inv.UpdatedAt, &inv.ApprovedAt,
		); err != nil {
			return nil, fmt.Errorf("scan invariant: %w", err)
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

// ModulePrefixesForFile returns candidate module target_key patterns for a
// repository-relative file path, e.g. "internal/pay/*" and "internal/*".
func ModulePrefixesForFile(filePath string) []string {
	clean := filepath.ToSlash(strings.TrimPrefix(strings.TrimSpace(filePath), "./"))
	if clean == "" {
		return nil
	}
	var out []string
	dir := filepath.ToSlash(filepath.Dir(clean))
	for dir != "." && dir != "" && dir != "/" {
		out = append(out, dir+"/*")
		dir = filepath.ToSlash(filepath.Dir(dir))
	}
	return out
}

// ApprovedInvariantsForTargets fetches approved invariants matching the given
// symbolKey, filePath, modulePrefixes, or repo, ordered by severity DESC
// (block -> warn -> info) and capped at maxItems and maxBytes.
func (r *Registry) ApprovedInvariantsForTargets(ctx context.Context, filePath, symbolKey string, modulePrefixes []string, maxItems, maxBytes int) ([]Invariant, error) {
	if maxItems <= 0 {
		maxItems = DefaultMCPMaxItems
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMCPMaxBytes
	}
	clauses := []string{"target_kind = 'repo'"}
	var args []any

	if symbolKey != "" {
		clauses = append(clauses, "(target_kind = 'symbol' AND target_key = ?)")
		args = append(args, symbolKey)
	}
	if filePath != "" {
		clauses = append(clauses, "(target_kind = 'file' AND target_key = ?)")
		args = append(args, filePath)
	}
	if len(modulePrefixes) > 0 {
		placeholders := make([]string, len(modulePrefixes))
		for i, p := range modulePrefixes {
			placeholders[i] = "?"
			args = append(args, p)
		}
		clauses = append(clauses, fmt.Sprintf("(target_kind = 'module' AND target_key IN (%s))", strings.Join(placeholders, ",")))
	}

	q := fmt.Sprintf(`
		SELECT id, target_kind, target_key, title, body, severity, status,
		       proposed_by, COALESCE(approved_by, ''), COALESCE(source_commit, ''),
		       COALESCE(anchored_ast_hash, ''), created_at, updated_at, COALESCE(approved_at, 0)
		FROM invariants
		WHERE status = 'approved' AND (%s)
		ORDER BY CASE severity WHEN 'block' THEN 3 WHEN 'warn' THEN 2 ELSE 1 END DESC, created_at ASC
		LIMIT ?`, strings.Join(clauses, " OR "))
	args = append(args, maxItems)

	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("query approved invariants: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Invariant
	usedBytes := 0
	for rows.Next() {
		var inv Invariant
		if err := rows.Scan(
			&inv.ID, &inv.TargetKind, &inv.TargetKey, &inv.Title, &inv.Body, &inv.Severity, &inv.Status,
			&inv.ProposedBy, &inv.ApprovedBy, &inv.SourceCommit, &inv.AnchoredASTHash,
			&inv.CreatedAt, &inv.UpdatedAt, &inv.ApprovedAt,
		); err != nil {
			return nil, fmt.Errorf("scan approved invariant: %w", err)
		}
		b, _ := json.Marshal(struct {
			ID       string `json:"id"`
			Severity string `json:"severity"`
			Title    string `json:"title"`
			Body     string `json:"body"`
		}{inv.ID, inv.Severity, inv.Title, inv.Body})
		if len(out) > 0 && usedBytes+len(b) > maxBytes {
			break
		}
		usedBytes += len(b)
		out = append(out, inv)
		if usedBytes >= maxBytes {
			break
		}
	}
	return out, rows.Err()
}

// ComputeSymbolASTHash resolves a canonical target_key ("path::SymbolName") in
// the current committed run and hashes its signature and source span lines.
// Returns "", nil if the symbol or file is not found.
func (r *Registry) ComputeSymbolASTHash(ctx context.Context, repoRoot, targetKey string) (string, error) {
	filePath, symName, ok := strings.Cut(targetKey, "::")
	if !ok || filePath == "" || symName == "" {
		return "", nil
	}
	run, err := r.CurrentRun(ctx)
	if err != nil {
		if errors.Is(err, ErrNoCommittedRun) {
			return "", nil
		}
		return "", err
	}
	var startLine, endLine int
	var sig string
	err = r.db.QueryRowContext(ctx, `
		SELECT s.start_line, s.end_line, COALESCE(s.signature, '')
		FROM symbols s
		JOIN files f ON f.id = s.file_id
		WHERE s.index_run_id = ? AND f.path = ? AND (s.name = ? OR s.fqn = ?)
		ORDER BY s.start_line ASC LIMIT 1`,
		run.ID, filepath.ToSlash(filePath), symName, symName,
	).Scan(&startLine, &endLine, &sig)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}

	h := sha256.New()
	h.Write([]byte(sig))
	h.Write([]byte{0})
	if repoRoot != "" && startLine > 0 && endLine >= startLine {
		if rootDir, err := os.OpenRoot(repoRoot); err == nil {
			defer func() { _ = rootDir.Close() }()
			if data, err := rootDir.ReadFile(filepath.FromSlash(filePath)); err == nil {
				lines := strings.Split(string(data), "\n")
				if startLine <= len(lines) {
					hi := min(endLine, len(lines))
					for _, l := range lines[startLine-1 : hi] {
						h.Write([]byte(strings.TrimSpace(l)))
						h.Write([]byte{'\n'})
					}
				}
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil)[:16]), nil
}

// ReconcileInvariantStaleness sweeps approved symbol-anchored invariants that
// have an anchored_ast_hash and marks any whose symbol AST hash changed as 'stale'.
// Returns the number of invariants marked stale.
func (r *Registry) ReconcileInvariantStaleness(ctx context.Context, repoRoot string) (int, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, target_key, anchored_ast_hash
		FROM invariants
		WHERE status = 'approved' AND target_kind = 'symbol' AND COALESCE(anchored_ast_hash, '') <> ''`)
	if err != nil {
		return 0, fmt.Errorf("query symbol invariants: %w", err)
	}
	type item struct{ id, key, hash string }
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.key, &it.hash); err != nil {
			_ = rows.Close()
			return 0, err
		}
		items = append(items, it)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}

	staleCount := 0
	now := r.now()
	for _, it := range items {
		curHash, err := r.ComputeSymbolASTHash(ctx, repoRoot, it.key)
		if err != nil || curHash == "" || curHash == it.hash {
			continue
		}
		if _, err := r.db.Writer().ExecContext(ctx, `
			UPDATE invariants SET status = 'stale', updated_at = ? WHERE id = ?`, now, it.id); err != nil {
			return staleCount, err
		}
		staleCount++
	}
	return staleCount, nil
}
