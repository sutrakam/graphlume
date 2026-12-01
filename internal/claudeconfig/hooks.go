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

// The PreToolUse hook GraphLume writes.
const (
	HookCommand = "graphlume hook pre-tool"
	HookMatcher = "Bash|Read|Grep"
	// HookTimeout is in seconds. The hook answers in milliseconds.
	HookTimeout = 5

	hooksKey = "hooks"
	preTool  = "PreToolUse"
)

// Hook is one PreToolUse command hook.
type Hook struct {
	Matcher string
	Command string
}

// Ours reports whether h runs GraphLume's hook: as written here, or by the
// binary's full path.
func (h Hook) Ours() bool {
	f := strings.Fields(h.Command)
	if len(f) < 3 || f[len(f)-2] != "hook" || f[len(f)-1] != "pre-tool" {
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

// PreToolHooks are the PreToolUse command hooks of a settings file.
func PreToolHooks(data []byte) ([]Hook, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	var s struct {
		Hooks map[string]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("not plain JSON (it may contain comments): %w", err)
	}
	raw, ok := s.Hooks[preTool]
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
		return nil, fmt.Errorf("hooks.%s: %w", preTool, err)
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

// SetHook returns data with GraphLume's PreToolUse hook added after every
// other; a file that already has it, in any form, comes back as it is.
func SetHook(data []byte) ([]byte, error) {
	have, err := PreToolHooks(data)
	if err != nil {
		return nil, err
	}
	for _, h := range have {
		if h.Ours() {
			return data, nil
		}
	}
	entry := fmt.Sprintf(`{"matcher": %q, "hooks": [{"type": "command", "command": %q, "timeout": %d}]}`, HookMatcher, HookCommand, HookTimeout)
	if len(bytes.TrimSpace(data)) == 0 {
		return []byte("{\n  \"hooks\": {\n    \"PreToolUse\": [\n      " + entry + "\n    ]\n  }\n}\n"), nil
	}
	hooks, ok, err := child(data, 0, len(data), hooksKey)
	if err != nil {
		return nil, err
	}
	if !ok {
		return insert(data, 0, len(data), `"hooks": {"PreToolUse": [`+entry+`]}`)
	}
	list, ok, err := child(data, hooks.value, hooks.end, preTool)
	if err != nil {
		return nil, err
	}
	if !ok {
		return insert(data, hooks.value, hooks.end, `"PreToolUse": [`+entry+`]`)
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

// RemoveHook returns data without GraphLume's PreToolUse hook. A group that
// held nothing else goes with it, and so do a list and a hooks key left empty.
func RemoveHook(data []byte) ([]byte, error) {
	for {
		have, err := PreToolHooks(data)
		if err != nil {
			return nil, err
		}
		ours := false
		for _, h := range have {
			ours = ours || h.Ours()
		}
		if !ours {
			return data, nil
		}
		if data, err = removeOneHook(data); err != nil {
			return nil, err
		}
	}
}

func removeOneHook(data []byte) ([]byte, error) {
	hooks, ok, err := child(data, 0, len(data), hooksKey)
	if err != nil || !ok {
		return nil, errors.Join(errors.New("no hooks"), err)
	}
	list, ok, err := child(data, hooks.value, hooks.end, preTool)
	if err != nil || !ok {
		return nil, errors.Join(errors.New("no PreToolUse"), err)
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
			if json.Unmarshal(data[inner.value+c.start:inner.value+c.end], &h) != nil || !(Hook{Command: h.Command}).Ours() {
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
				return cutNamed(data, hooks.value, events, preTool), nil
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
