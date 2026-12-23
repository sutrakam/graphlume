package hookrouter

import (
	"io"
	"slices"
)

// Shape is one agent's hook contract: how its pre-tool event is read and how
// an answer is written back. The router decides on an Input and answers with
// an Output whatever agent asked; only the shape differs.
//
// An agent is added here only when its hook input and output are confirmed
// from its documentation, so a hook is never registered that cannot answer.
// Cursor, Gemini CLI and Windsurf have hooks with payloads of their own,
// not yet confirmed; they have no shape.
type Shape interface {
	// Decode reads one pre-tool event.
	Decode(r io.Reader) (Input, error)
	// Encode writes one answer as a line of JSON.
	Encode(o *Output) ([]byte, error)
}

// claudeShape is Claude Code's PreToolUse contract: Input in, Output out.
type claudeShape struct{}

func (claudeShape) Decode(r io.Reader) (Input, error) { return ReadInput(r) }
func (claudeShape) Encode(o *Output) ([]byte, error)  { return o.Encode() }

// ClaudeCode is Claude Code's shape, the one `graphlume hook pre-tool` reads.
var ClaudeCode Shape = claudeShape{}

// shapes are the agents whose hooks GraphLume answers, by the name
// `install --list` and the client table know them. Factory Droid documents
// Claude Code's hook input and output.
var shapes = map[string]Shape{
	"claude-code":   ClaudeCode,
	"factory-droid": ClaudeCode,
}

// ShapeFor is the shape of agent's hook, false for an agent whose hook
// contract is not confirmed.
func ShapeFor(agent string) (Shape, bool) {
	s, ok := shapes[agent]
	return s, ok
}

// Agents are the agents that have a shape, sorted.
func Agents() []string {
	out := make([]string, 0, len(shapes))
	for a := range shapes {
		out = append(out, a)
	}
	slices.Sort(out)
	return out
}
