package hookrouter

import (
	"bytes"
	"encoding/json"
	"io"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/hookledger"
)

// PostEvent is the hook event `graphlume hook post-tool` records.
const PostEvent = "PostToolUse"

// MaxPostInput bounds a PostToolUse input: it carries the tool's result, and a
// Read result can be a whole file.
const MaxPostInput = 16 << 20

const (
	maxHits   = 20
	maxDepth  = 8
	maxNested = 1 << 20 // the largest text block parsed as JSON
)

// PostInput is what Claude Code sends a PostToolUse hook. ToolResponse stays
// raw: its shape is documented for neither Read nor MCP tools
// (code.claude.com/docs/en/hooks, checked 2026-12-02).
type PostInput struct {
	SessionID    string          `json:"session_id"`
	AgentID      string          `json:"agent_id"`
	CWD          string          `json:"cwd"`
	ToolName     string          `json:"tool_name"`
	ToolInput    map[string]any  `json:"tool_input"`
	ToolResponse json.RawMessage `json:"tool_response"`
}

// ReadPostInput reads one PostInput, with SessionID as ReadInput gives it.
func ReadPostInput(r io.Reader) (PostInput, error) {
	var in PostInput
	dec := json.NewDecoder(io.LimitReader(r, MaxPostInput))
	dec.UseNumber()
	err := dec.Decode(&in)
	in.SessionID = hookledger.ConversationID(in.SessionID, in.AgentID)
	return in, err
}

// GraphLumeTool reports a tool of GraphLume's MCP server as Claude Code names
// it: mcp__<server>__<tool>, with the server registered as "graphlume".
func GraphLumeTool(name string) bool { return strings.HasPrefix(name, "mcp__graphlume__") }

// Ranged reports a Read input that names a part of the file.
func Ranged(in map[string]any) bool {
	return given(in, "offset") || given(in, "limit") || given(in, "pages")
}

// Hit is a place an answer named.
type Hit struct {
	Path string
	Line int
}

// FocusHits are the places a GraphLume answer named: every object with a
// string "path" and a positive "line", the first per file, in the answer's
// order, at most maxHits. A text block holding JSON is read too.
func FocusHits(raw json.RawMessage) []Hit {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&v) != nil {
		return nil
	}
	var out []Hit
	seen := map[string]bool{}
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > maxDepth || len(out) >= maxHits {
			return
		}
		switch t := v.(type) {
		case map[string]any:
			if p, ok := t["path"].(string); ok && p != "" {
				if n, ok := t["line"].(json.Number); ok {
					if line, err := n.Int64(); err == nil && line > 0 && !seen[p] {
						seen[p] = true
						out = append(out, Hit{Path: p, Line: int(line)})
					}
				}
			}
			keys := make([]string, 0, len(t))
			for k := range t {
				keys = append(keys, k)
			}
			sort.Strings(keys) // map order is random; the hits must not be
			for _, k := range keys {
				walk(t[k], depth+1)
			}
		case []any:
			for _, e := range t {
				walk(e, depth+1)
			}
		case string:
			s := strings.TrimSpace(t)
			if len(s) > 1 && len(s) <= maxNested && (s[0] == '{' || s[0] == '[') {
				var inner any
				d := json.NewDecoder(strings.NewReader(s))
				d.UseNumber()
				if d.Decode(&inner) == nil {
					walk(inner, depth+1)
				}
			}
		}
	}
	walk(v, 0)
	return out
}

// ReadText is the file text a Read's tool_response holds, "" for a picture and
// for a shape this does not know.
func ReadText(raw json.RawMessage) string {
	var res struct {
		File struct {
			Content string `json:"content"`
		} `json:"file"`
	}
	if json.Unmarshal(raw, &res) != nil {
		return ""
	}
	return res.File.Content
}

// ReadResponseBytes is the size of the file text a Read's tool_response
// holds: the content of its file object, or the response when it is one
// string. The ledger counts a Read guard's saving in file bytes, so what a
// later Read returned is counted in them too; the response as JSON is longer
// by its escapes and its other fields. A shape this does not know is counted
// whole, which can only make the reported saving smaller.
func ReadResponseBytes(raw json.RawMessage) int64 {
	var obj struct {
		File *struct {
			Content *string `json:"content"`
		} `json:"file"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.File != nil && obj.File.Content != nil {
		return int64(len(*obj.File.Content))
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return int64(len(text))
	}
	return int64(len(raw))
}
