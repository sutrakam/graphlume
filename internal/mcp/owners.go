package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/impact"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/ownership"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// owners answers "who should look at this change": the people who have
// recently worked on the code a change to a symbol can reach.
//
// It was `graphlume owners` only. An agent preparing a pull request had no way to
// suggest a reviewer from evidence, and guessed from file headers or did not
// suggest one.
//
// NAMES, NEVER ADDRESSES. The capability reads author names and emails from the
// local git history, and the terminal command prints both to the person who
// owns that history. A tool answer goes into a model's context and, over the
// REST endpoint, to whatever is calling it. An email address is personal data
// with no use to an agent choosing a reviewer, so it is not put in the answer:
// no field of an Item carries one.

type ownersArgs struct {
	Symbol string `json:"symbol" jsonschema:"The symbol you are changing, e.g. 'updateStatus' or 'TransactionService'."`
	Path   string `json:"path,omitempty" jsonschema:"File or directory of the definition, to choose between symbols that share the name."`
	lineArg
	Limit  int `json:"limit,omitempty" jsonschema:"Most people to list. Default 5."`
	Months int `json:"months,omitempty" jsonschema:"How many months of history to read, counted back from the newest commit. Default 12 (at most 5000 commits)."`
}

const defaultOwners = 5

func (s *Server) registerOwners(allowed map[string]bool) {
	if s.deps.Graph == nil {
		return
	}
	addTool(s, allowed, &sdk.Tool{
		Name:        "owners",
		Description: toolDescriptions()["owners"],
	}, s.findOwners)
}

func (s *Server) findOwners(ctx context.Context, req *sdk.CallToolRequest, args ownersArgs) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(args.Symbol) == "" {
		return failWith("invalid_argument",
			"Pass a non-empty symbol name, then call owners again.",
			"symbol must not be empty")
	}
	if args.Limit < 0 || args.Months < 0 {
		return failWith("invalid_argument", "Pass limit and months as positive numbers, or omit them.",
			"limit and months must not be negative")
	}
	q := targetQuery("owners", args.Symbol, args.Path, args.Line)
	sel, sc, scResp := s.selectSymbol(ctx, req, q)
	if sc != nil {
		return sc, scResp, nil
	}
	runID, status := sel.RunID, sel.Status
	if s.deps.Owners == nil {
		return s.guide(ctx, req, runID, status,
			"No commit history is available to this server, so nobody can be named.",
			"This reads git history. The project is not a git repository, or its history could not be opened.")
	}

	blast, err := impact.AnalyzeTarget(ctx, s.capDeps, runID,
		capability.TargetFromCandidate(args.Symbol, sel.Target), impact.Options{})
	if err != nil {
		return failFrom(err, "blast radius of %s: %v", args.Symbol, err)
	}

	lim := ownership.DefaultLimits()
	lim.MaxPeople = defaultOwners
	if args.Limit > 0 {
		lim.MaxPeople = min(args.Limit, s.limits.MaxItems)
	}
	if args.Months > 0 {
		lim.Months = args.Months
	}
	an, err := ownership.New(s.deps.Owners, ownership.WithLimits(lim))
	if err != nil {
		return failFrom(err, "find owners: %v", err)
	}
	rep, err := an.Analyze(ctx, blast)
	if err != nil {
		return failFrom(err, "find owners: %v", err)
	}

	resp := &Response{
		IndexRevision: runID,
		IndexStatus:   status,
		Summary: fmt.Sprintf("%d person(s) have recently changed code that a change to %s (%s:%d) reaches (%d symbol(s) in %d file(s)), from %s.",
			len(rep.People), sel.Target.Name, sel.Target.FilePath, sel.Target.StartLine,
			rep.Reach.Symbols, rep.Reach.Files,
			windowPhrase(rep.Window.Months, rep.Window.CommitsRead, rep.Window.PeriodCovered)),
		History: &HistoryWindow{
			Months: rep.Window.Months, Since: ymd(rep.Window.SinceUnix), From: ymd(rep.Window.OldestUnix),
			To: ymd(rep.Window.NewestUnix), Commits: rep.Window.CommitsRead, Budget: rep.Window.Requested,
			Covered: rep.Window.PeriodCovered, Partial: rep.Window.Partial, Shallow: rep.Window.Shallow,
		},
	}
	// The people are ranked over what the change REACHES, so the answer is as
	// good as that reach: when the callers could not be determined, the list
	// is of who touched the definition and little else.
	cov := s.coverageFor(ctx, runID, blast.Target.Language, blast.Target.FilePath, blast.Binding, aboutCallers)
	s.applyCoverage(resp, cov, "the reach this ranking is drawn from")
	for _, p := range rep.People {
		name := p.Name
		if idx := strings.Index(name, "@"); idx >= 0 {
			name = name[:idx]
		}
		why := fmt.Sprintf("changed %d of the reached symbol(s) (%.0f%%) across %d file(s), in %d commit(s)",
			p.Symbols, 100*p.Share, p.FilesTouched, p.CommitCount)
		if p.LastTouchUnix > 0 {
			why += ", most recently " + time.Unix(p.LastTouchUnix, 0).UTC().Format("2006-01-02")
		}
		// The first few files, so the agent can say what each person knows.
		path := ""
		if len(p.Files) > 0 {
			path = p.Files[0]
		}
		resp.Items = append(resp.Items, Item{Kind: "person", Name: name, Path: path, Why: why})
	}

	reached := []string{sel.Target.FilePath}
	for _, group := range [][]impact.Impacted{blast.Direct, blast.Indirect} {
		for _, im := range group {
			reached = append(reached, im.FilePath)
		}
	}
	s.attachCodeowners(resp, reached)

	resp.Notes = append(resp.Notes,
		"This is who has recently CHANGED the code, not who owns it or who must approve. "+
			"Someone who wrote it years ago and someone listed in CODEOWNERS may both be absent. "+
			"Email addresses are deliberately left out of this answer.")
	resp.Notes = append(resp.Notes, rep.Caveats...)
	if n := sel.note(q); n != "" {
		resp.Notes = append(resp.Notes, n)
	}
	if rep.Window.Partial {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"Partial: %d of %d commits were read before the history time budget ran out; ask again to read further.",
			rep.Window.CommitsRead, rep.Window.Requested))
	} else if !rep.Window.Exhausted && !rep.Window.PeriodCovered {
		resp.Notes = append(resp.Notes, fmt.Sprintf(
			"Only the last %d commit(s) were read; earlier history exists and was not.", rep.Window.CommitsRead))
	}
	return s.reply(ctx, req, resp)
}
