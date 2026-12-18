package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// CLI end-to-end CFG-6: impact --base marked every definition in a touched
// file "modified". A one-line change to Run seeded Run, local, far and other.
func TestImpactBaseSeedsOnlyTheDefinitionsTheDiffTouches(t *testing.T) {
	parallelTest(t)
	r := newImpactRepo(t)
	r.write(t, "go.mod", "module example.com/a\n\ngo 1.22\n")
	const before = "package a\n\nfunc Run() int { return 1 }\n\nfunc local() int { return 2 }\n\nfunc far() int {\n\treturn 3\n}\n\nfunc other() int { return 4 }\n"
	r.write(t, "a.go", before)
	r.commit(t, "base", "go.mod", "a.go")
	r.write(t, "a.go", "package a\n\nfunc Run() int { return 10 }\n\nfunc local() int { return 2 }\n\nfunc far() int {\n\treturn 3\n}\n\nfunc other() int { return 4 }\n")
	r.commit(t, "change Run", "a.go")
	r.index(t)

	seeds := func(args ...string) []string {
		t.Helper()
		out, err := run(t, r.root, append(args, "--json")...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		var rep struct {
			SeedsFound int `json:"seeds_found"`
		}
		if err := json.Unmarshal([]byte(out), &rep); err != nil {
			t.Fatalf("decode: %v\n%s", err, out)
		}
		text, err := run(t, r.root, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, text)
		}
		var names []string
		for _, line := range strings.Split(text, "\n") {
			if f := strings.Fields(line); len(f) >= 3 && f[0] == "modified" {
				names = append(names, f[2])
			}
		}
		if len(names) != rep.SeedsFound {
			t.Logf("text lists %v, JSON counts %d seeds\n%s", names, rep.SeedsFound, text)
		}
		return names
	}
	if got := seeds("impact", "--base", "HEAD~1"); len(got) != 1 || got[0] != "Run" {
		t.Errorf("seeds = %v, want [Run]", got)
	}

	// A comment between definitions changes none of them.
	r.write(t, "a.go", "package a\n\nfunc Run() int { return 10 }\n\n// local is two.\nfunc local() int { return 2 }\n\nfunc far() int {\n\treturn 3\n}\n\nfunc other() int { return 4 }\n")
	r.commit(t, "comment", "a.go")
	r.index(t)
	if got := seeds("impact", "--base", "HEAD~1"); len(got) != 0 {
		t.Errorf("a comment-only change seeded %v", got)
	}

	// An uncommitted edit means the index does not hold the committed lines,
	// so the file is not narrowed: every definition is a seed, as before.
	r.write(t, "a.go", "package a\n\n\n\nfunc Run() int { return 10 }\n\n// local is two.\nfunc local() int { return 2 }\n\nfunc far() int {\n\treturn 3\n}\n\nfunc other() int { return 4 }\n")
	r.index(t)
	if got := seeds("impact", "--base", "HEAD~2"); len(got) < 4 {
		t.Errorf("an index of uncommitted lines was narrowed: seeds = %v", got)
	}
}
