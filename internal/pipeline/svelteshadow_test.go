package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// fakeNode stands in for `node svelte2tsx.cjs <module> <work>`: it answers
// for src/Counter.svelte with the golden output of the real svelte2tsx and
// refuses every other component, as svelte2tsx does one it cannot parse.
type fakeNode struct {
	exit int
	// err is node failing to start or being killed, with stderr so far.
	err error
	// cancel is the pass being cancelled while node runs.
	cancel func()
	jobs   []svelteJob
	ran    int
}

func (f *fakeNode) LookPath(file string) (string, error) {
	if file != "node" {
		return "", os.ErrNotExist
	}
	return filepath.Join(os.TempDir(), "graphlume-fake-bin", "node"), nil
}

func (f *fakeNode) Run(_ context.Context, c indexer.Command) (indexer.Result, error) {
	f.ran++
	if f.err != nil {
		return indexer.Result{Stderr: []byte("node: out of memory\n    at ...")}, f.err
	}
	if f.cancel != nil {
		f.cancel()
		return indexer.Result{}, context.Canceled
	}
	if f.exit != 0 {
		return indexer.Result{ExitCode: f.exit, Stderr: []byte("Error: Cannot find module 'svelte/compiler'\n    at ...")}, nil
	}
	if script, err := os.ReadFile(c.Args[0]); err != nil || !bytes.Equal(script, svelte2tsxScript) {
		return indexer.Result{}, errors.New("node was not given GraphLume's own driver")
	}
	work := c.Args[2]
	raw, err := os.ReadFile(filepath.Join(work, "manifest.json"))
	if err != nil {
		return indexer.Result{}, err
	}
	if err := json.Unmarshal(raw, &f.jobs); err != nil {
		return indexer.Result{}, err
	}
	if err := os.MkdirAll(filepath.Join(work, "out"), 0o700); err != nil {
		return indexer.Result{}, err
	}
	for _, j := range f.jobs {
		if j.Filename != "src/Counter.svelte" {
			continue
		}
		n := filepath.Join(work, "out", strconv.Itoa(j.N))
		for from, to := range map[string]string{"Counter.svelte.ts.golden": n + ".ts", "Counter.svelte.ts.map.json": n + ".map.json"} {
			b, err := os.ReadFile(filepath.Join("testdata", "svelte", from))
			if err != nil {
				return indexer.Result{}, err
			}
			if err := os.WriteFile(to, b, 0o600); err != nil {
				return indexer.Result{}, err
			}
		}
	}
	return indexer.Result{}, nil
}

const plainComponent = "<script>\nlet a = 1;\n</script>\n<p>{a}</p>\n"

// svelteRepo writes src/Counter.svelte (the fixture), src/Plain.svelte, a
// link src/Link.svelte to a component outside the root, and src/a.ts, and
// returns the root and the index's file list for them.
func svelteRepo(t *testing.T) (string, []model.File) {
	t.Helper()
	root := t.TempDir()
	counter, err := os.ReadFile(filepath.Join("testdata", "svelte", "Counter.svelte"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	for p, b := range map[string][]byte{"src/Counter.svelte": counter, "src/Plain.svelte": []byte(plainComponent), "src/a.ts": []byte("export const a = 1;\n")} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(p)), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(t.TempDir(), "Secret.svelte")
	if err := os.WriteFile(outside, []byte("<script>\nexport const secret = 1;\n</script>\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "src", "Link.svelte")); err != nil {
		t.Fatal(err)
	}
	return root, []model.File{
		{Path: "src/Counter.svelte", Language: "svelte"},
		{Path: "src/Plain.svelte", Language: "svelte"},
		{Path: "src/Link.svelte", Language: "svelte"},
		{Path: "src/a.ts", Language: "typescript"},
	}
}

var tsRoot = []indexer.Project{{Language: indexer.LangTypeScript, Dir: "."}}

func TestStageSvelteShadowsConvertsWithSvelte2TSX(t *testing.T) {
	root, files := svelteRepo(t)
	fake := &fakeNode{}
	conv := &svelteConverter{runner: fake, node: "/fake/node", module: "/fake/svelte2tsx", version: "0.7.63", timeout: time.Minute}
	ss, written := stageSvelteShadows(root, convertSvelte(context.Background(), root, tsRoot, files, conv, nil))
	defer removeAll(written)

	if len(written) != 2 || len(ss.byMirror) != 2 {
		t.Fatalf("written %v, mirrors %v: want Counter and Plain, never the link", written, ss.byMirror)
	}
	golden, _ := os.ReadFile(filepath.Join("testdata", "svelte", "Counter.svelte.ts.golden"))
	if got, _ := os.ReadFile(filepath.Join(root, "src", "Counter.svelte.ts")); !bytes.Equal(got, golden) {
		t.Error("Counter's mirror is not svelte2tsx's output")
	}
	if ss.byMirror["src/Counter.svelte.ts"].Map == nil {
		t.Error("Counter's mirror has no map")
	}
	plain := ss.byMirror["src/Plain.svelte.ts"]
	if plain == nil || plain.Map != nil {
		t.Fatalf("Plain: %+v; svelte2tsx refused it, so its mirror is its <script> block", plain)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "src", "Plain.svelte.ts")); len(got) != len(plainComponent) || !strings.Contains(string(got), "let a = 1;") || strings.Contains(string(got), "<p>") {
		t.Errorf("Plain's mirror %q", got)
	}
	if len(fake.jobs) != 2 || !fake.jobs[0].TS || fake.jobs[1].TS {
		t.Errorf("jobs %+v: want Counter as TypeScript and Plain as JavaScript", fake.jobs)
	}
}

func TestStageSvelteShadowsFallsBackWhenSvelte2TSXFails(t *testing.T) {
	root, files := svelteRepo(t)
	conv := &svelteConverter{runner: &fakeNode{exit: 1}, node: "/fake/node", module: "/fake/svelte2tsx", version: "0.7.63", timeout: time.Minute}
	ss, written := stageSvelteShadows(root, convertSvelte(context.Background(), root, tsRoot, files, conv, nil))
	defer removeAll(written)
	if len(written) != 2 {
		t.Fatalf("written %v", written)
	}
	for m, s := range ss.byMirror {
		if s.Map != nil {
			t.Errorf("%s has a map although svelte2tsx did not run", m)
		}
	}
}

func TestStageSvelteShadowsWithoutSvelte2TSX(t *testing.T) {
	root, files := svelteRepo(t)
	ss, written := stageSvelteShadows(root, convertSvelte(context.Background(), root, tsRoot, files, nil, nil))
	defer removeAll(written)
	if len(written) != 2 || ss.byMirror["src/Counter.svelte.ts"] == nil || ss.byMirror["src/Counter.svelte.ts"].Map != nil {
		t.Fatalf("written %v, mirrors %v: want both as <script>-only mirrors", written, ss.byMirror)
	}
}

func TestStageSvelteShadowsLeavesAUserFileAlone(t *testing.T) {
	root, files := svelteRepo(t)
	mine := filepath.Join(root, "src", "Counter.svelte.ts")
	if err := os.WriteFile(mine, []byte("// mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ss, written := stageSvelteShadows(root, convertSvelte(context.Background(), root, tsRoot, files, nil, nil))
	defer removeAll(written)
	if got, _ := os.ReadFile(mine); string(got) != "// mine\n" {
		t.Fatalf("the user's file was overwritten: %q", got)
	}
	for _, w := range written {
		if w == mine {
			t.Fatal("the user's file was recorded as staged, so it would be removed afterwards")
		}
	}
	if ss.byMirror["src/Counter.svelte.ts"] != nil {
		t.Error("a mirror was recorded for a path GraphLume did not write")
	}
}

func TestStageSvelteShadowsOnlyInTypeScriptProjects(t *testing.T) {
	root, files := svelteRepo(t)
	ss, written := stageSvelteShadows(root, convertSvelte(context.Background(), root, []indexer.Project{{Language: indexer.LangPython, Dir: "."}}, files, nil, nil))
	if len(written) != 0 || len(ss.byMirror) != 0 {
		t.Fatalf("staged %v outside any TypeScript project", written)
	}
}

func removeAll(paths []string) {
	for _, p := range paths {
		_ = os.Remove(p)
	}
}

// A <script>-only mirror is told the component's text, so a lone "\r" in it
// leaves the mirror unmapped (see otherLineBreak).
func TestStageSvelteShadowsScriptOnlyMirrorSeesTheComponent(t *testing.T) {
	root, files := svelteRepo(t)
	if err := os.WriteFile(filepath.Join(root, "src", "Plain.svelte"), []byte("<script>\nlet s = \"\r\";\nlet a = 1;\n</script>\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ss, written := stageSvelteShadows(root, convertSvelte(context.Background(), root, tsRoot, files, nil, nil))
	defer removeAll(written)
	plain := ss.byMirror["src/Plain.svelte.ts"]
	if plain == nil {
		t.Fatal("Plain has no mirror")
	}
	if got, ok := plain.mapName(rng(2, 4, 2, 5)); ok {
		t.Errorf("a in a component with a lone CR kept at %v", got)
	}
	if got, ok := ss.byMirror["src/Counter.svelte.ts"].mapName(rng(4, 5, 4, 10)); !ok || got != rng(4, 5, 4, 10) {
		t.Errorf("Counter, with no such break, moved: %v, %v", got, ok)
	}
}

// A conversion that failed as a whole is reported, with node's first line
// of output; svelte2tsx refusing a component is not a failure.
func TestConvertSvelteReportsAProcessFailure(t *testing.T) {
	root, files := svelteRepo(t)
	newConv := func(f *fakeNode) *svelteConverter {
		return &svelteConverter{runner: f, node: "/fake/node", module: "/fake/svelte2tsx", version: "0.7.63", timeout: time.Minute}
	}
	if prep := convertSvelte(context.Background(), root, tsRoot, files, newConv(&fakeNode{}), nil); prep.convertFailed || prep.cancelled || len(prep.done) != 1 {
		t.Errorf("Plain refused, Counter converted: failed %v, cancelled %v, %d converted", prep.convertFailed, prep.cancelled, len(prep.done))
	}
	for _, f := range []*fakeNode{{exit: 1}, {err: errors.New("signal: killed")}} {
		if prep := convertSvelte(context.Background(), root, tsRoot, files, newConv(f), nil); !prep.convertFailed || len(prep.done) != 0 {
			t.Errorf("exit %d, err %v: failed %v, %d converted", f.exit, f.err, prep.convertFailed, len(prep.done))
		}
	}
	_, diag, err := newConv(&fakeNode{err: errors.New("signal: killed")}).convert(context.Background(), []svelteInput{{path: "src/A.svelte", src: []byte("<p/>")}})
	if err == nil || diag != "node: out of memory" {
		t.Errorf("err %v, diag %q: want node's first line kept with the error", err, diag)
	}
}

// A pass cancelled while svelte2tsx runs stages nothing, not even
// <script>-only mirrors.
func TestStageSvelteShadowsAfterCancelStagesNothing(t *testing.T) {
	root, files := svelteRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conv := &svelteConverter{runner: &fakeNode{cancel: cancel}, node: "/fake/node", module: "/fake/svelte2tsx", version: "0.7.63", timeout: time.Minute}
	prep := convertSvelte(ctx, root, tsRoot, files, conv, nil)
	if !prep.cancelled {
		t.Fatal("the cancel was not seen")
	}
	ss, written := stageSvelteShadows(root, prep)
	defer removeAll(written)
	if len(written) != 0 || len(ss.byMirror) != 0 {
		t.Fatalf("staged %v after a cancel", written)
	}
}
