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
	"explore": true, "inspect": true, "context": true, "search": true,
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
	return hex.EncodeToString(h.Sum(nil)[:12])
}

// graphlumeFrontdoor is the registered front door: it dispatches the action,
// then stamps the etag, or answers not_modified when the caller's etag is
// still current.
func (s *Server) graphlumeFrontdoor(ctx context.Context, req *sdk.CallToolRequest, args frontdoorArgs) (*sdk.CallToolResult, *Response, error) {
	res, r, err := s.frontdoorDispatch(ctx, req, args)
	if err != nil || r == nil || res == nil || res.IsError || r.IndexRevision <= 0 || r.NextCursor != "" {
		return res, r, err
	}
	if !etagActions[strings.ToLower(strings.TrimSpace(args.Action))] {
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
		nm := &Response{
			Summary:       "not_modified: the index and the arguments are unchanged since the answer with this etag, so that answer still holds.",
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
