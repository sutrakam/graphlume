package discover

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// code is n different lines of a source file.
func code(from, n int) string {
	var b strings.Builder
	for i := from; i < from+n; i++ {
		fmt.Fprintf(&b, "\tstep(%d, \"a line of code that is like no other\")\n", i)
	}
	return b.String()
}

func numbered(s string) string {
	var b strings.Builder
	n := 0
	for l := range strings.Lines(s) {
		n++
		fmt.Fprintf(&b, "%6d\t%s", n, l)
	}
	return b.String()
}

func TestSourcesSayWhereTheTextCameFrom(t *testing.T) {
	dir := t.TempDir()
	s := newSession(t, "s")
	s.bash("cd x && sed -n 1,80p SECRET/a.go | head -90", code(0, 80))
	s.bash("go test ./... 2>&1 | tail -5", "ok\n")
	s.bash("git status", "clean\n")
	s.call("Read", map[string]any{"file_path": "/r/a.go", "offset": 1, "limit": 80}, numbered(code(0, 80))) // the same lines again
	s.bash("cat b.py", code(1000, 40))
	s.bash("cat b.py", code(1000, 10)) // too little to call a repeat
	s.save(dir, "s.jsonl")
	// Another agent has not been shown what this one was.
	o := newSession(t, "o")
	o.bash("cat a.go", code(0, 80))
	o.save(dir, "o.jsonl")

	rep := scanOf(t, dir, nil, nil)
	got := map[string]int64{}
	for _, src := range rep.Sources {
		got[src.Kind] = src.Calls
	}
	want := map[string]int64{fromPrintedCode: 4, fromChain: 1, fromCommand: 1, fromRead: 1}
	if fmt.Sprint(got) != fmt.Sprint(want) || rep.Sources[0].Kind != fromPrintedCode {
		t.Errorf("sources = %+v, want %v", rep.Sources, want)
	}
	if size := int64(len(numbered(code(0, 80))) / 4); rep.Repeated != size {
		t.Errorf("repeated = %d, want the second look at a.go, %d", rep.Repeated, size)
	}
	if b, _ := json.Marshal(rep); strings.Contains(string(b), "SECRET") {
		t.Errorf("the report holds an argument: %s", b)
	}
}
