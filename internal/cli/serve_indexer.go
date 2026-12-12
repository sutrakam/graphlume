package cli

import (
	stdctx "context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
)

// serveIndexer is the index runner behind the front door's 'index' and
// 'status' actions. Only a server that already writes the index (serve with
// CheckEdits) gets one; a read-only server, the portal and `graphlume tool`
// promise never to cause a write, so their 'index' action answers
// unsupported.
//
// The run is `graphlume index` in a child process: the same command a person
// would run, under the same reindex.lock, so it cannot race the edit
// refresher or a watch pass, and a crash in it cannot take the server down.
func serveIndexer(opts agentServerOptions, root string) devmcp.IndexRunner {
	if !opts.CheckEdits || opts.ReadOnly {
		return nil
	}
	return func(ctx stdctx.Context, progress func(done, total int)) error {
		return runIndexChild(ctx, root)
	}
}

// runIndexChild runs this graphlume binary's `index` for the project at root
// and waits for it. A failure carries the last line the child wrote.
func runIndexChild(ctx stdctx.Context, root string) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find the graphlume binary: %w", err)
	}
	c := exec.CommandContext(ctx, exe, "index", "--quiet", "--project", root) //nolint:gosec // G204: this binary; root is only ever the value of --project, which pflag takes whole even when it starts with '-'
	c.Dir = root
	c.Stdin = nil
	out, err := c.CombinedOutput()
	if err != nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
			return fmt.Errorf("graphlume index: %w: %s", err, last)
		}
		return fmt.Errorf("graphlume index: %w", err)
	}
	return nil
}
