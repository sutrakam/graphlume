package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

// claudeSettingsConstraints is testdata/claude_settings_constraints.json: the
// parts of Claude Code's settings schema init writes into, each with the
// file it was taken from.
type claudeSettingsConstraints struct {
	HookEvents struct {
		Names []string `json:"names"`
	} `json:"hook_events"`
	Matcher struct {
		RequiredFor []string `json:"required_for"`
	} `json:"matcher"`
	Entry struct {
		Keys          []string `json:"keys"`
		HooksMinItems int      `json:"hooks_min_items"`
	} `json:"entry"`
	CommandHook struct {
		Type     string   `json:"type"`
		Required []string `json:"required"`
		Allowed  []string `json:"allowed"`
	} `json:"command_hook"`
	Permissions struct {
		Lists []string `json:"lists"`
	} `json:"permissions"`
}

// checkClaudeSettings returns every way data breaks the constraints.
func checkClaudeSettings(c claudeSettingsConstraints, data []byte) []string {
	var bad []string
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(data, &doc); err != nil {
		return []string{"not a JSON object: " + err.Error()}
	}
	if raw, ok := doc["permissions"]; ok {
		var perms map[string]json.RawMessage
		if err := json.Unmarshal(raw, &perms); err != nil {
			bad = append(bad, "permissions is not an object")
		}
		for k, v := range perms {
			var list []string
			if slices.Contains(c.Permissions.Lists, k) && json.Unmarshal(v, &list) != nil {
				bad = append(bad, "permissions."+k+" is not a list of strings")
			}
		}
	}
	raw, ok := doc["hooks"]
	if !ok {
		return append(bad, "no hooks")
	}
	var events map[string][]map[string]json.RawMessage
	if err := json.Unmarshal(raw, &events); err != nil {
		return append(bad, "hooks is not an object of entry lists: "+err.Error())
	}
	for event, entries := range events {
		if !slices.Contains(c.HookEvents.Names, event) {
			// Another program's event: not ours to judge.
			continue
		}
		for _, e := range entries {
			for k := range e {
				if !slices.Contains(c.Entry.Keys, k) {
					bad = append(bad, event+": entry key "+k)
				}
			}
			if m, ok := e["matcher"]; ok {
				var s string
				if err := json.Unmarshal(m, &s); err != nil {
					bad = append(bad, event+": matcher is not a string")
				} else if _, err := regexp.Compile(s); err != nil {
					bad = append(bad, event+": matcher "+s+" is not a regular expression")
				}
			} else if slices.Contains(c.Matcher.RequiredFor, event) {
				bad = append(bad, event+": entry without a matcher")
			}
			var hooks []map[string]any
			if err := json.Unmarshal(e["hooks"], &hooks); err != nil || len(hooks) < c.Entry.HooksMinItems {
				bad = append(bad, event+": hooks is not a non-empty list")
				continue
			}
			for _, h := range hooks {
				if h["type"] != c.CommandHook.Type {
					continue
				}
				for _, k := range c.CommandHook.Required {
					if s, _ := h[k].(string); s == "" {
						bad = append(bad, event+": command hook without "+k)
					}
				}
				for k := range h {
					if !slices.Contains(c.CommandHook.Allowed, k) {
						bad = append(bad, event+": command hook key "+k)
					}
				}
				if t, ok := h["timeout"]; ok {
					if n, isNum := t.(float64); !isNum || n <= 0 {
						bad = append(bad, event+": timeout is not a positive number of seconds")
					}
				}
			}
		}
	}
	return bad
}

func loadClaudeSettingsConstraints(t *testing.T) claudeSettingsConstraints {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "claude_settings_constraints.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c claudeSettingsConstraints
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	if len(c.HookEvents.Names) == 0 || c.CommandHook.Type == "" {
		t.Fatal("the constraints fixture is empty")
	}
	return c
}

// TestInitClaudeSettingsMeetClaudeCodesSchema (audit 13): the
// .claude/settings.json `init --claude` writes, into an empty project and
// into one with settings of its own, meets the parts of Claude Code's settings
// schema the fixture holds.
func TestInitClaudeSettingsMeetClaudeCodesSchema(t *testing.T) {
	c := loadClaudeSettingsConstraints(t)
	for name, existing := range map[string]string{"none": "", "own": settingsFixtures["own-hooks"], "permissions": settingsFixtures["permissions"]} {
		t.Run(name, func(t *testing.T) {
			isolateHome(t)
			root := isolate(t)
			if existing != "" {
				writeFiles(t, root, map[string]string{".claude/settings.json": existing})
			}
			if out, err := run(t, root, "init", "--claude"); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			for _, b := range checkClaudeSettings(c, []byte(readText(t, filepath.Join(root, ".claude", "settings.json")))) {
				t.Error(b)
			}
		})
	}
}

// TestTheSchemaCheckCatchesBadSettings: the check is not vacuous.
func TestTheSchemaCheckCatchesBadSettings(t *testing.T) {
	c := loadClaudeSettingsConstraints(t)
	for _, s := range []string{
		`{"hooks": {"PreToolUse": [{"hooks": [{"type": "command", "command": "x"}]}]}}`,
		`{"hooks": {"PreToolUse": [{"matcher": "(", "hooks": [{"type": "command", "command": "x"}]}]}}`,
		`{"hooks": {"PostToolUse": [{"matcher": "Read", "hooks": []}]}}`,
		`{"hooks": {"PostToolUse": [{"matcher": "Read", "hooks": [{"type": "command", "command": ""}]}]}}`,
		`{"hooks": {"PostToolUse": [{"matcher": "Read", "hooks": [{"type": "command", "command": "x", "timeout": "5"}]}]}}`,
		`{"hooks": {"PostToolUse": [{"matcher": "Read", "hooks": [{"type": "command", "command": "x", "timeout_ms": 5}]}]}}`,
		`{"hooks": {"SessionStart": [{"hook": [{"type": "command", "command": "x"}]}]}}`,
		`{"permissions": {"allow": "Bash"}, "hooks": {}}`,
		`{"hooks": []}`,
	} {
		if len(checkClaudeSettings(c, []byte(s))) == 0 {
			t.Errorf("not caught: %s", s)
		}
	}
}
