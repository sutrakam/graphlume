package mcp

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// ---------------------------------------------------------------- call identity
//
// WHICH CONVERSATION A CALL BELONGS TO, WITHOUT INVENTING ONE.
//
// The audit log, x-ray's loops and streaks, and the per-session counters all
// need to know which calls came from one agent. Before MCP 2026-07-28 the
// transport said so: a stdio process is one session, and stateful HTTP hands
// out an Mcp-Session-Id. 2026-07-28 removed that header (SEP-2567), and a
// stateless server sees every request on its own.
//
// The tempting fixes each make up an identity, and a made-up identity is worse
// than none: x-ray would report a loop that is two agents, or miss one that is
// a single agent split in two.
//
//   - A W3C traceparent names one trace, and many clients start one per
//     request. It is recorded as a per-call correlation field, never as the
//     session.
//   - A hash of client name, host and a time bucket merges two instances of
//     one client and splits one session at every bucket boundary.
//
// So the session is taken from the first of these that exists, and when none
// does the call is said to have no session and is grouped by the client that
// made it, under a label that says so:
//
//	1. stdio                      stdio-<pid>-<start-unix>: one process is one
//	                              local agent session.
//	2. X-GraphLume-Session (HTTP) a salted hash of its value: a grouping the
//	                              client asserts, for CI and multi-agent
//	                              runners. It groups calls and proves nothing.
//	3. stateful HTTP              the transport's Mcp-Session-Id, as before.
//	4. stateless HTTP, no header  "unknown", grouped by client name@version.
//
// In-process front ends (REST, `tool call`, the portal) are not protocol
// sessions and keep the transport's own id, which is empty.

// SessionMode is how protocol clients reach a server, which decides what a
// session is for its calls.
type SessionMode string

const (
	// SessionModeSDK, the zero value, takes the transport's session id as it
	// is. It is what an in-memory transport in a test, or an embedding
	// caller, gets.
	SessionModeSDK SessionMode = ""
	// SessionModeStdio is `graphlume serve` on stdio.
	SessionModeStdio SessionMode = "stdio"
	// SessionModeHTTP is `graphlume serve --http`, stateful.
	SessionModeHTTP SessionMode = "http"
	// SessionModeStateless is `graphlume serve --http --stateless`: no
	// sessions, and so no per-session state.
	SessionModeStateless SessionMode = "stateless"
)

// SessionHeader is the optional HTTP header a client sends to group its calls.
//
//nolint:gosec // G101: a header name, not a credential
const SessionHeader = "X-GraphLume-Session"

// UnknownSession is the session recorded for a stateless call that named
// none. Its calls are grouped per client, never per conversation.
const UnknownSession = "unknown"

// traceparentHeader carries the W3C trace context.
const traceparentHeader = "traceparent"

// maxClientLabel bounds the name@version kept per call. The client chooses
// both, so neither is written in full.
const maxClientLabel = 96

// callIdentity is who made one call.
type callIdentity struct {
	// session is the audit log's session key; see the table above. Empty on
	// a transport that has none and for an in-process front end.
	session string
	// header is X-GraphLume-Session as sent. It keys in-memory state and is
	// never written anywhere: the log holds its salted hash.
	header string
	// client is the calling client's name@version, set in stateless mode,
	// where it is what calls are grouped by. Empty when the client sent no
	// clientInfo.
	client string
	// perClient is true when the call has no session and is grouped by
	// client instead (row 4).
	perClient bool
	// trace is the trace id of the call's traceparent: a per-call
	// correlation field, never a session.
	trace string
}

// stdioSessionID is row 1's key: one stdio process is one session.
func stdioSessionID(pid int, start time.Time) string {
	return fmt.Sprintf("stdio-%d-%d", pid, start.Unix())
}

// newStdioSessionID is stdioSessionID for this process, started now.
func newStdioSessionID(now time.Time) string { return stdioSessionID(os.Getpid(), now) }

// identify says who made call. An X-GraphLume-Session value is returned as
// sent; the audit log hashes it before writing (AuditLog.Record), and the
// in-memory counters key on it as it is.
func (s *Server) identify(call *sdk.CallToolRequest) callIdentity {
	var id callIdentity
	if call == nil {
		return id
	}
	var header http.Header
	if call.Extra != nil {
		header = call.Extra.Header
	}
	id.trace = traceID(header.Get(traceparentHeader))

	if call.Session != nil {
		if _, frontEnd := s.frontEnds.Load(call.Session); frontEnd {
			id.session = call.Session.ID()
			return id
		}
	}
	mode := s.deps.SessionMode
	if mode == SessionModeStdio {
		id.session = s.stdioSession
		return id
	}
	if mode == SessionModeStateless {
		id.client = clientLabel(call.ClientInfo())
	}
	if v := strings.TrimSpace(header.Get(SessionHeader)); v != "" {
		id.header = v
		return id
	}
	if mode == SessionModeStateless {
		id.session, id.perClient = UnknownSession, true
		return id
	}
	if call.Session != nil {
		id.session = call.Session.ID()
	}
	return id
}

// clientLabel is a client's name@version, bounded and reduced to characters
// that cannot break a log line or a table. Empty when the client sent no name:
// a missing name stays missing rather than becoming a guess.
func clientLabel(impl *sdk.Implementation) string {
	if impl == nil || strings.TrimSpace(impl.Name) == "" {
		return ""
	}
	label := strings.TrimSpace(impl.Name)
	if v := strings.TrimSpace(impl.Version); v != "" {
		label += "@" + v
	}
	b := []byte(label)
	for i, c := range b {
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') &&
			c != '.' && c != '-' && c != '_' && c != '@' && c != '+' && c != '/' {
			b[i] = '_'
		}
	}
	return clip(string(b), maxClientLabel)
}

// traceID is the trace id of a W3C traceparent (version-traceid-spanid-flags),
// or "" when the value is not one. Only the 32-hex trace id is kept: the span
// id names one hop and adds nothing to correlating a call.
func traceID(traceparent string) string {
	parts := strings.Split(strings.TrimSpace(traceparent), "-")
	if len(parts) < 4 || len(parts[0]) != 2 || len(parts[1]) != 32 || len(parts[2]) != 16 || len(parts[3]) != 2 {
		return ""
	}
	if parts[0] == "ff" || !lowerHex(parts[0]) || !lowerHex(parts[1]) || !lowerHex(parts[2]) || !lowerHex(parts[3]) {
		return ""
	}
	if strings.Trim(parts[1], "0") == "" {
		return "" // the all-zero trace id is invalid by the specification
	}
	return parts[1]
}

func lowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// AuditGroupKey is the key x-ray groups an event's calls by: its session, or
// for a stateless call with none, its client. Two clients without sessions
// are two groups; two conversations of one such client are one, and the
// summary says so (AuditSummary.ClientGroups).
func AuditGroupKey(ev AuditEvent) string {
	if ev.Session == UnknownSession {
		return UnknownSession + " " + ev.Client
	}
	return ev.Session
}
