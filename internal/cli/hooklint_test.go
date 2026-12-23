package cli

import (
	"regexp"
	"testing"
)

// TestGeneratedGitHookLint: the Git hook script and the guidance text init
// writes never run a blanket git add, make a network call, or expand an
// unquoted variable.
func TestGeneratedGitHookLint(t *testing.T) {
	gitAdd := regexp.MustCompile(`git\s+add\s+(-A|--all|\.)(\s|$)`)
	network := regexp.MustCompile(`(^|[\s;&|(])(curl|wget|nc|ssh|scp)\s`)
	unquoted := regexp.MustCompile(`(^|[^"'])\$[A-Za-z0-9_{(]`)
	texts := map[string]string{"guidance": agentGuidance}
	for _, n := range managedHookNames {
		texts[n] = hookBody("/usr/bin/graphlume", n)
	}
	for name, text := range texts {
		if gitAdd.MatchString(text) || network.MatchString(text) {
			t.Errorf("%s: blanket git add or network call", name)
		}
		if name == "guidance" {
			continue
		}
		for _, line := range regexp.MustCompile(`\n`).Split(text, -1) {
			// every expansion in a hook line sits inside double quotes
			stripped := regexp.MustCompile(`"[^"]*"`).ReplaceAllString(line, `""`)
			if unquoted.MatchString(stripped) && !regexp.MustCompile(`^\s*#`).MatchString(line) {
				t.Errorf("%s: unquoted variable in %q", name, line)
			}
		}
	}
}
