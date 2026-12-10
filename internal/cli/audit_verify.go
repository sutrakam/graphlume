package cli

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/auditfile"
)

// auditLogName is the audit log `init --agents` has the server write, under
// the project's index directory.
const auditLogName = "audit.jsonl"

// newAuditCmd groups the commands that read the audit log.
func newAuditCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "audit",
		Short: "Check and read the audit log: chain integrity, and who used which repositories and tools",
	}
	cmd.AddCommand(newAuditVerifyCmd(g), newAuditReportCmd())
	return cmd
}

// newAuditVerifyCmd walks the audit log's hash chain.
func newAuditVerifyCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Check that the audit log and its rotated files are complete and unedited",
		Long: `Walks the audit log's hash chain through audit.jsonl and its rotated files,
oldest first. Every line points to the one before it, and every rotated file
ends in a seal signed with this machine's key, so an edited line, a removed
line or a missing rotated file shows where the chain breaks.

With this machine's key, a seal without a signature is reported as broken:
anyone could have re-hashed the chain and dropped it. Verifying reads the
machine's trust key and creates it when there is none yet.

A log written before the chain existed is reported as unchained: nothing can
be said about it either way, and it is not reported as tampered.

Exit codes: 0 when the chain holds or the log is unchained, 1 when it is
broken.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, _ := cmd.Flags().GetString("dir")
			if dir == "" {
				dir = filepath.Dir(g.DBPath())
			}
			key, err := auditChainKey()
			if err != nil {
				return err
			}
			rep, err := auditfile.Verify(filepath.Join(dir, auditLogName), key)
			if err != nil {
				return err
			}
			if g.JSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				if err := enc.Encode(auditVerifyOutput{Status: rep.Status(), VerifyReport: rep}); err != nil {
					return err
				}
			} else {
				writeAuditVerify(cmd.OutOrStdout(), rep)
			}
			if rep.Status() == auditfile.ChainBroken {
				return &ExitCodeError{Code: 1, Silent: true, Err: fmt.Errorf("audit verify: the chain is broken")}
			}
			return nil
		},
	}
	cmd.Flags().String("dir", "", "directory holding audit.jsonl and its rotated files (default the project's .graphlume)")
	return cmd
}

// auditVerifyOutput is audit verify --json.
type auditVerifyOutput struct {
	Status auditfile.ChainStatus `json:"status"`
	auditfile.VerifyReport
}

func writeAuditVerify(w io.Writer, rep auditfile.VerifyReport) {
	_, _ = fmt.Fprintf(w, "audit log: %s\n", rep.Status())
	_, _ = fmt.Fprintf(w, "  %d files, %d chained lines, %d unchained, %d seals signed by this machine\n",
		len(rep.Files), rep.Chained, rep.Unchained, rep.SealsChecked)
	if rep.UnsignedSeals > 0 {
		_, _ = fmt.Fprintf(w, "  %d seals carry no signature\n", rep.UnsignedSeals)
	}
	if rep.Unreadable > 0 {
		_, _ = fmt.Fprintf(w, "  %d lines are not JSON (a writer stopped mid-line); the chain covers them\n", rep.Unreadable)
	}
	if rep.StartsAfter != "" {
		_, _ = fmt.Fprintf(w, "  the chain starts after %s, which is no longer present (removed by retention, or deleted)\n", rep.StartsAfter)
	}
	for _, p := range rep.Problems {
		_, _ = fmt.Fprintf(w, "  BROKEN %s:%d: %s\n", p.File, p.Line, p.Message)
	}
}

// auditChainKey is the key the audit log's seals are signed with: derived
// from this machine's index-trust key, so it never leaves the machine and is
// never the index key itself.
func auditChainKey() ([]byte, error) {
	k, err := machineIndexKey()
	if err != nil {
		return nil, err
	}
	m := hmac.New(sha256.New, k)
	_, _ = io.WriteString(m, "graphlume audit chain key v1")
	return m.Sum(nil), nil
}
