package registry

import (
	"context"
	"fmt"
	"strings"

	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

// settleConventionTables makes the table nodes that stand on an ORM's naming
// convention agree with the run, and reports whether it changed any.
//
// A model on a base of another file (model.InheritRef) has a table of its own
// only when that base is a model, and an abstract one where the ORM shares a
// concrete model's table: its node is added here and removed here.
//
// `db.AutoMigrate(&models.Company{})` declares a table, and the file it is in
// can only give it the default name, `companies`. When Company's own package
// has a TableName method the table is another one, already declared there, and
// a node called `companies` is a table that does not exist: it is removed. It
// is put back when the method goes, since the AutoMigrate file, unchanged, is
// not read again.
func (r *Registry) settleConventionTables(ctx context.Context, runID int64, models ormModelIndex, inherited inheritedTables, modules map[string]string) (bool, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT ta.table_name, ta.file_id, f.path, ta.start_line
		  FROM table_accesses ta JOIN files f ON f.id = ta.file_id
		 WHERE ta.index_run_id = ? AND ta.access = 'DDL'
		   AND ta.file_id IN (SELECT file_id FROM table_accesses
		                       WHERE index_run_id = ? AND access = 'DDL'
		                          AND (table_name GLOB '`+model.EntityRefPrefix+`~*@*' OR table_name GLOB '`+model.EntityRefPrefix+`~<*'))
		 ORDER BY ta.file_id, ta.start_line, ta.id`, runID, runID)
	if err != nil {
		return false, fmt.Errorf("registry: convention tables: %w", err)
	}
	defer func() { _ = rows.Close() }()
	type node struct {
		file int64
		name string
	}
	// first is the line of the first statement that declares the node, 0 when
	// every statement naming it turned out to mean another table.
	first := map[node]int{}
	var order []node
	for rows.Next() {
		var table, from string
		var n node
		var line int
		if err := rows.Scan(&table, &n.file, &from, &line); err != nil {
			return false, fmt.Errorf("registry: convention tables: %w", err)
		}
		class, def, pkg, convention := model.ParseConventionRef(table)
		n.name = strings.ToLower(table)
		if convention {
			n.name = def
			if stated, _ := models.resolveGo(pkg, class, from, modules); stated != "" && stated != def {
				line = 0
			}
		} else if ref, ok := model.ParseInheritRef(table); ok {
			// Its own table, unless it has none or uses its base's.
			n.name = ref.Table
			if inherited.of(from, table) != ref.Table {
				line = 0
			}
		}
		was, seen := first[n]
		if !seen {
			order = append(order, n)
		}
		if !seen || was == 0 {
			first[n] = line
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("registry: convention tables: %w", err)
	}
	if len(order) == 0 {
		return false, nil
	}

	held := map[node]int64{}
	syms, err := r.db.QueryContext(ctx, `
		SELECT id, file_id, lower(name) FROM symbols
		 WHERE index_run_id = ? AND kind = ? AND kind IN ('endpoint', 'event', 'table', 'package')`,
		runID, string(model.KindTable))
	if err != nil {
		return false, fmt.Errorf("registry: convention tables: %w", err)
	}
	defer func() { _ = syms.Close() }()
	for syms.Next() {
		var id int64
		var n node
		if err := syms.Scan(&id, &n.file, &n.name); err != nil {
			return false, fmt.Errorf("registry: convention tables: %w", err)
		}
		held[n] = id
	}
	if err := syms.Err(); err != nil {
		return false, fmt.Errorf("registry: convention tables: %w", err)
	}
	var gone []int64
	var missing []node
	for _, n := range order {
		id, have := held[n]
		switch {
		case first[n] == 0 && have:
			gone = append(gone, id)
		case first[n] > 0 && !have && !strings.HasPrefix(n.name, model.EntityRefPrefix):
			missing = append(missing, n)
		}
	}
	if len(gone) == 0 && len(missing) == 0 {
		return false, nil
	}

	tx, err := r.db.BeginWrite(ctx)
	if err != nil {
		return false, fmt.Errorf("registry: convention tables: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	meta, err := readSemanticMeta(ctx, tx)
	if err != nil {
		return false, fmt.Errorf("registry: convention tables: %w", err)
	}
	var removedVectors int64
	for _, id := range gone {
		var n int64
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM symbol_embeddings WHERE symbol_id = ?`, id).Scan(&n); err != nil {
			return false, fmt.Errorf("registry: convention tables: count vectors: %w", err)
		}
		removedVectors += n
		if _, err := tx.ExecContext(ctx, `DELETE FROM symbols WHERE id = ? AND index_run_id = ?`, id, runID); err != nil {
			return false, fmt.Errorf("registry: convention tables: delete: %w", err)
		}
	}
	if err := noteVectorChange(ctx, tx, meta, runID, removedVectors, 0); err != nil {
		return false, fmt.Errorf("registry: convention tables: %w", err)
	}
	for _, n := range missing {
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO symbols
				(index_run_id, file_id, kind, name, fqn, start_line, end_line, name_fold, signature, exported, confidence, source)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)`,
			runID, n.file, string(model.KindTable), n.name, "table:"+n.name, first[n], first[n], store.FoldName(n.name), model.ConventionTable,
			string(model.ConfidenceMedium), string(model.SourceSourceCode)); err != nil {
			return false, fmt.Errorf("registry: convention tables: insert: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE index_runs SET mutation_seq = mutation_seq + 1 WHERE id = ?`, runID); err != nil {
		return false, fmt.Errorf("registry: convention tables: bump mutation_seq: %w", err)
	}
	return true, tx.Commit()
}
