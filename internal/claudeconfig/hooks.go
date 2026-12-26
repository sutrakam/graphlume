package claudeconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/sutrakam/graphlume/internal/binname"
)

// The hooks GraphLume writes.
const (
	HookCommand = "graphlume hook pre-tool"
	// HookMatcher includes Glob for the enrich mode (hook_mode) and Write for the interlock that stops a whole-file
	// overwrite after a Read the hook narrowed (hookrouter, read_rewrite).
	HookMatcher = "Bash|Read|Grep|Glob|Write"
	// PostHookCommand records what GraphLume answers named and what Reads
	// returned, and names the callers an edit may have broken (graphlume hook
	// post-tool).
	PostHookCommand = "graphlume hook post-tool"
	// PostHookMatcher is a regular expression, anchored because Claude Code
	// runs matchers unanchored: "Read" alone would also match mcp__x__ReadFile.
	PostHookMatcher = "^(Bash|Read|Edit|Write|MultiEdit|mcp__graphlume__.*)$"
	// PostEditMatcher is the entry an install from before the edit check
	// gains for the edit tools alone.
	PostEditMatcher = "^(Edit|Write|MultiEdit)$"
	// PostBashMatcher is the entry an install from before repeated shell
	// output was left out gains.
	PostBashMatcher = "^Bash$"
	// FreshnessHookCommand is the SessionStart hook, and the PostToolUse hook
	// after a Bash git commit, merge or rebase, that add a line when the index
	// is behind HEAD or has diverged from it. They never index.
	FreshnessHookCommand = "graphlume hook freshness"
	// FreshnessHookMatcher is anchored for the reason PostHookMatcher is.
	FreshnessHookMatcher = "^Bash$"
	// CallerHookCommand tells the server which calls a helper agent makes
	// (graphlume hook caller): the call itself does not say.
	CallerHookCommand = "graphlume hook caller"
	// CallerHookMatcher is anchored for the reason PostHookMatcher is.
	CallerHookMatcher = "^mcp__graphlume__.*$"
	// HookMCPServer and HookMCPTool are what the mcp_tool form of the hook
	// calls: the server init registers, and the tool serve adds for it.
	HookMCPServer = "graphlume"
	HookMCPTool   = "hook_pre_tool"
	// HookTimeout is in seconds. The hook answers in milliseconds.
	HookTimeout = 5

	hooksKey     = "hooks"
	preTool      = "PreToolUse"
	postTool     = "PostToolUse"
	sessionStart = "SessionStart"
)

// Hook is one PreToolUse hook: a command, or an mcp_tool call to GraphLume's
// hook_pre_tool.
type Hook struct {
	Matcher string
	Command string
	MCP     bool // an mcp_tool hook calling HookMCPServer's HookMCPTool
}

// Ours reports whether h runs GraphLume's PreToolUse hook: as written here,
// or by the binary's full path.
func (h Hook) Ours() bool { return h.MCP || h.runs("pre-tool") }

// OursPost reports whether h runs GraphLume's PostToolUse recorder.
func (h Hook) OursPost() bool { return h.runs("post-tool") }

// OursSession reports whether h is the SessionStart hook `setup --hooks`
// writes: graphlume (or its gl link), by name or full path, ending in "agent --guidance".
func (h Hook) OursSession() bool {
	f := strings.Fields(h.Command)
	if len(f) < 3 || f[len(f)-2] != "agent" || f[len(f)-1] != "--guidance" {
		return false
	}
	first := strings.Trim(f[0], `"'`)
	return binname.IsOurs(filepath.Base(filepath.ToSlash(first)))
}

// OursFreshness reports whether h runs GraphLume's freshness hook, as a
// SessionStart or PostToolUse entry.
func (h Hook) OursFreshness() bool { return h.runs("freshness") }

// OursCaller reports whether h runs GraphLume's caller hook.
func (h Hook) OursCaller() bool { return h.runs("caller") }

func (h Hook) runs(sub string) bool {
	f := strings.Fields(h.Command)
	if len(f) < 3 || f[len(f)-2] != "hook" || f[len(f)-1] != sub {
		return false
	}
	first := strings.Trim(strings.Join(f[:len(f)-2], " "), `"'`)
	return binname.IsOurs(filepath.Base(filepath.ToSlash(first)))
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

// hookJSON is the part of a hook entry this package reads.
type hookJSON struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Server  string `json:"server"`
	Tool    string `json:"tool"`
}

// isMCP reports whether the entry is the mcp_tool form of GraphLume's hook.
func (h hookJSON) isMCP() bool {
	return h.Type == "mcp_tool" && h.Server == HookMCPServer && h.Tool == HookMCPTool
}

// asHook is the entry as the predicates see it.
func (h hookJSON) asHook() Hook { return Hook{Command: h.Command, MCP: h.isMCP()} }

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
		Matcher string     `json:"matcher"`
		Hooks   []hookJSON `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &groups); err != nil {
		return nil, fmt.Errorf("hooks.%s: %w", event, err)
	}
	var out []Hook
	for _, g := range groups {
		for _, h := range g.Hooks {
			switch {
			case h.isMCP():
				out = append(out, Hook{Matcher: g.Matcher, MCP: true})
			case h.Command != "":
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

// SessionStartHooks are the SessionStart command hooks of a settings file.
func SessionStartHooks(data []byte) ([]Hook, error) { return hooksOf(data, sessionStart) }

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
		if h.MCP {
			// Never both forms: every call would be answered twice.
			if data, err = removeOurs(data, preTool, PreToolHooks, Hook.Ours); err != nil {
				return nil, err
			}
			return SetHook(data)
		}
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

// SetHookFor returns data with GraphLume's PreToolUse command hook for the
// tools matcher names, for a client whose hook payload is Claude Code's (Factory
// Droid). A file that already has one comes back as it is.
func SetHookFor(matcher string) func([]byte) ([]byte, error) {
	return func(data []byte) ([]byte, error) {
		have, err := PreToolHooks(data)
		if err != nil {
			return nil, err
		}
		for _, h := range have {
			if h.Ours() {
				return data, nil
			}
		}
		return addEntry(data, preTool, hookEntry(matcher, HookCommand))
	}
}

// HookMCPKeys marks an mcp_tool entry that passes every key of a Bash, Read
// and Grep input the router reads or must hand back. An entry without it (an
// earlier install) passes only part of a Bash input, so the server rewrites no
// command for it: Claude Code replaces the whole input with the one returned.
const HookMCPKeys = "2"

// hookMCPEntry is the mcp_tool form: each field the router reads, by ${path}
// substitution from the hook input.
func hookMCPEntry() string {
	return fmt.Sprintf(`{"matcher": %q, "hooks": [{"type": "mcp_tool", "server": %q, "tool": %q, "input": {`+
		`"tool_name": "${tool_name}", "cwd": "${cwd}", "session_id": "${session_id}", "agent_id": "${agent_id}", `+
		`"file_path": "${tool_input.file_path}", "pattern": "${tool_input.pattern}", "path": "${tool_input.path}", `+
		`"command": "${tool_input.command}", "offset": "${tool_input.offset}", "limit": "${tool_input.limit}", `+
		`"pages": "${tool_input.pages}", "glob": "${tool_input.glob}", "type": "${tool_input.type}", `+
		`"output_mode": "${tool_input.output_mode}", "multiline": "${tool_input.multiline}", `+
		`"description": "${tool_input.description}", "timeout": "${tool_input.timeout}", `+
		`"run_in_background": "${tool_input.run_in_background}", `+
		`"dangerouslyDisableSandbox": "${tool_input.dangerouslyDisableSandbox}", "keys": %q}, `+
		`"timeout": %d}]}`, HookMatcher, HookMCPServer, HookMCPTool, HookMCPKeys, HookTimeout)
}

// SetHookMCP returns data with GraphLume's PreToolUse hook in its mcp_tool
// form and without the command form: never both, or every call would be
// answered twice. The PostToolUse recorder is not touched.
func SetHookMCP(data []byte) ([]byte, error) {
	have, err := PreToolHooks(data)
	if err != nil {
		return nil, err
	}
	for _, h := range have {
		if h.MCP {
			return data, nil
		}
	}
	data, err = removeOurs(data, preTool, PreToolHooks, Hook.Ours)
	if err != nil {
		return nil, err
	}
	return addEntry(data, preTool, hookMCPEntry())
}

// SetCallerHook returns data with the caller hook added to PreToolUse; a file
// that already has it comes back as it is.
func SetCallerHook(data []byte) ([]byte, error) {
	have, err := PreToolHooks(data)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(have, Hook.OursCaller) {
		return data, nil
	}
	return addEntry(data, preTool, hookEntry(CallerHookMatcher, CallerHookCommand))
}

// SetHooksMCP is SetHookMCP and the three command hooks: what `init --claude --hook=mcp`
// writes.
func SetHooksMCP(data []byte) ([]byte, error) {
	data, err := SetHookMCP(data)
	if err != nil {
		return nil, err
	}
	if data, err = SetPostHook(data); err != nil {
		return nil, err
	}
	if data, err = SetFreshnessHook(data); err != nil {
		return nil, err
	}
	return SetCallerHook(data)
}

// SetPostHook returns data with GraphLume's PostToolUse recorder added after
// every other. A file that already has one covering Edit and Bash comes back
// as it is; an older one gains an entry for the tools it lacks, so nothing of
// the user's is rewritten.
func SetPostHook(data []byte) ([]byte, error) {
	have, err := PostToolHooks(data)
	if err != nil {
		return nil, err
	}
	ours, edit, bash := false, false, false
	for _, h := range have {
		if h.OursPost() {
			ours = true
			edit = edit || h.Covers("Edit")
			bash = bash || h.Covers("Bash")
		}
	}
	if !ours {
		return addEntry(data, postTool, hookEntry(PostHookMatcher, PostHookCommand))
	}
	if !edit {
		if data, err = addEntry(data, postTool, hookEntry(PostEditMatcher, PostHookCommand)); err != nil {
			return nil, err
		}
	}
	if !bash {
		return addEntry(data, postTool, hookEntry(PostBashMatcher, PostHookCommand))
	}
	return data, nil
}

// SetFreshnessHook returns data with the freshness hook added to SessionStart
// and, for Bash, to PostToolUse; an event that already has it is left as it is.
func SetFreshnessHook(data []byte) ([]byte, error) {
	starts, err := SessionStartHooks(data)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(starts, Hook.OursFreshness) {
		entry := fmt.Sprintf(`{"hooks": [{"type": "command", "command": %q, "timeout": %d}]}`, FreshnessHookCommand, HookTimeout)
		if data, err = addEntry(data, sessionStart, entry); err != nil {
			return nil, err
		}
	}
	posts, err := PostToolHooks(data)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(posts, Hook.OursFreshness) {
		return data, nil
	}
	return addEntry(data, postTool, hookEntry(FreshnessHookMatcher, FreshnessHookCommand))
}

// SetHooks is SetHook, SetPostHook, SetFreshnessHook and SetCallerHook: what `init --claude`
// writes.
func SetHooks(data []byte) ([]byte, error) {
	data, err := SetHook(data)
	if err != nil {
		return nil, err
	}
	if data, err = SetPostHook(data); err != nil {
		return nil, err
	}
	if data, err = SetFreshnessHook(data); err != nil {
		return nil, err
	}
	return SetCallerHook(data)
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

// RemoveHook returns data without GraphLume's hooks: PreToolUse, PostToolUse
// and the SessionStart hook `setup --hooks` writes, which left behind would
// run a removed graphlume at every session start. A group that held nothing
// else goes with it, and so do a list and a hooks key left empty.
func RemoveHook(data []byte) ([]byte, error) {
	data, err := removeOurs(data, preTool, PreToolHooks, Hook.Ours)
	if err != nil {
		return nil, err
	}
	if data, err = removeOurs(data, preTool, PreToolHooks, Hook.OursCaller); err != nil {
		return nil, err
	}
	if data, err = removeOurs(data, postTool, PostToolHooks, Hook.OursPost); err != nil {
		return nil, err
	}
	if data, err = removeOurs(data, postTool, PostToolHooks, Hook.OursFreshness); err != nil {
		return nil, err
	}
	if data, err = removeOurs(data, sessionStart, SessionStartHooks, Hook.OursFreshness); err != nil {
		return nil, err
	}
	return removeOurs(data, sessionStart, SessionStartHooks, Hook.OursSession)
}

// removeOurs removes every hook of event for which ours holds.
func removeOurs(data []byte, event string, list func([]byte) ([]Hook, error), ours func(Hook) bool) ([]byte, error) {
	for {
		have, err := list(data)
		if err != nil {
			return nil, err
		}
		found := false
		for _, h := range have {
			found = found || ours(h)
		}
		if !found {
			return data, nil
		}
		if data, err = removeOneHook(data, event, ours); err != nil {
			return nil, err
		}
	}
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
			var h hookJSON
			if json.Unmarshal(data[inner.value+c.start:inner.value+c.end], &h) != nil || !ours(h.asHook()) {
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
