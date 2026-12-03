package claudeconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// The hooks GraphLume writes.
const (
	HookCommand = "graphlume hook pre-tool"
	// HookMatcher includes Write for the interlock that stops a whole-file
	// overwrite after a Read the hook narrowed (hookrouter, read_rewrite).
	HookMatcher = "Bash|Read|Grep|Write"
	// PostHookCommand records what GraphLume answers named and what Reads
	// returned (graphlume hook post-tool).
	PostHookCommand = "graphlume hook post-tool"
	// PostHookMatcher is a regular expression, anchored because Claude Code
	// runs matchers unanchored: "Read" alone would also match mcp__x__ReadFile.
	PostHookMatcher = "^(Read|mcp__graphlume__.*)$"
	// HookTimeout is in seconds. The hook answers in milliseconds.
	HookTimeout = 5

	hooksKey = "hooks"
	preTool  = "PreToolUse"
	postTool = "PostToolUse"
)

// Hook is one PreToolUse command hook.
type Hook struct {
	Matcher string
	Command string
}

// Ours reports whether h runs GraphLume's PreToolUse hook: as written here,
// or by the binary's full path.
func (h Hook) Ours() bool { return h.runs("pre-tool") }

// OursPost reports whether h runs GraphLume's PostToolUse recorder.
func (h Hook) OursPost() bool { return h.runs("post-tool") }

func (h Hook) runs(sub string) bool {
	f := strings.Fields(h.Command)
	if len(f) < 3 || f[len(f)-2] != "hook" || f[len(f)-1] != sub {
		return false
	}
	first := strings.Trim(strings.Join(f[:len(f)-2], " "), `"'`)
	return strings.TrimSuffix(filepath.Base(filepath.ToSlash(first)), ".exe") == "graphlume"
}

// exactMatcher is a matcher Claude Code reads as a list of tool names; any
// other is a regular expression.
var exactMatcher = regexp.MustCompile(`^[A-Za-z0-9_\-, |]+$`)

// Covers reports whether h runs for tool.
func (h Hook) Covers(tool string) bool {
	if h.Matcher == "" || h.Matcher == "*" {
		return true
	}
	if exactMatcher.MatchString(h.Matcher) {
		for _, n := range strings.FieldsFunc(h.Matcher, func(r rune) bool { return r == '|' || r == ',' }) {
			if strings.TrimSpace(n) == tool {
				return true
			}
		}
		return false
	}
	re, err := regexp.Compile(h.Matcher)
	return err == nil && re.MatchString(tool)
}

// hooksOf are the command hooks of one event in a settings file.
func hooksOf(data []byte, event string) ([]Hook, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	var s struct {
		Hooks map[string]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("not plain JSON (it may contain comments): %w", err)
	}
	raw, ok := s.Hooks[event]
	if !ok {
		return nil, nil
	}
	var groups []struct {
		Matcher string `json:"matcher"`
		Hooks   []struct {
			Command string `json:"command"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &groups); err != nil {
		return nil, fmt.Errorf("hooks.%s: %w", event, err)
	}
	var out []Hook
	for _, g := range groups {
		for _, h := range g.Hooks {
			if h.Command != "" {
				out = append(out, Hook{Matcher: g.Matcher, Command: h.Command})
			}
		}
	}
	return out, nil
}

// PreToolHooks are the PreToolUse command hooks of a settings file.
func PreToolHooks(data []byte) ([]Hook, error) { return hooksOf(data, preTool) }

// PostToolHooks are the PostToolUse command hooks of a settings file.
func PostToolHooks(data []byte) ([]Hook, error) { return hooksOf(data, postTool) }

func hookEntry(matcher, command string) string {
	return fmt.Sprintf(`{"matcher": %q, "hooks": [{"type": "command", "command": %q, "timeout": %d}]}`, matcher, command, HookTimeout)
}

// SetHook returns data with GraphLume's PreToolUse hook added after every
// other. A file that already has one covering Write comes back as it is; one
// from before the Write interlock gains a second entry for Write alone.
func SetHook(data []byte) ([]byte, error) {
	have, err := PreToolHooks(data)
	if err != nil {
		return nil, err
	}
	ours, write := false, false
	for _, h := range have {
		if h.Ours() {
			ours = true
			write = write || h.Covers("Write")
		}
	}
	switch {
	case ours && write:
		return data, nil
	case ours:
		return addEntry(data, preTool, hookEntry("Write", HookCommand))
	}
	return addEntry(data, preTool, hookEntry(HookMatcher, HookCommand))
}

// SetPostHook returns data with GraphLume's PostToolUse recorder added after
// every other; a file that already has it comes back as it is.
func SetPostHook(data []byte) ([]byte, error) {
	have, err := PostToolHooks(data)
	if err != nil {
		return nil, err
	}
	for _, h := range have {
		if h.OursPost() {
			return data, nil
		}
	}
	return addEntry(data, postTool, hookEntry(PostHookMatcher, PostHookCommand))
}

// SetHooks is SetHook then SetPostHook: what `init --claude` writes.
func SetHooks(data []byte) ([]byte, error) {
	data, err := SetHook(data)
	if err != nil {
		return nil, err
	}
	return SetPostHook(data)
}

// addEntry appends entry to hooks.<event>, creating what is missing.
func addEntry(data []byte, event, entry string) ([]byte, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return []byte("{\n  \"hooks\": {\n    \"" + event + "\": [\n      " + entry + "\n    ]\n  }\n}\n"), nil
	}
	hooks, ok, err := child(data, 0, len(data), hooksKey)
	if err != nil {
		return nil, err
	}
	if !ok {
		return insert(data, 0, len(data), `"hooks": {"`+event+`": [`+entry+`]}`)
	}
	list, ok, err := child(data, hooks.value, hooks.end, event)
	if err != nil {
		return nil, err
	}
	if !ok {
		return insert(data, hooks.value, hooks.end, `"`+event+`": [`+entry+`]`)
	}
	items, open, err := elements(data[list.value:list.end])
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return splice(data, list.value+open, list.value+open, entry), nil
	}
	sep := string(data[list.value+open : list.value+items[0].start])
	if sep == "" {
		sep = " "
	}
	at := list.value + items[len(items)-1].end
	return splice(data, at, at, ","+sep+entry), nil
}

// RemoveHook returns data without GraphLume's hooks, PreToolUse and
// PostToolUse. A group that held nothing else goes with it, and so do a list
// and a hooks key left empty.
func RemoveHook(data []byte) ([]byte, error) {
	for _, ev := range []struct {
		name string
		list func([]byte) ([]Hook, error)
		ours func(Hook) bool
	}{{preTool, PreToolHooks, Hook.Ours}, {postTool, PostToolHooks, Hook.OursPost}} {
		for {
			have, err := ev.list(data)
			if err != nil {
				return nil, err
			}
			found := false
			for _, h := range have {
				found = found || ev.ours(h)
			}
			if !found {
				break
			}
			if data, err = removeOneHook(data, ev.name, ev.ours); err != nil {
				return nil, err
			}
		}
	}
	return data, nil
}

func removeOneHook(data []byte, event string, ours func(Hook) bool) ([]byte, error) {
	hooks, ok, err := child(data, 0, len(data), hooksKey)
	if err != nil || !ok {
		return nil, errors.Join(errors.New("no hooks"), err)
	}
	list, ok, err := child(data, hooks.value, hooks.end, event)
	if err != nil || !ok {
		return nil, errors.Join(errors.New("no "+event), err)
	}
	groups, _, err := elements(data[list.value:list.end])
	if err != nil {
		return nil, err
	}
	for gi, g := range groups {
		from, to := list.value+g.start, list.value+g.end
		inner, ok, err := child(data, from, to, hooksKey)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		cmds, _, err := elements(data[inner.value:inner.end])
		if err != nil {
			return nil, err
		}
		for ci, c := range cmds {
			var h struct {
				Command string `json:"command"`
			}
			if json.Unmarshal(data[inner.value+c.start:inner.value+c.end], &h) != nil || !ours(Hook{Command: h.Command}) {
				continue
			}
			switch {
			case len(cmds) > 1:
				return cut(data, inner.value, cmds, ci), nil
			case len(groups) > 1:
				return cut(data, list.value, groups, gi), nil
			}
			events, _, err := members(data[hooks.value:hooks.end])
			if err != nil {
				return nil, err
			}
			if len(events) > 1 {
				return cutNamed(data, hooks.value, events, event), nil
			}
			top, _, err := members(data)
			if err != nil {
				return nil, err
			}
			return cutNamed(data, 0, top, hooksKey), nil
		}
	}
	return nil, errors.New("the hook was not found where it was read")
}

// cut removes ms[i], with the comma that goes with it.
func cut(data []byte, base int, ms []member, i int) []byte {
	switch {
	case len(ms) == 1:
		return splice(data, base+ms[0].start, base+ms[0].end, "")
	case i == 0:
		return splice(data, base+ms[0].start, base+ms[1].start, "")
	}
	return splice(data, base+ms[i-1].end, base+ms[i].end, "")
}

func cutNamed(data []byte, base int, ms []member, name string) []byte {
	for i, m := range ms {
		if m.name == name {
			return cut(data, base, ms, i)
		}
	}
	return data
}

// child locates a member of the object at data[from:to], by offsets in data.
func child(data []byte, from, to int, name string) (member, bool, error) {
	ms, _, err := members(data[from:to])
	if err != nil {
		return member{}, false, fmt.Errorf("%q: %w", name, err)
	}
	at := -1
	for i, m := range ms {
		if m.name == name {
			if at >= 0 {
				return member{}, false, fmt.Errorf("%q appears twice", name)
			}
			at = i
		}
	}
	if at < 0 {
		return member{}, false, nil
	}
	m := ms[at]
	m.start, m.end, m.value = m.start+from, m.end+from, m.value+from
	return m, true, nil
}

// insert adds a member at the end of the object at data[from:to], set apart
// as the object's own members are.
func insert(data []byte, from, to int, entry string) ([]byte, error) {
	ms, open, err := members(data[from:to])
	if err != nil {
		return nil, err
	}
	if len(ms) == 0 {
		return splice(data, from+open, from+open, entry), nil
	}
	sep := string(data[from+open : from+ms[0].start])
	if sep == "" {
		sep = " "
	}
	at := from + ms[len(ms)-1].end
	return splice(data, at, at, ","+sep+entry), nil
}

// elements locates the elements of a JSON array.
func elements(data []byte) ([]member, int, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, 0, err
	}
	if tok != json.Delim('[') {
		return nil, 0, errors.New("not a JSON array")
	}
	open := int(dec.InputOffset())
	var out []member
	for dec.More() {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, 0, err
		}
		end := int(dec.InputOffset())
		out = append(out, member{start: end - len(raw), end: end, value: end - len(raw)})
	}
	return out, open, nil
}
