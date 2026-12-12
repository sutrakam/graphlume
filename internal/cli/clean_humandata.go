package cli

import (
	"bufio"
	stdctx "context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// humanDataIn counts what people wrote into the index directory metaDir: the
// rows of the invariants table in index.db, read through a read-only open,
// and the non-empty lines of lessons.jsonl. A file that is missing or does
// not read counts as zero; neither is created.
func humanDataIn(metaDir string) (invariants int, lessons int) {
	dbPath := filepath.Join(metaDir, IndexFile)
	if fi, err := os.Lstat(dbPath); err == nil && fi.Mode().IsRegular() {
		ctx := stdctx.Background()
		if db, err := openReadOnlyAnyVersion(ctx, dbPath); err == nil {
			for _, table := range store.HumanTables {
				var n int
				q := `SELECT count(*) FROM "` + strings.ReplaceAll(table, `"`, `""`) + `"`
				if err := db.DB.QueryRowContext(ctx, q).Scan(&n); err == nil {
					invariants += n
				}
			}
			_ = db.Close()
		}
	}
	if f, err := os.Open(filepath.Join(metaDir, lessonsFile)); err == nil { //nolint:gosec // G304: a fixed name under the index's own metadata directory
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
		for sc.Scan() {
			if strings.TrimSpace(sc.Text()) != "" {
				lessons++
			}
		}
		_ = f.Close()
	}
	return invariants, lessons
}

// confirmHumanDataLoss guards a project clean that removes the index of
// projects holding invariants or lessons. At a terminal it asks; without one
// it refuses, since --yes was not given. ok is false when the clean must
// not go ahead; err is set when it was refused rather than declined.
func confirmHumanDataLoss(out io.Writer, in io.Reader, targets []cleanTarget, interactive bool) (ok bool, err error) {
	var inv, les int
	for _, t := range targets {
		if t.Missing {
			continue
		}
		i, l := humanDataIn(filepath.Join(t.Root, IndexDir))
		inv += i
		les += l
	}
	if inv+les == 0 {
		return true, nil
	}
	what := fmt.Sprintf("This removes %d invariant(s) and %d lesson(s).", inv, les)
	if !interactive {
		return false, errors.New(what + " No terminal to ask on: run `graphlume invariant export --out FILE` to keep the invariants, " +
			"then run it again with --yes, or keep the index with --keep index")
	}
	u := NewUI(out)
	u.Warn("Save the invariants first with `graphlume invariant export --out FILE`, or keep the index with --keep index.")
	u.Prompt(what+" Continue?", false)
	scanner := bufio.NewScanner(in)
	if scanner.Scan() {
		ans := strings.ToLower(strings.TrimSpace(scanner.Text()))
		if ans == "y" || ans == "yes" {
			return true, nil
		}
	} else {
		_, _ = fmt.Fprintln(out)
	}
	_, _ = fmt.Fprintln(out, "Cleanup aborted.")
	return false, nil
}
