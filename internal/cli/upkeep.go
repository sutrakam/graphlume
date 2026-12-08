package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/enrich"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/procreg"
)

// upkeepReport is what keeps this index current and proven, in one read: how
// far the compiler indexers have got, whether git hooks or a watcher follow
// the code, whether Claude Code can call GraphLume here, the estate file, and
// this project's GraphLume processes. The portal's header, Index Health and
// Agents pages show it through the upkeep tool. It reads files and the process
// registry; it starts, stops and writes nothing.
type upkeepReport struct {
	CompilerProof upkeepProof     `json:"compiler_proof"`
	KeepCurrent   upkeepCurrent   `json:"keep_current"`
	ClaudeCode    upkeepClaude    `json:"claude_code"`
	Estate        upkeepEstate    `json:"estate"`
	Processes     []procreg.Entry `json:"processes"`
}

type upkeepProof struct {
	Present     bool         `json:"present"`
	Running     bool         `json:"running"`
	Interrupted bool         `json:"interrupted"`
	Phase       string       `json:"phase,omitempty"`
	Done        int          `json:"done"`
	Total       int          `json:"total"`
	Failed      int          `json:"failed"`
	Summary     string       `json:"summary"`
	Steps       []upkeepStep `json:"steps"`
}

type upkeepStep struct {
	Project string `json:"project"`
	Indexer string `json:"indexer"`
	Status  string `json:"status"`
	Code    string `json:"code,omitempty"`
}

type upkeepCurrent struct {
	// Mode is "hooks", "watch", "hooks+watch" or "none".
	Mode     string          `json:"mode"`
	Hooks    map[string]bool `json:"hooks"`
	Watchers int             `json:"watchers"`
}

type upkeepCheck struct {
	Status string `json:"status"` // ok | warn | fail
	Detail string `json:"detail,omitempty"`
	Remedy string `json:"remedy,omitempty"`
}

type upkeepClaude struct {
	MCP        upkeepCheck `json:"mcp"`
	StatusLine upkeepCheck `json:"status_line"`
}

type upkeepEstate struct {
	Configured bool   `json:"configured"`
	File       string `json:"file,omitempty"`
	Members    int    `json:"members"`
	Error      string `json:"error,omitempty"`
}

func newUpkeepCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:    "upkeep",
		Short:  "Report what keeps this index current and proven, as JSON (the portal reads it)",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return emitJSON(cmd.OutOrStdout(), readUpkeep(g))
		},
	}
}

func readUpkeep(g *Global) upkeepReport {
	root := g.Config().RepoRoot
	r := upkeepReport{Processes: []procreg.Entry{}}

	r.CompilerProof = upkeepProof{Summary: "no compiler enrichment has run for this index", Steps: []upkeepStep{}}
	if st, ok := enrich.Load(filepath.Dir(g.DBPath())); ok {
		done, total := st.Done()
		r.CompilerProof = upkeepProof{
			Present: true, Running: st.Running(), Interrupted: st.Interrupted(), Phase: string(st.Phase),
			Done: done, Total: total, Failed: len(st.Failed()), Summary: enrichSummary(st, true),
			Steps: []upkeepStep{},
		}
		for _, s := range st.Steps {
			r.CompilerProof.Steps = append(r.CompilerProof.Steps, upkeepStep{Project: s.Project, Indexer: s.Indexer, Status: s.Status, Code: s.Code})
		}
	}

	hooks := AllHooksStatus(root)
	r.KeepCurrent.Hooks = map[string]bool{
		"post_commit": hooks.PostCommit.Installed, "post_merge": hooks.PostMerge.Installed, "post_checkout": hooks.PostCheckout.Installed,
		"post_rewrite": hooks.PostRewrite.Installed,
	}
	if entries, err := procreg.List(); err == nil {
		for _, e := range entries {
			if e.Project != root {
				continue
			}
			r.Processes = append(r.Processes, e)
			if e.Command == "watch" {
				r.KeepCurrent.Watchers++
			}
		}
	}
	hooked, watched := hooks.PostCommit.Installed, r.KeepCurrent.Watchers > 0
	switch {
	case hooked && watched:
		r.KeepCurrent.Mode = "hooks+watch"
	case hooked:
		r.KeepCurrent.Mode = "hooks"
	case watched:
		r.KeepCurrent.Mode = "watch"
	default:
		r.KeepCurrent.Mode = "none"
	}

	if home, err := os.UserHomeDir(); err == nil {
		short := func(c check) upkeepCheck {
			return upkeepCheck{Status: c.Status, Detail: strings.ReplaceAll(c.Detail, home, "~"), Remedy: strings.ReplaceAll(c.Remedy, home, "~")}
		}
		r.ClaudeCode = upkeepClaude{
			MCP:        short(claudeMCPCheck(home, root)),
			StatusLine: short(claudeStatusLineCheck(home, root, exec.LookPath)),
		}
	} else {
		unknown := upkeepCheck{Status: "warn", Detail: "the home directory could not be read: " + err.Error()}
		r.ClaudeCode = upkeepClaude{MCP: unknown, StatusLine: unknown}
	}

	r.Estate = estateStatus(g.Config())
	return r
}

// estateStatus says whether an estate is configured for this repository and,
// when one is, whether its file can be read: the error the portal's Estate
// page shows when the estate tool is absent because the file is broken.
func estateStatus(cfg config.Config) upkeepEstate {
	path, err := resolveServeEstate(cfg, "")
	if err != nil {
		return upkeepEstate{Configured: true, Error: err.Error()}
	}
	if path == "" {
		return upkeepEstate{}
	}
	file := path
	if real, rerr := filepath.EvalSymlinks(cfg.RepoRoot); rerr == nil {
		if rel, rerr := filepath.Rel(real, path); rerr == nil && !strings.HasPrefix(rel, "..") {
			file = filepath.ToSlash(rel)
		}
	}
	members, err := multirepo.LoadEstate(path)
	if err != nil {
		return upkeepEstate{Configured: true, File: file, Error: err.Error()}
	}
	return upkeepEstate{Configured: true, File: file, Members: len(members)}
}
