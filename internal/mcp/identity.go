package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// ---------------------------------------------------------------- call identity
//
// WHOSE CALL WAS THIS.
//
// Loops and failure streaks are a property of one agent's run of calls, so
// they are counted per caller. Who the caller is depends on the transport,
// and the server never invents a session where the transport gives none:
//
//  1. stdio: one process is one local agent session, stdio-<pid>-<start>.
//  2. X-GraphLume-Session sent over HTTP: a salted hash of its value. The
//     client asserts the grouping; it groups calls and proves nothing.
//  3. stateful HTTP: the transport's session id.
//  4. HTTP with neither: grouped by client name@version, and said to be per
//     client, not per session.
//
// An in-process front end (REST, the CLI) is a series of unrelated questions,
// so it is grouped per front end and token, and labelled as per client too.
//
// Every reader of a caller's identity goes through callIdentity, so the
// grouping is decided in one place.

// sessionHeader is the optional HTTP header a client sends to group its calls
// into one session when the transport has none.
const sessionHeader = "X-GraphLume-Session"

// processStart is when this process started, for the stdio identity.
var processStart = time.Now()

// callIdentity is who made a call.
type callIdentity struct {
	// key groups one caller's calls. Never shown: it may hold a transport
	// session id.
	key string
	// perClient is set when key groups every session of one client, because
	// the transport cannot tell them apart.
	perClient bool
	// client names the client for a per-client key: name@version, or
	// "unknown client" when it gave none.
	client string
}

// callIdentity says who made call, by the scheme above. A nil call (a handler
// invoked directly, as tests do) is the local process.
func (s *Server) callIdentity(call *sdk.CallToolRequest) callIdentity {
	local := callIdentity{key: fmt.Sprintf("stdio-%d-%d", os.Getpid(), processStart.Unix())}
	if call == nil {
		return local
	}
	if call.Session != nil {
		if fe, ok := s.frontEnds.Load(call.Session); ok {
			if f, ok := fe.(frontEndInfo); ok {
				return callIdentity{key: "frontend:" + f.name + ":" + f.tokenName, perClient: true, client: "graphlume-" + f.name}
			}
		}
		if id := call.Session.ID(); id != "" {
			return callIdentity{key: "session:" + s.tokenNameOf(call) + ":" + id}
		}
	}
	if call.Extra == nil || call.Extra.Header == nil {
		return local
	}
	if v := call.Extra.Header.Get(sessionHeader); v != "" {
		h := sha256.New()
		h.Write(s.escalations.salt)
		h.Write([]byte(s.tokenNameOf(call)))
		h.Write([]byte{0})
		h.Write([]byte(v))
		return callIdentity{key: "header:" + hex.EncodeToString(h.Sum(nil)[:16])}
	}
	client := "unknown client"
	if ci := call.ClientInfo(); ci != nil && clientLabel(ci.Name, 64) != "" {
		client = clientLabel(ci.Name, 64)
		if v := clientLabel(ci.Version, 32); v != "" {
			client += "@" + v
		}
	}
	return callIdentity{key: "client:" + s.tokenNameOf(call) + ":" + client, perClient: true, client: client}
}

// clientLabel is a client-chosen name made fit to print in an answer: at most
// limit bytes of letters, digits and . _ - / +, anything else dropped.
func clientLabel(s string, limit int) string {
	out := make([]byte, 0, min(len(s), limit))
	for i := 0; i < len(s) && len(out) < limit; i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-' || c == '/' || c == '+' {
			out = append(out, c)
		}
	}
	return string(out)
}
