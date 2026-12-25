package discover

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sutrakam/graphlume/internal/hookindex"
	"github.com/sutrakam/graphlume/internal/hookledger"
	"github.com/sutrakam/graphlume/internal/hookrouter"
)

type fakeIndex struct{ asked int }

func (f *fakeIndex) Outline(_ context.Context, p string) (*hookindex.File, error) {
	if filepath.Base(p) != "big.go" {
		return nil, nil
	}
	return &hookindex.File{Path: "src/big.go", Lines: 900, Bytes: 40000, Symbols: []hookindex.Symbol{{Name: "F", Kind: "function", Start: 1, End: 900}}}, nil
}

func (f *fakeIndex) Known(_ context.Context, name string) (bool, error) {
	f.asked++
	return name == "ChargeCard", nil
}

// session writes transcripts as Claude Code does.
type session struct {
	t    *testing.T
	id   string
	b    strings.Builder
	n    int
	when time.Time
}

func newSession(t *testing.T, id string) *session {
	return &session{t: t, id: id, when: time.Now()}
}

func (s *session) line(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		s.t.Fatal(err)
	}
	s.b.Write(append(b, '\n'))
}

func (s *session) call(tool string, input map[string]any, result any) {
	s.n++
	id := fmt.Sprintf("toolu_%s_%d", s.id, s.n)
	s.line(map[string]any{"type": "assistant", "sessionId": s.id, "timestamp": s.when, "message": map[string]any{
		"role": "assistant", "content": []any{map[string]any{"type": "text", "text": "ok"}, map[string]any{"type": "tool_use", "id": id, "name": tool, "input": input}}}})
	s.line(map[string]any{"type": "user", "sessionId": s.id, "timestamp": s.when, "message": map[string]any{
		"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": result}}}})
}

func (s *session) bash(command, result string) {
	s.call("Bash", map[string]any{"command": command}, result)
}

func (s *session) save(dir, name string) {
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s.b.String()), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

func scanOf(t *testing.T, dir string, ledger []hookledger.Row, ix Index) *Report {
	t.Helper()
	rep, err := Scan(context.Background(), Options{Root: "/r", Dirs: []string{dir}, Since: time.Now().Add(-24 * time.Hour),
		Config: hookrouter.DefaultConfig(), Ledger: ledger, Index: ix})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

// noise is n lines a wrapper would fold away.
func noise(n int) string {
	return strings.Repeat("=== RUN   TestA\n--- PASS: TestA (0.00s)\n", n) + "ok\n"
}

func TestRewrittenCommandsAreNotMissed(t *testing.T) {
	dir := t.TempDir()
	s := newSession(t, "sess-1")
	s.bash("go test ./...", "ok\n[900 passing tests not shown]\n")
	s.bash("go test ./...", noise(500)) // the same command: its row says it was wrapped
	s.call("Read", map[string]any{"file_path": "/r/src/big.go"}, strings.Repeat("line\n", 900))
	s.call("Grep", map[string]any{"pattern": "ChargeCard"}, strings.Repeat("a.go:1: x\n", 300))
	s.call("Grep", map[string]any{"pattern": "ChargeCard"}, strings.Repeat("a.go:1: x\n", 300))
	s.save(dir, "sess-1.jsonl")

	// The same command in a session with no row was not rewritten.
	o := newSession(t, "sess-2")
	o.bash("go test ./...", noise(500))
	o.save(dir, "sess-2.jsonl")

	code := 0
	now := time.Now()
	rep := scanOf(t, dir, []hookledger.Row{
		{Session: "sess-1", Time: now, Tool: "Bash", Hash: hookledger.Hash("go test ./..."), Route: hookledger.RouteWrap},
		{Session: "sess-1", Time: now, Tool: "Bash", Hash: hookledger.Hash("other words"), Route: hookledger.RouteWrap, Raw: 40000, Compressed: 4000, ExitCode: &code},
		{Session: "sess-1", Time: now, Tool: "Read", Hash: hookledger.Hash("/r/src/big.go"), Route: hookledger.RouteRead, Raw: 8000, Compressed: 400},
		{Session: "sess-1", Time: now, Tool: "Grep", Hash: hookledger.Hash("ChargeCard"), Route: hookledger.RouteGrep, Raw: 800, Compressed: 400},
		{Session: "sess-2", Time: now, Tool: "Bash", Hash: hookledger.Hash("go test ./..."), Route: hookledger.RoutePassthrough},
	}, &fakeIndex{})
	if a := rep.Already; a.Commands != 2 || a.Reads != 1 || a.Greps != 2 || a.Saved != (36000+7600+400)/4 {
		t.Errorf("already: %+v", a)
	}
	if len(rep.Shell) != 1 || rep.Shell[0].Command != "go test" || rep.Shell[0].Calls != 1 || !rep.Shell[0].Configured || len(rep.Navigation) != 0 {
		t.Errorf("missed: %+v %+v", rep.Shell, rep.Navigation)
	}
	if rep.Calls != 6 || rep.Files != 2 || rep.Missed != rep.Shell[0].Saving || rep.Missed == 0 {
		t.Errorf("%+v", rep)
	}
}

func TestMissedCommandsAreFoundByFamily(t *testing.T) {
	dir := t.TempDir()
	s := newSession(t, "s")
	s.bash("cargo bench --workspace SECRET_ARG", noise(400))
	s.bash("cd sub && RUST_LOG=SECRET_ENV cargo bench", noise(400))
	s.bash("git diff HEAD SECRET_REF", strings.Repeat("+ a changed line of code\n", 900))
	s.bash("cargo bench", "ok\n")                                // small
	s.bash("cat SECRET_FILE", strings.Repeat("line\n", 3000))    // its content is what was asked for
	s.bash("go test ./... | tail -5", noise(400))                // compound: the hook leaves it alone
	s.bash("npm run dev", noise(400))                            // runs until stopped
	s.bash("graphlume status", noise(400))                       // ours
	s.bash("rm -rf x", noise(400))                               // excluded
	s.bash("./SECRET_SCRIPT$X.sh", noise(400))                   // no name worth printing
	s.bash("cargo build", strings.Repeat("distinct ", 10)+"end") // nothing to save
	s.call("Bash", map[string]any{"command": "cargo bench", "run_in_background": true}, noise(400))
	s.call("Bash", map[string]any{"command": "make"}, []any{map[string]any{"type": "text", "text": noise(400)}})
	s.save(dir, "s.jsonl")
	rep := scanOf(t, dir, nil, nil)
	got := map[string]Family{}
	for _, f := range rep.Shell {
		got[f.Command] = f
	}
	if len(got) != 3 || got["cargo bench"].Calls != 2 || got["cargo bench"].Configured || !strings.Contains(got["cargo bench"].Suggestion, `add "cargo bench" to wrap_commands`) ||
		got["git diff"].Calls != 1 || !got["git diff"].Configured || got["make"].Calls != 1 {
		t.Errorf("%+v", rep.Shell)
	}
	if rep.Already.Commands != 0 || rep.Indexed {
		t.Errorf("%+v", rep)
	}
	b, _ := json.Marshal(rep)
	if strings.Contains(string(b), "SECRET") {
		t.Errorf("the report holds an argument: %s", b)
	}
}

func TestBlindReadsAndGrepLoopsAreFound(t *testing.T) {
	dir := t.TempDir()
	s := newSession(t, "s")
	long := strings.Repeat("     1\tline of code\n", 900)
	s.call("Read", map[string]any{"file_path": "/r/src/big.go"}, long)
	s.call("Read", map[string]any{"file_path": "/r/src/big.go"}, long)
	s.call("Read", map[string]any{"file_path": "/r/src/big.go", "offset": 10, "limit": 400}, long) // targeted
	s.call("Read", map[string]any{"file_path": "/r/src/big.go"}, strings.Repeat("l\n", 100))       // short
	s.call("Read", map[string]any{"file_path": "/r/notes.md"}, long)                               // not code in the index
	hits := strings.Repeat("src/a.go:10: ChargeCard(1)\n", 200)
	s.call("Grep", map[string]any{"pattern": "ChargeCard"}, hits)
	s.call("Grep", map[string]any{"pattern": "ChargeCard", "output_mode": "content"}, hits)
	s.call("Grep", map[string]any{"pattern": "ChargeCard", "glob": "*.go"}, hits) // narrowed
	s.call("Grep", map[string]any{"pattern": "Charge.*"}, hits)
	s.call("Grep", map[string]any{"pattern": "Charge.*"}, hits)
	s.call("Grep", map[string]any{"pattern": "NotIndexed"}, hits)
	s.call("Grep", map[string]any{"pattern": "NotIndexed"}, hits)
	s.save(dir, "s.jsonl")
	one := newSession(t, "t") // one search is not a loop
	one.call("Grep", map[string]any{"pattern": "ChargeCard"}, hits)
	one.save(dir, "t.jsonl")

	ix := &fakeIndex{}
	rep := scanOf(t, dir, nil, ix)
	if len(rep.Navigation) != 2 {
		t.Fatalf("%+v", rep.Navigation)
	}
	r, g := rep.Navigation[0], rep.Navigation[1]
	if r.Kind != "read" || r.Target != "src/big.go" || r.Calls != 2 || r.Saving <= 0 || r.Saving >= r.Tokens {
		t.Errorf("%+v", r)
	}
	if g.Kind != "grep" || g.Target != "ChargeCard" || g.Calls != 2 || g.Saving != int64(2*len(hits)-grepAnswer)/4 {
		t.Errorf("%+v", g)
	}
	if rep.Missed != r.Saving+g.Saving {
		t.Errorf("missed %d", rep.Missed)
	}
	if ix.asked > 3 {
		t.Errorf("the index was asked %d times about 2 names", ix.asked)
	}
	if rep := scanOf(t, dir, nil, nil); len(rep.Navigation) != 0 {
		t.Errorf("without an index: %+v", rep.Navigation)
	}
}

func TestCorruptLinesAreSkippedAndCounted(t *testing.T) {
	dir := t.TempDir()
	s := newSession(t, "s")
	s.bash("make", noise(400))
	good := s.b.String()
	s.b.Reset()
	s.b.WriteString("{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"tool_use\"\n") // cut short
	s.b.WriteString("\x00\xff garbage\n\n   \n")
	s.b.WriteString("\"tool_use\" \xff\xfe\n")
	s.b.WriteString(`{"type":"x","tool_result":` + strings.Repeat("[", 20000) + "\n")
	s.b.WriteString(`{"message":{"content":"a string that says \"tool_use\""}}` + "\n")
	s.b.WriteString(`{"message":{"content":[{"type":"tool_use","id":5}]}}` + "\n")
	s.b.WriteString(`{"message":{"content":[{"type":"tool_use","id":"a","name":"Bash","input":"x"}]}}` + "\n")
	s.b.WriteString(`{"message":{"content":[{"type":"tool_result","tool_use_id":"none","content":7}]}}` + "\n")
	s.b.WriteString(`{"pad":"` + strings.Repeat("x", maxLine+10) + `"}` + "\n")
	s.b.WriteString(good)
	s.b.WriteString(`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"z","na`) // still being written
	s.save(dir, "s.jsonl")
	rep := scanOf(t, dir, nil, nil)
	if len(rep.Shell) != 1 || rep.Shell[0].Command != "make" || rep.Shell[0].Calls != 1 {
		t.Errorf("%+v", rep.Shell)
	}
	if rep.SkippedLines != 6 {
		t.Errorf("%d lines skipped", rep.SkippedLines)
	}
}

// A resumed or forked session repeats what came before it in a new file.
func TestACallInTwoTranscriptsIsCountedOnce(t *testing.T) {
	dir := t.TempDir()
	s := newSession(t, "s")
	s.bash("make", noise(400))
	s.save(dir, "a.jsonl")
	s.save(dir, "b.jsonl")
	s.save(dir, filepath.Join("a", "subagents", "agent-1.jsonl"))
	s.save(dir, filepath.Join("a", "other", "x.jsonl")) // not a transcript
	rep := scanOf(t, dir, nil, nil)
	if rep.Files != 3 || rep.Calls != 1 || len(rep.Shell) != 1 || rep.Shell[0].Calls != 1 {
		t.Errorf("%+v", rep)
	}
}

func TestOldCallsAndFilesAreLeftOut(t *testing.T) {
	dir := t.TempDir()
	s := newSession(t, "s")
	s.when = time.Now().Add(-48 * time.Hour)
	s.bash("make", noise(400))
	s.save(dir, "recently-touched.jsonl")
	s.save(dir, "old.jsonl")
	old := time.Now().Add(-72 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "old.jsonl"), old, old); err != nil {
		t.Fatal(err)
	}
	if rep := scanOf(t, dir, nil, nil); rep.Files != 1 || rep.Calls != 0 {
		t.Errorf("%+v", rep)
	}
}

// Calls whose result never came are forgotten, so memory does not grow with
// the transcript.
func TestPendingCallsAreBounded(t *testing.T) {
	dir := t.TempDir()
	s := newSession(t, "s")
	for i := range maxPending + 500 {
		s.line(map[string]any{"sessionId": "s", "timestamp": s.when, "message": map[string]any{"content": []any{
			map[string]any{"type": "tool_use", "id": fmt.Sprint("p", i), "name": "Bash", "input": map[string]any{"command": "make"}}}}})
	}
	s.save(dir, "s.jsonl")
	sc := &scan{o: Options{Config: hookrouter.DefaultConfig()}, rep: &Report{}, router: &hookrouter.Router{Config: hookrouter.DefaultConfig()},
		rewrote: map[[2]string]string{}, seen: map[string]bool{}, pending: map[string]call{}}
	if err := sc.file(context.Background(), filepath.Join(dir, "s.jsonl")); err != nil {
		t.Fatal(err)
	}
	if len(sc.pending) > maxPending || len(sc.order) > maxPending || sc.rep.Calls != maxPending+500 {
		t.Errorf("%d pending, %d ordered, %d calls", len(sc.pending), len(sc.order), sc.rep.Calls)
	}
}

func TestDirs(t *testing.T) {
	if got := Encode("/Users/you/My Repo.v2/x_y"); got != "-Users-you-My-Repo-v2-x-y" {
		t.Errorf("%s", got)
	}
	claude, real := t.TempDir(), t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no symbolic links")
	}
	resolved, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{link, resolved} {
		if err := os.MkdirAll(filepath.Join(claude, "projects", Encode(p)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if got := Dirs(claude, link); len(got) != 2 {
		t.Errorf("%v", got)
	}
	if got := Dirs(claude, "/no/such/project"); len(got) != 0 {
		t.Errorf("%v", got)
	}
	// A directory name Glob would read as a pattern.
	odd := filepath.Join(t.TempDir(), "a[b]*c?")
	s := newSession(t, "s")
	s.bash("make", noise(400))
	s.save(odd, "s.jsonl")
	if rep := scanOf(t, odd, nil, nil); rep.Files != 1 {
		t.Errorf("%+v", rep)
	}
}

func TestSumMatchesTheRows(t *testing.T) {
	ok, bad := 0, 2
	day := time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)
	rows := []hookledger.Row{
		{Time: day, Route: hookledger.RouteWrap},
		{Time: day, Route: hookledger.RouteWrap, Raw: 10003, Compressed: 2000, ExitCode: &ok},
		{Time: day.AddDate(0, 0, 1), Route: hookledger.RouteWrap, Raw: 100, Compressed: 502, ExitCode: &bad, TeePath: "x"},
		{Time: day, Route: hookledger.RouteRead, Raw: 40001, Compressed: 1000},
		{Time: day, Route: hookledger.RouteGrep, Raw: 900, Compressed: 400},
		{Time: day, Route: hookledger.RoutePassthrough, Raw: 7},
		{Time: day, Route: hookledger.RouteDiff},
	}
	g := Sum(rows, 7, day)
	var raw, shown int64
	for _, r := range rows {
		if r.ExitCode != nil || r.Route == hookledger.RouteRead || r.Route == hookledger.RouteGrep {
			raw += r.Raw
			shown += r.Compressed
		}
	}
	if g.TotalRaw != raw || g.TotalShown != shown || g.TotalSaved != (raw-shown)/4 {
		t.Errorf("%+v", g)
	}
	if g.Wrap.Events != 2 || g.Wrap.Raw != 10103 || g.Wrap.Compressed != 2502 || g.Failed != 1 || g.Logs != 1 || g.Read.Events != 1 || g.Grep.Events != 1 || g.Decisions != 5 || g.Passed != 1 {
		t.Errorf("%+v", g)
	}
	// -402 bytes on the second day, rounded so that the days add up to the total.
	if len(g.ByDay) != 2 || g.ByDay[0].Date != "2026-12-01" || g.ByDay[0].Events != 3 || g.ByDay[1].Saved != -101 ||
		g.ByDay[0].Saved+g.ByDay[1].Saved != g.TotalSaved {
		t.Errorf("%+v", g.ByDay)
	}
	if g := Sum(nil, 7, day); g.TotalSaved != 0 || g.ByDay == nil {
		t.Errorf("%+v", g)
	}
}

func FuzzLine(f *testing.F) {
	f.Add([]byte(`{"message":{"content":[{"type":"tool_use","id":"a","name":"Bash","input":{"command":"make"}}]}}`))
	f.Add([]byte(`{"message":{"content":[{"type":"tool_result","tool_use_id":"a","content":[{"text":"x"}]}]}}`))
	f.Fuzz(func(_ *testing.T, b []byte) {
		if len(strings.TrimSpace(string(b))) == 0 {
			return
		}
		s := &scan{o: Options{Config: hookrouter.DefaultConfig()}, rep: &Report{}, router: &hookrouter.Router{Config: hookrouter.DefaultConfig()},
			rewrote: map[[2]string]string{}, seen: map[string]bool{}, pending: map[string]call{"a": {tool: "Bash", target: "make", whole: true}},
			shell: map[string]*Family{}, reads: map[string]*Navigation{}, greps: map[[2]string]*Navigation{}, files: map[string]*hookindex.File{}}
		s.line(context.Background(), b)
	})
}
