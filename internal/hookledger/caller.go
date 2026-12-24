package hookledger

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Which agent of a session made a call.
//
// Claude Code gives a helper agent the session id of the conversation that
// started it, and the same connection to GraphLume's server; the helper starts
// with an empty context all the same. Only a hook is told which agent is
// calling (agent_id), so it says so: to the ledger by the session key
// (ConversationID), and to the server by a note named by the call's id, which
// the server is given too.
//
// The notes are kept for the user, not in a project, because a server can
// answer for a project other than the one the call was made in. A note holds
// a hash and nothing else.
const (
	callerDir = "callers"
	// callerKeep is how long a note can be of use: a call reaches the server
	// as soon as its hook has run, and a batch reads it more than once.
	callerKeep = 10 * time.Minute
	// callerIDLen is how much of the hash of an agent's id names the agent.
	callerIDLen = 16
	// agentMark sets the agent apart from the session in a session key.
	agentMark = "_sub_"
)

// ConversationID is the session id the ledger keeps for a call: the session's
// own for the main conversation (agentID is empty), and one per helper agent.
func ConversationID(sessionID, agentID string) string {
	if sessionID == "" || agentID == "" {
		return sessionID
	}
	s := session(sessionID)
	return s[:min(len(s), maxSession-len(agentMark)-callerIDLen)] + agentMark + AgentKey(agentID)
}

// MainSession is the session a ConversationID belongs to.
func MainSession(id string) string {
	s, _, _ := strings.Cut(id, agentMark)
	return s
}

// AgentKey names an agent without its id.
func AgentKey(agentID string) string { return Hash("agent\x00" + agentID)[:callerIDLen] }

func callersDir() (string, bool) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return "", false
	}
	return filepath.Join(home, ".graphlume", callerDir), true
}

// NoteCaller notes that the helper agent agentID makes the call callID. Best
// effort: without the note the server takes the call for the main
// conversation's.
func NoteCaller(callID, agentID string, now time.Time) {
	dir, ok := callersDir()
	if !ok || callID == "" || agentID == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	pruneCallers(dir, now)
	f, err := os.OpenFile(filepath.Join(dir, Hash(callID)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: a hash under the user's own state directory
	if err != nil {
		return
	}
	_, _ = f.WriteString(AgentKey(agentID))
	_ = f.Close()
}

// Caller is the AgentKey of the helper agent that made the call callID, empty
// for the main conversation and for a call no hook noted.
func Caller(callID string) string {
	dir, ok := callersDir()
	if !ok || callID == "" {
		return ""
	}
	p := filepath.Join(dir, Hash(callID))
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != callerIDLen {
		return ""
	}
	b, err := os.ReadFile(p) //nolint:gosec // G304: as in NoteCaller
	if err != nil {
		return ""
	}
	return string(b)
}

// pruneCallers removes the notes of calls long over.
func pruneCallers(dir string, now time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() && now.Sub(fi.ModTime()) > callerKeep {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
