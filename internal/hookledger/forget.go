package hookledger

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/sutrakam/graphlume/internal/safefile"
)

// When a conversation lost what it had been sent.
//
// After a compaction or /clear the agent no longer holds the source and the
// explanations GraphLume's server sent it, and the server, on the same
// connection, is not told. The SessionStart hook is, so it leaves a mark here
// under the conversation (ConversationID). The caller hook, which knows both
// the conversation and the id of the call being made, passes the mark on in
// the call's note (NoteCaller), and a server that sees a mark it has not seen
// before drops what it remembers of that conversation. So each server of a
// session learns of it from its own next call, and no server has to know which
// session its connection belongs to.
//
// A mark is a time and its file is named by a hash. It stays until it is too
// old to matter: a server that was not called since still has to see it.
const (
	forgetDir = "forgets"
	// forgetKeep is how long a session may lie idle after a compaction and
	// still have its servers told.
	forgetKeep = 30 * 24 * time.Hour
	// forgetLen is the length of a mark.
	forgetLen = 16
)

func forgetPath(conversation string) (string, bool) {
	dir, ok := stateDir(forgetDir)
	if !ok || conversation == "" {
		return "", false
	}
	return filepath.Join(dir, Hash(session(conversation))), true
}

// NoteForget marks that the conversation holds nothing it was sent before now.
// Best effort: without the mark the agent can still ask with fresh: true.
func NoteForget(conversation string, now time.Time) {
	p, ok := forgetPath(conversation)
	if !ok {
		return
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	pruneOlder(dir, now, forgetKeep)
	_ = safefile.WriteAtomic(p, fmt.Appendf(nil, "%0*x", forgetLen, now.UnixNano()), 0o600)
}

// Forgot is the conversation's last mark, empty when it has none.
func Forgot(conversation string) string {
	p, ok := forgetPath(conversation)
	if !ok {
		return ""
	}
	b := readNote(p, forgetLen)
	if len(b) != forgetLen {
		return ""
	}
	return b
}

// ForgotAt is when the conversation's last mark was made, the zero time when
// it has none.
func ForgotAt(conversation string) time.Time {
	var ns int64
	if _, err := fmt.Sscanf(Forgot(conversation), "%x", &ns); err != nil {
		return time.Time{}
	}
	return time.Unix(0, ns)
}
