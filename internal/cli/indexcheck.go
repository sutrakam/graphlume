package cli

import (
	stdctx "context"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/sutrakam/graphlume/internal/store"
)

// syncCheckMaxBytes is the largest index whose full quick check runs before
// a server opens it. The check reads the whole file, so on a larger index it
// runs in the background instead, after an O(1) header check (see
// store.HeaderSuspect) has passed; a header that looks wrong is always
// checked in full at once.
const syncCheckMaxBytes = 64 << 20

// checkIndexOnOpen checks the index a server is about to open. A damaged
// GraphLume index is moved aside (store.CheckIndexFile), an empty one takes
// its place so the server can open, and a background auto-index builds it
// again; until that finishes, status and every answer say so. A healthy
// index and a SQLite file that is not GraphLume's are left as they are. A
// check that cannot be made is not a reason to refuse to serve.
//
// The full check is O(index size): it runs here only for a small index or a
// suspect header. A large index whose header passes is checked in the
// background, and damage found there is set aside and rebuilt the same way;
// the answers of this session then read the rebuilding record.
//
// oneShot is a command that asks one question and exits. It skips the full
// check when the header passes, as the commands that open the index without a
// server do: reading the whole file cost more than the answer, and the process
// ended before a background check could act. A damaged page its query reads is
// still reported as a damaged index. Whether the index was built on this
// machine is not decided here but at every open (guardOpened).
func checkIndexOnOpen(ctx stdctx.Context, g *Global, dbPath string, oneShot bool) {
	fi, err := os.Stat(dbPath)
	if err != nil {
		return
	}
	suspect, _ := store.HeaderSuspect(dbPath)
	if !suspect && oneShot {
		return
	}
	if !suspect && fi.Size() > syncCheckMaxBytes {
		go fullIndexCheck(stdctx.WithoutCancel(ctx), g, dbPath)
		return
	}
	fullIndexCheck(ctx, g, dbPath)
}

// fullIndexCheck runs the quick check and, on damage, sets the index aside,
// opens a new one in its place and starts the rebuild.
func fullIndexCheck(ctx stdctx.Context, g *Global, dbPath string) {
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
	c := exec.Command(exe, "--project", root, "auto-index") //nolint:gosec // G204: this binary; root is only ever the value of --project, which pflag takes whole even when it starts with '-'
	c.Dir = root
	c.Stdout, c.Stderr = logf, logf
	return startDetached(c)
}
