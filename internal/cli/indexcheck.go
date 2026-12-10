package cli

import (
	stdctx "context"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// checkIndexOnOpen runs SQLite's quick check over the index a server is about
// to open. A damaged GraphLume index is moved aside (store.CheckIndexFile),
// an empty one takes its place so the server can open, and a background
// auto-index builds it again; until that finishes, status and every answer
// say so. A healthy index and a SQLite file that is not GraphLume's are left
// as they are. A check that cannot be made is not a reason to refuse to
// serve.
func checkIndexOnOpen(ctx stdctx.Context, g *Global, dbPath string) {
	v, _, err := store.CheckIndexFile(ctx, dbPath, time.Now())
	if err != nil || v != store.IndexSetAside {
		return
	}
	db, err := openWritable(ctx, g, dbPath)
	if err != nil {
		return
	}
	_ = db.Close()
	_ = spawnIndexRebuild(g.Config().RepoRoot, filepath.Dir(dbPath))
}

// spawnIndexRebuild starts `graphlume auto-index` detached for the project at
// root, its output in indexDir/logs/auto-index.log.
func spawnIndexRebuild(root, indexDir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir := filepath.Join(indexDir, "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	logf, err := openLogFile(filepath.Join(dir, "auto-index.log"))
	if err != nil {
		return err
	}
	defer func() { _ = logf.Close() }()
	c := exec.Command(exe, "--project", root, "auto-index") //nolint:gosec // G204: this binary, re-run with fixed arguments
	c.Dir = root
	c.Stdout, c.Stderr = logf, logf
	return startDetached(c)
}
