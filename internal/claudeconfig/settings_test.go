package claudeconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func replace(b []byte) ([]byte, error) { return Set(b, false) }

// Adding and removing gives back the very bytes the file had.
func TestSetThenRemoveRestoresEveryByte(t *testing.T) {
	for _, doc := range []string{
		"{\n  \"zeta\": 1,\n  \"alpha\": {\"hooks\": [1e2, 12345678901234567890]},\n  \"html\": \"<a>&\"\n}\n",
		"{\"a\":1}", "{\n\t\"a\": [],\n\t\"b\": \"}{,\\\"statusLine\\\":\"\n}", "{\"nested\":{\"statusLine\":{\"command\":\"x\"}}}",
		"{\r\n  \"a\": true\r\n}\r\n",
	} {
		set, err := Set([]byte(doc), false)
		if err != nil {
			t.Fatalf("%s: %v", doc, err)
		}
		s, ok, err := Read(set)
		if err != nil || !ok || !s.Ours() || s.Type != "command" || s.RefreshInterval != RefreshSeconds || !json.Valid(set) {
			t.Fatalf("%s -> %s: %+v %v", doc, set, s, err)
		}
		again, err := Set(set, false)
		if err != nil || !bytes.Equal(again, set) {
			t.Errorf("a second set changed the file: %s %v", again, err)
		}
		back, err := Remove(set)
		if err != nil || string(back) != doc {
			t.Errorf("after remove: %q %v, want %q", back, err, doc)
		}
	}
	for _, doc := range []string{"", " \n", "{}", "{ }"} {
		set, err := Set([]byte(doc), false)
		if _, ok, rerr := Read(set); err != nil || rerr != nil || !ok {
			t.Errorf("%q -> %q: %v %v", doc, set, err, rerr)
		}
	}
}

func TestRemoveWhereverTheKeyIs(t *testing.T) {
	const sl = `"statusLine": {"type":"command","command":"/usr/local/bin/graphlume statusline"}`
	for doc, want := range map[string]string{
		`{` + sl + `, "a": 1}`:            `{"a": 1}`,
		`{"a": 1, ` + sl + `, "b": 2}`:    `{"a": 1, "b": 2}`,
		`{"a": 1, ` + sl + `}`:            `{"a": 1}`,
		`{` + sl + `}`:                    `{}`,
		`{"a": 1}`:                        `{"a": 1}`,
		`{"statusLine": {"command":"x"}}`: `{"statusLine": {"command":"x"}}`,
	} {
		if got, err := Remove([]byte(doc)); err != nil || string(got) != want {
			t.Errorf("%s: %s %v, want %s", doc, got, err, want)
		}
	}
}

func TestAnotherStatusLineIsKept(t *testing.T) {
	doc := []byte(`{"statusLine": {"type":"command","command":"~/.claude/mine.sh"}, "a": 1}`)
	if _, err := Set(doc, false); !errors.Is(err, ErrOther) {
		t.Fatalf("err = %v, want ErrOther", err)
	}
	got, err := Set(doc, true)
	if s, ok, _ := Read(got); err != nil || !ok || !s.Ours() || !bytes.Contains(got, []byte(`"a": 1`)) {
		t.Fatalf("replace: %s %v", got, err)
	}
	for cmd, ours := range map[string]bool{
		"graphlume statusline": true, "/opt/x/graphlume statusline --json": true, `C:/x/graphlume.exe statusline`: true,
		"graphlume status": false, "mygraphlume statusline": false, "echo graphlume statusline": false, "": false,
	} {
		if (StatusLine{Command: cmd}).Ours() != ours {
			t.Errorf("Ours(%q) = %v", cmd, !ours)
		}
	}
}

func TestUnreadableFilesAreRefused(t *testing.T) {
	for _, doc := range []string{"[]", "{", "// c\n{}", "{\"a\":1,}", "{\"a\":1} x", "\xef\xbb\xbf{}", `{"statusLine":{},"statusLine":{}}`, "null"} {
		if out, err := Set([]byte(doc), true); err == nil {
			t.Errorf("%q was rewritten to %q", doc, out)
		}
	}
}

func TestEdit(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "dotfiles.json"), filepath.Join(dir, "settings.json")
	doc := []byte("{\n  \"a\": 1\n}\n")
	if err := os.WriteFile(target, doc, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if changed, err := Edit(link, replace); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced by a file")
	}
	if fi, _ := os.Stat(target); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o640 {
		t.Errorf("mode %v, want 0640", fi.Mode().Perm())
	}
	if bak, _ := os.ReadFile(target + ".graphlume.bak"); !bytes.Equal(bak, doc) {
		t.Errorf("backup %q", bak)
	}
	if changed, err := Edit(link, replace); err != nil || changed {
		t.Errorf("second edit: %v %v", changed, err)
	}
	if changed, err := Edit(filepath.Join(dir, "new", ".claude", "settings.json"), replace); err != nil || !changed {
		t.Errorf("new file: %v %v", changed, err)
	}

	// Another program writes while we edit: its version wins.
	other := []byte(`{"b": 2}`)
	_, err := Edit(target, func(b []byte) ([]byte, error) {
		if err := os.WriteFile(target, other, 0o600); err != nil {
			t.Fatal(err)
		}
		return append(append([]byte{}, b...), ' '), nil
	})
	if got, _ := os.ReadFile(target); !errors.Is(err, ErrChanged) || !bytes.Equal(got, other) {
		t.Errorf("err %v, file %s", err, got)
	}

	// A change that fails or breaks the JSON leaves the file alone.
	for _, bad := range []func([]byte) ([]byte, error){
		func([]byte) ([]byte, error) { return nil, errors.New("no") },
		func([]byte) ([]byte, error) { return []byte("{"), nil },
	} {
		if _, err := Edit(target, bad); err == nil {
			t.Error("a bad edit was accepted")
		}
	}
	if got, _ := os.ReadFile(target); !bytes.Equal(got, other) {
		t.Errorf("file changed by a failed edit: %s", got)
	}
	left, _ := filepath.Glob(filepath.Join(dir, ".*tmp-*"))
	if len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}
