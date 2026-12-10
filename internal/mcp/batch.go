package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxBatchItems is how many read-only questions one batch call may carry.
const maxBatchItems = 8

// batchItem is one question of a batch: a front-door action and the
// arguments it would be called with.
type batchItem struct {
	Action string         `json:"action"`
	Args   map[string]any `json:"args,omitempty"`
}

// batchRefusal names why an item may not run in a batch, or "" when it may.
// A batch is read-only by construction: an action that writes, applies a
// plan, or itself fans out is refused for the whole call, before any item
// runs.
func batchRefusal(action string) string {
	switch {
	case action == "batch":
		return "a batch cannot contain a batch"
	case isFrontdoorWriteAction(action) || editActionName(action) != "":
		return "it writes to the repository"
	case action == "rename" || action == "plan_rename":
		return "it can apply a rename"
	}
	return ""
}

// runBatch answers up to maxBatchItems read-only items as one answer: one
// header (index revision and provenance, from the single reply below), each
// item's own reliability line kept beside its rows, and the shared output cap
// applied to the rows of all of them together.
func (s *Server) runBatch(ctx context.Context, req *sdk.CallToolRequest, args frontdoorArgs) (*sdk.CallToolResult, *Response, error) {
	n := len(args.Items)
	if n == 0 {
		return frontdoorNeeds("batch", "items must not be empty",
			fmt.Sprintf("Pass items: up to %d {action, args} read-only questions", maxBatchItems))
	}
	if n > maxBatchItems {
		return failWith("invalid_argument",
			fmt.Sprintf("Send at most %d items per batch, then ask for the rest in a second batch.", maxBatchItems),
			"a batch takes up to %d items, got %d", maxBatchItems, n)
	}
	acts := make([]string, n)
	for i, it := range args.Items {
		acts[i] = strings.ToLower(strings.TrimSpace(it.Action))
		if acts[i] == "" {
			return failWith("invalid_argument", "Give every item an action.", "item %d has no action", i+1)
		}
		if why := batchRefusal(acts[i]); why != "" {
			return failWith("permission_denied",
				"A batch only reads. Call the action on its own (graphlume_edit for edits); nothing in this batch was run.",
				"item %d (%s) is not allowed in a batch: %s", i+1, acts[i], why)
		}
	}

	before, _ := s.runStamp.Load().(string)
	share := max(1, s.limits.MaxItems/n)
	subs := make([]batchResult, n)
	for i, it := range args.Items {
		raw, err := json.Marshal(it.Args)
		if err != nil {
			return failWith("invalid_argument", "Pass args as an object.", "item %d: args are not valid JSON", i+1)
		}
		var sub frontdoorArgs
		if err := json.Unmarshal(raw, &sub); err != nil {
			return failEcho("invalid_argument", "Pass each argument as the front door takes it.", "item %d has arguments the front door does not take", err.Error(), i+1)
		}
		sub.Action, sub.Items = acts[i], nil
		if sub.Limit <= 0 {
			sub.Limit = share
		}
		res, r, err := s.graphlumeFrontdoor(ctx, req, sub)
		subs[i] = batchResult{action: acts[i], res: res, resp: r, err: err}
	}
	out := mergeBatch(subs)
	if after, _ := s.runStamp.Load().(string); after != before && before != "" {
		out.Notes = append(out.Notes, "The index changed while this batch ran, so items may come from different revisions; each item's own line says which.")
	}
	return s.reply(ctx, req, out)
}

// batchResult is one item's outcome.
type batchResult struct {
	action string
	res    *sdk.CallToolResult
	resp   *Response
	err    error
}

// mergeBatch folds the items' answers into one Response. The header is the
// first answered item's revision; each item keeps its own summary (which
// opens with its own reliability word when it has one) and notes under its
// number; the answer as a whole takes the worst item's reliability so the
// first line cannot read better than any item beneath it.
func mergeBatch(subs []batchResult) *Response {
	out := &Response{}
	seen := map[string]bool{}
	answered := 0
	for i, b := range subs {
		tag := fmt.Sprintf("[%d] %s", i+1, b.action)
		switch {
		case b.err != nil:
			out.Notes = append(out.Notes, tag+": failed; call it on its own for the reason.")
		case b.resp == nil:
			// Only the failure's code, which GraphLume wrote: the rest of an
			// error answer can quote repository text and belongs under SOURCE
			// EVIDENCE, not in a note.
			msg := "failed; call it on its own for the reason."
			if b.res != nil {
				for _, c := range b.res.Content {
					tc, ok := c.(*sdk.TextContent)
					if !ok {
						continue
					}
					for _, ln := range strings.Split(tc.Text, "\n") {
						if code, found := strings.CutPrefix(ln, "error_code: "); found {
							msg = "failed (" + singleLine(code) + "); call it on its own for the reason."
						}
					}
					break
				}
			}
			out.Notes = append(out.Notes, tag+": "+msg)
		default:
			r := b.resp
			answered++
			if out.IndexRevision == 0 {
				out.IndexRevision, out.IndexStatus = r.IndexRevision, r.IndexStatus
			}
			out.Notes = append(out.Notes, tag+": "+singleLine(r.Summary))
			for _, n := range r.Notes {
				if !seen[n] {
					seen[n] = true
					out.Notes = append(out.Notes, tag+": "+n)
				}
			}
			for _, it := range r.Items {
				it.Why = strings.TrimSpace(fmt.Sprintf("[%d] %s", i+1, it.Why))
				out.Items = append(out.Items, it)
			}
			if rel := r.Reliability; rel != nil && (out.Reliability == nil || rel.Level.rank() < out.Reliability.Level.rank()) {
				cp := *rel
				out.Reliability = &cp
			}
			if r.Truncated {
				out.Truncated = true
				out.TruncatedReason = "item " + fmt.Sprint(i+1) + ": " + r.TruncatedReason
			}
		}
	}
	out.Summary = fmt.Sprintf("Batch of %d read-only item(s), %d answered, under one index revision.", len(subs), answered)
	return out
}
