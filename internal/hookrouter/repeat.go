package hookrouter

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sutrakam/graphlume/internal/hookindex"
	"github.com/sutrakam/graphlume/internal/hookledger"
	"github.com/sutrakam/graphlume/internal/security"
)

// repeatMinBytes is the smallest Read whose repeat is worth answering with a
// note: below it a mistaken note would cost about what it could save.
const repeatMinBytes = 8 << 10

// repeatedRead answers a Read this conversation already made, of lines that
// have not changed since, by narrowing it to its first line and saying so.
// Claude Code sends the whole text again otherwise. As with an outline the
// Read still runs, so the file stays read and a later Edit is accepted, and
// the second return is the bytes kept out. Asked once more, the Read goes
// through whole: the agent may have lost the text.
func (r *Router) repeatedRead(ctx context.Context, in Input, p, key string) (*Output, int64) {
	if !r.Config.ReadGuard || r.enriching() || r.Ledger == nil || in.SessionID == "" || in.AgentUnknown || readWhole(p) {
		return nil, 0
	}
	offset, limit, ok := readRange(in.ToolInput)
	if !ok {
		return nil, 0
	}
	src := containedSource(r.Root, r.abs(in, p))
	if len(src) < repeatMinBytes {
		return nil, 0
	}
	text, first, last := readLines(src, offset, limit)
	if len(text) < repeatMinBytes {
		return nil, 0
	}
	l := r.ledger(ctx)
	if l == nil {
		return nil, 0
	}
	hash, size, ok := l.Shown(ctx, in.SessionID, key, offset, limit)
	if !ok || hash != hookledger.Hash(text) {
		return nil, 0
	}
	note := fmt.Sprintf("GraphLume: you already read lines %d-%d of %s in this conversation and they have not changed since, so this Read was shortened to line %d. "+
		"Use the text you have. If it is no longer in your context, make the same Read again and it returns every line.",
		first, last, oneLine(p, 300), first)
	return narrow(in.ToolInput, first, first, note), max(0, size-int64(len(text)/(last-first+1)))
}

// ShownBy is the part of its file a Read returned, for the ledger to keep. Its
// Hash is empty for a small Read, and whenever the text in the result is not
// exactly the lines asked for as the file has them now: a result cut short, a
// file changed meanwhile, a picture.
func ShownBy(root string, in PostInput) hookledger.Part {
	offset, limit, ok := readRange(in.ToolInput)
	p, _ := in.ToolInput["file_path"].(string)
	if !ok || p == "" || readWhole(p) {
		return hookledger.Part{}
	}
	var res struct {
		File struct {
			Content string `json:"content"`
		} `json:"file"`
	}
	if json.Unmarshal(in.ToolResponse, &res) != nil || len(res.File.Content) < repeatMinBytes {
		return hookledger.Part{}
	}
	text, _, _ := readLines(containedSource(root, in.abs(root, p)), offset, limit)
	if text == "" || text != trimLines(res.File.Content) {
		return hookledger.Part{}
	}
	return hookledger.Part{Offset: offset, Limit: limit, Hash: hookledger.Hash(text)}
}

// FileHash is the SHA-256 of the file a Read was of, as it is now, for the
// ledger to tell a second Read of the same text from one after an edit. It is
// "" for a file containedSource does not give.
func FileHash(root string, in PostInput) string {
	p, _ := in.ToolInput["file_path"].(string)
	if p == "" {
		return ""
	}
	src := containedSource(root, in.abs(root, p))
	if src == nil {
		return ""
	}
	return hookledger.Hash(string(src))
}

// abs is p from the directory the call was made in.
func (in PostInput) abs(root, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	if in.CWD != "" {
		root = in.CWD
	}
	return filepath.Join(root, p)
}

// containedSource is the contents of a project's file, nil for one outside
// it, one that may hold credentials, one too large or one that cannot be read.
func containedSource(root, path string) []byte {
	rel, ok := hookindex.Rel(root, path)
	if !ok || security.IsSecretBearingPath(rel) {
		return nil
	}
	src, resolved, err := security.ReadFileContained(root, rel, security.WithMaxBytes(hookindex.MaxFileBytes))
	if err != nil {
		return nil
	}
	if rel, ok = hookindex.Rel(root, resolved); !ok || security.IsSecretBearingPath(rel) {
		return nil
	}
	return src
}

// readLines is what a Read of src with this offset and limit returns (0: not
// given), and the numbers of its first and last line.
func readLines(src []byte, offset, limit int) (text string, first, last int) {
	lines := strings.Split(trimLines(string(src)), "\n")
	first = max(offset, 1)
	if limit <= 0 {
		limit = hookledger.ReadMaxLines
	}
	if first > len(lines) {
		return "", first, first
	}
	last = min(len(lines), first-1+min(limit, len(lines)))
	return trimLines(strings.Join(lines[first-1:last], "\n")), first, last
}

func trimLines(s string) string {
	return strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
}

// readRange is a Read's offset and limit, 0 for one not given. It is not ok
// for pages, and for a number it cannot read.
func readRange(in map[string]any) (offset, limit int, ok bool) {
	if given(in, "pages") {
		return 0, 0, false
	}
	num := func(key string) (int, bool) {
		if !given(in, key) {
			return 0, true
		}
		n, err := strconv.Atoi(fmt.Sprint(in[key]))
		return n, err == nil && n >= 0
	}
	offset, ok1 := num("offset")
	limit, ok2 := num("limit")
	return offset, limit, ok1 && ok2
}
