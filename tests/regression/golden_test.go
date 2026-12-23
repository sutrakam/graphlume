package regression

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// goldenQuestion is one fixed question and the exact set of answers it must
// return. The sets were checked by hand against testdata/golden/src.
type goldenQuestion struct {
	// Ask is "symbol" (definitions of the name) or "callers" (the functions
	// that call it).
	Ask  string   `json:"ask"`
	Name string   `json:"name"`
	Want []string `json:"want"`
}

// TestGoldenAnswers asks the fixed questions of a fixed tree and compares the
// answer sets. An empty answer is a failure of its own: a question with a known
// answer never returns "nothing found".
func TestGoldenAnswers(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "golden", "questions.json"))
	if err != nil {
		t.Fatal(err)
	}
	var questions []goldenQuestion
	if err := json.Unmarshal(raw, &questions); err != nil {
		t.Fatal(err)
	}
	if len(questions) < 6 {
		t.Fatalf("only %d golden questions; the set is meant to cover definitions and callers", len(questions))
	}

	root := t.TempDir()
	src := filepath.Join("testdata", "golden", "src")
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		body, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		writeFile(t, root, filepath.ToSlash(rel), string(body))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	indexProject(t, root)

	for _, q := range questions {
		t.Run(q.Ask+"/"+q.Name, func(t *testing.T) {
			got := answerSet(t, root, q)
			if len(got) == 0 {
				t.Fatalf("%s %s found nothing; want %v", q.Ask, q.Name, q.Want)
			}
			want := append([]string(nil), q.Want...)
			sort.Strings(want)
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("%s %s:\n got %v\nwant %v", q.Ask, q.Name, got, want)
			}
		})
	}
}

// answerSet runs the question and returns its sorted answers.
func answerSet(t *testing.T, root string, q goldenQuestion) []string {
	t.Helper()
	var out []string
	switch q.Ask {
	case "symbol":
		var r struct {
			Symbols []struct {
				FilePath  string `json:"file_path"`
				StartLine int    `json:"start_line"`
			} `json:"symbols"`
		}
		decode(t, graphlume(t, root, "--json", "symbol", q.Name), &r)
		for _, s := range r.Symbols {
			out = append(out, fmt.Sprintf("%s:%d", s.FilePath, s.StartLine))
		}
	case "callers":
		var r struct {
			Callers []struct {
				Name string `json:"src_name"`
				Path string `json:"src_path"`
			} `json:"callers"`
		}
		decode(t, graphlume(t, root, "--json", "callers", q.Name), &r)
		for _, c := range r.Callers {
			out = append(out, c.Path+":"+c.Name)
		}
	default:
		t.Fatalf("unknown question kind %q", q.Ask)
	}
	sort.Strings(out)
	return out
}

func decode(t *testing.T, raw string, into any) {
	t.Helper()
	if err := json.Unmarshal([]byte(raw), into); err != nil {
		t.Fatalf("decode: %v\n%s", err, raw)
	}
}
