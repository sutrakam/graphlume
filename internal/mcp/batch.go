package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxBatchItems is how many read-only questions one batch call may carry.
const maxBatchItems = 8

// batchItem is one question of a batch: a front-door action and the
// arguments it would be called with. As names it for the references of the
// items after it (batchRef).
type batchItem struct {
	Action string         `json:"action"`
	As     string         `json:"as,omitempty"`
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
	case action == "index":
		return "it re-indexes the project"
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

	aliases, wrong := batchAliases(args.Items)
	if wrong != "" {
		return failWith("invalid_argument", "Give each item its own short name in as, or leave as out.", "%s", wrong)
	}

	// Every callers item of this batch shares one lexical scan budget.
	ctx = s.withLexicalBudget(ctx)
	share := max(1, s.limits.MaxItems/n)
	subs := make([]batchResult, n)
	for i, it := range args.Items {
		itemArgs, why := fillBatchRefs(it.Args, aliases, subs[:i])
		if why != "" {
			// The items it depends on answered; only this one has nothing to ask.
			subs[i] = batchResult{action: acts[i], skipped: why}
			continue
		}
		subReq, sub, fail := s.batchSubCall(req, acts[i], itemArgs, i+1)
		if fail != nil && !reflect.DeepEqual(itemArgs, it.Args) {
			// The caller cannot know a row's type before it is read.
			subs[i] = batchResult{action: acts[i], skipped: "a value it refers to does not fit the argument it was given for"}
			continue
		}
		if fail != nil {
			return fail()
		}
		if sub.Limit <= 0 {
			sub.Limit = share
		}
		subCtx := ctx
		switch {
		case sub.Budget == 0:
		case budgetActions[acts[i]]:
			subCtx = withBudget(ctx, sub.Budget)
		case !readsBudget(acts[i]):
			subs[i] = batchResult{action: acts[i], skipped: "it reads no budget"}
			continue
		}
		res, r, err := s.frontdoorDispatch(subCtx, subReq, sub)
		// The item's own freshness and advice are not carried into the batch.
		s.forgetStanding(subReq, r)
		subs[i] = batchResult{action: acts[i], res: res, resp: r, err: err}
	}
	return s.reply(ctx, req, mergeBatch(subs))
}

// batchSubCall is one item as the call it stands for: its arguments with the
// name/symbol spelling made forgiving as argsMiddleware does for a direct
// call, decoded strictly (an argument the front door does not take is
// refused, not dropped), and a request of its own carrying those arguments.
// The request is what a cursor is minted and checked against
// (questionHash), so an item's cursor continues that item, inside a batch or
// on its own call; the batch's other items and its share of the limit are
// not part of it.
func (s *Server) batchSubCall(req *sdk.CallToolRequest, action string, itemArgs map[string]any, n int) (*sdk.CallToolRequest, frontdoorArgs, func() (*sdk.CallToolResult, *Response, error)) {
	var sub frontdoorArgs
	args := map[string]any{}
	for k, v := range itemArgs {
		args[k] = v
	}
	args["action"] = action
	delete(args, "items")
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, sub, func() (*sdk.CallToolResult, *Response, error) {
			return failWith("invalid_argument", "Pass args as an object.", "item %d: args are not valid JSON", n)
		}
	}
	name := "graphlume"
	if req != nil && req.Params != nil && req.Params.Name != "" {
		name = req.Params.Name
	}
	raw = aliasSymbolName(raw, s.toolArgs[name])
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&sub); err != nil {
		return nil, sub, func() (*sdk.CallToolResult, *Response, error) {
			return failEcho("invalid_argument", "Pass each argument as the front door takes it.", "item %d has arguments the front door does not take", err.Error(), n)
		}
	}
	sub.Action, sub.Items = action, nil
	subReq := &sdk.CallToolRequest{Params: &sdk.CallToolParamsRaw{Name: name, Arguments: raw}}
	if req != nil {
		subReq.Session, subReq.Extra = req.Session, req.Extra
		if req.Params != nil {
			subReq.Params.Meta = req.Params.Meta
		}
	}
	return subReq, sub, nil
}

// batchResult is one item's outcome.
type batchResult struct {
	action string
	res    *sdk.CallToolResult
	resp   *Response
	err    error
	// skipped is why the item was not run: a reference with nothing to
	// stand for.
	skipped string
}

// BatchItemDetail is what one batch item answered beyond its rows and
// notes: the parts of a Response that are one per answer and so cannot be
// merged into the batch's own. Item is the item's number, from 1.
type BatchItemDetail struct {
	Item              int                `json:"item"`
	Action            string             `json:"action"`
	IndexRevision     int64              `json:"index_revision,omitempty"`
	Epistemic         string             `json:"epistemic,omitempty"`
	Causes            []string           `json:"causes,omitempty"`
	NextCursor        string             `json:"next_cursor,omitempty"`
	Flow              *FlowVerdict       `json:"flow,omitempty"`
	Route             *RouteSummary      `json:"route,omitempty"`
	Boundary          *BoundaryReport    `json:"boundary,omitempty"`
	LexicalCandidates []LexicalCandidate `json:"lexical_candidates,omitempty"`
	Codeowners        []string           `json:"codeowners,omitempty"`
	RequiredReviewers []string           `json:"required_reviewers,omitempty"`
}

// mergeBatch folds the items' answers into one Response. The header is the
// first answered item's revision; each item keeps its own summary (which
// opens with its own reliability word when it has one) and notes under its
// number; the answer as a whole takes the worst item's reliability, and is a
// lower bound when any item is, so the first line cannot read better than any
// item beneath it. What an item answered once per answer (its cursor, flow
// verdict, route, boundary, lexical candidates, owners) is kept per item in
// BatchItems; the cursor is also said in a note, for a client that reads only
// the text.
func mergeBatch(subs []batchResult) *Response {
	out := &Response{}
	seen := map[string]bool{}
	answered := 0
	versions := map[string]bool{}
	revisions := map[int64]bool{}
	for _, b := range subs {
		if b.err == nil && b.resp != nil {
			versions[b.resp.indexVersion] = true
			revisions[b.resp.IndexRevision] = true
		}
	}
	mixed := len(versions) > 1 || len(revisions) > 1
	owners := map[string]bool{}
	reviewers := map[string]bool{}
	for i, b := range subs {
		tag := fmt.Sprintf("[%d] %s", i+1, b.action)
		switch {
		case b.skipped != "":
			out.Notes = append(out.Notes, tag+": not run; "+b.skipped+".")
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
			head := tag
			if mixed {
				head = fmt.Sprintf("%s (index revision %d)", tag, r.IndexRevision)
			}
			out.Notes = append(out.Notes, head+": "+singleLine(r.Summary))
			for _, n := range r.Notes {
				if !seen[n] {
					seen[n] = true
					out.Notes = append(out.Notes, tag+": "+n)
				}
			}
			if r.NextCursor != "" {
				out.Notes = append(out.Notes, fmt.Sprintf(
					"%s: more rows remain; pass cursor=%s in this item's args (or on its own call with the same arguments) to read on.",
					tag, singleLine(r.NextCursor)))
			}
			if r.symbolHash != "" && !r.wasCut() && len(r.Items) == 1 {
				r.Items[0].wholeHash = r.symbolHash
				out.wholes = append(out.wholes, wholeRow{hash: r.symbolHash,
					cut: fmt.Sprintf("%s: %s is not whole here: call read_symbol for it on its own, and do not replace its body from this text.", head, singleLine(r.Items[0].Name))})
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
			switch r.Epistemic {
			case epistemicLowerBound:
				out.Epistemic = epistemicLowerBound
				for _, c := range r.Causes {
					out.Causes = append(out.Causes, tag+": "+c)
				}
			case epistemicExact:
				if out.Epistemic == "" {
					out.Epistemic = epistemicExact
				}
			}
			for _, o := range r.Codeowners {
				if !owners[o] {
					owners[o] = true
					out.Codeowners = append(out.Codeowners, o)
				}
			}
			for _, o := range r.RequiredReviewers {
				if !reviewers[o] {
					reviewers[o] = true
					out.RequiredReviewers = append(out.RequiredReviewers, o)
				}
			}
			out.BatchItems = append(out.BatchItems, BatchItemDetail{
				Item: i + 1, Action: b.action, IndexRevision: r.IndexRevision,
				Epistemic: r.Epistemic, Causes: r.Causes, NextCursor: r.NextCursor,
				Flow: r.Flow, Route: r.Route, Boundary: r.Boundary,
				LexicalCandidates: r.LexicalCandidates,
				Codeowners:        r.Codeowners, RequiredReviewers: r.RequiredReviewers,
			})
		}
	}
	if mixed {
		out.Summary = fmt.Sprintf("Batch of %d read-only item(s), %d answered.", len(subs), answered)
		out.Notes = append(out.Notes, "The index changed while this batch ran, so items come from different index states; each item's line names its revision.")
	} else {
		out.Summary = fmt.Sprintf("Batch of %d read-only item(s), %d answered, under one index state.", len(subs), answered)
	}
	return out
}
