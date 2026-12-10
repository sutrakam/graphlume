package mcp

import (
	"context"
	"fmt"
	"sort"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/satyendrakumarsingh/graphlume/internal/estate"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// RepoRenamePlan is what one other repository needs for an estate rename.
type RepoRenamePlan struct {
	Repo string `json:"repo"`
	// Write lists the sites a branch would change: at `high` or above, the
	// strongest grade a call across a repository boundary can carry.
	Write []RenameEdit `json:"write"`
	// Review lists the weaker sites, which are never written.
	Review []RenameEdit `json:"review"`
	// Branch and Patch are set once the change set was written.
	Branch  string   `json:"branch,omitempty"`
	Patch   string   `json:"patch,omitempty"`
	Skipped []string `json:"skipped,omitempty"`
}

// repoRooter is implemented by an estate that can say where a member's
// checkout is.
type repoRooter interface{ RepoRoot(name string) string }

// estateRename plans a rename in every other repository that calls the
// symbol, and with apply=true writes each as a local branch and patch.
func (s *Server) estateRename(ctx context.Context, req *sdk.CallToolRequest, args renameArgs) (*sdk.CallToolResult, *Response, error) {
	if s.deps.Estate == nil {
		return failWith("unsupported",
			"Start the server with 'graphlume serve --estate <file>', or set estate: in your user config.",
			"no estate is configured for this server")
	}
	name, repl, member := strings.TrimSpace(args.Name), strings.TrimSpace(args.NewName), strings.TrimSpace(args.Member)
	if name == "" || repl == "" || member == "" {
		return failWith("invalid_argument",
			"Pass name, new_name and member (the estate member that defines the symbol), then call rename again.",
			"an estate rename needs name, new_name and member")
	}
	if args.Apply && !s.deps.Config.AllowEdits {
		return failWith("permission_denied", s.editDeniedHint(), "editing is disabled")
	}
	rep, _, err := s.deps.Estate.Callers(ctx, member+":"+name, strings.TrimSpace(args.Path), multirepo.DefaultSystemCallersLimit)
	if err != nil {
		return s.symbolRefused(ctx, req, err)
	}

	byRepo := map[string]*RepoRenamePlan{}
	for _, c := range rep.Callers {
		if c.Member == rep.Target.Member || c.Leg != multirepo.LegGoModule {
			continue
		}
		p := byRepo[c.Member]
		if p == nil {
			p = &RepoRenamePlan{Repo: c.Member, Write: []RenameEdit{}, Review: []RenameEdit{}}
			byRepo[c.Member] = p
		}
		conf := crossingConfidence(c.Confidence)
		e := RenameEdit{Path: c.File, Line: c.Line, Confidence: conf,
			Why: fmt.Sprintf("calls %s across a repository boundary (leg %s)", c.Call, c.Leg)}
		if model.Confidence(conf).Rank() >= model.ConfidenceHigh.Rank() {
			p.Write = append(p.Write, e)
		} else {
			p.Review = append(p.Review, e)
		}
	}
	repos := make([]RepoRenamePlan, 0, len(byRepo))
	for _, p := range byRepo {
		repos = append(repos, *p)
	}
	sort.Slice(repos, func(i, j int) bool { return repos[i].Repo < repos[j].Repo })

	resp := &Response{IndexStatus: estateStatus, Provenance: estateProvenance()}
	resp.Notes = append(resp.Notes, rep.Warnings...)
	for _, m := range rep.UnavailableMembers {
		resp.Notes = append(resp.Notes, "member "+m+" could not be read, so a consumer there is missing from this plan")
	}
	written := 0
	if args.Apply {
		if s.deps.Changesets == nil {
			return failWith("unsupported", "Start the server so it can keep change sets, then call rename again.",
				"no change set directory is configured")
		}
		rooter, _ := s.deps.Estate.(repoRooter)
		for i := range repos {
			p := &repos[i]
			if len(p.Write) == 0 {
				continue
			}
			root := ""
			if rooter != nil {
				root = rooter.RepoRoot(p.Repo)
			}
			if root == "" {
				p.Skipped = append(p.Skipped, "the checkout of "+p.Repo+" is not known (its index is not at <repo>/.graphlume/index.db); nothing was written")
				continue
			}
			sites := make([]estate.Site, 0, len(p.Write))
			for _, w := range p.Write {
				sites = append(sites, estate.Site{Path: w.Path, Line: w.Line})
			}
			e, err := s.deps.Changesets.Create(ctx, estate.RepoPlan{Repo: p.Repo, Root: root, Sites: sites}, name, repl)
			if err != nil {
				p.Skipped = append(p.Skipped, err.Error())
				continue
			}
			p.Branch, p.Patch = e.Branch, e.Patch
			p.Skipped = append(p.Skipped, e.Skipped...)
			written++
		}
	}
	switch {
	case args.Apply:
		resp.Summary = fmt.Sprintf("Wrote %d of %d repository change set(s) renaming %s:%s to %q, each as a local branch and patch. Nothing was checked out or pushed.",
			written, len(repos), member, name, repl)
	default:
		resp.Summary = fmt.Sprintf("Rename %s:%s to %q reaches %d other repositor(ies). Call again with apply=true to write a local branch and patch in each; nothing is pushed.",
			member, name, repl, len(repos))
	}
	resp.Notes = append(resp.Notes,
		"Every site here crosses a repository boundary, so none is proven: review each branch before it is merged. The defining repository is renamed with an ordinary rename in that repository.",
		"Follow the branches with the estate tool's action 'changesets'.")
	resp.RenamePlan = &RenamePlan{Apply: []RenameEdit{}, Review: []RenameEdit{}, Warning: renameWarning, Repos: repos}
	return s.reply(ctx, req, resp)
}
