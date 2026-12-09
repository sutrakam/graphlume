package cli

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/download"
)

// cardLog writes an audit log built to tempt a saving claim: the files the
// answers named are far larger than the answers, so "named minus answered"
// is a large, plausible-looking number. It also holds a loop (the same call
// three times in five minutes) and a failure streak (three failures in a row
// in one session).
func cardLog(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	add := func(at, session, tool, hash, outcome string, bytes, cited, citedBytes int) {
		b.WriteString(`{"time":"2026-11-12T` + at + `Z","transport":"mcp","session":"` + session +
			`","tool":"` + tool + `","arg_hash":"` + hash + `","duration_ms":3,"outcome":"` + outcome +
			`","result_bytes":` + strconv.Itoa(bytes) + `,"cited_files":` + strconv.Itoa(cited) +
			`,"cited_file_bytes":` + strconv.Itoa(citedBytes) + "}\n")
	}
	add("09:00:00", "s1", "context", "h1", "ok", 4000, 6, 90000)
	add("09:01:00", "s1", "callers", "h2", "ok", 1200, 2, 30000)
	add("09:01:30", "s1", "callers", "h2", "ok", 1200, 0, 0)
	add("09:02:00", "s1", "callers", "h2", "ok", 1200, 0, 0)
	add("09:10:00", "s2", "search", "h3", "tool_error", 100, 0, 0)
	add("09:10:10", "s2", "search", "h4", "tool_error", 100, 0, 0)
	add("09:10:20", "s2", "search", "h5", "tool_error", 100, 0, 0)
	add("09:20:00", "s2", "impact", "h6", "ok", 2400, 3, 50000)
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func cardOut(t *testing.T, root string, args ...string) string {
	t.Helper()
	out, err := run(t, root, append([]string{"stats", "--card"}, args...)...)
	if err != nil {
		t.Fatalf("stats --card %v: %v\n%s", args, err, out)
	}
	return out
}

// TestStatsCardNeverClaimsTokensSaved: the card, its SVG and its JSON report
// what GraphLume observed and nothing it did not. No "tokens saved", no
// saving in any wording, no difference between files named and answers given,
// and nothing about what the agent sends to its model provider. The estimate
// and the upper bound say what they are.
func TestStatsCardNeverClaimsTokensSaved(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	logPath := cardLog(t)
	svgPath := filepath.Join(t.TempDir(), "card.svg")

	text := cardOut(t, root, logPath, "--svg", svgPath)
	svg, err := os.ReadFile(svgPath) //nolint:gosec // G304: a path under t.TempDir
	if err != nil {
		t.Fatalf("the SVG was not written: %v", err)
	}
	asJSON, err := run(t, root, "--json", "stats", "--card", logPath)
	if err != nil {
		t.Fatalf("stats --card --json: %v\n%s", err, asJSON)
	}

	flatText := flat(text)
	for _, want := range []string{
		"Tool calls 8 in 2 session(s)",
		"Failed 3 (37.5%)",
		"Answer bytes 10,300",
		"Est. answer tokens 2,575 (an estimate: bytes / 4, rounded up)",
		"Loops caught 1",
		"Failure streaks 1",
		"Files answers named 11, 170,000 bytes when indexed (an upper bound)",
		"callers 3 0", "search 3 3", "context 1 0", "impact 1 0",
		"No saving is claimed",
	} {
		if !strings.Contains(flatText, want) {
			t.Errorf("card lacks %q:\n%s", want, text)
		}
	}

	// 170,000 named less 10,300 answered: the figure a saving claim would
	// print, in bytes and in estimated tokens.
	forbidden := []string{"159,700", "159700", "39,925", "39925", "42,500", "42500"}
	for name, got := range map[string]string{"card": text, "svg": string(svg), "json": asJSON} {
		low := strings.ToLower(got)
		for _, banned := range []string{
			"tokens saved", "saved", "savings", "fewer tokens", "reduction", "reduced",
			"instead of reading", "would have", "provider", "sent to the model", "leaves your machine",
		} {
			if strings.Contains(low, banned) {
				t.Errorf("%s contains %q, which claims more than GraphLume observed:\n%s", name, banned, got)
			}
		}
		for _, n := range forbidden {
			if strings.Contains(got, n) {
				t.Errorf("%s prints %s, the files-named minus answers difference:\n%s", name, n, got)
			}
		}
	}
	for _, want := range []string{"estimate", "upper bound"} {
		if !strings.Contains(string(svg), want) {
			t.Errorf("the SVG does not label its figures as %q:\n%s", want, svg)
		}
	}
}

// TestStatsCardCountsGraphLumeNetworkRequests: the card counts the requests
// GraphLume itself sent, read from the ledger its one download path writes
// before each request. Zero, and said as zero, until a request is made; then
// every request, a redirect included, by host.
func TestStatsCardCountsGraphLumeNetworkRequests(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv(download.OfflineEnv, "")
	root := isolate(t)
	logPath := cardLog(t)

	before := flat(cardOut(t, root, logPath))
	if !strings.Contains(before, "Network requests 0 made by GraphLume itself") {
		t.Errorf("with no request made, the card should say 0:\n%s", before)
	}
	if _, err := os.Stat(filepath.Join(home, ".graphlume", download.LedgerFile)); err == nil {
		t.Error("the card created the ledger; only a request may")
	}

	// A command turned recording on (the root does, for every command); a
	// download now goes through the ledger as it would in `semantic enable`
	// or indexer provisioning.
	body := []byte("pinned bytes")
	var served atomic.Int32
	file := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		served.Add(1)
		_, _ = w.Write(body)
	}))
	t.Cleanup(file.Close)
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		http.Redirect(w, r, file.URL+"/asset", http.StatusFound)
	}))
	t.Cleanup(redirect.Close)
	t.Cleanup(func() { download.SetLedger("") })
	sum, err := download.SHA256File(writeTemp(t, body))
	if err != nil {
		t.Fatal(err)
	}
	if err := download.Verified(context.Background(), download.Request{
		URL: redirect.URL, SHA256: sum, Dest: filepath.Join(t.TempDir(), "asset"), What: "test asset",
	}); err != nil {
		t.Fatalf("download: %v", err)
	}
	if got := served.Load(); got != 2 {
		t.Fatalf("the servers saw %d requests, want 2 (a redirect and the file)", got)
	}

	after := flat(cardOut(t, root, logPath))
	if !strings.Contains(after, "Network requests 2 made by GraphLume itself") ||
		!strings.Contains(after, "127.0.0.1 2") {
		t.Errorf("the card should count both requests, by host:\n%s", after)
	}

	raw, err := run(t, root, "--json", "stats", "--card", logPath)
	if err != nil {
		t.Fatalf("stats --card --json: %v\n%s", err, raw)
	}
	var card statsCard
	if err := json.Unmarshal([]byte(raw), &card); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, raw)
	}
	if card.Network.Requests != 2 || !card.Network.Recorded || len(card.Network.Hosts) != 1 {
		t.Errorf("network = %+v, want 2 requests to one host", card.Network)
	}

	// --days counts the ledger over the same window as the calls: the log's
	// calls are older than a day, the requests are not.
	days := flat(cardOut(t, root, logPath, "--days", "1"))
	if !strings.Contains(days, "No tool calls recorded") || !strings.Contains(days, "Network requests 2 made by GraphLume itself") {
		t.Errorf("--days 1 should hold the requests and none of the older calls:\n%s", days)
	}
}

func writeTemp(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestStatsCardDeterministic: one log gives the same card, the same SVG bytes
// and the same JSON every time, wherever the log lives, and the SVG is one
// self-contained, well-formed file.
func TestStatsCardDeterministic(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	logPath := cardLog(t)
	data, err := os.ReadFile(logPath) //nolint:gosec // G304: a path under t.TempDir
	if err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(t.TempDir(), "elsewhere", "audit.jsonl")
	if err := os.MkdirAll(filepath.Dir(moved), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(moved, data, 0o600); err != nil {
		t.Fatal(err)
	}

	var texts, svgs, jsons []string
	for i, p := range []string{logPath, moved, logPath} {
		svgPath := filepath.Join(t.TempDir(), "card"+strconv.Itoa(i)+".svg")
		texts = append(texts, cardOut(t, root, p, "--svg", svgPath))
		svg, err := os.ReadFile(svgPath) //nolint:gosec // G304: a path under t.TempDir
		if err != nil {
			t.Fatal(err)
		}
		svgs = append(svgs, string(svg))
		j, err := run(t, root, "--json", "stats", "--card", p)
		if err != nil {
			t.Fatalf("stats --card --json: %v\n%s", err, j)
		}
		jsons = append(jsons, j)
	}
	for i := 1; i < len(texts); i++ {
		if texts[i] != texts[0] {
			t.Errorf("run %d printed a different card:\n%s\n---\n%s", i, texts[0], texts[i])
		}
		if svgs[i] != svgs[0] {
			t.Errorf("run %d wrote different SVG bytes", i)
		}
		if jsons[i] != jsons[0] {
			t.Errorf("run %d wrote different JSON:\n%s\n---\n%s", i, jsons[0], jsons[i])
		}
	}
	for _, local := range []string{filepath.Dir(logPath), filepath.Dir(moved)} {
		if strings.Contains(texts[0], local) || strings.Contains(svgs[0], local) || strings.Contains(jsons[0], local) {
			t.Errorf("the card names the local directory %s", local)
		}
	}

	svg := svgs[0]
	if !strings.HasPrefix(svg, "<svg ") {
		t.Errorf("the SVG does not start with <svg:\n%s", svg)
	}
	body := strings.Replace(svg, `xmlns="http://www.w3.org/2000/svg"`, "", 1)
	for _, external := range []string{"http://", "https://", "href", "<script", "@import", "url("} {
		if strings.Contains(body, external) {
			t.Errorf("the SVG is not self-contained: it holds %q", external)
		}
	}
	dec := xml.NewDecoder(strings.NewReader(svg))
	for {
		if _, err := dec.Token(); err != nil {
			if !errors.Is(err, io.EOF) {
				t.Errorf("the SVG is not well-formed XML: %v", err)
			}
			break
		}
	}
}

// TestStatsCardFlagsAreChecked: the card's own flags are refused where they
// mean nothing or contradict another flag.
func TestStatsCardFlagsAreChecked(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	logPath := cardLog(t)
	for _, bad := range [][]string{
		{"stats", logPath, "--days", "7"},
		{"stats", logPath, "--svg", filepath.Join(t.TempDir(), "x.svg")},
		{"stats", "--card", logPath, "--days", "-1"},
		{"stats", "--card", logPath, "--days", "7", "--since", "2026-11-01"},
		{"stats", "--card", logPath, "--export", "csv"},
		{"stats", "--card", logPath, "--purge-args"},
	} {
		if out, err := run(t, root, bad...); err == nil {
			t.Errorf("%v should be refused:\n%s", bad, out)
		}
	}
}
