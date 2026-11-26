package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	devctx "github.com/satyendrakumarsingh/graphlume/internal/context"
)

// groundingDecision runs `prompt --json` and reports whether grounding was
// attempted. With no index built, an attempt ends in index_unavailable and a
// refusal in disabled, so the decision is observable without an index.
func groundingDecision(t *testing.T, root string, args ...string) bool {
	t.Helper()
	out, err := run(t, root, append([]string{"--json", "prompt"}, append(args, "fix the payment callback")...)...)
	if err != nil {
		t.Fatalf("prompt %v: %v\n%s", args, err, out)
	}
	var spec devctx.PromptSpec
	if err := json.Unmarshal([]byte(out), &spec); err != nil {
		t.Fatalf("prompt --json is not JSON: %v\n%s", err, out)
	}
	switch spec.Reason {
	case "disabled":
		return false
	case "index_unavailable":
		return true
	}
	t.Fatalf("unexpected reason %q:\n%s", spec.Reason, out)
	return false
}

// writeUserGrounding writes a user config that sets prompt_grounding.enabled,
// or none at all when enabled is nil.
func writeUserGrounding(t *testing.T, enabled *bool) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	if enabled == nil {
		return
	}
	body := "prompt_grounding:\n  enabled: false\n"
	if *enabled {
		body = "prompt_grounding:\n  enabled: true\n"
	}
	if err := os.WriteFile(filepath.Join(home, "config.yml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestGroundingEnvBeatsFlagAndConfig is the precedence table: environment,
// then flag, then user config, then the default (off). Each row sets the
// sources it names and leaves the others unset.
func TestGroundingEnvBeatsFlagAndConfig(t *testing.T) {
	on, off := true, false
	cases := []struct {
		name   string
		env    string // "" leaves GRAPHLUME_PROMPT_GROUNDING unset
		flag   string // "", "--ground" or "--no-ground"
		config *bool  // nil writes no user config at all
		want   bool
	}{
		{name: "default is off", want: false},
		{name: "config on", config: &on, want: true},
		{name: "config off", config: &off, want: false},
		{name: "flag on beats config off", flag: "--ground", config: &off, want: true},
		{name: "flag off beats config on", flag: "--no-ground", config: &on, want: false},
		{name: "flag on with no config", flag: "--ground", want: true},
		{name: "env on with no user config file", env: "1", want: true},
		{name: "env off with no user config file", env: "0", want: false},
		{name: "env on beats config off", env: "true", config: &off, want: true},
		{name: "env off beats config on", env: "off", config: &on, want: false},
		{name: "env on beats flag off", env: "yes", flag: "--no-ground", config: &off, want: true},
		{name: "env off beats flag on", env: "no", flag: "--ground", config: &on, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writeUserGrounding(t, tc.config)
			t.Setenv("GRAPHLUME_PROMPT_GROUNDING", tc.env)
			root := t.TempDir()
			var args []string
			if tc.flag != "" {
				args = append(args, tc.flag)
			}
			if got := groundingDecision(t, root, args...); got != tc.want {
				t.Errorf("grounding attempted = %v, want %v", got, tc.want)
			}
		})
	}
}

// A value that is neither a yes nor a no is refused, not ignored, by the
// command that grounds. Every other command still runs: a typo in this
// opt-in switch made status, index and serve fail too.
func TestGroundingEnvRejectsAnUnknownValue(t *testing.T) {
	writeUserGrounding(t, nil)
	t.Setenv("GRAPHLUME_PROMPT_GROUNDING", "sometimes")
	root := t.TempDir()
	out, err := run(t, root, "--json", "prompt", "fix it")
	if err == nil {
		t.Fatalf("GRAPHLUME_PROMPT_GROUNDING=sometimes was accepted:\n%s", out)
	}
	if !strings.Contains(out+err.Error(), "GRAPHLUME_PROMPT_GROUNDING") {
		t.Fatalf("the refusal does not name the variable: %v\n%s", err, out)
	}
	for _, args := range [][]string{{"init"}, {"status"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v failed over a grounding typo: %v\n%s", args, err, out)
		}
	}
}

func TestGroundAndNoGroundContradict(t *testing.T) {
	writeUserGrounding(t, nil)
	t.Setenv("GRAPHLUME_PROMPT_GROUNDING", "")
	if out, err := run(t, t.TempDir(), "prompt", "--ground", "--no-ground", "fix it"); err == nil {
		t.Fatalf("--ground with --no-ground was accepted:\n%s", out)
	}
}

// --ground outranks a user config whose mode is off, not only its enabled.
func TestGroundFlagOverridesAnOffMode(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", home)
	t.Setenv("GRAPHLUME_PROMPT_GROUNDING", "")
	body := "prompt_grounding:\n  enabled: false\n  mode: \"off\"\n"
	if err := os.WriteFile(filepath.Join(home, "config.yml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if !groundingDecision(t, t.TempDir(), "--ground") {
		t.Error("--ground did not ground with mode: off in the user config")
	}
}

func TestPromptTimeoutFlagIsBounded(t *testing.T) {
	writeUserGrounding(t, nil)
	t.Setenv("GRAPHLUME_PROMPT_GROUNDING", "")
	for _, ms := range []string{"-5", "10", "60000"} {
		if out, err := run(t, t.TempDir(), "prompt", "--timeout-ms", ms, "fix it"); err == nil {
			t.Errorf("--timeout-ms %s was accepted:\n%s", ms, out)
		}
	}
}
