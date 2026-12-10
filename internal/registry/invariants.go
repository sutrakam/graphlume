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
	// AnchorQuote is a short excerpt of the anchored code with the symbol's
	// name masked; AnchorGrade is exact, moved or stale after the last update.
	AnchorQuote string `json:"anchor_quote,omitempty"`
	AnchorGrade string `json:"anchor_grade,omitempty"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
	ApprovedAt  int64  `json:"approved_at,omitempty"`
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
		       COALESCE(anchored_ast_hash, ''), created_at, updated_at, COALESCE(approved_at, 0),
		       anchor_quote, anchor_grade
		FROM invariants WHERE id = ?`, id)
	var inv Invariant
	err := row.Scan(
		&inv.ID, &inv.TargetKind, &inv.TargetKey, &inv.Title, &inv.Body, &inv.Severity, &inv.Status,
		&inv.ProposedBy, &inv.ApprovedBy, &inv.SourceCommit, &inv.AnchoredASTHash,
		&inv.CreatedAt, &inv.UpdatedAt, &inv.ApprovedAt, &inv.AnchorQuote, &inv.AnchorGrade,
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
		       COALESCE(anchored_ast_hash, ''), created_at, updated_at, COALESCE(approved_at, 0),
		       anchor_quote, anchor_grade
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
			&inv.CreatedAt, &inv.UpdatedAt, &inv.ApprovedAt, &inv.AnchorQuote, &inv.AnchorGrade,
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

// Anchor grades: how a note's anchor held after the last update.
const (
	GradeExact = "exact" // same place, same text
	GradeMoved = "moved" // the same text with the name masked, found elsewhere
	GradeStale = "stale" // not found; the note stays, flagged
)

const (
	anchorQuoteMax  = 160 // bytes of the masked excerpt kept for display
	anchorCandLimit = 400 // symbols compared when looking for a moved anchor
)

// symbolSpan is one symbol of the current run, with the lines it covers.
type symbolSpan struct {
	file, name string
	start, end int
	sig        string
}

// maskedSymbolText is the signature and body lines of a symbol with the
// symbol's own name replaced by "_", so a renamed copy reads the same.
func maskedSymbolText(root *os.Root, s symbolSpan) (text string, ok bool) {
	data, err := root.ReadFile(filepath.FromSlash(s.file))
	if err != nil || s.start <= 0 || s.end < s.start {
		return "", false
	}
	lines := strings.Split(string(data), "\n")
	if s.start > len(lines) {
		return "", false
	}
	var b strings.Builder
	b.WriteString(strings.ReplaceAll(strings.TrimSpace(s.sig), s.name, "_"))
	b.WriteByte('\n')
	for _, l := range lines[s.start-1 : min(s.end, len(lines))] {
		b.WriteString(strings.ReplaceAll(strings.TrimSpace(l), s.name, "_"))
		b.WriteByte('\n')
	}
	return b.String(), true
}

func quoteHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:16])
}

func quoteExcerpt(text string) string {
	t := strings.Join(strings.Fields(text), " ")
	if len(t) > anchorQuoteMax {
		t = strings.ToValidUTF8(t[:anchorQuoteMax], "")
	}
	return t
}

// currentSymbolSpan finds the symbol a "path::name" key points at in the
// current committed run. found is false when it is not there.
func (r *Registry) currentSymbolSpan(ctx context.Context, targetKey string) (s symbolSpan, found bool, err error) {
	filePath, symName, ok := strings.Cut(targetKey, "::")
	if !ok || filePath == "" || symName == "" {
		return s, false, nil
	}
	run, err := r.CurrentRun(ctx)
	if err != nil {
		if errors.Is(err, ErrNoCommittedRun) {
			return s, false, nil
		}
		return s, false, err
	}
	err = r.db.QueryRowContext(ctx, `
		SELECT f.path, s.name, s.start_line, s.end_line, COALESCE(s.signature, '')
		FROM symbols s JOIN files f ON f.id = s.file_id
		WHERE s.index_run_id = ? AND f.path = ? AND (s.name = ? OR s.fqn = ?)
		ORDER BY s.start_line ASC LIMIT 1`,
		run.ID, filepath.ToSlash(filePath), symName, symName,
	).Scan(&s.file, &s.name, &s.start, &s.end, &s.sig)
	if errors.Is(err, sql.ErrNoRows) {
		return s, false, nil
	}
	return s, err == nil, err
}

// AnchorInvariant records the second anchor of a symbol note: the masked quote
// and its hash, taken from the symbol as it is now. A note not anchored to a
// symbol, or whose symbol is not in the index, is left as it is.
func (r *Registry) AnchorInvariant(ctx context.Context, repoRoot, id string) error {
	inv, err := r.GetInvariant(ctx, id)
	if err != nil {
		return err
	}
	if inv.TargetKind != TargetSymbol || repoRoot == "" {
		return nil
	}
	return r.anchorSymbol(ctx, repoRoot, inv.ID, inv.TargetKey, GradeExact)
}

func (r *Registry) anchorSymbol(ctx context.Context, repoRoot, id, key, grade string) error {
	sp, found, err := r.currentSymbolSpan(ctx, key)
	if err != nil || !found {
		return err
	}
	root, err := os.OpenRoot(repoRoot)
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	text, ok := maskedSymbolText(root, sp)
	if !ok {
		return nil
	}
	_, err = r.db.Writer().ExecContext(ctx, `
		UPDATE invariants SET anchor_quote = ?, anchor_quote_hash = ?, anchor_span = ?, anchor_grade = ?, updated_at = ?
		WHERE id = ?`, quoteExcerpt(text), quoteHash(text), sp.end-sp.start+1, grade, r.now(), id)
	return err
}

// findMovedSymbol looks in the current run for exactly one symbol whose masked
// text hashes to want. Two or more matches are not a move: the answer is none.
func (r *Registry) findMovedSymbol(ctx context.Context, root *os.Root, want string, span int) (symbolSpan, bool, error) {
	run, err := r.CurrentRun(ctx)
	if err != nil {
		if errors.Is(err, ErrNoCommittedRun) {
			return symbolSpan{}, false, nil
		}
		return symbolSpan{}, false, err
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT f.path, s.name, s.start_line, s.end_line, COALESCE(s.signature, '')
		FROM symbols s JOIN files f ON f.id = s.file_id
		WHERE s.index_run_id = ? AND s.end_line - s.start_line + 1 = ?
		ORDER BY f.path, s.start_line LIMIT ?`, run.ID, span, anchorCandLimit)
	if err != nil {
		return symbolSpan{}, false, fmt.Errorf("find moved note anchor: %w", err)
	}
	var cands []symbolSpan
	for rows.Next() {
		var c symbolSpan
		if err := rows.Scan(&c.file, &c.name, &c.start, &c.end, &c.sig); err != nil {
			_ = rows.Close()
			return symbolSpan{}, false, err
		}
		cands = append(cands, c)
	}
	if err := rows.Close(); err != nil {
		return symbolSpan{}, false, err
	}
	var hit symbolSpan
	n := 0
	for _, c := range cands {
		if text, ok := maskedSymbolText(root, c); ok && quoteHash(text) == want {
			hit = c
			n++
		}
	}
	return hit, n == 1, nil
}

// ReconcileInvariantStaleness grades every approved symbol note after an
// update and returns how many went stale. A note whose symbol is unchanged is
// exact. One whose symbol changed but whose masked text turns up unchanged
// elsewhere (a rename or a move) is moved: its target_key follows. Any other
// note is marked stale and kept, so it shows as stale, never silently dropped.
func (r *Registry) ReconcileInvariantStaleness(ctx context.Context, repoRoot string) (int, error) {
	if _, err := r.CurrentRun(ctx); err != nil {
		if errors.Is(err, ErrNoCommittedRun) {
			return 0, nil // nothing to compare against yet
		}
		return 0, err
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, target_key, anchored_ast_hash, anchor_quote_hash, anchor_span
		FROM invariants
		WHERE status = 'approved' AND target_kind = 'symbol' AND COALESCE(anchored_ast_hash, '') <> ''`)
	if err != nil {
		return 0, fmt.Errorf("query symbol invariants: %w", err)
	}
	type item struct {
		id, key, hash, qhash string
		span                 int
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.key, &it.hash, &it.qhash, &it.span); err != nil {
			_ = rows.Close()
			return 0, err
		}
		items = append(items, it)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}

	var root *os.Root
	if repoRoot != "" {
		if root, err = os.OpenRoot(repoRoot); err == nil {
			defer func() { _ = root.Close() }()
		} else {
			root = nil
		}
	}
	staleCount := 0
	now := r.now()
	for _, it := range items {
		curHash, err := r.ComputeSymbolASTHash(ctx, repoRoot, it.key)
		if err == nil && curHash == it.hash {
			if it.qhash == "" {
				err = r.anchorSymbol(ctx, repoRoot, it.id, it.key, GradeExact) // older note: add its quote
			} else {
				_, err = r.db.Writer().ExecContext(ctx, `UPDATE invariants SET anchor_grade = 'exact' WHERE id = ? AND anchor_grade <> 'exact'`, it.id)
			}
			if err != nil {
				return staleCount, err
			}
			continue
		}
		if err != nil {
			continue
		}
		if it.qhash != "" && root != nil {
			if hit, ok, err := r.findMovedSymbol(ctx, root, it.qhash, it.span); err != nil {
				return staleCount, err
			} else if ok {
				newKey := hit.file + "::" + hit.name
				newHash, err := r.ComputeSymbolASTHash(ctx, repoRoot, newKey)
				if err != nil {
					return staleCount, err
				}
				if _, err := r.db.Writer().ExecContext(ctx, `
					UPDATE invariants SET target_key = ?, anchored_ast_hash = ?, anchor_grade = 'moved', updated_at = ?
					WHERE id = ?`, newKey, newHash, now, it.id); err != nil {
					return staleCount, err
				}
				continue
			}
		}
		if _, err := r.db.Writer().ExecContext(ctx, `
			UPDATE invariants SET status = 'stale', anchor_grade = 'stale', updated_at = ? WHERE id = ?`, now, it.id); err != nil {
			return staleCount, err
		}
		staleCount++
	}
	return staleCount, nil
}
