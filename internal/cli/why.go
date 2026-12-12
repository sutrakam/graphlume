package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

// whyEdge is one recorded relationship between two symbols, with what proved
// or suggested it.
type whyEdge struct {
	From       string `json:"from"`
	To         string `json:"to"`
	Kind       string `json:"kind"`
	Confidence string `json:"confidence"`
	Source     string `json:"source"`
	Detail     string `json:"detail,omitempty"`
	Evidence   string `json:"evidence"`
}

func newWhyCmd(g *Global) *cobra.Command {
	return &cobra.Command{
		Use:   "why <from> <to>",
		Short: "Explain the recorded relationship from one symbol to another",
		Long: `Lists every edge the index holds from a symbol named <from> to a symbol
named <to>: its kind, its confidence, what produced it (the compiler or a
heuristic, with the rule) and the file and line that justify it.

Use it when an answer surprises you: why is this call "high" and not "exact",
and where is it written?

  graphlume why handleOrder saveOrder`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openQuery(cmd.Context(), g)
			if err != nil {
				return err
			}
			defer s.close()
			rows, err := s.db.QueryContext(cmd.Context(), `
				SELECT src.fqn, dst.fqn, e.kind, e.confidence, e.source, COALESCE(e.detail, ''),
				       e.evidence_file, e.evidence_line
				  FROM edges_v e
				  JOIN symbols src ON src.id = e.src_id
				  JOIN symbols dst ON dst.id = e.dst_id
				 WHERE e.index_run_id = ? AND src.name = ? AND dst.name = ?
				 ORDER BY e.confidence, src.fqn, dst.fqn, e.evidence_file, e.evidence_line
				 LIMIT 200`, s.runID, args[0], args[1])
			if err != nil {
				return err
			}
			defer func() { _ = rows.Close() }()
			var out []whyEdge
			for rows.Next() {
				var e whyEdge
				var file string
				var line int
				if err := rows.Scan(&e.From, &e.To, &e.Kind, &e.Confidence, &e.Source, &e.Detail, &file, &line); err != nil {
					return err
				}
				e.Evidence = fmt.Sprintf("%s:%d", file, line)
				out = append(out, e)
			}
			if err := rows.Err(); err != nil {
				return err
			}
			rank := map[string]int{"exact": 0, "high": 1, "medium": 2, "low": 3}
			sort.SliceStable(out, func(i, j int) bool { return rank[out[i].Confidence] < rank[out[j].Confidence] })
			if g.JSON {
				return emitJSON(cmd.OutOrStdout(), map[string]any{"from": args[0], "to": args[1], "edges": out})
			}
			w := cmd.OutOrStdout()
			ui := NewUI(w)
			if len(out) == 0 {
				if ui.color {
					ui.ActionNotice("warn",
						fmt.Sprintf("No edge from %s to %s is recorded", args[0], args[1]),
						"unresolved, not proof there is no call",
						nil,
						"Inspect callers", fmt.Sprintf("graphlume callers %s", args[1]))
					return nil
				}
				_, _ = fmt.Fprintf(w, "No edge from %s to %s is recorded. That is unresolved, not proof there is no call: "+
					"graphlume callers %s lists what does reach it.\n", args[0], args[1], args[1])
				return nil
			}
			tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "KIND\tCONFIDENCE\tSOURCE\tEVIDENCE\tFROM -> TO")
			for _, e := range out {
				src := e.Source
				if e.Detail != "" {
					src += " (" + e.Detail + ")"
				}
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s -> %s\n", e.Kind, e.Confidence, src, e.Evidence, e.From, e.To)
			}
			_ = tw.Flush()
			if out[0].Confidence != "exact" {
				if ui.color {
					fmt.Fprintln(w)
					ui.ActionNotice("info", "None of these edges is compiler-proven", "graded by AST heuristics", nil,
						"Check indexers", "graphlume indexers list")
				} else {
					_, _ = fmt.Fprintln(w, "\nNone of these is compiler-proven. A compiler indexer for the language (graphlume indexers list) would prove or withdraw them.")
				}
			}
			return nil
		},
	}
}

func newLogsCmd(g *Global) *cobra.Command {
	var lines int
	var follow bool
	cmd := &cobra.Command{
		Use:         "logs [component]",
		Annotations: map[string]string{textOnlyOutput: "true"},
		Short:       "Show the logs GraphLume's background work writes",
		Long: `Prints the end of a log under .graphlume/logs: enrich (background compiler
enrichment, the default) or auto-index (git hooks). "hub" prints the portal's
~/.graphlume/hub.log and "network" the network ledger ~/.graphlume/network.jsonl.
--follow keeps printing as it grows, until Ctrl-C; when the log does not exist
yet it waits for it to appear.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := filepath.Join(filepath.Dir(g.DBPath()), "logs")
			name := "enrich"
			if len(args) == 1 {
				name = strings.TrimSuffix(args[0], ".log")
			}
			if strings.ContainsAny(name, `/\`) || name == ".." || name == "." {
				return fmt.Errorf("log %q: give a name such as enrich or auto-index", name)
			}
			path := filepath.Join(dir, name+".log")
			if userDir := download.UserDir(""); userDir != "" {
				switch name {
				case "hub":
					path = filepath.Join(userDir, "hub.log")
				case "network":
					path = filepath.Join(userDir, download.LedgerFile)
				}
			}
			fi, err := os.Lstat(path)
			if err != nil && follow && errors.Is(err, os.ErrNotExist) {
				// --follow on a log that is not written yet: wait for it.
				for err != nil {
					select {
					case <-cmd.Context().Done():
						return nil
					case <-time.After(500 * time.Millisecond):
					}
					fi, err = os.Lstat(path)
				}
			}
			if err != nil || !fi.Mode().IsRegular() {
				var have []string
				if entries, err := os.ReadDir(dir); err == nil {
					for _, e := range entries {
						if strings.HasSuffix(e.Name(), ".log") {
							have = append(have, strings.TrimSuffix(e.Name(), ".log"))
						}
					}
				}
				if len(have) == 0 {
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "No logs yet under %s.\n", dir)
					return nil
				}
				return fmt.Errorf("no %s log; there are: %s", name, strings.Join(have, ", "))
			}
			f, err := os.Open(path) //nolint:gosec // G304: a plain name under the index's logs directory, checked to be a regular file
			if err != nil {
				return err
			}
			defer func() { _ = f.Close() }()
			var tail []string
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 64*1024), 1024*1024)
			for sc.Scan() {
				tail = append(tail, sc.Text())
				if len(tail) > lines {
					tail = tail[1:]
				}
			}
			w := cmd.OutOrStdout()
			for _, l := range tail {
				_, _ = fmt.Fprintln(w, l)
			}
			if !follow {
				return nil
			}
			r := bufio.NewReader(f)
			for {
				line, err := r.ReadString('\n')
				if line != "" {
					_, _ = fmt.Fprint(w, line)
				}
				if err != nil {
					select {
					case <-cmd.Context().Done():
						return nil
					case <-time.After(500 * time.Millisecond):
					}
				}
			}
		},
	}
	cmd.Flags().IntVarP(&lines, "limit", "n", 50, "how many lines from the end to print")
	addDeprecatedFlagAlias(cmd, "lines", "limit")
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "keep printing new lines until Ctrl-C")
	return cmd
}
