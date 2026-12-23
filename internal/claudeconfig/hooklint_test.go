package claudeconfig

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

var (
	lintNetwork = regexp.MustCompile(`(^|[\s;&|(])(curl|wget|nc|ncat|ssh|scp|ftp|telnet)(\s|$)`)
	lintGitAdd  = regexp.MustCompile(`git\s+add\s+(-A|--all|\.)(\s|$)`)
)

// lintShell returns the problems in one generated shell text: an unquoted
// variable expansion, a blanket git add, or a network call.
func lintShell(text string) []string {
	var bad []string
	if lintGitAdd.MatchString(text) {
		bad = append(bad, "git add -A")
	}
	if lintNetwork.MatchString(text) {
		bad = append(bad, "network call")
	}
	if v := unquotedVar(text); v != "" {
		bad = append(bad, "unquoted variable "+v)
	}
	return bad
}

// unquotedVar is the first $name, ${name} or $(...) outside any quotes.
func unquotedVar(s string) string {
	var in rune
	for i, r := range s {
		switch {
		case in == '\'':
			if r == '\'' {
				in = 0
			}
		case in == '"':
			if r == '"' {
				in = 0
			}
		case r == '\'' || r == '"':
			in = r
		case r == '$' && i+1 < len(s) && (s[i+1] == '{' || s[i+1] == '(' || s[i+1] == '_' ||
			s[i+1] >= 'a' && s[i+1] <= 'z' || s[i+1] >= 'A' && s[i+1] <= 'Z' || s[i+1] >= '0' && s[i+1] <= '9'):
			end := min(len(s), i+12)
			return s[i:end]
		}
	}
	return ""
}

// generatedSettings is every settings file shape init can write.
func generatedSettings(t *testing.T) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for name, set := range map[string]func([]byte) ([]byte, error){
		"SetHooks": SetHooks, "SetHooksMCP": SetHooksMCP,
	} {
		b, err := set([]byte("{}"))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out[name] = b
	}
	return out
}

func TestGeneratedHooksLint(t *testing.T) {
	for name, data := range generatedSettings(t) {
		var doc struct {
			Hooks map[string][]struct {
				Hooks []struct {
					Type    string `json:"type"`
					Command string `json:"command"`
					Timeout int    `json:"timeout"`
				} `json:"hooks"`
			} `json:"hooks"`
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for event, entries := range doc.Hooks {
			for _, e := range entries {
				for _, h := range e.Hooks {
					if h.Timeout <= 0 {
						t.Errorf("%s %s: hook %q has no deadline", name, event, h.Command)
					}
					if h.Type == "command" {
						if bad := lintShell(h.Command); len(bad) > 0 {
							t.Errorf("%s %s: %q: %s", name, event, h.Command, strings.Join(bad, ", "))
						}
					}
				}
			}
		}
	}
}

func TestHookLintCatchesBadText(t *testing.T) {
	for _, s := range []string{`rm $f`, `git add -A`, `git add .`, `curl http://x`, `echo "ok" && wget x`} {
		if len(lintShell(s)) == 0 {
			t.Errorf("lint missed %q", s)
		}
	}
	for _, s := range []string{`graphlume hook pre-tool`, `x --project "$(git rev-parse --show-toplevel)"`, `echo '$HOME'`} {
		if bad := lintShell(s); len(bad) > 0 {
			t.Errorf("lint flagged %q: %v", s, bad)
		}
	}
}
