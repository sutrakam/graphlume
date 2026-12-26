package sandbox

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func numbered(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "row %d\n", i)
	}
	return b.String()
}

func TestLineModes(t *testing.T) {
	text := numbered(100)
	for name, c := range map[string]struct {
		q     Query
		first string
		last  string
		next  int
	}{
		"head":  {Query{Mode: ModeHead, Count: 3}, "1: row 1", "3: row 3", 4},
		"tail":  {Query{Mode: ModeTail, Count: 3}, "98: row 98", "100: row 100", 0},
		"lines": {Query{Mode: ModeLines, Line: 50, Count: 2}, "50: row 50", "51: row 51", 52},
		"end":   {Query{Mode: ModeLines, Line: 99, Count: 9}, "99: row 99", "100: row 100", 0},
		"grep":  {Query{Mode: ModeGrep, Pattern: `row \d0$`, Count: 2}, "10: row 10", "20: row 20", 30},
		"on":    {Query{Mode: ModeGrep, Pattern: `row \d0$`, Line: 30, Count: 99}, "30: row 30", "90: row 90", 0},
	} {
		res, err := Run(text, c.q)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		rows := strings.Split(strings.TrimSpace(res.Text), "\n")
		if rows[0] != c.first || rows[len(rows)-1] != c.last || res.Next != c.next {
			t.Errorf("%s: %q to %q, next %d; want %q to %q, next %d", name, rows[0], rows[len(rows)-1], res.Next, c.first, c.last, c.next)
		}
	}
	if res, _ := Run(text, Query{Mode: ModeGrep, Pattern: `row \d0$`, Count: 2}); res.Matches != 9 {
		t.Errorf("grep counts %d matches, want all 9 though 2 are shown", res.Matches)
	}
}

// One line of a megabyte is the usual shape of a JSON response or a minified
// bundle: no mode may return it whole.
func TestEveryAnswerIsBounded(t *testing.T) {
	for name, text := range map[string]string{
		"one line":   strings.Repeat("x", 500_000) + "needle" + strings.Repeat("é", 250_000),
		"many lines": strings.Repeat(strings.Repeat("error needle ", 60)+"\n", 5000),
		"json":       `{"needle":"` + strings.Repeat("y", 1_000_000) + `","b":[` + strings.Repeat("1,", 9000) + `1]}`,
	} {
		for _, q := range []Query{{}, {Mode: ModeHead, Count: 400}, {Mode: ModeTail, Count: 400}, {Mode: ModeLines, Count: 400},
			{Mode: ModeGrep, Pattern: "needle", Count: 400}, {Mode: ModeJSON}, {Mode: ModeJSON, Pattern: "needle"}} {
			res, err := Run(text, q)
			if q.Mode == ModeJSON && name != "json" {
				if !errors.Is(err, ErrQuery) {
					t.Errorf("%s: json of a text that is not JSON: %v", name, err)
				}
				continue
			}
			if err != nil {
				t.Fatalf("%s %+v: %v", name, q, err)
			}
			if limit := MaxBytes + 3000; len(res.Text) > limit {
				t.Errorf("%s %+v answers %d bytes, over %d", name, q, len(res.Text), limit)
			}
			if res.Text == "" {
				t.Errorf("%s %+v answers nothing", name, q)
			}
		}
	}
	res, _ := Run(strings.Repeat("x", 9000)+"needle"+strings.Repeat("x", 9000), Query{Mode: ModeGrep, Pattern: "needle"})
	if !strings.Contains(res.Text, "needle") || !res.Cut {
		t.Errorf("a match deep in a long line is not shown: %q", res.Text)
	}
}

func TestJSONPath(t *testing.T) {
	doc := `{"items":[{"name":"a","tags":["x","y"]},{"name":"b"}],"odd.key":7,"n":12345678901234567890}`
	for path, want := range map[string]string{
		"items[1].name": `"b"`, "$.items[0].tags[1]": `"y"`, `"odd.key"`: "7", "n": "12345678901234567890",
		"": "{items: array(2) of {name: string, tags: array(2)}, n: number, odd.key: number}",
	} {
		res, err := Run(doc, Query{Mode: ModeJSON, Pattern: path})
		if err != nil || strings.TrimSpace(res.Text) != want {
			t.Errorf("%q: %q, %v; want %q", path, res.Text, err, want)
		}
	}
	for _, path := range []string{"items[9]", "items.name", "nope", "items[x]", "items[0", "n.", "a..b"} {
		if _, err := Run(doc, Query{Mode: ModeJSON, Pattern: path}); !errors.Is(err, ErrQuery) {
			t.Errorf("%q: %v, want ErrQuery", path, err)
		}
	}
}

func TestSummaryNamesFailuresAndIsStable(t *testing.T) {
	text := numbered(200) + "--- FAIL: TestX\n" + numbered(200)
	first, err := Run(text, Query{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(first.Text, "201: --- FAIL: TestX") || !strings.Contains(first.Text, "401: row 200") {
		t.Errorf("summary lacks the failure or the end:\n%s", first.Text)
	}
	obj := `{"z":1,"a":{"y":1,"b":2},"m":[{"q":1,"c":2}]}`
	want, _ := Run(obj, Query{})
	for range 50 {
		if got, _ := Run(obj, Query{}); got != want {
			t.Fatalf("the same text gave two summaries:\n%s\n%s", got.Text, want.Text)
		}
	}
}

func TestBadQueries(t *testing.T) {
	for _, q := range []Query{{Mode: "nope"}, {Mode: ModeGrep}, {Mode: ModeGrep, Pattern: "("}, {Mode: ModeLines, Line: -1},
		{Mode: ModeLines, Line: 11}, {Mode: ModeHead, Count: -1}} {
		if _, err := Run(numbered(10), q); !errors.Is(err, ErrQuery) {
			t.Errorf("%+v: %v, want ErrQuery", q, err)
		}
	}
	if _, err := Run("", Query{Mode: ModeTail}); err != nil {
		t.Errorf("an empty text: %v", err)
	}
}
