package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	devmcp "github.com/sutrakam/graphlume/internal/mcp"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/restapi"
)

// portalReports answers the portal's questions that no agent tool answers, by
// running the command that does. Like the report tools it runs the command in
// this process, and only one that reads: each report below fixes the command
// and its flags, and takes from the address nothing but the values.
type portalReports struct {
	run *reportRunner
	// probe runs the one report that asks every toolchain for its version. That
	// can take many seconds, and it has slots of its own so that the others
	// never wait behind it.
	probe *reportRunner
}

// portalReportCommands are the commands behind them, each with the subcommand
// that makes it read-only. `compat` writes only with --sarif, which no report
// passes.
var portalReportCommands = map[string][]string{
	"languages": {""},
	"indexers":  {"list"},
	"note":      {"search"},
	"compat":    {""},
}

// portalNotes is how many notes one answer holds.
const portalNotes = 100

func newPortalReports(root string) *portalReports {
	run, probe := newReportRunner(root), newReportRunner(root)
	run.allow, probe.allow = portalReportCommands, portalReportCommands
	return &portalReports{run: run, probe: probe}
}

func (p *portalReports) report(ctx context.Context, name string, args url.Values) (any, error) {
	switch name {
	case "languages":
		return reportJSON(ctx, p.run, "languages", "--json")
	case "indexers":
		return reportJSON(ctx, p.probe, "indexers", "list", "--json")
	case "notes":
		return p.notes(ctx, args)
	case "compat":
		base := strings.TrimSpace(args.Get("base"))
		if base == "" {
			return nil, errors.New("name the revision to compare against")
		}
		return reportJSON(ctx, p.run, "compat", "--json", "--base="+base)
	}
	return nil, restapi.ErrNoReport
}

// reportJSON runs a command and hands back the JSON it printed.
func reportJSON(ctx context.Context, run *reportRunner, args ...string) (json.RawMessage, error) {
	out, err := run.Run(ctx, args...)
	if err != nil {
		return nil, err
	}
	if out.Truncated {
		return nil, fmt.Errorf("the answer is too large to show here; run graphlume %s", strings.Join(args, " "))
	}
	if !json.Valid(out.Stdout) {
		return nil, fmt.Errorf("graphlume %s printed no JSON", strings.Join(args, " "))
	}
	return json.RawMessage(out.Stdout), nil
}

// portalNote is a note with what it is about spelled out: the page links it.
type portalNote struct {
	registry.AgentNote
	Path string `json:"path"`
	Name string `json:"name,omitempty"`
}

func (p *portalReports) notes(ctx context.Context, q url.Values) (any, error) {
	raw, err := reportJSON(ctx, p.run, "note", "search", "--json", fmt.Sprintf("--limit=%d", portalNotes),
		"--type="+q.Get("type"), "--within="+q.Get("within"), "--", q.Get("q"))
	if err != nil {
		return nil, err
	}
	var found struct {
		Notes []registry.AgentNote `json:"notes"`
		More  bool                 `json:"more"`
	}
	if err := json.Unmarshal(raw, &found); err != nil {
		return nil, fmt.Errorf("read the notes: %w", err)
	}
	notes := make([]portalNote, 0, len(found.Notes))
	for _, n := range found.Notes {
		path, name, _ := strings.Cut(devmcp.NoteSubject(n), "::")
		notes = append(notes, portalNote{AgentNote: n, Path: path, Name: name})
	}
	return map[string]any{"notes": notes, "more": found.More, "kinds": registry.NoteKinds}, nil
}
