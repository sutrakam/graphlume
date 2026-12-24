package claudeconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

const entry = `{"matcher": "Bash|Read|Grep|Glob|Write", "hooks": [{"type": "command", "command": "graphlume hook pre-tool", "timeout": 5}]}`

const others = `{
  "permissions": {"allow": ["Bash(ls:*)"]},
  "hooks": {
    "PostToolUse": [{"matcher": "Write", "hooks": [{"type": "command", "command": "fmt.sh"}]}],
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [{"type": "command", "command": "guard.sh", "timeout": 1e1}]
      }
    ]
  },
  "big": 12345678901234567890
}
`

func TestSetHookKeepsEveryOtherByte(t *testing.T) {
	for in, want := range map[string]string{
		"":                               "{\n  \"hooks\": {\n    \"PreToolUse\": [\n      " + entry + "\n    ]\n  }\n}\n",
		"{}":                             `{"hooks": {"PreToolUse": [` + entry + `]}}`,
		`{"a":1}`:                        `{"a":1, "hooks": {"PreToolUse": [` + entry + `]}}`,
		"{\n  \"a\": 1\n}\n":             "{\n  \"a\": 1,\n  \"hooks\": {\"PreToolUse\": [" + entry + "]}\n}\n",
		`{"hooks":{}}`:                   `{"hooks":{"PreToolUse": [` + entry + `]}}`,
		`{"hooks":{"PreToolUse":[]}}`:    `{"hooks":{"PreToolUse":[` + entry + `]}}`,
		`{"hooks": {"Stop": []}, "z":0}`: `{"hooks": {"Stop": [], "PreToolUse": [` + entry + `]}, "z":0}`,
		others:                           strings.Replace(others, "      }\n    ]\n", "      },\n      "+entry+"\n    ]\n", 1),
	} {
		got, err := SetHook([]byte(in))
		if err != nil || string(got) != want {
			t.Errorf("%q: %v\n got  %s\n want %s", in, err, got, want)
			continue
		}
		if !json.Valid(got) {
			t.Errorf("not JSON: %s", got)
		}
		again, err := SetHook(got)
		if err != nil || string(again) != string(got) {
			t.Errorf("a second time changed it: %v %s", err, again)
		}
		back, err := RemoveHook(got)
		if err != nil {
			t.Errorf("remove: %v", err)
			continue
		}
		var a, b any
		if in == "" {
			in = "{}"
		}
		_ = json.Unmarshal([]byte(in), &a)
		if err := json.Unmarshal(back, &b); err != nil {
			t.Errorf("removed: %v %s", err, back)
		}
		if in == others && string(back) != others {
			t.Errorf("removing it did not give back the file: %s", back)
		}
		if h, err := PreToolHooks(back); err != nil || len(h) > 0 && h[len(h)-1].Ours() {
			t.Errorf("still there: %+v %v", h, err)
		}
		if strings.Contains(in, "Stop") && !reflect.DeepEqual(a, b) {
			t.Errorf("%s became %s", in, back)
		}
	}
}

func TestRemoveHookLeavesItsNeighbours(t *testing.T) {
	in := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"a.sh"},{"type":"command","command":"/opt/graphlume hook pre-tool"},{"type":"command","command":"b.sh"}]},` + entry + `]}}`
	got, err := RemoveHook([]byte(in))
	want := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"a.sh"},{"type":"command","command":"b.sh"}]}]}}`
	if err != nil || string(got) != want {
		t.Errorf("%v\n%s", err, got)
	}
	if got, err := RemoveHook([]byte(others)); err != nil || string(got) != others {
		t.Errorf("a file without it was changed: %v %s", err, got)
	}
}

func TestHookOfAFileThatIsNotPlainJSONIsRefused(t *testing.T) {
	for _, in := range []string{"// c\n{}", "{", "[]", `{"hooks":[]}`, `{"hooks":{"PreToolUse":{}}}`, `{"hooks":{"PreToolUse":[1]}}`, `{"hooks":{},"hooks":{}}`, `{} x`} {
		if got, err := SetHook([]byte(in)); err == nil {
			t.Errorf("%q became %s", in, got)
		}
	}
}

func TestHookOursAndCovers(t *testing.T) {
	for cmd, want := range map[string]bool{"graphlume hook pre-tool": true, "/usr/local/bin/graphlume hook pre-tool": true, `"/a b/graphlume" hook pre-tool`: true,
		"graphlume.exe hook pre-tool": true, "graphlume hooks status": false, "other hook pre-tool": false, "graphlume hook": false, "": false, "notgraphlume hook pre-tool": false} {
		if got := (Hook{Command: cmd}).Ours(); got != want {
			t.Errorf("%q: %v", cmd, got)
		}
	}
	for m, want := range map[string]bool{"": true, "*": true, "Bash": true, "Read|Bash": true, "Edit, Bash": true, "Read": false, "BashOutput": false, "^Ba.h$": true, "mcp__.*": false, "(": false} {
		if got := (Hook{Matcher: m}).Covers("Bash"); got != want {
			t.Errorf("%q: %v", m, got)
		}
	}
}

// Several installs at once leave one hook and a whole file.
func TestSetHookConcurrently(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(others), 0o600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := Edit(path, SetHook); err != nil && !errors.Is(err, ErrChanged) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	b, err := os.ReadFile(path)
	if err != nil || strings.Count(string(b), HookCommand) != 1 || !json.Valid(b) {
		t.Errorf("%v %s", err, b)
	}
}

func FuzzSetHook(f *testing.F) {
	f.Add(others)
	f.Add(`{"hooks":{"PreToolUse":[{"hooks":[]}]}}`)
	f.Fuzz(func(t *testing.T, s string) {
		got, err := SetHook([]byte(s))
		if err != nil {
			return
		}
		if !json.Valid(got) {
			t.Fatalf("%q became %q", s, got)
		}
		back, err := RemoveHook(got)
		if err != nil || !json.Valid(back) {
			t.Fatalf("%q: %v %q", got, err, back)
		}
	})
}

func TestSetHookMCPReplacesTheCommandHook(t *testing.T) {
	withCommand, err := SetHooks([]byte(`{"permissions": {}}`))
	if err != nil {
		t.Fatal(err)
	}
	out, err := SetHooksMCP(withCommand)
	if err != nil {
		t.Fatal(err)
	}
	hooks, err := PreToolHooks(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(hooks) != 2 || !hooks[0].OursCaller() || !hooks[1].MCP || !hooks[1].Ours() || hooks[1].Matcher != HookMatcher {
		t.Fatalf("hooks = %+v, want the mcp hook and the caller hook", hooks)
	}
	post, _ := PostToolHooks(out)
	recorders := 0
	for _, h := range post {
		if h.OursPost() {
			recorders++
		}
	}
	if recorders != 1 {
		t.Errorf("the post-tool recorder was lost or doubled: %+v", post)
	}
	for _, key := range []string{"timeout", "run_in_background", "description", "glob", "output_mode", "pages"} {
		if !bytes.Contains(out, []byte(`"${tool_input.`+key+`}"`)) {
			t.Errorf("the entry does not pass %s, so a rewritten input would drop it", key)
		}
	}
	if !bytes.Contains(out, []byte(`"keys": "`+HookMCPKeys+`"`)) {
		t.Error("the entry does not say which keys it passes")
	}
	if !bytes.Contains(out, []byte(`"${tool_input.file_path}"`)) || !bytes.Contains(out, []byte(`"server": "graphlume"`)) {
		t.Errorf("entry missing fields:\n%s", out)
	}
	again, _ := SetHooksMCP(out)
	if !bytes.Equal(again, out) {
		t.Error("SetHooksMCP is not idempotent")
	}
	back, err := SetHook(out)
	if err != nil {
		t.Fatal(err)
	}
	if hooks, _ = PreToolHooks(back); len(hooks) != 2 || hooks[0].MCP || hooks[1].MCP {
		t.Errorf("switching back left %+v, want only command hooks", hooks)
	}
	none, err := RemoveHook(out)
	if err != nil {
		t.Fatal(err)
	}
	if hooks, _ = PreToolHooks(none); len(hooks) != 0 {
		t.Errorf("RemoveHook left %+v", hooks)
	}
	if post, _ := PostToolHooks(none); len(post) != 0 {
		t.Errorf("RemoveHook left %+v", post)
	}
}
