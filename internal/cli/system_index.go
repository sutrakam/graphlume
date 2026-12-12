package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/sharedstore"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// projectIndexPath is the index file 'graphlume index' writes for the project
// at root: .graphlume/index.db. Global.DBPath and the estate commands share it
// so a member is read from the file it was written to.
//
// On a network file system the index lives instead in
// ~/.cache/graphlume/idx/<hash of root>/index.db (see localIndexPath), unless
// storage.allow_network_fs is set; the registry records whichever path was
// used.
func projectIndexPath(root string) string {
	if indexLocation() == config.IndexLocationUser && sharedstore.ForeignCheckout(root) {
		if p, ok := sharedstore.UserIndexPath(root); ok {
			return p
		}
	}
	if name, network := networkFSDetector(root); name != "" && network && !allowNetworkFS() {
		if p, ok := localIndexPath(root); ok {
			return p
		}
	}
	return filepath.Join(root, IndexDir, IndexFile)
}

// networkFSDetector and allowNetworkFS are variables so a test can stand in
// for a network file system.
var (
	networkFSDetector = store.NetworkFileSystem
	indexLocation     = config.LoadIndexLocation
	allowNetworkFS    = func() bool { return config.LoadStorageSettings().AllowNetworkFS }
)

// localIndexPath is the machine-local home of root's index: a directory named
// by a hash of the cleaned root, so every command finds the same file.
func localIndexPath(root string) (string, bool) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", false
	}
	sum := sha256.Sum256([]byte(filepath.Clean(root)))
	return filepath.Join(home, ".cache", "graphlume", "idx", hex.EncodeToString(sum[:8]), IndexFile), true
}

// memberIndexFile is a member's repository root and the index file indexing it
// writes. A member names its repository directory or that repository's
// .graphlume/index.db.
//
// Any other database path is refused. 'system index' indexes the repository at
// a root and the indexer writes <root>/.graphlume/index.db; for a member named
// by some other file (a copied index, ../shared/orders.db) the indexer would
// write one file and 'system' would go on reading the other, so the estate
// would report the old graph after a successful re-index.
func memberIndexFile(m multirepo.EstateMember) (root, dbPath string, err error) {
	clean := filepath.Clean(m.Index)
	if fi, statErr := os.Stat(clean); statErr == nil && fi.IsDir() {
		return clean, projectIndexPath(clean), nil
	}
	parent := filepath.Dir(clean)
	if filepath.Base(clean) == IndexFile && filepath.Base(parent) == IndexDir {
		return filepath.Dir(parent), clean, nil
	}
	if !strings.HasSuffix(clean, ".db") {
		return "", "", fmt.Errorf("index path %s does not exist; name the repository directory or its %s/%s", clean, IndexDir, IndexFile)
	}
	return "", "", fmt.Errorf("index path %s is not where 'graphlume index' writes; name the repository directory "+
		"or its %s/%s so the file indexed is the file the system graph reads", clean, IndexDir, IndexFile)
}

// newSystemIndexCmd indexes and resolves all member repositories in an estate sequentially.
func newSystemIndexCmd(g *Global) *cobra.Command {
	var (
		continueOnError bool
		skipResolve     bool
	)

	cmd := &cobra.Command{
		Use:   "index",
		Short: "Index and resolve all member repositories in an estate sequentially",
		Long: `Indexes every member repository listed in an estate file or in --member flags.

Runs sequentially to respect the memory limit (never exceeding peak RAM) and ensure
all members have an up-to-date SQLite index and cross-file reference graph.

Example:
  graphlume system index --members ./estate.yml
  graphlume system index --member auth=./services/auth --member payments=./services/payments
`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			members, err := systemMembers(cmd)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			ctx := cmd.Context()
			total := len(members)
			// Under --json stdout is one document, written at the end: the
			// progress lines go to stderr, and each member's index and
			// resolve answers are collected into it.
			progress := out
			if g.JSON {
				progress = cmd.ErrOrStderr()
			}
			results := []systemIndexMember{}

			_, _ = fmt.Fprintf(progress, "Indexing %d estate member repositories sequentially...\n\n", total)

			var failed []string
			for i, m := range members {
				root, primary, err := memberIndexFile(m)
				if err != nil {
					if !continueOnError {
						return fmt.Errorf("member %q: %w", m.Name, err)
					}
					failed = append(failed, m.Name+": "+err.Error())
					continue
				}
				_, _ = fmt.Fprintf(progress, "[%d/%d] Member %q (%s)...\n", i+1, total, m.Name, root)
				res := systemIndexMember{Name: m.Name, Root: root}

				start := time.Now()
				// Ensure index directory exists and schema is initialized
				dir := filepath.Dir(primary)
				if _, err := os.Stat(primary); errors.Is(err, os.ErrNotExist) {
					if err := os.MkdirAll(dir, 0o750); err != nil {
						errMsg := fmt.Sprintf("create index directory: %v", err)
						if !continueOnError {
							return fmt.Errorf("member %q: %s", m.Name, errMsg)
						}
						failed = append(failed, m.Name+": "+errMsg)
						continue
					}
					db, err := openWritable(ctx, g, primary)
					if err != nil {
						errMsg := fmt.Sprintf("initialize database: %v", err)
						if !continueOnError {
							return fmt.Errorf("member %q: %s", m.Name, errMsg)
						}
						failed = append(failed, m.Name+": "+errMsg)
						continue
					}
					_ = db.Close()
				}

				memberGlobal := &Global{
					Project: root,
					Quiet:   g.Quiet,
					Verbose: g.Verbose,
					JSON:    g.JSON,
				}
				if err := memberGlobal.setup(cmd); err != nil {
					if !continueOnError {
						return fmt.Errorf("member %q: setup: %w", m.Name, err)
					}
					failed = append(failed, m.Name+": "+err.Error())
					continue
				}

				idxCmd := newIndexCmd(memberGlobal)
				idxCmd.SetContext(ctx)
				var idxOut, resOut bytes.Buffer
				idxCmd.SetOut(memberOut(g, out, &idxOut))
				idxCmd.SetErr(cmd.ErrOrStderr())
				if err := idxCmd.RunE(idxCmd, nil); err != nil {
					if !continueOnError {
						return fmt.Errorf("member %q: index: %w", m.Name, err)
					}
					failed = append(failed, m.Name+": index: "+err.Error())
					continue
				}

				if !skipResolve {
					resCmd := newResolveCmd(memberGlobal)
					resCmd.SetContext(ctx)
					resCmd.SetOut(memberOut(g, out, &resOut))
					resCmd.SetErr(cmd.ErrOrStderr())
					if err := resCmd.RunE(resCmd, nil); err != nil {
						if !continueOnError {
							return fmt.Errorf("member %q: resolve: %w", m.Name, err)
						}
						failed = append(failed, m.Name+": resolve: "+err.Error())
						continue
					}
				}

				_, _ = fmt.Fprintf(progress, "%s [%d/%d] Member %q finished in %s\n\n", successMark(progress), i+1, total, m.Name, time.Since(start).Round(time.Millisecond))
				if g.JSON {
					res.Index, res.Resolve = memberDoc(idxOut.Bytes()), memberDoc(resOut.Bytes())
					res.DurationMS = time.Since(start).Milliseconds()
					results = append(results, res)
				}
			}

			if g.JSON {
				if failed == nil {
					failed = []string{}
				}
				if err := emitJSON(out, map[string]any{"members": results, "failed": failed}); err != nil {
					return err
				}
				if len(failed) > 0 {
					err := fmt.Errorf("system index: %d member(s) failed", len(failed))
					errorLine(cmd.ErrOrStderr(), err.Error())
					return &ExitCodeError{Code: 1, Silent: true, Err: err}
				}
				return nil
			}
			if len(failed) > 0 {
				_, _ = fmt.Fprintf(out, "Completed with %d error(s):\n", len(failed))
				for _, f := range failed {
					_, _ = fmt.Fprintf(out, "  - %s\n", f)
				}
				return fmt.Errorf("system index: %d member(s) failed", len(failed))
			}

			_, _ = fmt.Fprintf(out, "All %d estate member repositories indexed successfully.\n", total)
			return nil
		},
	}

	cmd.Flags().BoolVar(&continueOnError, "continue-on-error", false, "continue indexing remaining members if one member fails")
	cmd.Flags().BoolVar(&skipResolve, "skip-resolve", false, "skip reference resolution pass")
	return cmd
}

// systemIndexMember is one member's result in `system index --json`.
type systemIndexMember struct {
	Name       string `json:"name"`
	Root       string `json:"root"`
	DurationMS int64  `json:"duration_ms"`
	// Index and Resolve are the member's `index --json` and `resolve --json`
	// answers; Resolve is null under --skip-resolve.
	Index   any `json:"index"`
	Resolve any `json:"resolve"`
}

// memberOut is where a member's index or resolve writes its answer: buf
// under --json, to be collected into the one document, else out.
func memberOut(g *Global, out io.Writer, buf *bytes.Buffer) io.Writer {
	if g.JSON {
		return buf
	}
	return out
}

// memberDoc decodes a member command's JSON answer, or nil when it wrote
// none.
func memberDoc(b []byte) any {
	var v any
	if json.Unmarshal(bytes.TrimSpace(b), &v) != nil {
		return nil
	}
	return v
}
