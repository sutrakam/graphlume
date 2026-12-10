package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/satyendrakumarsingh/graphlume/internal/compat"
	"github.com/satyendrakumarsingh/graphlume/internal/diffgraph"
	"github.com/satyendrakumarsingh/graphlume/internal/sharedstore"
	"github.com/satyendrakumarsingh/graphlume/internal/snapcompare"
)

// compareMaxItems bounds the changes one compare answer lists.
const compareMaxItems = 60

// compareAnswer is the 'compare' action: what changed about the code's facts
// between two commits whose indexes the shared store holds. name is the base
// commit and query the head.
func (s *Server) compareAnswer(ctx context.Context, req *sdk.CallToolRequest, base, head string) (*sdk.CallToolResult, *Response, error) {
	base, head = strings.TrimSpace(base), strings.TrimSpace(head)
	if base == "" || head == "" {
		return failWith("invalid_argument",
			"Pass name: the base commit and query: the head commit, both ones whose index the shared store holds.",
			"compare needs two commits")
	}
	root := s.deps.Config.RepoRoot
	if root == "" {
		return failWith("unsupported", "Run graphlume from a repository to compare its indexed commits.", "no repository root is configured")
	}
	rep, err := snapcompare.Commits(ctx, snapcompare.StoreFinder(root), base, head, diffgraph.WithMaxPerSection(compareMaxItems))
	if errors.Is(err, sharedstore.ErrNoSnapshot) || errors.Is(err, sharedstore.ErrNoStore) {
		// Not a failure: the two commits were never indexed here. Say so
		// instead of answering "nothing changed".
		return s.reply(ctx, req, &Response{
			Reliability: &Reliability{Level: ReliabilityNone,
				Lead: fmt.Sprintf("Cannot compare %s and %s: the shared store holds no index for one of them.", base, head)},
			Notes: []string{"Index each commit first ('graphlume index' at that commit commits its index to the shared store). " +
				"This is not evidence that nothing changed."},
		})
	}
	if err != nil {
		return failFrom(err, "compare %s..%s failed: %v", base, head, err)
	}
	resp := &Response{}
	for _, c := range rep.Symbols {
		resp.Items = append(resp.Items, Item{
			Kind: string(c.Change), Name: c.Key.FQN, FQN: c.Key.FQN, Path: c.Key.Path,
			Why: fmt.Sprintf("%s (%s)%s", c.Change, c.Key.Kind, reasonSuffix(c.Reason)),
		})
	}
	for _, c := range rep.Edges {
		it := Item{Kind: string(c.Change), Name: c.Key.String(), Path: c.Key.Src.Path,
			Why: string(c.Change) + reasonSuffix(c.Reason)}
		if c.To != nil {
			it.Confidence, it.Source = string(c.To.Confidence), string(c.To.Source)
		} else if c.From != nil {
			it.Confidence, it.Source = string(c.From.Confidence), string(c.From.Source)
		}
		resp.Items = append(resp.Items, it)
	}
	if rep.Empty() {
		resp.Summary = fmt.Sprintf("No change in symbols or relationships between %s and %s.", base, head)
	} else {
		resp.Summary = fmt.Sprintf("Between %s and %s: %d symbol change(s), %d relationship change(s), matched on stable keys, not line numbers.",
			base, head, len(rep.Symbols), len(rep.Edges))
	}
	resp.Notes = append(resp.Notes, rep.Caveats.Notes...)
	for _, t := range rep.Truncations {
		resp.Notes = append(resp.Notes, fmt.Sprintf("%s: %d of %d shown; %d omitted.", t.Section, t.Shown, t.Total, t.Omitted))
	}
	return s.reply(ctx, req, resp)
}

func reasonSuffix(r string) string {
	if r == "" {
		return ""
	}
	return ": " + r
}

// compatAnswer is the 'compat' action: whether the change between two commits
// whose indexes the shared store holds breaks its consumers. name is the base
// commit and query the head.
func (s *Server) compatAnswer(ctx context.Context, req *sdk.CallToolRequest, base, head string) (*sdk.CallToolResult, *Response, error) {
	base, head = strings.TrimSpace(base), strings.TrimSpace(head)
	if base == "" || head == "" {
		return failWith("invalid_argument",
			"Pass name: the base commit and query: the head commit, both ones whose index the shared store holds.",
			"compat needs two commits")
	}
	root := s.deps.Config.RepoRoot
	if root == "" {
		return failWith("unsupported", "Run graphlume from a repository to classify the change between its indexed commits.", "no repository root is configured")
	}
	rep, err := snapcompare.Contracts(ctx, snapcompare.StoreFinder(root), base, head)
	if errors.Is(err, sharedstore.ErrNoSnapshot) || errors.Is(err, sharedstore.ErrNoStore) {
		return s.reply(ctx, req, &Response{
			Reliability: &Reliability{Level: ReliabilityNone,
				Lead: fmt.Sprintf("Cannot classify %s..%s: the shared store holds no index for one of them.", base, head)},
			Notes: []string{"Index each commit first ('graphlume index' at that commit commits its index to the shared store). " +
				"This is not evidence that the change is compatible."},
		})
	}
	if err != nil {
		return failFrom(err, "compat %s..%s failed: %v", base, head, err)
	}
	return s.reply(ctx, req, compatResponse(rep, base, head))
}

// compatIndexOnlyLead is why an index-only compat answer is INCOMPLETE: the
// protobuf and SQL schema rules read file text an index does not keep.
const compatIndexOnlyLead = "the protobuf and SQL schema rules did not run, because they read file text an index does not keep"

// compatResponse frames a compat report read from two indexes. A break or a
// risk it found is named; the absence of one is not called SAFE, since the
// rules for protobuf and SQL schemas never ran.
func compatResponse(rep compat.Report, base, head string) *Response {
	resp := &Response{Reliability: &Reliability{Level: ReliabilityIncomplete, Lead: compatIndexOnlyLead}}
	if rep.Verdict == compat.Safe || rep.Verdict == "" {
		resp.Summary = fmt.Sprintf("No breaking or risky change to routes or signatures between %s and %s (%d compatible). "+
			"Run 'graphlume compat --base %s' for the protobuf and SQL schema rules.", base, head, rep.Safe, base)
	} else {
		resp.Summary = fmt.Sprintf("%s between %s and %s: %d breaking, %d risky, %d safe.",
			rep.Verdict, base, head, rep.Breaking, rep.Risky, rep.Safe)
	}
	for _, c := range rep.Changes {
		why := fmt.Sprintf("%s: %s", c.Verdict, c.Message)
		if len(c.Readers) > 0 {
			why += " Still used by " + strings.Join(c.Readers, ", ") + "."
		}
		resp.Items = append(resp.Items, Item{Kind: string(c.Verdict), Name: c.Subject, Path: c.Path, Why: why})
	}
	resp.Notes = append(resp.Notes, rep.Notes...)
	return resp
}
