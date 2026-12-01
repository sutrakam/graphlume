package hookrouter

import (
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/claudeconfig"
)

// Rules are the permission rules Claude Code has for Bash, from every settings
// file this package can see. It cannot see rules given on the command line or
// for the session.
type Rules struct {
	Allow, Ask, Deny []string
	// Unsandboxed are the commands that run outside the sandbox.
	Unsandboxed []string
	// Unreadable is set when a settings file exists and could not be read: what
	// it denies is then unknown.
	Unreadable bool
}

// SettingsFiles are the files Claude Code can read permission rules from.
// configs are its configuration directories and roots the folders it may take
// for its project: a rule found in one it does not read only keeps a command
// from being wrapped, and one missed could be gone around.
func SettingsFiles(configs, roots []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, c := range configs {
		if c != "" {
			add(filepath.Join(c, "settings.json"))
			add(filepath.Join(c, "remote-settings.json")) // server-managed
		}
	}
	for _, r := range roots {
		if r != "" {
			add(filepath.Join(r, ".claude", "settings.json"))
			add(filepath.Join(r, ".claude", "settings.local.json"))
		}
	}
	managed := "/etc/claude-code"
	switch runtime.GOOS {
	case "darwin":
		managed = "/Library/Application Support/ClaudeCode"
	case "windows":
		managed = `C:\Program Files\ClaudeCode`
	}
	out = append(out, filepath.Join(managed, "managed-settings.json"))
	extra, _ := filepath.Glob(filepath.Join(managed, "managed-settings.d", "*.json"))
	return append(out, extra...)
}

// managedElsewhere reports a source of managed settings this package does not
// read: preferences an administrator's MDM or registry policy installs. What
// it denies is unknown, so no command is wrapped where there is one.
func managedElsewhere() bool {
	if runtime.GOOS == "darwin" {
		m, _ := filepath.Glob("/Library/Managed Preferences/com.anthropic.claudecode.plist")
		u, _ := filepath.Glob("/Library/Managed Preferences/*/com.anthropic.claudecode.plist")
		if len(m)+len(u) > 0 {
			return true
		}
	}
	return registryPolicy()
}

// SystemRules is LoadRules, and knows of the sources that are not files.
func SystemRules(files []string) Rules {
	r := LoadRules(files)
	if managedElsewhere() {
		r.Unreadable = true
	}
	return r
}

// LoadRules reads the Bash rules in files. A missing file has none.
func LoadRules(files []string) Rules {
	var out Rules
	for _, path := range files {
		data, err := claudeconfig.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		var s struct {
			Permissions struct {
				Allow, Ask, Deny []string
			} `json:"permissions"`
			Sandbox struct {
				Excluded []string `json:"excludedCommands"`
			} `json:"sandbox"`
		}
		if err != nil || json.Unmarshal(data, &s) != nil {
			out.Unreadable = true
			continue
		}
		out.Allow = append(out.Allow, bashRules(s.Permissions.Allow)...)
		out.Ask = append(out.Ask, bashRules(s.Permissions.Ask)...)
		out.Deny = append(out.Deny, bashRules(s.Permissions.Deny)...)
		out.Unsandboxed = append(out.Unsandboxed, s.Sandbox.Excluded...)
	}
	return out
}

// CoversWrapper reports an allow rule that covers the wrapper whatever it runs,
// and is not one that allows every command anyway.
func (r Rules) CoversWrapper() bool {
	const some, any = "graphlume hook wrap -- zz-no-such-command", "zz-no-such-command"
	return anyMatch(r.Allow, some) && !anyMatch(r.Allow, any)
}

// bashRules keeps the Bash rules, as the pattern inside Bash(...). A bare
// "Bash" is every command.
func bashRules(rules []string) []string {
	var out []string
	for _, r := range rules {
		r = strings.TrimSpace(r)
		if r == "Bash" || r == "*" {
			out = append(out, "*")
		} else if p, ok := strings.CutPrefix(r, "Bash("); ok {
			out = append(out, strings.TrimSuffix(p, ")"))
		}
	}
	return out
}

// matchRule reports whether a rule's pattern covers a command, as Claude Code
// reads it: * is any text, a trailing " *" (or ":*") also covers the command
// with nothing after it.
func matchRule(pattern, command string) bool {
	if p, ok := strings.CutSuffix(pattern, ":*"); ok {
		pattern = p + " *"
	}
	if p, ok := strings.CutSuffix(pattern, " *"); ok && glob(p, command) {
		return true
	}
	return glob(pattern, command)
}

// glob matches * against any text, spaces included.
func glob(pattern, s string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == s
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	for _, p := range parts[1 : len(parts)-1] {
		i := strings.Index(s, p)
		if i < 0 {
			return false
		}
		s = s[i+len(p):]
	}
	return strings.HasSuffix(s, parts[len(parts)-1])
}

func anyMatch(patterns []string, commands ...string) bool {
	for _, p := range patterns {
		for _, c := range commands {
			if c != "" && matchRule(p, c) {
				return true
			}
		}
	}
	return false
}

// permits reports whether running wrapped in place of c leaves the user's
// rules meaning what they meant.
//
// Claude Code matches its rules against the rewritten command. So a deny or
// ask rule written for the original would not be found; an allow rule for
// graphlume would cover any command wrapped in it; and one for the original
// would not cover the wrapped one, adding a prompt the user had answered. In
// each case the command is left alone and the rule decides. A user who allows
// a command and wants it wrapped allows both forms.
//
// Modes: auto mode reviews the command Claude sent and can refuse one a hook
// changed, plan mode judges a command by what it is, and dontAsk refuses what
// no rule allows.
func (r Rules) permits(mode string, c command, wrapped string) bool {
	if r.Unreadable {
		return false
	}
	switch mode {
	case "auto", "plan":
		return false
	}
	full := strings.TrimSpace(c.env + " " + c.body)
	if anyMatch(r.Deny, c.body, full, c.cd, wrapped) || anyMatch(r.Ask, c.body, full, c.cd) {
		return false
	}
	// Loosely too: a rule may name a program this command runs further in
	// (Bash(*push*)), and a deny rule is never worth guessing about.
	plain := strings.Join(c.args, " ")
	if anyMatch(r.Deny, plain) || anyMatch(r.Ask, plain) {
		return false
	}
	if anyMatch(r.Unsandboxed, wrapped) != anyMatch(r.Unsandboxed, c.body, full) {
		return false
	}
	// Claude Code matches a command without its redirections.
	bare := func(s string) string { return strings.TrimRight(strings.TrimSuffix(s, "2>&1"), " \t") }
	before, after := anyMatch(r.Allow, bare(c.body), bare(full)), anyMatch(r.Allow, bare(wrapped))
	if mode == "dontAsk" && !after {
		return false
	}
	return before == after
}
