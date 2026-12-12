package hookrouter

import (
	"encoding/json"
	"strings"
	"testing"
)

// Each agent whose hook GraphLume answers has a shape: how its pre-tool event
// is read and how the answer is written. Only agents whose contract is
// confirmed are in the table; one whose hook payload differs is not, so no
// hook is registered for it that cannot answer.
func TestShapes(t *testing.T) {
	event := `{"session_id":"s1","cwd":"/repo","hook_event_name":"PreToolUse","permission_mode":"default",` +
		`"tool_name":"Bash","tool_input":{"command":"rg ChargeCard","timeout":5}}`
	for _, c := range []struct {
		agent     string
		confirmed bool
		// wantKey is the top-level key of the agent's answer.
		wantKey string
	}{
		{"claude-code", true, "hookSpecificOutput"},
		{"factory-droid", true, "hookSpecificOutput"},
		{"cursor", false, ""},
		{"gemini-cli", false, ""},
		{"windsurf", false, ""},
		{"codex-cli", false, ""},
		{"", false, ""},
	} {
		s, ok := ShapeFor(c.agent)
		if ok != c.confirmed {
			t.Errorf("%q: confirmed=%v, want %v", c.agent, ok, c.confirmed)
			continue
		}
		if !ok {
			continue
		}
		in, err := s.Decode(strings.NewReader(event))
		if err != nil || in.SessionID != "s1" || in.CWD != "/repo" || in.ToolName != "Bash" || in.ToolInput["command"] != "rg ChargeCard" {
			t.Errorf("%s: decoded %+v, %v", c.agent, in, err)
		}
		if n, ok := in.ToolInput["timeout"].(json.Number); !ok || n.String() != "5" {
			t.Errorf("%s: a number did not keep its form: %#v", c.agent, in.ToolInput["timeout"])
		}
		b, err := s.Encode(&Output{Specific{Event: Event, Context: "added"}})
		if err != nil {
			t.Fatalf("%s: %v", c.agent, err)
		}
		var doc map[string]map[string]any
		if err := json.Unmarshal(b, &doc); err != nil || doc[c.wantKey]["additionalContext"] != "added" || doc[c.wantKey]["hookEventName"] != Event {
			t.Errorf("%s: encoded %s, %v", c.agent, b, err)
		}
		if _, err := s.Decode(strings.NewReader("not json")); err == nil {
			t.Errorf("%s: read what is not an event", c.agent)
		}
	}
	for _, a := range Agents() {
		if _, ok := ShapeFor(a); !ok {
			t.Errorf("Agents lists %q, which has no shape", a)
		}
	}
	if len(Agents()) != 2 {
		t.Errorf("agents: %v", Agents())
	}
}
