package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// ---------------------------------------------------------------- etag
//
// AN ANSWER THE AGENT ALREADY HOLDS NEED NOT BE SENT AGAIN.
//
// A read answer carries an etag: a hash of the index version (the run and its
// mutation sequence, so an in-place incremental update moves it) and of the
// arguments that produced it. An agent that asks the same question again may
// send that etag as if_none_match; while the index has not moved the reply is
// one short not_modified line instead of the whole answer.
//
// Only actions whose answer is a function of the index and the arguments get
// an etag. Anything that reads the working tree, git or the network (changes,
// handoff, history, diff, patch, rename, batch, ...) never does, because an
// unchanged revision would not mean an unchanged answer there.

// etagActions are the front-door read actions whose answer follows from the
// index revision and the arguments alone.
var etagActions = map[string]bool{
	"explore": true, "inspect": true, "search": true,
	"symbol": true, "callers": true, "callees": true, "references": true,
	"writers": true, "impact": true, "tests": true, "implementations": true,
	"overview": true, "query": true, "endpoints": true, "outbound": true,
	"tables": true, "blindspots": true, "paths": true, "flow_verdict": true, "mentions": true,
}

// indexVersion names one index state: the committed run's ID and its
// mutation sequence. The run ID alone is not enough: an incremental update
// (watch, a hook's index pass, resolve) rewrites the run in place under the
// same ID and moves only the sequence. When the sequence cannot be read the
// version carries a marker that never matches a readable one, so nothing is
// taken for unchanged on a failed read.
func (s *Server) indexVersion(ctx context.Context, runID int64) string {
	if runID <= 0 || s.deps.Registry == nil {
		return ""
	}
	seq, err := s.deps.Registry.MutationSeq(ctx, runID)
	if err != nil {
		return fmt.Sprintf("%d/unread", runID)
	}
	return fmt.Sprintf("%d/%d", runID, seq)
}

// computeEtag hashes the index version with the arguments, leaving out the
// etag the caller sent so the same question always hashes the same.
//
// Parts of an answer read from the working tree rather than the index (the
// lexical candidates of callers) are hashed in too: the answer is computed
// before the etag is compared, so the etag can follow what was actually
// found.
func computeEtag(version string, args frontdoorArgs, r *Response) string {
	args.IfNoneMatch = ""
	raw, _ := json.Marshal(args)
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00", version)
	h.Write(raw)
	if r != nil && r.LexicalCandidates != nil {
		lex, _ := json.Marshal(r.LexicalCandidates)
		h.Write([]byte{0})
		h.Write(lex)
	}
	if r != nil && r.memoryHint != "" {
		fmt.Fprintf(h, "\x00%s", r.memoryHint)
	}
	return hex.EncodeToString(h.Sum(nil)[:12])
}

// contentEtagActions are the actions whose answer is a bundle of cited lines,
// bodies and declarations, some read from the working tree. Their etag follows
// the content the answer used, not the index revision, so an unrelated
// reindex does not invalidate it and an edit to a line it cites does.
var contentEtagActions = map[string]bool{
	"context": true, "task": true, "task_context": true, "pack": true, "changes": true,
	"outline": true, "skeleton": true, "read_symbol": true,
}

// contentEtag hashes the action, its arguments (without the etag the caller
// sent) and what the answer is made of: the summary and every item, in the
// order the answer gives them, which is canonical. An item whose file the
// index holds is identified by that file's content hash, so a body the
// session dedup replaced by a back-reference hashes like the body itself.
// The index revision, notes and any timing are left out on purpose.
func contentEtag(action string, args frontdoorArgs, r *Response) string {
	args.IfNoneMatch = ""
	// skeleton is an alias of outline: one answer, one etag.
	if action == "skeleton" {
		action = "outline"
	}
	if strings.EqualFold(strings.TrimSpace(args.Action), "skeleton") {
		args.Action = "outline"
	}
	raw, _ := json.Marshal(args)
	h := sha256.New()
	fmt.Fprintf(h, "content\x00%s\x00", action)
	h.Write(raw)
	fmt.Fprintf(h, "\x00%s", r.Summary)
	for _, it := range r.Items {
		fmt.Fprintf(h, "\x00%s|%s|%s|%s|%d|%s|%s|%s|%g|%s|", it.Kind, it.Name, it.FQN, it.Path, it.Line,
			it.Confidence, it.Source, it.Why, it.Relevance, it.DiscoveryMode)
		if it.ContentHash != "" {
			h.Write([]byte(it.ContentHash))
		} else {
			h.Write([]byte(it.Excerpt))
		}
	}
	if r.memoryHint != "" {
		fmt.Fprintf(h, "\x00%s", r.memoryHint)
	}
	return hex.EncodeToString(h.Sum(nil)[:12])
}

// notModifiedSummary is the one wording of a not_modified answer, for both
// kinds of etag: it leads with not_modified so a reader looks for one word.
func notModifiedSummary(tag, what string) string {
	return "not_modified: unchanged since " + tag + ": " + what + " the same, so that answer still holds."
}

// graphlumeFrontdoor is the registered front door: it dispatches the action,
// then stamps the etag, or answers not_modified when the caller's etag is
// still current.
func (s *Server) graphlumeFrontdoor(ctx context.Context, req *sdk.CallToolRequest, args frontdoorArgs) (*sdk.CallToolResult, *Response, error) {
	if err := mergeParams(&args); err != nil {
		return failEcho("invalid_argument", "Pass params as a JSON object matching front-door fields.", "invalid params"+errEvidenceTail, err.Error())
	}
	if act := strings.ToLower(strings.TrimSpace(args.Action)); args.Budget != 0 && !readsBudget(act) {
		return failWith("invalid_argument",
			"Omit budget, or use it with "+budgetActionNames+".",
			"action %q reads no budget", act)
	} else if budgetActions[act] {
		ctx = withBudget(ctx, args.Budget)
	}
	if len(args.Fields) > 0 {
		parsed, ferr := parseFields(args.Fields)
		if ferr != nil {
			return failWith("invalid_argument",
				"Pass fields from: kind, name/symbol, fqn, path/file, line, evidence, confidence, source, why, excerpt.",
				"%v", ferr)
		}
		ctx = withFields(ctx, parsed)
	}
	res, r, err := s.frontdoorDispatch(ctx, req, args)
	if err != nil || r == nil || res == nil || res.IsError || r.IndexRevision <= 0 || r.NextCursor != "" {
		return res, r, err
	}
	action := strings.ToLower(strings.TrimSpace(args.Action))
	if contentEtagActions[action] {
		tag := contentEtag(action, args, r)
		if args.IfNoneMatch != "" && args.IfNoneMatch == tag {
			s.forgetStanding(req, r)
			nm := &Response{
				Summary:       notModifiedSummary(tag, "the content the answer cites and the arguments are"),
				IndexRevision: r.IndexRevision,
				IndexStatus:   r.IndexStatus,
				Etag:          tag,
				NotModified:   true,
			}
			return s.reply(ctx, req, nm)
		}
		r.Etag = tag
		res.Content = []sdk.Content{&sdk.TextContent{Text: r.RenderText()}}
		return res, r, nil
	}
	if !etagActions[action] {
		return res, r, err
	}
	version := r.indexVersion
	if version == "" {
		version = s.indexVersion(ctx, r.IndexRevision)
	}
	if strings.HasSuffix(version, "/unread") {
		return res, r, err
	}
	tag := computeEtag(version, args, r)
	if args.IfNoneMatch != "" && args.IfNoneMatch == tag {
		s.forgetStanding(req, r)
		nm := &Response{
			Summary:       notModifiedSummary(tag, "the index and the arguments are"),
			IndexRevision: r.IndexRevision,
			IndexStatus:   r.IndexStatus,
			Etag:          tag,
			NotModified:   true,
		}
		return s.reply(ctx, req, nm)
	}
	r.Etag = tag
	res.Content = []sdk.Content{&sdk.TextContent{Text: r.RenderText()}}
	return res, r, nil
}
