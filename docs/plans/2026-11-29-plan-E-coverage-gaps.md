# E. Coverage Gaps (Svelte through svelte2tsx; compatibility run at a terminal) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Svelte components get compiler proof (scip-typescript reading the TypeScript the pinned svelte2tsx makes of them, every position mapped back to the component through svelte2tsx's source map), and the compatibility run can measure the user who answers "y" at a terminal.

**Architecture:** E1: when a TypeScript project is indexed, each `.svelte` component in the index gets a mirror `<component>.svelte.ts` written beside it for the run. With svelte2tsx installed (a pinned npm *library*, run by node through a small script embedded in the binary) the mirror is the whole component as TypeScript, markup included; otherwise it is the existing `<script>`-only mirror. After scip-typescript runs, the `.scip` file is rewritten in place before it is cached: each mirror document is renamed to its component, each occurrence is moved through the source map to the component line and column, or dropped when the map does not place it exactly on the same text, and every SCIP symbol that names a mirror file is renamed to name the component. Nothing that names a mirror reaches the cache, the import or the graph. E2: `scripts/compat/run.sh` gains `COMPAT_TTY_YES=1`, which runs `init` through `scripts/compat/tty_yes.py` (a pseudo-terminal that answers "y" to every question) and records the mode per repository.

**Tech Stack:** Go 1.26 (no new module dependency; `github.com/scip-code/scip/bindings/go/scip` and `google.golang.org/protobuf` are already direct), node (already required by scip-typescript), svelte2tsx 0.7.63 (pinned), POSIX sh, Python 3 standard library.

Design: `docs/plans/2026-11-29-perf-coverage-release-design.md`, section E.

---

## Read this first: where this plan departs from the design, and why

These were found by reading the code and svelte2tsx 0.7.63 itself. Each one is load-bearing for the tasks below.

1. **The mirror is `<component>.svelte.ts`, not `.svelte.tsx`.** svelte2tsx 0.7 emits plain TypeScript (`svelteHTML.createElement(...)` calls, not JSX; it parses component scripts as `ScriptKind.TS` itself). Parsed as TSX, a component's own `<T>value` casts and `<T>(x: T) => x` generic arrows are syntax errors. SvelteKit's generated `.svelte-kit/tsconfig.json` includes `src/**/*.ts`, not `*.tsx`, so a `.tsx` mirror would be read only when something imports it (route components never are). The existing mirror (`internal/pipeline/compilerindex_vue.go`) and path mapper (`internal/resolve/scip/paths.go`) already use `.svelte.ts`. The "no shadow path in the index" check below covers both `.svelte.ts` and `.svelte.tsx`.
2. **svelte2tsx has no command.** The npm package has no `bin`; it is a library (`svelte2tsx(code, {filename, isTsFile, mode})` returning `{code, map}`). Its pin today says `Binary: "svelte2tsx"` with `--version`, so `Provisioner.Available` can never find it and an install would end in "installed but svelte2tsx is not on PATH"; nothing offers it either. Task 3 makes it a library pin found by its package directory under `~/.graphlume/npm`; Task 6 adds the node script that calls it.
3. **svelte2tsx's source maps are usable.** It returns `str.generateMap({ hires: true, source: filename })` (magic-string): one segment per character of text copied from the component, in UTF-16 columns, the unit scip-typescript counts in. A version-3 VLQ decoder is ~150 lines with tests (Task 1); no dependency is added.
4. **svelte2tsx needs `svelte/compiler` and `typescript`,** which are its *peer* dependencies. npm 7+ installs peers with the package, at whatever version their range resolves to on the day (svelte `^5`), so the pinned tarball digest covers svelte2tsx only, not the svelte compiler that parses the component. This is the same class as scip-typescript's own dependency ranges, but svelte2tsx's output can change with the svelte release. **Owner decision (2026-11-29): pin them** — Task 3b packs `svelte` and `typescript` at exact versions, checks their own digests, and installs them with svelte2tsx using `--legacy-peer-deps`.
5. **A `<script>`-only mirror already exists** (`stageSvelteMirrors`, since 2026-11-25) and is why sveltekit is not at 0%. It stays as the fallback when svelte2tsx is not installed, is under the container runner, or cannot convert a component.
6. **Positions are not the only leak.** scip-typescript's symbols embed the file name (`` src/`Counter.svelte.ts`/increment(). ``), and the graph stores SCIP symbols verbatim as FQNs. So the `.scip` file is rewritten (paths, positions *and* symbols) right after the run and before the cache key is written; a reused or pulled index therefore never carries a mirror name either. (`.vue.ts` mirrors have the same symbol leak; out of scope, not touched.)
7. **SvelteKit imports go through `$lib`.** The sveltekit corpus repository has no `tsconfig.json`, only a `jsconfig.json` that extends `.svelte-kit/tsconfig.json`, which does not exist before `svelte-kit sync`; scip-typescript runs with `--infer-tsconfig`, which knows nothing of `$lib`, so a mirror's `import X from '$lib/X.svelte'` resolves to nothing. Task 5 gives a Svelte project without a `tsconfig.json` the stand-in tsconfig GraphLume already writes for Nuxt/SvelteKit fallbacks, with `$lib` → `src/lib` (the default; `kit.alias` in `svelte.config.js` is program text and is not read).
8. **At a terminal, resolve hands the compiler indexers to a background `graphlume enrich`** (`internal/cli/enrich.go`, `backgroundEnrichment`). A pseudo-terminal run that did nothing about it would record `status` before any proof landed and then delete the clone under the background process. `tty_yes.py` sets `GRAPHLUME_ENRICH=foreground`, the documented switch.
9. **The compatibility PATH deliberately leaves rust-analyzer out,** so a "y" to "Install rust-analyzer with rustup now?" could never take effect there: rustup installs the component behind the `rust-analyzer` proxy in `$CARGO_HOME/bin`, which a real rustup user has on PATH. In the terminal mode only, run.sh links that proxy into its shim. On a machine where the component is already installed, rust then runs without the question being asked; the offer path itself is only exercised where the component is missing.
10. **Answering "y" to everything installs on the machine.** Toolchain offers run Homebrew (the .NET SDK, a JDK, ...) and rustup, outside the throwaway HOME. The run.sh header says so. Section F's "15 repositories in both modes" gate will therefore install those toolchains; that is an owner decision.

Not changed, noted: `internal/indexer/svelte.go` (`PrepareSvelteShadow`, `.graphlume/shadow/svelte`) is referenced only by its own test; `graphlume indexers install` installs only per-step indexers, so svelte2tsx is offered by `graphlume init --indexers` (and accepted by `--yes`), not by `indexers install`.

---

## Before you start

- [ ] **Work on a branch, not a detached HEAD or `main`.**

Run: `cd /Users/satyendra/Documents/AI-TOOLS/graphlume && git status -sb | head -1`
If it shows `HEAD (no branch)` or `main`, run `git switch -c plan-e-coverage-gaps`.

- [ ] **Record the baseline of the packages this plan touches.**

Run: `go test ./internal/indexer/ ./internal/pipeline/ ./internal/resolve/scip/ 2>&1 | tail -5`
Expected: three `ok` lines. If anything fails before you change code, stop and report it; do not fix it inside this plan.

Commit rules for every task: `git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "..."`, no AI attribution, never push. This plan file stays uncommitted. No `t.Skip`, retries, longer timeouts, build tags (other than platform pairs), `//nolint` or `#nosec`, or weakened assertions: if lint flags new code, restructure the code.

---

## File structure

| File | Responsibility |
|---|---|
| Create `internal/sourcemap/sourcemap.go` | Decode a version-3 source map; exact lookup of one generated column. |
| Create `internal/sourcemap/sourcemap_test.go` | VLQ and mapping vectors, malformed maps refused. |
| Create `internal/resolve/scip/rewrite.go` | Stream a `.scip` file through an editor, same size limits as ingest. |
| Create `internal/resolve/scip/rewrite_test.go` | Edit, drop, external symbols, refusals. |
| Modify `internal/indexer/provision.go` | `Pin.Library`; svelte2tsx as a library pin; `NPMModuleDir`, `Svelte2TSXPin`, library lookup in `Available` and `locateInstalled`. |
| Create `internal/indexer/library_test.go` | Found by package dir at the pinned version only; installs into the npm prefix. |
| Create `internal/indexer/sveltekit.go` | `hasSvelteConfig`, `svelteProjects`, `svelteStandIn`. |
| Create `internal/indexer/sveltekit_test.go` | Svelte projects, setup offer, `$lib` stand-in. |
| Modify `internal/indexer/orchestrate.go` | `Plan.SvelteProjects`, `Plan.Svelte2TSX`. |
| Modify `internal/indexer/guide.go` | Offer svelte2tsx as a pinned `[Y/n]` indexer. |
| Modify `internal/indexer/run.go` | Svelte stand-in tsconfig; `$lib` in every stand-in of a Svelte project. |
| Create `internal/pipeline/svelte2tsx.cjs` | Node driver: components in, TypeScript and maps out, in a scratch dir. |
| Create `internal/pipeline/testdata/svelte/Counter.svelte` (+ `.svelte.ts.golden`, `.svelte.ts.map.json`) | Hand-labelled component and the real svelte2tsx output for it. |
| Create `internal/pipeline/svelteremap.go` | Mirror-to-component mapping, symbol renaming, in-place index rewrite. |
| Create `internal/pipeline/svelteremap_test.go` | Exact-only mapping on a tiny map and on the golden fixture; rewrite leaves no mirror name. |
| Create `internal/pipeline/svelteshadow.go` | Run svelte2tsx; stage mirrors (converted or `<script>`-only). |
| Create `internal/pipeline/svelteshadow_test.go` | Staging with a fake node, fallbacks, user files, symlinks. |
| Modify `internal/pipeline/compilerindex.go` | Wire staging, cache key, rewrite, notes. |
| Modify `internal/pipeline/compilerindex_vue.go`, `compilerindex_vue_test.go` | Remove `stageSvelteMirrors` and its test (replaced). |
| Modify `internal/pipeline/compilerindex_test.go` | `fakeIndexers` can report a Svelte mirror document. |
| Create `internal/pipeline/compilerindex_svelte_test.go` | End to end through `RunCompilerIndexers`. |
| Modify `scripts/compat/notes.md` | The sveltekit sentence, with the measured number. |
| Create `scripts/compat/tty_yes.py`, `scripts/compat/tty_yes_test.py` | Pseudo-terminal driver and its test. |
| Modify `scripts/compat/run.sh`, `scripts/compat/report.py` | `COMPAT_TTY_YES`, mode recorded and reported. |

---

### Task 1: Source map decoding

**Files:**
- Create: `internal/sourcemap/sourcemap.go`
- Test: `internal/sourcemap/sourcemap_test.go`

- [ ] **Step 1: Write the failing test**

```go
package sourcemap

import (
	"errors"
	"reflect"
	"testing"
)

func TestVLQ(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int64
	}{{"A", 0}, {"C", 1}, {"D", -1}, {"gB", 16}, {"2H", 123}, {"3H", -123}} {
		got, next, err := vlq(tc.in, 0)
		if err != nil || got != tc.want || next != len(tc.in) {
			t.Errorf("vlq(%q) = %d, %d, %v; want %d, %d, nil", tc.in, got, next, err, tc.want, len(tc.in))
		}
	}
}

func TestDecodeAccumulatesAcrossLines(t *testing.T) {
	got, err := Decode("AAAA;AACA,EAAE;;C")
	if err != nil {
		t.Fatal(err)
	}
	want := [][]Segment{
		{{GenCol: 0, HasSource: true, Line: 0, Col: 0}},
		{{GenCol: 0, HasSource: true, Line: 1, Col: 0}, {GenCol: 2, HasSource: true, Line: 1, Col: 2}},
		nil,
		{{GenCol: 1}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Decode = %+v\nwant     %+v", got, want)
	}
}

func TestDecodeRefusesMalformedMappings(t *testing.T) {
	for _, in := range []string{"A$", "AA", "AAAAAA", "g", "AAAD"} {
		if _, err := Decode(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("Decode(%q) err = %v, want ErrInvalid", in, err)
		}
	}
}

func TestParseAndExact(t *testing.T) {
	m, err := Parse([]byte(`{"version":3,"sources":["Counter.svelte"],"names":[],"mappings":"AAAA,CAAC;AACA"}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Sources) != 1 || m.Sources[0] != "Counter.svelte" {
		t.Fatalf("sources %v", m.Sources)
	}
	if s, ok := m.Exact(0, 1); !ok || s != (Segment{GenCol: 1, HasSource: true, Line: 0, Col: 1}) {
		t.Errorf("Exact(0,1) = %+v, %v", s, ok)
	}
	if s, ok := m.Exact(1, 0); !ok || s != (Segment{GenCol: 0, HasSource: true, Line: 1, Col: 1}) {
		t.Errorf("Exact(1,0) = %+v, %v", s, ok)
	}
	// No segment of its own: the one before it is not stretched to cover it.
	for _, p := range [][2]int32{{0, 2}, {2, 0}, {-1, 0}} {
		if s, ok := m.Exact(p[0], p[1]); ok {
			t.Errorf("Exact(%d,%d) = %+v, want none", p[0], p[1], s)
		}
	}
}

func TestExactRefusesDisagreeingSegments(t *testing.T) {
	m, err := Parse([]byte(`{"version":3,"sources":["a"],"mappings":"AAAA,AACA"}`))
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := m.Exact(0, 0); ok {
		t.Errorf("two segments at one column that disagree gave %+v", s)
	}
}

func TestParseRefuses(t *testing.T) {
	for _, in := range []string{
		`not json`,
		`{"version":2,"sources":["a"],"mappings":"AAAA"}`,
		`{"version":3,"sections":[{"offset":{"line":0,"column":0},"map":{}}]}`,
		`{"version":3,"sources":["a"],"mappings":"AEAA"}`,
	} {
		if _, err := Parse([]byte(in)); !errors.Is(err, ErrInvalid) {
			t.Errorf("Parse(%s) err = %v, want ErrInvalid", in, err)
		}
	}
}
```

- [ ] **Step 2: Run it to make sure it fails**

Run: `go test ./internal/sourcemap/`
Expected: FAIL, the package has no non-test Go files (`no non-test Go files` or `undefined: vlq`).

- [ ] **Step 3: Write the implementation**

```go
// Package sourcemap reads version 3 source maps: what a code generator such
// as svelte2tsx writes beside its output to say which position of the
// original each position of the output came from.
//
// Only what GraphLume needs is decoded: generated line and column to source,
// line and column. Names are skipped. Columns are in whatever unit the
// generator counted; for a JavaScript tool that is UTF-16 code units, the
// unit scip-typescript counts in.
package sourcemap

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

// ErrInvalid is returned for a map that does not decode.
var ErrInvalid = errors.New("sourcemap: invalid")

// Segment is one mapping: GenCol is its generated column and, when
// HasSource, it came from Source (an index into Map.Sources) at Line and
// Col. All are 0-based.
type Segment struct {
	GenCol    int32
	HasSource bool
	Source    int32
	Line      int32
	Col       int32
}

// Map is a decoded source map.
type Map struct {
	Sources []string
	lines   [][]Segment
}

type rawMap struct {
	Version  int             `json:"version"`
	Sources  []string        `json:"sources"`
	Mappings string          `json:"mappings"`
	Sections json.RawMessage `json:"sections"`
}

// Parse decodes a version 3 source map. An index map (one with "sections")
// and any other version are refused, as is a segment naming a source the
// map does not list.
func Parse(b []byte) (*Map, error) {
	var r rawMap
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if r.Version != 3 {
		return nil, fmt.Errorf("%w: version %d, want 3", ErrInvalid, r.Version)
	}
	if len(r.Sections) > 0 {
		return nil, fmt.Errorf("%w: an index map (sections) is not read", ErrInvalid)
	}
	lines, err := Decode(r.Mappings)
	if err != nil {
		return nil, err
	}
	for _, l := range lines {
		for _, s := range l {
			if s.HasSource && int(s.Source) >= len(r.Sources) {
				return nil, fmt.Errorf("%w: a segment names source %d of %d", ErrInvalid, s.Source, len(r.Sources))
			}
		}
	}
	return &Map{Sources: r.Sources, lines: lines}, nil
}

// Exact returns the segment that starts at exactly this generated line and
// column. A column with no segment of its own has no answer: the segment
// before it is not stretched to cover it, because that is how text a
// generator inserted gets attributed to the source text it was inserted
// beside. Two segments at one column that disagree have no answer either.
func (m *Map) Exact(line, col int32) (Segment, bool) {
	if m == nil || line < 0 || int(line) >= len(m.lines) {
		return Segment{}, false
	}
	segs := m.lines[line]
	i := sort.Search(len(segs), func(i int) bool { return segs[i].GenCol >= col })
	if i == len(segs) || segs[i].GenCol != col {
		return Segment{}, false
	}
	for j := i + 1; j < len(segs) && segs[j].GenCol == col; j++ {
		if segs[j] != segs[i] {
			return Segment{}, false
		}
	}
	return segs[i], true
}

// Decode reads the "mappings" field: one entry per generated line, each the
// line's segments in column order. Generated columns restart at every line;
// source index, line and column carry on across the whole field.
func Decode(mappings string) ([][]Segment, error) {
	var out [][]Segment
	var line []Segment
	var genCol, src, srcLine, srcCol int64
	for i := 0; ; {
		if i == len(mappings) || mappings[i] == ';' {
			sort.SliceStable(line, func(a, b int) bool { return line[a].GenCol < line[b].GenCol })
			out = append(out, line)
			if i == len(mappings) {
				return out, nil
			}
			line, genCol = nil, 0
			i++
			continue
		}
		if mappings[i] == ',' {
			i++
			continue
		}
		var f [5]int64
		n := 0
		for i < len(mappings) && mappings[i] != ',' && mappings[i] != ';' {
			if n == len(f) {
				return nil, fmt.Errorf("%w: a segment has more than five fields", ErrInvalid)
			}
			v, next, err := vlq(mappings, i)
			if err != nil {
				return nil, err
			}
			f[n], n, i = v, n+1, next
		}
		if n != 1 && n != 4 && n != 5 {
			return nil, fmt.Errorf("%w: a segment has %d fields", ErrInvalid, n)
		}
		genCol += f[0]
		var seg Segment
		var ok bool
		if seg.GenCol, ok = narrow(genCol); !ok {
			return nil, fmt.Errorf("%w: generated column %d", ErrInvalid, genCol)
		}
		if n >= 4 {
			src, srcLine, srcCol = src+f[1], srcLine+f[2], srcCol+f[3]
			s, ok1 := narrow(src)
			l, ok2 := narrow(srcLine)
			c, ok3 := narrow(srcCol)
			if !ok1 || !ok2 || !ok3 {
				return nil, fmt.Errorf("%w: source position %d:%d:%d", ErrInvalid, src, srcLine, srcCol)
			}
			seg.HasSource, seg.Source, seg.Line, seg.Col = true, s, l, c
		}
		line = append(line, seg)
	}
}

// narrow returns v as an int32 when it is a position a map can hold: not
// negative, and within int32.
func narrow(v int64) (int32, bool) {
	if v < 0 || v > math.MaxInt32 {
		return 0, false
	}
	return int32(v), true
}

const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

// vlq reads the base64 VLQ value of s that starts at i, and returns it and
// the index after it.
func vlq(s string, i int) (int64, int, error) {
	var v int64
	for shift := 0; ; shift += 5 {
		if i >= len(s) {
			return 0, i, fmt.Errorf("%w: a value ends in the middle", ErrInvalid)
		}
		if shift > 30 {
			return 0, i, fmt.Errorf("%w: a value is too large", ErrInvalid)
		}
		d := strings.IndexByte(alphabet, s[i])
		if d < 0 {
			return 0, i, fmt.Errorf("%w: %q is not base64", ErrInvalid, s[i])
		}
		i++
		v |= int64(d&31) << shift
		if d&32 == 0 {
			break
		}
	}
	if v&1 == 1 {
		return -(v >> 1), i, nil
	}
	return v >> 1, i, nil
}
```

- [ ] **Step 4: Run the tests**

Run: `go test ./internal/sourcemap/ -v 2>&1 | tail -15`
Expected: every test `--- PASS`, last line `ok  	github.com/satyendrakumarsingh/graphlume/internal/sourcemap`.

- [ ] **Step 5: Lint the new package**

Run: `go vet ./internal/sourcemap/ && golangci-lint run ./internal/sourcemap/`
Expected: no output. (If gosec reports G115 on `int32(v)` in `narrow`, the bound check is already in the same function; restructure rather than suppress, for example by comparing against `int64(math.MaxInt32)` explicitly.)

- [ ] **Step 6: Commit**

```bash
git add internal/sourcemap/
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "sourcemap: decode version 3 source maps, exact column lookup only"
```

---

### Task 2: Rewriting a SCIP index as a stream

**Files:**
- Create: `internal/resolve/scip/rewrite.go`
- Test: `internal/resolve/scip/rewrite_test.go`

- [ ] **Step 1: Write the failing test**

```go
package scip

import (
	"bytes"
	"context"
	"errors"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/proto"
)

func TestRewriteEditsDocumentsAndKeepsTheRest(t *testing.T) {
	idx := &scippb.Index{
		Metadata: &scippb.Metadata{ProjectRoot: "file:///repo", ToolInfo: &scippb.ToolInfo{Name: "scip-typescript", Version: "0.3.14"}},
		Documents: []*scippb.Document{
			{RelativePath: "a.ts", Language: "typescript"},
			{RelativePath: "drop.ts", Language: "typescript"},
			{RelativePath: "b.ts", Language: "typescript"},
		},
		ExternalSymbols: []*scippb.SymbolInformation{{Symbol: "npm ext 1.0.0 `x.ts`/y."}},
	}
	raw, err := proto.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err = Rewrite(context.Background(), bytes.NewReader(raw), &out, Options{}, Editor{
		Document: func(d *scippb.Document) bool {
			if d.GetRelativePath() == "drop.ts" {
				return false
			}
			d.RelativePath = "src/" + d.GetRelativePath()
			return true
		},
		External: func(si *scippb.SymbolInformation) { si.Symbol += "z." },
	})
	if err != nil {
		t.Fatal(err)
	}
	var got scippb.Index
	if err := proto.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.GetMetadata().GetToolInfo().GetName() != "scip-typescript" {
		t.Errorf("metadata %v", got.GetMetadata())
	}
	var paths []string
	for _, d := range got.GetDocuments() {
		paths = append(paths, d.GetRelativePath())
	}
	if len(paths) != 2 || paths[0] != "src/a.ts" || paths[1] != "src/b.ts" {
		t.Errorf("documents %v, want [src/a.ts src/b.ts]", paths)
	}
	if es := got.GetExternalSymbols(); len(es) != 1 || es[0].GetSymbol() != "npm ext 1.0.0 `x.ts`/y.z." {
		t.Errorf("external symbols %v", es)
	}
}

func TestRewriteRefusesAnIndexWithoutMetadata(t *testing.T) {
	raw, err := proto.Marshal(&scippb.Index{Documents: []*scippb.Document{{RelativePath: "a.ts"}}})
	if err != nil {
		t.Fatal(err)
	}
	err = Rewrite(context.Background(), bytes.NewReader(raw), &bytes.Buffer{}, Options{}, Editor{})
	if !errors.Is(err, ErrNoMetadata) {
		t.Fatalf("err = %v, want ErrNoMetadata", err)
	}
}

func TestRewriteRefusesAnOversizedMessage(t *testing.T) {
	raw, err := proto.Marshal(&scippb.Index{Metadata: &scippb.Metadata{ProjectRoot: "file:///a/very/long/project/root/path"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := Rewrite(context.Background(), bytes.NewReader(raw), &bytes.Buffer{}, Options{MaxMessageBytes: 16}, Editor{}); err == nil {
		t.Fatal("a message over the limit was read")
	}
}
```

- [ ] **Step 2: Run it to make sure it fails**

Run: `go test ./internal/resolve/scip/ -run TestRewrite`
Expected: FAIL with `undefined: Rewrite` and `undefined: Editor`.

- [ ] **Step 3: Write the implementation**

```go
package scip

import (
	"bufio"
	"context"
	"fmt"
	"io"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

// Editor changes an index while Rewrite copies it.
type Editor struct {
	// Document may change d in place; returning false leaves it out.
	Document func(d *scippb.Document) bool
	// External may change an external symbol in place.
	External func(si *scippb.SymbolInformation)
}

// The Index fields of scip.proto.
const (
	fieldMetadata        protowire.Number = 1
	fieldDocuments       protowire.Number = 2
	fieldExternalSymbols protowire.Number = 3
)

// Rewrite copies the index read from r to w one message at a time, passing
// each document and external symbol through ed. Memory is bounded by the
// largest document, as in Ingest, and Ingest's limits apply: the index is
// read through the framing check that refuses an oversized message before
// it is allocated, and a parser panic on a malformed index is an error.
func Rewrite(ctx context.Context, r io.Reader, w io.Writer, opts Options, ed Editor) (err error) {
	if opts.MaxBytes == 0 {
		opts.MaxBytes = DefaultMaxBytes
	}
	if opts.MaxMessageBytes <= 0 {
		opts.MaxMessageBytes = DefaultMaxMessageBytes
	}
	editing := false
	defer func() {
		if p := recover(); p != nil {
			if editing {
				panic(p)
			}
			err = fmt.Errorf("scip: malformed index: recovered from %v", p)
		}
	}()
	counted := &framingReader{r: r, max: opts.MaxBytes, maxMessage: opts.MaxMessageBytes}
	in := bufio.NewReaderSize(counted, 64<<10)
	out := bufio.NewWriterSize(w, 64<<10)
	var frame []byte
	write := func(field protowire.Number, m proto.Message) error {
		b, merr := proto.Marshal(m)
		if merr != nil {
			return merr
		}
		frame = protowire.AppendTag(frame[:0], field, protowire.BytesType)
		frame = protowire.AppendBytes(frame, b)
		_, werr := out.Write(frame)
		return werr
	}
	sawMetadata := false
	v := scippb.IndexVisitor{
		VisitMetadata: func(_ context.Context, m *scippb.Metadata) error {
			sawMetadata = true
			return write(fieldMetadata, m)
		},
		VisitDocument: func(_ context.Context, d *scippb.Document) error {
			if !sawMetadata {
				return ErrNoMetadata
			}
			if ed.Document != nil {
				editing = true
				keep := ed.Document(d)
				editing = false
				if !keep {
					return nil
				}
			}
			return write(fieldDocuments, d)
		},
		VisitExternalSymbol: func(_ context.Context, si *scippb.SymbolInformation) error {
			if ed.External != nil {
				editing = true
				ed.External(si)
				editing = false
			}
			return write(fieldExternalSymbols, si)
		},
	}
	if perr := v.ParseStreaming(ctx, in); perr != nil {
		return fmt.Errorf("scip: rewrite after %d byte(s): %w", counted.n, perr)
	}
	if !sawMetadata {
		return ErrNoMetadata
	}
	return out.Flush()
}
```

- [ ] **Step 4: Run the tests**

Run: `go test ./internal/resolve/scip/ -run TestRewrite -v 2>&1 | tail -8`
Expected: three `--- PASS` lines and `ok`.

- [ ] **Step 5: Run the whole package and lint**

Run: `go test ./internal/resolve/scip/ && golangci-lint run ./internal/resolve/scip/`
Expected: `ok  	github.com/satyendrakumarsingh/graphlume/internal/resolve/scip` and no lint output.

- [ ] **Step 6: Commit**

```bash
git add internal/resolve/scip/rewrite.go internal/resolve/scip/rewrite_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "scip: rewrite an index as a stream, under ingest's size limits"
```

---

### Task 3: svelte2tsx as a library pin

**Files:**
- Modify: `internal/indexer/provision.go` (imports; `Pin` struct ~line 96; svelte2tsx pin ~line 285; `Available` ~line 560; `locateInstalled` ~line 965; after `NPMPrefixDir` ~line 1009)
- Test: `internal/indexer/library_test.go`

- [ ] **Step 1: Write the failing test**

```go
package indexer

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// writeLibrary puts a package.json where npm leaves pkg in GraphLume's
// prefix under home.
func writeLibrary(t *testing.T, home, pkg, version string) string {
	t.Helper()
	dir := filepath.Join(home, ".graphlume", "npm", "lib", "node_modules", pkg)
	if runtime.GOOS == "windows" {
		dir = filepath.Join(home, ".graphlume", "npm", "node_modules", pkg)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"name":"` + pkg + `","version":"` + version + `"}`
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLibraryPinIsFoundByItsPackageDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	pin := Svelte2TSXPin()
	if !pin.Library || pin.Binary != "" || len(pin.VersionArgs) != 0 || pin.NPMPackage != "svelte2tsx" {
		t.Fatalf("pin %+v: want a library pin with no binary", pin)
	}
	p := &Provisioner{Runner: newFakeRunner(), Audit: &MemoryAudit{}}
	ctx := context.Background()
	if inst, ok := p.Available(ctx, pin); ok {
		t.Fatalf("found %+v before anything was installed", inst)
	}
	writeLibrary(t, home, "svelte2tsx", "0.7.62")
	if inst, ok := p.Available(ctx, pin); ok {
		t.Fatalf("another version was taken for the pinned one: %+v", inst)
	}
	dir := writeLibrary(t, home, "svelte2tsx", pin.Version)
	inst, ok := p.Available(ctx, pin)
	if !ok || inst.Path != dir || inst.Version != pin.Version || !inst.Preexisting {
		t.Fatalf("Available = %+v, %v; want the package directory %s at %s", inst, ok, dir, pin.Version)
	}
}

func TestLibraryPinInstallsIntoTheNPMPrefix(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	const payload = "the svelte2tsx tarball"
	pin := Svelte2TSXPin()
	pin.TarballSHA256 = sha256Of(payload)
	r := newFakeRunner("npm")
	r.handle("npm", func(c Command) (Result, error) {
		switch {
		case contains(c.Args, "pack"):
			dest := flagValue(c.Args, "--pack-destination")
			if err := os.WriteFile(filepath.Join(dest, "svelte2tsx-0.7.63.tgz"), []byte(payload), 0o600); err != nil {
				return Result{ExitCode: 1}, err
			}
		case contains(c.Args, "install"):
			writeLibrary(t, home, "svelte2tsx", pin.Version)
		}
		return Result{}, nil
	})
	p := &Provisioner{Runner: r, Policy: config.ProvisionAuto, Audit: &MemoryAudit{}}
	inst, err := p.Ensure(context.Background(), pin)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if inst.Preexisting || inst.Path != NPMModuleDir("svelte2tsx") || inst.Version != pin.Version {
		t.Fatalf("installed %+v; want a fresh install in %s", inst, NPMModuleDir("svelte2tsx"))
	}
}
```

- [ ] **Step 2: Run it to make sure it fails**

Run: `go test ./internal/indexer/ -run TestLibraryPin`
Expected: FAIL with `undefined: Svelte2TSXPin`, `pin.Library undefined` and `undefined: NPMModuleDir`.

- [ ] **Step 3: Add the `Library` field to `Pin`**

In `internal/indexer/provision.go`, in `type Pin struct`, after the `TarballSHA256 string` field and its comment, add:

```go
	// Library marks an npm package that is a library, not a command: it
	// installs no executable, so it is found by its package directory under
	// GraphLume's npm prefix (NPMModuleDir) and its version is read from that
	// directory's package.json. Binary and VersionArgs are empty.
	Library bool
```

- [ ] **Step 4: Replace the svelte2tsx pin**

Replace the whole entry

```go
	{
		Indexer:       Svelte2TSX,
		Language:      "svelte",
		Version:       "0.7.63",
		Binary:        "svelte2tsx",
		VersionArgs:   []string{"--version"},
		Channel:       ChannelNPM,
		NPMPackage:    "svelte2tsx",
		TarballSHA256: "f7232c6bbd19be3fc1cbc16f6e1e0c0ab228edfc21e5b2c9e66dcfa63a479e79",
		InstallHint:   "npm install -g svelte2tsx",
	},
```

with

```go
	{
		// svelte2tsx is the Svelte language tools' converter from a .svelte
		// component to TypeScript, with a source map back to the component.
		// It is a library with no command: GraphLume runs it with node through
		// a script of its own (internal/pipeline/svelte2tsx.cjs). npm installs
		// its peer dependencies beside it, the svelte compiler it parses with
		// and typescript; the digest below covers svelte2tsx's tarball only.
		Indexer:       Svelte2TSX,
		Language:      "svelte",
		Version:       "0.7.63",
		Library:       true,
		Channel:       ChannelNPM,
		NPMPackage:    "svelte2tsx",
		TarballSHA256: "f7232c6bbd19be3fc1cbc16f6e1e0c0ab228edfc21e5b2c9e66dcfa63a479e79",
		InstallHint:   "graphlume init --indexers (offered for a TypeScript project with a svelte.config file)",
	},
```

- [ ] **Step 5: Find a library in `Available`**

In `func (p *Provisioner) Available(ctx context.Context, pin Pin) (Installed, bool) {`, make the first statement of the body:

```go
	if pin.Library {
		return libraryAvailable(pin)
	}
```

- [ ] **Step 6: Locate a library after install**

Make the first statement of `func (p *Provisioner) locateInstalled(pin Pin) (Installed, error) {`:

```go
	if pin.Library {
		inst, ok := libraryAvailable(pin)
		if !ok {
			return Installed{}, errs.Wrap(errs.KindUnsupported, "indexer.Ensure",
				fmt.Errorf("installed %s but %s holds no package.json of that version", pin.Ref(), NPMModuleDir(pin.NPMPackage)))
		}
		inst.Preexisting = false
		return inst, nil
	}
```

- [ ] **Step 7: Add the helpers after `func NPMPrefixDir() string { ... }`**

```go
// NPMModuleDir is where npm puts package pkg installed into GraphLume's npm
// prefix: <prefix>/lib/node_modules/<pkg> on Unix, <prefix>/node_modules/<pkg>
// on Windows.
func NPMModuleDir(pkg string) string {
	prefix := NPMPrefixDir()
	if prefix == "" {
		return ""
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(prefix, "node_modules", filepath.FromSlash(pkg))
	}
	return filepath.Join(prefix, "lib", "node_modules", filepath.FromSlash(pkg))
}

// libraryAvailable finds a Library pin installed under GraphLume's npm
// prefix at exactly the pinned version. Another version is not the one
// pinned, and a copy anywhere else is not one GraphLume verified.
func libraryAvailable(pin Pin) (Installed, bool) {
	dir := NPMModuleDir(pin.NPMPackage)
	if dir == "" {
		return Installed{}, false
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Installed{}, false
	}
	defer func() { _ = root.Close() }()
	raw, err := root.ReadFile("package.json")
	if err != nil {
		return Installed{}, false
	}
	var pkg struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if json.Unmarshal(raw, &pkg) != nil || pkg.Name != pin.NPMPackage || pkg.Version != pin.Version {
		return Installed{}, false
	}
	return Installed{Indexer: pin.Indexer, Version: pkg.Version, Path: dir, Preexisting: true}, true
}

// Svelte2TSXPin is the pin of the Svelte component converter.
func Svelte2TSXPin() Pin {
	for _, p := range pins {
		if p.Indexer == Svelte2TSX {
			return p
		}
	}
	return Pin{}
}
```

Add `"encoding/json"` to the import block of `provision.go` (it is not imported there today).

- [ ] **Step 8: Run the tests**

Run: `go test ./internal/indexer/ -run 'TestLibraryPin|TestProvision' -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: every line `--- PASS` and a final `ok`.

- [ ] **Step 9: Run the whole package and lint**

Run: `go test ./internal/indexer/ && golangci-lint run ./internal/indexer/`
Expected: `ok` and no lint output.

- [ ] **Step 10: Commit**

```bash
git add internal/indexer/provision.go internal/indexer/library_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "indexer: svelte2tsx is a library pin, found by its package directory"
```

---

### Task 3b: Pin svelte2tsx's peer dependencies (owner decision, 2026-11-29)

The owner chose to pin `svelte` and `typescript` with digests, like every other indexer. npm 7+ otherwise installs a package's peers at whatever version their range resolves to, unverified. This task makes a pin carry verified peer tarballs and installs them together with `--legacy-peer-deps`, so npm never fetches its own copies of the peers. (The peers' own dependencies are installed by npm from their lockfile-free ranges, the same class as every npm-channel indexer's dependencies today; that is unchanged and stays a known limitation.)

**Files:**
- Modify: `internal/indexer/provision.go` (`Pin` struct ~line 96; svelte2tsx pin; `npmInstall` ~line 847)
- Test: `internal/indexer/library_test.go` (append)

- [ ] **Step 1: Choose the peer versions and record their digests**

```bash
S=$(mktemp -d)
cd "$S"
npm view svelte2tsx@0.7.63 peerDependencies --json
npm pack svelte@<highest 5.x that satisfies the range above> typescript@<highest 5.x that satisfies it> --ignore-scripts --loglevel error
shasum -a 256 svelte-*.tgz typescript-*.tgz
```

Expected: the peer ranges (svelte `^3.55 || ^4.0.0-next.0 || ^4.0 || ^5.0.0-next.0`, typescript `^4.9.4 || ^5.0.0` or as printed), two tarballs and two digests. Pick the newest version in each range (`npm view svelte@'^5' version --json | tail -2`, same for typescript) and write the exact versions and digests down; they go into Step 4.

- [ ] **Step 2: Write the failing test** (append to `internal/indexer/library_test.go`):

```go
// A pin's peers are packed, checked against their own digests and installed in
// the same npm call, with npm told not to fetch peers itself.
func TestNPMInstallVerifiesAndInstallsPeers(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	pin := Svelte2TSXPin()
	pin.TarballSHA256 = sha256Of("main")
	pin.Peers = []NPMPeer{
		{Package: "svelte", Version: "5.0.0", TarballSHA256: sha256Of("svelte")},
		{Package: "typescript", Version: "5.0.0", TarballSHA256: sha256Of("typescript")},
	}
	var installArgs []string
	r := newFakeRunner("npm")
	r.handle("npm", func(c Command) (Result, error) {
		switch {
		case contains(c.Args, "pack"):
			dest := flagValue(c.Args, "--pack-destination")
			name, body := "svelte2tsx-0.7.63.tgz", "main"
			switch {
			case contains(c.Args, "svelte@5.0.0"):
				name, body = "svelte-5.0.0.tgz", "svelte"
			case contains(c.Args, "typescript@5.0.0"):
				name, body = "typescript-5.0.0.tgz", "typescript"
			}
			if err := os.WriteFile(filepath.Join(dest, name), []byte(body), 0o600); err != nil {
				return Result{ExitCode: 1}, err
			}
		case contains(c.Args, "install"):
			installArgs = c.Args
			writeLibrary(t, home, "svelte2tsx", pin.Version)
		}
		return Result{}, nil
	})
	p := &Provisioner{Runner: r, Audit: &MemoryAudit{}}
	if _, err := p.npmInstall(context.Background(), pin); err != nil {
		t.Fatal(err)
	}
	if !contains(installArgs, "--legacy-peer-deps") {
		t.Errorf("npm may fetch peers itself: %v", installArgs)
	}
	tgz := 0
	for _, a := range installArgs {
		if filepath.Ext(a) == ".tgz" {
			tgz++
		}
	}
	if tgz != 3 {
		t.Errorf("want svelte2tsx and both peers installed from verified tarballs, got %v", installArgs)
	}

	// A peer whose bytes differ from its digest stops the install.
	pin.Peers[1].TarballSHA256 = sha256Of("something else")
	if _, err := p.npmInstall(context.Background(), pin); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("a tampered peer was installed: %v", err)
	}
}
```

Add `"errors"` to the test file's imports.

- [ ] **Step 3: Run it to verify it fails**

Run: `go test -count=1 -run TestNPMInstallVerifiesAndInstallsPeers ./internal/indexer/`
Expected: FAIL to compile: `unknown field Peers in struct literal` / `undefined: NPMPeer`.

- [ ] **Step 4: Add peers to `Pin` and to the svelte2tsx pin.** In the `Pin` struct, after `TarballSHA256 string`, add:

```go
	// Peers are npm peer dependencies installed with the package from their
	// own verified tarballs (npm is told not to fetch peers itself), for a
	// package whose output depends on its peers' versions.
	Peers []NPMPeer
```

and below the `Pin` type:

```go
// NPMPeer is a peer dependency pinned to an exact version and the SHA-256 of
// its published tarball.
type NPMPeer struct {
	Package, Version, TarballSHA256 string
}
```

In the svelte2tsx pin (as Task 3 left it), replace the comment's last sentence ("the digest below covers svelte2tsx's tarball only") with "its peers, the svelte compiler it parses with and typescript, are pinned with their own digests", and add:

```go
		Peers: []NPMPeer{
			{Package: "svelte", Version: "<from Step 1>", TarballSHA256: "<from Step 1>"},
			{Package: "typescript", Version: "<from Step 1>", TarballSHA256: "<from Step 1>"},
		},
```

with the four values from Step 1 written in (no `<` may remain: `grep -n '<from Step 1>' internal/indexer/provision.go` prints nothing).

- [ ] **Step 5: Pack and verify each tarball through one helper, install them together.** In `npmInstall`, replace everything from `packCmd := Command{` down to and including the `if !download.EqualHex(sum, pin.TarballSHA256) { … }` block with:

```go
	tarball, err := p.packVerified(ctx, npmBin, scratch, pin, pin.NPMPackage, pin.Version, pin.TarballSHA256)
	if err != nil {
		return Installed{}, err
	}
	tarballs := []string{tarball}
	for _, peer := range pin.Peers {
		dir := filepath.Join(scratch, "peer-"+peer.Package)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return Installed{}, errs.Wrap(errs.KindInternal, "indexer.Ensure", err)
		}
		t, err := p.packVerified(ctx, npmBin, dir, pin, peer.Package, peer.Version, peer.TarballSHA256)
		if err != nil {
			return Installed{}, err
		}
		tarballs = append(tarballs, t)
	}
```

In `installCmd`, replace the `Args` with:

```go
		Args: append([]string{
			"install", "--global", "--prefix", prefix, "--ignore-scripts", "--legacy-peer-deps",
			"--no-audit", "--no-fund", "--loglevel", "error",
		}, tarballs...),
```

and add the helper below `npmInstall`:

```go
// packVerified packs pkg@version into dir and checks the tarball against
// sha before anything installs it.
func (p *Provisioner) packVerified(ctx context.Context, npmBin, dir string, pin Pin, pkg, version, sha string) (string, error) {
	res, runErr := p.Runner.Run(ctx, Command{
		Path: npmBin,
		Args: []string{
			"pack", pkg + "@" + version,
			"--pack-destination", dir,
			"--ignore-scripts",
			"--no-audit", "--no-fund", "--loglevel", "error",
		},
		Dir:     dir,
		Env:     os.Environ(),
		Timeout: p.timeout(),
	})
	recordErr(p.Audit, ActionProvision, AuditRecord{Indexer: pin.Indexer, Language: pin.Language, Result: res}, runErr)
	if runErr != nil {
		return "", errs.Wrap(errs.KindOf(runErr), "indexer.Ensure", runErr)
	}
	if res.ExitCode != 0 {
		return "", errs.Wrap(errs.KindUnsupported, "indexer.Ensure",
			fmt.Errorf("npm pack %s@%s exited %d: %s", pkg, version, res.ExitCode, res.Diagnostic()))
	}
	tarball, err := soleTarball(dir)
	if err != nil {
		return "", errs.Wrap(errs.KindInternal, "indexer.Ensure", err)
	}
	sum, err := download.SHA256File(tarball)
	if err != nil {
		return "", errs.Wrap(errs.KindInternal, "indexer.Ensure", err)
	}
	if !download.EqualHex(sum, sha) {
		return "", errs.Wrap(errs.KindCorrupt, "indexer.Ensure",
			fmt.Errorf("%w: %s@%s has sha256 %s, pinned %s", ErrChecksumMismatch, pkg, version, sum, sha)).
			WithField("indexer", string(pin.Indexer))
	}
	return tarball, nil
}
```

`soleTarball(dir)` finds the one `.tgz` in a directory, which is why each peer is packed into its own subdirectory.

- [ ] **Step 6: Run the tests**

Run: `go test -count=1 ./internal/indexer/`
Expected: `ok`. The existing npm tests (scip-python, scip-typescript) still pass: a pin without `Peers` installs one tarball as before, now with `--legacy-peer-deps`, which changes nothing for a package with no peers.

- [ ] **Step 7: Commit**

```bash
git add internal/indexer/provision.go internal/indexer/library_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "indexer: pin svelte2tsx's peers, svelte and typescript, with their own digests"
```

Task 6's check that the peers landed now reads the pinned versions: the svelte version it prints must equal the pinned one.

---

### Task 4: The plan knows Svelte projects; init offers svelte2tsx

**Files:**
- Create: `internal/indexer/sveltekit.go`
- Modify: `internal/indexer/orchestrate.go` (`Plan` struct ~line 146; end of `NewPlanWith` ~line 408)
- Modify: `internal/indexer/guide.go` (`SetupItems`, before `for _, l := range plan.Unplanned() {`)
- Test: `internal/indexer/sveltekit_test.go`

- [ ] **Step 1: Write the failing test**

```go
package indexer

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

func TestSvelteProjectsNeedASvelteConfig(t *testing.T) {
	root := writeFiles(t, t.TempDir(), map[string]string{
		"web/package.json":     `{}`,
		"web/svelte.config.js": `export default {}`,
		"api/package.json":     `{}`,
		"kit/package.json":     `{}`,
		"kit/svelte.config.ts": `export default {}`,
	})
	steps := []Step{
		{Project: Project{Language: LangTypeScript, Dir: "web"}},
		{Project: Project{Language: LangTypeScript, Dir: "api"}},
		{Project: Project{Language: LangPython, Dir: "web"}},
		{Project: Project{Language: LangTypeScript, Dir: "kit"}, Blocked: true},
	}
	got := svelteProjects(root, steps)
	if len(got) != 1 || got[0] != "web" {
		t.Fatalf("svelteProjects = %v, want [web]", got)
	}
}

func TestSetupOffersSvelte2TSXForASvelteProject(t *testing.T) {
	offer := func(plan Plan) *SetupItem {
		for _, it := range SetupItems(plan, SetupEnv{GOOS: "linux"}) {
			if it.Key == "indexer:svelte2tsx" {
				return &it
			}
		}
		return nil
	}
	plan := Plan{RepoRoot: "/r", ProvisionPolicy: config.ProvisionPrompt, SvelteProjects: []string{"."}}
	it := offer(plan)
	if it == nil {
		t.Fatal("no svelte2tsx offer for a Svelte project without it")
	}
	if it.Kind != SetupIndexer || !it.DefaultYes || it.Install == nil || !it.Install.Pin.Library {
		t.Fatalf("offer %+v: want a pinned [Y/n] indexer install", it)
	}
	plan.Svelte2TSX = Installed{Indexer: Svelte2TSX, Version: "0.7.63", Path: "/x"}
	if offer(plan) != nil {
		t.Error("offered although installed")
	}
	plan.Svelte2TSX = Installed{}
	plan.ProvisionPolicy = config.ProvisionNever
	if offer(plan) != nil {
		t.Error("offered although provisioning is never")
	}
	plan.ProvisionPolicy = config.ProvisionPrompt
	plan.SvelteProjects = nil
	if offer(plan) != nil {
		t.Error("offered with no Svelte project")
	}
}
```

- [ ] **Step 2: Run it to make sure it fails**

Run: `go test ./internal/indexer/ -run 'TestSvelteProjects|TestSetupOffersSvelte2TSX'`
Expected: FAIL with `undefined: svelteProjects` and `unknown field SvelteProjects in struct literal`.

- [ ] **Step 3: Create `internal/indexer/sveltekit.go`**

```go
package indexer

import "path/filepath"

// svelteConfigNames make a directory a Svelte project. Checked by name only,
// like every marker: a svelte.config.js is program text and is never opened.
var svelteConfigNames = []string{"svelte.config.js", "svelte.config.mjs", "svelte.config.cjs", "svelte.config.ts"}

// hasSvelteConfig reports whether dir holds a Svelte config file.
func hasSvelteConfig(dir string) bool {
	for _, n := range svelteConfigNames {
		if isRegularFile(filepath.Join(dir, n)) {
			return true
		}
	}
	return false
}

// svelteProjects lists the TypeScript steps that can run (not excluded, not
// blocked, no toolchain missing) whose directory has a Svelte config: the
// projects whose components svelte2tsx turns into TypeScript.
func svelteProjects(repoRoot string, steps []Step) []string {
	var out []string
	for _, s := range steps {
		if s.Project.Language != LangTypeScript || s.Excluded || s.Blocked || len(s.MissingTools) > 0 {
			continue
		}
		if hasSvelteConfig(filepath.Join(repoRoot, filepath.FromSlash(s.Project.Dir))) {
			out = append(out, s.Project.Dir)
		}
	}
	return out
}
```

- [ ] **Step 4: Add the fields to `Plan`**

In `internal/indexer/orchestrate.go`, in `type Plan struct`, directly after the line `	Steps      []Step`, add:

```go

	// SvelteProjects are the TypeScript projects with a Svelte config file,
	// and Svelte2TSX the pinned converter that turns their components into
	// TypeScript for scip-typescript, when it is installed. Both stay empty
	// under the container runner, where the converter is not run. Not part
	// of the JSON form, which predates them.
	SvelteProjects []string  `json:"-"`
	Svelte2TSX     Installed `json:"-"`
```

- [ ] **Step 5: Fill them in `NewPlanWith`**

Replace

```go
		plan.Steps = append(plan.Steps, planStep(ctx, p, plan, cfg, allowed, prov, opts, found))
	}
	return plan, nil
}
```

with

```go
		plan.Steps = append(plan.Steps, planStep(ctx, p, plan, cfg, allowed, prov, opts, found))
	}
	if plan.RunnerFor(LangTypeScript) == RunnerNative {
		plan.SvelteProjects = svelteProjects(abs, plan.Steps)
		if len(plan.SvelteProjects) > 0 {
			if inst, ok := prov.Available(ctx, Svelte2TSXPin()); ok {
				plan.Svelte2TSX = inst
			}
		}
	}
	return plan, nil
}
```

- [ ] **Step 6: Offer it in `SetupItems`**

In `internal/indexer/guide.go`, directly before the line `	for _, l := range plan.Unplanned() {`, add:

```go
	if len(plan.SvelteProjects) > 0 && plan.Svelte2TSX.Path == "" && canProvision {
		if pin := Svelte2TSXPin(); pin.verifiable() == nil {
			it := pinnedIndexerItem(pin, LangTypeScript, "")
			it.Missing = "svelte2tsx, which turns Svelte components into TypeScript so scip-typescript can prove their references"
			it.Notes = append(it.Notes, "Without it only the <script> blocks of a .svelte file are read; nothing in its markup is proved.")
			add(it)
		}
	}
```

- [ ] **Step 7: Run the tests**

Run: `go test ./internal/indexer/ -run 'TestSvelteProjects|TestSetupOffersSvelte2TSX|TestSetup' -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: all `--- PASS`, final `ok`.

- [ ] **Step 8: Run the whole package and lint**

Run: `go test ./internal/indexer/ ./internal/cli/ && golangci-lint run ./internal/indexer/`
Expected: two `ok` lines, no lint output. (`internal/cli` is run because its init tests walk `SetupItems`.)

- [ ] **Step 9: Commit**

```bash
git add internal/indexer/sveltekit.go internal/indexer/sveltekit_test.go internal/indexer/orchestrate.go internal/indexer/guide.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "indexer: a Svelte project is offered the pinned svelte2tsx"
```

---

### Task 5: A Svelte project without a tsconfig.json runs on the stand-in, with `$lib`

**Files:**
- Modify: `internal/indexer/sveltekit.go` (add `svelteStandIn`)
- Modify: `internal/indexer/run.go` (scip-typescript branch of `command` ~line 276; `writeStandInTsconfig` ~line 1003; comment of `isWorkspaceStandIn` ~line 955)
- Test: `internal/indexer/sveltekit_test.go`

- [ ] **Step 1: Write the failing test** (append to `internal/indexer/sveltekit_test.go`; add `"encoding/json"`, `"os"` and `"path/filepath"` to its imports)

```go
func TestSvelteStandInMapsLib(t *testing.T) {
	proj := writeFiles(t, t.TempDir(), map[string]string{
		"package.json":     `{}`,
		"svelte.config.js": `export default {}`,
		"jsconfig.json":    `{"extends":"./.svelte-kit/tsconfig.json"}`,
		"src/lib/api.js":   `export const x = 1;`,
	})
	dir := filepath.Join(t.TempDir(), "typescript"+workspaceDirSuffix)
	got, ok := svelteStandIn(proj, proj, dir)
	if !ok || got != dir {
		t.Fatalf("svelteStandIn = %q, %v; want %q", got, ok, dir)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "tsconfig.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		CompilerOptions struct {
			Paths map[string][]string `json:"paths"`
		} `json:"compilerOptions"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(proj, "src", "lib")
	if p := cfg.CompilerOptions.Paths["$lib"]; len(p) != 1 || p[0] != lib {
		t.Errorf("$lib = %v, want [%s]", p, lib)
	}
	if p := cfg.CompilerOptions.Paths["$lib/*"]; len(p) != 1 || p[0] != filepath.Join(lib, "*") {
		t.Errorf("$lib/* = %v", p)
	}
	other := writeFiles(t, t.TempDir(), map[string]string{"package.json": `{}`})
	if _, ok := svelteStandIn(other, other, filepath.Join(t.TempDir(), "o"+workspaceDirSuffix)); ok {
		t.Error("a project without a Svelte config got the Svelte stand-in")
	}
}

func TestCommandUsesTheSvelteStandInWithoutATsconfig(t *testing.T) {
	root := writeFiles(t, t.TempDir(), map[string]string{
		"package.json":     `{}`,
		"svelte.config.js": `export default {}`,
		"src/app.js":       `export const a = 1;`,
	})
	out := t.TempDir()
	e := &Executor{RunnerKind: RunnerNative}
	p := Project{Language: LangTypeScript, Dir: ".", Markers: []string{"package.json"}}
	inst := Installed{Indexer: SCIPTypeScript, Path: "/bin/scip-typescript"}
	cmd, err := e.command(inst, p, "", root, root, out, filepath.Join(out, "typescript.scip"))
	if err != nil {
		t.Fatal(err)
	}
	if hasArg(cmd.Args, "--infer-tsconfig") || argAfter(cmd.Args, "--cwd") != root {
		t.Fatalf("args %v: want the stand-in run from the project", cmd.Args)
	}
	// A failure on it falls back to the inferred tsconfig, as a workspace
	// stand-in's does.
	if !isWorkspaceStandIn(cmd.Args) {
		t.Fatalf("args %v: a failure would not be retried with the inferred tsconfig", cmd.Args)
	}
	p.Markers = []string{"package.json", "tsconfig.json"}
	cmd, _ = e.command(inst, p, "", root, root, out, filepath.Join(out, "typescript.scip"))
	if hasArg(cmd.Args, "--cwd") {
		t.Fatalf("a project with its own tsconfig.json runs on it: %v", cmd.Args)
	}
}
```

- [ ] **Step 2: Run it to make sure it fails**

Run: `go test ./internal/indexer/ -run 'TestSvelteStandIn|TestCommandUsesTheSvelteStandIn'`
Expected: FAIL with `undefined: svelteStandIn`.

- [ ] **Step 3: Add `svelteStandIn` to `internal/indexer/sveltekit.go`**

```go
// svelteStandIn writes the stand-in tsconfig for a Svelte project that has
// no tsconfig.json of its own, and returns its directory. Such a project's
// jsconfig.json, when it has one, extends what `svelte-kit sync` generates,
// which a checkout does not have, and the tsconfig scip-typescript infers
// knows nothing of SvelteKit's $lib, through which components import each
// other. dir carries the workspace stand-in's suffix, so a run that fails on
// it is retried with the inferred tsconfig (fallbackCommand).
func svelteStandIn(projectDir, repoRoot, dir string) (string, bool) {
	if !hasSvelteConfig(projectDir) {
		return "", false
	}
	if err := writeStandInTsconfig(dir, projectDir, repoRoot); err != nil {
		return "", false
	}
	return dir, true
}
```

- [ ] **Step 4: Use it in `command`**

In `internal/indexer/run.go`, replace

```go
		if !p.hasMarker("tsconfig.json") {
			if dir, ok := workspaceStandIn(projectDir, repoRoot, filepath.Join(outDir, slugFor(p)+workspaceDirSuffix)); ok {
				// A workspace root that was never installed: one program
				// over every member, with each member's name mapped to its
				// source, so an import of a sibling package is followed.
				args = []string{"index", "--cwd", projectDir, "--output", indexPath, dir}
			} else {
```

with

```go
		if !p.hasMarker("tsconfig.json") {
			standIn := filepath.Join(outDir, slugFor(p)+workspaceDirSuffix)
			if dir, ok := workspaceStandIn(projectDir, repoRoot, standIn); ok {
				// A workspace root that was never installed: one program
				// over every member, with each member's name mapped to its
				// source, so an import of a sibling package is followed.
				args = []string{"index", "--cwd", projectDir, "--output", indexPath, dir}
			} else if dir, ok := svelteStandIn(projectDir, repoRoot, standIn); ok {
				// A Svelte project: SvelteKit's $lib mapped (svelteStandIn).
				args = []string{"index", "--cwd", projectDir, "--output", indexPath, dir}
			} else {
```

- [ ] **Step 5: Map `$lib` in every stand-in of a Svelte project**

In `writeStandInTsconfig`, directly after

```go
	for _, alias := range []string{"~", "@", "~~", "@@"} {
		paths[alias+"/*"] = []string{filepath.Join(projectDir, "*")}
	}
```

add

```go
	if hasSvelteConfig(projectDir) {
		// SvelteKit's $lib is src/lib unless svelte.config.js moves it, and
		// that file is program text GraphLume does not run: this is what
		// `svelte-kit sync` writes into .svelte-kit/tsconfig.json by default.
		// The project's own paths, merged below, still win.
		lib := filepath.Join(projectDir, "src", "lib")
		paths["$lib"] = []string{lib}
		paths["$lib/*"] = []string{filepath.Join(lib, "*")}
	}
```

- [ ] **Step 6: Say so where the suffix is defined**

Replace the comment

```go
// isWorkspaceStandIn reports whether args are the command built by
// workspaceStandIn: the tsconfig directory it passes ends in the suffix.
```

with

```go
// isWorkspaceStandIn reports whether args are the command built by
// workspaceStandIn or svelteStandIn: the tsconfig directory they pass ends in
// the suffix, and a failure on either is retried with the inferred tsconfig.
```

- [ ] **Step 7: Run the tests**

Run: `go test ./internal/indexer/ -run 'TestSvelteStandIn|TestCommandUses|TestFallback|TestWorkspace' -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: all `--- PASS`, final `ok`.

- [ ] **Step 8: Run the whole package and lint**

Run: `go test ./internal/indexer/ && golangci-lint run ./internal/indexer/`
Expected: `ok`, no lint output.

- [ ] **Step 9: Commit**

```bash
git add internal/indexer/sveltekit.go internal/indexer/sveltekit_test.go internal/indexer/run.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "indexer: a Svelte project without a tsconfig runs on the stand-in, with \$lib"
```

---

### Task 6: The node driver and the svelte2tsx fixture

**Files:**
- Create: `internal/pipeline/svelte2tsx.cjs`
- Create: `internal/pipeline/testdata/svelte/Counter.svelte`
- Create (generated): `internal/pipeline/testdata/svelte/Counter.svelte.ts.golden`, `internal/pipeline/testdata/svelte/Counter.svelte.ts.map.json`

- [ ] **Step 1: Write the driver**

`internal/pipeline/svelte2tsx.cjs`:

```js
'use strict';
// GraphLume's driver for svelte2tsx (internal/pipeline/svelteshadow.go).
//
//   node svelte2tsx.cjs <svelte2tsx package directory> <work directory>
//
// <work>/manifest.json lists the components:
//   [{"n": 0, "filename": "src/Counter.svelte", "ts": true}, ...]
// Component n's text is <work>/in/<n>.svelte. For each, <work>/out/<n>.ts gets
// the TypeScript svelte2tsx makes of it and <work>/out/<n>.map.json the source
// map from that text back to the component. A component svelte2tsx refuses
// gets neither, and one line on stderr. Nothing is read from or written to the
// repository, and nothing of it runs: a component is parsed, not executed.
const fs = require('fs');
const path = require('path');

const [moduleDir, work] = process.argv.slice(2);
const { svelte2tsx } = require(moduleDir);
const jobs = JSON.parse(fs.readFileSync(path.join(work, 'manifest.json'), 'utf8'));
const out = path.join(work, 'out');
fs.mkdirSync(out, { recursive: true });
for (const job of jobs) {
	const source = fs.readFileSync(path.join(work, 'in', job.n + '.svelte'), 'utf8');
	try {
		const result = svelte2tsx(source, { filename: job.filename, isTsFile: job.ts, mode: 'ts' });
		fs.writeFileSync(path.join(out, job.n + '.ts'), result.code);
		fs.writeFileSync(path.join(out, job.n + '.map.json'), JSON.stringify(result.map));
	} catch (err) {
		const message = String((err && err.message) || err).split('\n')[0];
		process.stderr.write(job.filename + ': ' + message + '\n');
	}
}
```

- [ ] **Step 2: Write the hand-labelled component**

`internal/pipeline/testdata/svelte/Counter.svelte` (tabs for indentation, ASCII only, a trailing newline):

```svelte
<script lang="ts">
	import { formatCount } from './format';

	let { start = 0 }: { start?: number } = $props();
	let count = $state(start);

	function increment(): void {
		count += 1;
	}
</script>

<button onclick={increment}>
	{formatCount(count)}
</button>
```

The labels the tests check (0-based lines): `formatCount` on 1 and 12; `start` on 3 and 4; `count` on 4, 7 and 12; `increment` on 6 and 11. Lines 11 and 12 are markup: only svelte2tsx makes them reachable.

- [ ] **Step 3: Fetch and verify the pinned svelte2tsx in a scratch directory**

```bash
s2t=$(mktemp -d)
(cd "$s2t" && npm pack svelte2tsx@0.7.63 --ignore-scripts --loglevel error)
shasum -a 256 "$s2t/svelte2tsx-0.7.63.tgz"
```

Expected: `f7232c6bbd19be3fc1cbc16f6e1e0c0ab228edfc21e5b2c9e66dcfa63a479e79  .../svelte2tsx-0.7.63.tgz`. **If the digest differs, stop**: the pin in `provision.go` is wrong, and that is a security decision for the owner, not something to paste over.

- [ ] **Step 4: Install it the way GraphLume does, and check the peers landed**

```bash
npm install --global --prefix "$s2t/prefix" --ignore-scripts --no-audit --no-fund --loglevel error "$s2t/svelte2tsx-0.7.63.tgz"
node -e 'console.log(require.resolve("svelte/compiler", {paths: [process.argv[1]]}))' "$s2t/prefix/lib/node_modules/svelte2tsx"
node -e 'console.log(require(require("path").join(require.resolve("svelte/package.json", {paths: [process.argv[1]]}))).version)' "$s2t/prefix/lib/node_modules/svelte2tsx"
```

Expected: a path ending in `svelte/src/compiler/index.js` (or similar), then a version starting with `5.`. **If `require.resolve` fails with MODULE_NOT_FOUND, stop and report**: npm did not install the peer dependencies with the package, and Task 3's install would leave a converter that cannot load. Note the svelte version printed for Step 6.

- [ ] **Step 5: Generate the golden output with the driver**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
work=$(mktemp -d); mkdir "$work/in"
cp internal/pipeline/testdata/svelte/Counter.svelte "$work/in/0.svelte"
printf '[{"n":0,"filename":"src/Counter.svelte","ts":true}]' >"$work/manifest.json"
node internal/pipeline/svelte2tsx.cjs "$s2t/prefix/lib/node_modules/svelte2tsx" "$work"
cp "$work/out/0.ts" internal/pipeline/testdata/svelte/Counter.svelte.ts.golden
cp "$work/out/0.map.json" internal/pipeline/testdata/svelte/Counter.svelte.ts.map.json
grep -c increment internal/pipeline/testdata/svelte/Counter.svelte.ts.golden
python3 -I -c 'import json,sys; m=json.load(open(sys.argv[1])); print(m["version"], m["sources"], len(m["mappings"]) > 0)' internal/pipeline/testdata/svelte/Counter.svelte.ts.map.json
LC_ALL=C grep -c '[^ -~	]' internal/pipeline/testdata/svelte/Counter.svelte.ts.golden
```

Expected: no stderr from node; the first count is 2 or more; the map line is `3 ['src/Counter.svelte'] True` (the source may also be printed as `['Counter.svelte']`: one source either way); the last count is `0` (the golden file is ASCII, so byte and UTF-16 columns agree in the tests). If the last count is not 0, report it; the test helper in Task 7 refuses non-ASCII output.

- [ ] **Step 6: Record the provenance where the tests are read**

The provenance goes in the comment above `loadCounter` in Task 7 (`svelteremap_test.go`); write down now the svelte version Step 4 printed, to put there.

- [ ] **Step 7: Commit**

```bash
git add internal/pipeline/svelte2tsx.cjs internal/pipeline/testdata/svelte/
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "pipeline: node driver for svelte2tsx, and its output for a labelled component"
```

---

### Task 7: Mapping a mirror back to its component, and rewriting the index

**Files:**
- Create: `internal/pipeline/svelteremap.go`
- Test: `internal/pipeline/svelteremap_test.go`

- [ ] **Step 1: Write the failing tests**

`internal/pipeline/svelteremap_test.go` (replace `<SVELTE VERSION FROM TASK 6 STEP 4>` with the version that step printed, for example `5.55.7`; it is provenance, not something a test reads):

```go
package pipeline

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/proto"

	"github.com/satyendrakumarsingh/graphlume/internal/sourcemap"
)

func rng(l1, c1, l2, c2 int32) scippb.Range {
	return scippb.Range{Start: scippb.Position{Line: l1, Character: c1}, End: scippb.Position{Line: l2, Character: c2}}
}

// tinyShadow is a mirror "xab\nYcd\n" whose map places a, b, c and d on the
// component's "ab\ncd\n"; x and Y are text the generator made up.
func tinyShadow(t *testing.T, component, source string) *svelteShadow {
	t.Helper()
	m, err := sourcemap.Parse([]byte(`{"version":3,"sources":["A.svelte"],"names":[],"mappings":"CAAA,CAAC;CACD,CAAC"}`))
	if err != nil {
		t.Fatal(err)
	}
	return newSvelteShadow(component, []byte(source), []byte("xab\nYcd\n"), m)
}

func TestMapNameMovesOnlyCopiedText(t *testing.T) {
	s := tinyShadow(t, "src/A.svelte", "ab\ncd\n")
	if got, ok := s.mapName(rng(0, 1, 0, 3)); !ok || got != rng(0, 0, 0, 2) {
		t.Errorf("ab: %v, %v; want %v", got, ok, rng(0, 0, 0, 2))
	}
	if got, ok := s.mapName(rng(1, 1, 1, 3)); !ok || got != rng(1, 0, 1, 2) {
		t.Errorf("cd: %v, %v", got, ok)
	}
	for _, r := range []scippb.Range{rng(0, 0, 0, 1), rng(1, 0, 1, 2), rng(0, 1, 1, 1), rng(0, 2, 0, 2)} {
		if got, ok := s.mapName(r); ok {
			t.Errorf("%v mapped to %v: made-up, partly made-up, multi-line or empty text has no place in the component", r, got)
		}
	}
	// The map places d where the component has e: not the same text.
	if got, ok := tinyShadow(t, "src/A.svelte", "ab\nce\n").mapName(rng(1, 1, 1, 3)); ok {
		t.Errorf("cd mapped onto ce: %v", got)
	}
	// The component spells cd as the start of a longer name: not this name.
	if got, ok := tinyShadow(t, "src/A.svelte", "ab\ncdz\n").mapName(rng(1, 1, 1, 3)); ok {
		t.Errorf("cd mapped into cdz: %v", got)
	}
}

func TestMapSpanNeedsBothEnds(t *testing.T) {
	s := tinyShadow(t, "src/A.svelte", "ab\ncd\n")
	if got, ok := s.mapSpan(rng(0, 1, 1, 3)); !ok || got != rng(0, 0, 1, 2) {
		t.Errorf("span: %v, %v; want %v", got, ok, rng(0, 0, 1, 2))
	}
	for _, r := range []scippb.Range{rng(0, 0, 1, 3), rng(0, 1, 1, 0)} {
		if got, ok := s.mapSpan(r); ok {
			t.Errorf("%v mapped to %v", r, got)
		}
	}
}

func TestScriptOnlyMirrorKeepsItsPositions(t *testing.T) {
	s := newSvelteShadow("src/B.svelte", nil, nil, nil)
	if got, ok := s.mapName(rng(3, 4, 3, 5)); !ok || got != rng(3, 4, 3, 5) {
		t.Errorf("%v, %v", got, ok)
	}
}

func TestRewriteSvelteIndexNamesComponentsOnly(t *testing.T) {
	s := tinyShadow(t, "web/src/A.svelte", "ab\ncd\n")
	ss := &svelteShadows{byMirror: map[string]*svelteShadow{s.Mirror: s}}
	const mirrorSym = "scip-typescript npm web 1.0.0 src/`A.svelte.ts`/ab."
	const madeUp = "scip-typescript npm web 1.0.0 src/`A.svelte.ts`/x."
	def := &scippb.Occurrence{Symbol: mirrorSym, SymbolRoles: int32(scippb.SymbolRole_Definition)}
	def.SetSourceRange(rng(0, 1, 0, 3))
	def.SetEnclosingSourceRange(rng(0, 1, 1, 3))
	synthetic := &scippb.Occurrence{Symbol: madeUp, SymbolRoles: int32(scippb.SymbolRole_Definition)}
	synthetic.SetSourceRange(rng(0, 0, 0, 1))
	local := &scippb.Occurrence{Symbol: "local 0"}
	local.SetSourceRange(rng(1, 1, 1, 3))
	ref := &scippb.Occurrence{Symbol: mirrorSym}
	ref.SetSourceRange(rng(0, 0, 0, 2))
	idx := &scippb.Index{
		Metadata: &scippb.Metadata{ProjectRoot: "file:///repo/web", ToolInfo: &scippb.ToolInfo{Name: "scip-typescript", Version: "0.3.14"}},
		Documents: []*scippb.Document{
			{
				RelativePath: "src/A.svelte.ts", Language: "typescript", Text: "xab\nYcd\n",
				Occurrences: []*scippb.Occurrence{def, synthetic, local},
				Symbols: []*scippb.SymbolInformation{{
					Symbol:        mirrorSym,
					Relationships: []*scippb.Relationship{{Symbol: madeUp, IsReference: true}},
				}},
			},
			{RelativePath: "src/b.ts", Language: "typescript", Occurrences: []*scippb.Occurrence{ref}},
		},
		ExternalSymbols: []*scippb.SymbolInformation{{Symbol: "scip-typescript npm web 1.0.0 src/`A.svelte.ts`/ext."}},
	}
	raw, err := proto.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "web.scip")
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	// A project the mirror is not in: nothing to do, the file is untouched.
	if st, err := rewriteSvelteIndex(context.Background(), p, "api", ss); err != nil || st != (remapStats{}) {
		t.Fatalf("other project: %+v, %v", st, err)
	}
	if same, _ := os.ReadFile(p); !bytes.Equal(same, raw) {
		t.Fatal("the index of a project with no mirror was rewritten")
	}

	st, err := rewriteSvelteIndex(context.Background(), p, "web", ss)
	if err != nil {
		t.Fatal(err)
	}
	if st.Kept != 2 || st.Dropped != 1 {
		t.Errorf("stats %+v, want 2 kept and the made-up one dropped", st)
	}
	out, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, []byte(".svelte.ts")) {
		t.Fatal("the rewritten index still names the mirror")
	}
	var got scippb.Index
	if err := proto.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	doc := got.GetDocuments()[0]
	if doc.GetRelativePath() != "src/A.svelte" || doc.GetText() != "" || len(doc.GetOccurrences()) != 2 {
		t.Fatalf("component document %q, text %q, %d occurrences", doc.GetRelativePath(), doc.GetText(), len(doc.GetOccurrences()))
	}
	d := doc.GetOccurrences()[0]
	if r, _ := d.SourceRange(); r != rng(0, 0, 0, 2) {
		t.Errorf("definition at %v, want %v", r, rng(0, 0, 0, 2))
	}
	if r, ok := d.EnclosingSourceRange(); !ok || r != rng(0, 0, 1, 2) {
		t.Errorf("enclosing %v, %v; want %v", r, ok, rng(0, 0, 1, 2))
	}
	if !strings.Contains(d.GetSymbol(), "`A.svelte`/ab.") {
		t.Errorf("definition symbol %q", d.GetSymbol())
	}
	if l := doc.GetOccurrences()[1]; l.GetSymbol() != "local 0" {
		t.Errorf("local symbol renamed: %q", l.GetSymbol())
	} else if r, _ := l.SourceRange(); r != rng(1, 0, 1, 2) {
		t.Errorf("local at %v", r)
	}
	if rel := doc.GetSymbols()[0].GetRelationships()[0].GetSymbol(); !strings.Contains(rel, "`A.svelte`/x.") {
		t.Errorf("relationship %q", rel)
	}
	b := got.GetDocuments()[1].GetOccurrences()[0]
	if b.GetSymbol() != d.GetSymbol() {
		t.Errorf("the reference from b.ts names %q, the definition %q", b.GetSymbol(), d.GetSymbol())
	}
	if r, _ := b.SourceRange(); r != rng(0, 0, 0, 2) {
		t.Errorf("a .ts document's positions moved: %v", r)
	}
	if es := got.GetExternalSymbols()[0].GetSymbol(); !strings.Contains(es, "`A.svelte`/ext.") {
		t.Errorf("external symbol %q", es)
	}
}

// loadCounter reads testdata/svelte: Counter.svelte, written by hand, and
// what svelte2tsx 0.7.63 (with svelte <SVELTE VERSION FROM TASK 6 STEP 4>,
// the peer its install resolved) made of it through svelte2tsx.cjs. To
// regenerate, follow Task 6 of docs/plans/2026-11-29-plan-E-coverage-gaps.md:
// npm pack svelte2tsx@0.7.63, check its sha256 against the pin, install it
// with --prefix into a scratch directory, and run
// node svelte2tsx.cjs <prefix>/lib/node_modules/svelte2tsx <work>.
func loadCounter(t *testing.T) (src, gen []byte, m *sourcemap.Map) {
	t.Helper()
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join("testdata", "svelte", name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	src, gen = read("Counter.svelte"), read("Counter.svelte.ts.golden")
	m, err := sourcemap.Parse(read("Counter.svelte.ts.map.json"))
	if err != nil {
		t.Fatal(err)
	}
	return src, gen, m
}

// counterLabels are where Counter.svelte spells each name, 0-based lines.
// Lines 11 and 12 are markup.
var counterLabels = map[string][]int32{
	"formatCount": {1, 12},
	"start":       {3, 4},
	"count":       {4, 7, 12},
	"increment":   {6, 11},
}

type token struct {
	text     string
	line     int32
	from, to int32
}

var identRE = regexp.MustCompile(`[A-Za-z_$][A-Za-z0-9_$]*`)

// identTokens are the names in text, with columns that are UTF-16 columns
// because the text is ASCII (checked).
func identTokens(t *testing.T, text []byte) []token {
	t.Helper()
	for _, b := range text {
		if b >= 0x80 {
			t.Fatal("the golden output is not ASCII, so byte columns are not UTF-16 columns")
		}
	}
	var out []token
	for i, line := range strings.Split(string(text), "\n") {
		for _, m := range identRE.FindAllStringIndex(line, -1) {
			out = append(out, token{text: line[m[0]:m[1]], line: int32(i), from: int32(m[0]), to: int32(m[1])})
		}
	}
	return out
}

// TestSvelte2TSXOutputMapsBackToTheLabelledLines treats every name in the
// real svelte2tsx output as if scip-typescript had reported it: each one
// that maps must land where the component spells exactly that name, a name
// the component never spells must never map, and every labelled name,
// markup included, must be reached.
func TestSvelte2TSXOutputMapsBackToTheLabelledLines(t *testing.T) {
	src, gen, m := loadCounter(t)
	s := newSvelteShadow("src/Counter.svelte", src, gen, m)
	srcLines := strings.Split(string(src), "\n")
	hit := map[string]map[int32]bool{}
	madeUp := 0
	for _, tok := range identTokens(t, gen) {
		spelled := regexp.MustCompile(`(^|[^A-Za-z0-9_$])` + regexp.QuoteMeta(tok.text) + `([^A-Za-z0-9_$]|$)`).Match(src)
		if !spelled {
			madeUp++
		}
		got, ok := s.mapName(rng(tok.line, tok.from, tok.line, tok.to))
		if !ok {
			continue
		}
		if !spelled {
			t.Errorf("%q, which the component never spells, mapped to %v", tok.text, got)
			continue
		}
		l := srcLines[got.Start.Line]
		if int(got.End.Character) > len(l) || l[got.Start.Character:got.End.Character] != tok.text {
			t.Errorf("%q mapped to line %d columns %d-%d, where the component has %q",
				tok.text, got.Start.Line, got.Start.Character, got.End.Character, l)
			continue
		}
		if hit[tok.text] == nil {
			hit[tok.text] = map[int32]bool{}
		}
		hit[tok.text][got.Start.Line] = true
	}
	if madeUp == 0 {
		t.Fatal("svelte2tsx's output has no name of its own; the fixture no longer shows that its names are dropped")
	}
	for name, lines := range counterLabels {
		for _, l := range lines {
			if !hit[name][l] {
				t.Errorf("%s on component line %d is reached by no mapped name", name, l)
			}
		}
	}
}
```

- [ ] **Step 2: Run them to make sure they fail**

Run: `go test ./internal/pipeline/ -run 'TestMapName|TestMapSpan|TestScriptOnly|TestRewriteSvelte|TestSvelte2TSXOutput'`
Expected: FAIL with `undefined: svelteShadow`, `undefined: newSvelteShadow`, `undefined: rewriteSvelteIndex`.

- [ ] **Step 3: Write the implementation**

`internal/pipeline/svelteremap.go`:

```go
package pipeline

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf16"

	scippb "github.com/scip-code/scip/bindings/go/scip"

	"github.com/satyendrakumarsingh/graphlume/internal/resolve/scip"
	"github.com/satyendrakumarsingh/graphlume/internal/sourcemap"
)

// svelteShadow is one component's TypeScript mirror for this compiler pass:
// the file staged beside the component for scip-typescript to read, and
// what is needed to carry what scip-typescript says about it back to the
// component.
type svelteShadow struct {
	// Component is the .svelte file and Mirror the file staged beside it,
	// both repository-relative slash paths.
	Component, Mirror string
	// Map is svelte2tsx's source map from the mirror to the component; nil
	// for a mirror whose positions are the component's own (its <script>
	// blocks in place and everything else blanked, transformVueToTS).
	Map *sourcemap.Map
	// source and generated are the component's and the mirror's lines in
	// UTF-16 code units, the unit scip-typescript and the map count in.
	source, generated [][]uint16
}

func newSvelteShadow(component string, src, generated []byte, m *sourcemap.Map) *svelteShadow {
	s := &svelteShadow{Component: component, Mirror: component + ".ts", Map: m}
	if m != nil {
		s.source, s.generated = utf16Lines(src), utf16Lines(generated)
	}
	return s
}

func utf16Lines(b []byte) [][]uint16 {
	parts := bytes.Split(b, []byte("\n"))
	out := make([][]uint16, len(parts))
	for i, p := range parts {
		out[i] = utf16.Encode([]rune(string(p)))
	}
	return out
}

// mapName moves an occurrence's range from the mirror to the component. It
// moves only a name svelte2tsx copied from the component unchanged: the map
// must place the first and the last unit of the range, on one line and the
// same distance apart; the component must spell there, unit for unit, what
// the mirror spells; and a name must not be the middle of a longer one.
// Anything else, a name svelte2tsx made up or text it rewrote, has no place
// in the component, and the caller drops the occurrence rather than put it
// on the nearest line.
func (s *svelteShadow) mapName(r scippb.Range) (scippb.Range, bool) {
	if s.Map == nil {
		return r, true
	}
	if r.Start.Line != r.End.Line || r.End.Character <= r.Start.Character {
		return scippb.Range{}, false
	}
	n := r.End.Character - r.Start.Character
	first, ok := s.Map.Exact(r.Start.Line, r.Start.Character)
	if !ok || !first.HasSource || first.Source != 0 {
		return scippb.Range{}, false
	}
	last, ok := s.Map.Exact(r.Start.Line, r.End.Character-1)
	if !ok || !last.HasSource || last.Source != 0 || last.Line != first.Line || last.Col-first.Col != n-1 {
		return scippb.Range{}, false
	}
	if !s.sameText(r.Start.Line, r.Start.Character, first.Line, first.Col, n) || !s.wholeWord(first.Line, first.Col, n) {
		return scippb.Range{}, false
	}
	return scippb.Range{
		Start: scippb.Position{Line: first.Line, Character: first.Col},
		End:   scippb.Position{Line: first.Line, Character: first.Col + n},
	}, true
}

// sameText reports whether the mirror's n units at genLine:genCol are the
// component's at srcLine:srcCol.
func (s *svelteShadow) sameText(genLine, genCol, srcLine, srcCol, n int32) bool {
	if genLine < 0 || srcLine < 0 || genCol < 0 || srcCol < 0 || n <= 0 ||
		int(genLine) >= len(s.generated) || int(srcLine) >= len(s.source) {
		return false
	}
	g, o := s.generated[genLine], s.source[srcLine]
	gFrom, oFrom, size := int(genCol), int(srcCol), int(n)
	if gFrom+size > len(g) || oFrom+size > len(o) {
		return false
	}
	for i := range size {
		if g[gFrom+i] != o[oFrom+i] {
			return false
		}
	}
	return true
}

// wholeWord reports whether the component's n units at line:col are not the
// inside of a longer name. Called after sameText, so the bounds hold.
func (s *svelteShadow) wholeWord(line, col, n int32) bool {
	src := s.source[line]
	from, to := int(col), int(col)+int(n)
	if identUnit(src[from]) && from > 0 && identUnit(src[from-1]) {
		return false
	}
	if identUnit(src[to-1]) && to < len(src) && identUnit(src[to]) {
		return false
	}
	return true
}

// identUnit reports whether u can be part of a JavaScript name. Anything
// outside ASCII counts as one, which can only refuse more.
func identUnit(u uint16) bool {
	return u == '_' || u == '$' || u >= 0x80 ||
		(u >= '0' && u <= '9') || (u >= 'a' && u <= 'z') || (u >= 'A' && u <= 'Z')
}

// point maps the one unit at line:col: the map must place exactly that
// column, and the component must hold the same unit there.
func (s *svelteShadow) point(line, col int32) (scippb.Position, bool) {
	seg, ok := s.Map.Exact(line, col)
	if !ok || !seg.HasSource || seg.Source != 0 || !s.sameText(line, col, seg.Line, seg.Col, 1) {
		return scippb.Position{}, false
	}
	return scippb.Position{Line: seg.Line, Character: seg.Col}, true
}

// mapSpan moves an enclosing range, a definition's whole body: its first
// and its last unit must each map, as in point, and stay in order.
func (s *svelteShadow) mapSpan(r scippb.Range) (scippb.Range, bool) {
	if s.Map == nil {
		return r, true
	}
	if r.End.Character == 0 {
		return scippb.Range{}, false
	}
	start, ok := s.point(r.Start.Line, r.Start.Character)
	if !ok {
		return scippb.Range{}, false
	}
	last, ok := s.point(r.End.Line, r.End.Character-1)
	if !ok || last.Less(start) {
		return scippb.Range{}, false
	}
	return scippb.Range{Start: start, End: scippb.Position{Line: last.Line, Character: last.Character + 1}}, true
}

// spanHolds reports whether span contains name.
func spanHolds(span, name scippb.Range) bool {
	return span.Start.Compare(name.Start) <= 0 && name.End.Compare(span.End) <= 0
}

// remapStats count a mirror's occurrences kept and left out.
type remapStats struct {
	Kept, Dropped int
}

// rewrite turns the mirror's document into the component's: renamed, its
// text dropped (it is the mirror's), each occurrence moved or left out, and
// every symbol naming a mirror renamed.
func (s *svelteShadow) rewrite(d *scippb.Document, component string, r *shadowRenamer, st *remapStats) {
	d.RelativePath = component
	d.Text = ""
	kept := d.Occurrences[:0]
	for _, occ := range d.Occurrences {
		rng, ok := occ.SourceRange()
		if ok {
			rng, ok = s.mapName(rng)
		}
		if !ok {
			st.Dropped++
			continue
		}
		occ.SetSourceRange(rng)
		if enc, has := occ.EnclosingSourceRange(); has {
			if span, ok := s.mapSpan(enc); ok && spanHolds(span, rng) {
				occ.SetEnclosingSourceRange(span)
			} else {
				occ.EnclosingRange, occ.TypedEnclosingRange = nil, nil
			}
		}
		occ.Symbol = r.symbol(occ.GetSymbol())
		occ.Diagnostics = nil
		kept = append(kept, occ)
		st.Kept++
	}
	d.Occurrences = kept
	r.infos(d.GetSymbols())
}

// shadowRenamer rewrites a SCIP symbol whose descriptors name a mirror file
// so that they name its component: src/`Counter.svelte.ts`/increment().
// becomes src/`Counter.svelte`/increment(). scip-typescript writes the file
// into every global symbol it defines, and the graph keeps symbols verbatim.
type shadowRenamer struct {
	mirrors map[string]*svelteShadow // by path relative to the project
	cache   map[string]string
}

func (r *shadowRenamer) symbol(sym string) string {
	if !strings.Contains(sym, ".svelte.ts") || scippb.IsLocalSymbol(sym) {
		return sym
	}
	if v, ok := r.cache[sym]; ok {
		return v
	}
	out := sym
	if parsed, err := scippb.ParseSymbol(sym); err == nil {
		var dir []string
		for _, d := range parsed.GetDescriptors() {
			if d.GetSuffix() != scippb.Descriptor_Namespace {
				break
			}
			dir = append(dir, d.GetName())
			if _, ok := r.mirrors[strings.Join(dir, "/")]; ok {
				d.Name = strings.TrimSuffix(d.GetName(), ".ts")
				out = scippb.VerboseSymbolFormatter.FormatSymbol(parsed)
				break
			}
		}
	}
	r.cache[sym] = out
	return out
}

func (r *shadowRenamer) infos(infos []*scippb.SymbolInformation) {
	for _, si := range infos {
		si.Symbol = r.symbol(si.GetSymbol())
		si.EnclosingSymbol = r.symbol(si.GetEnclosingSymbol())
		for _, rel := range si.GetRelationships() {
			rel.Symbol = r.symbol(rel.GetSymbol())
		}
	}
}

// svelteShadows are the mirrors staged for one compiler pass, by Mirror.
type svelteShadows struct {
	byMirror map[string]*svelteShadow
}

// under returns the mirrors inside project directory dir, keyed by their
// path relative to dir: the path scip-typescript gives a document it read
// in a project run from dir.
func (ss *svelteShadows) under(dir string) map[string]*svelteShadow {
	out := map[string]*svelteShadow{}
	if ss == nil {
		return out
	}
	prefix := ""
	if dir != "" && dir != "." {
		prefix = dir + "/"
	}
	for m, s := range ss.byMirror {
		if strings.HasPrefix(m, prefix) {
			out[strings.TrimPrefix(m, prefix)] = s
		}
	}
	return out
}

// rewriteSvelteIndex rewrites, in place, the index scip-typescript wrote for
// the project in dir, so that it speaks of components and never of the
// mirrors staged for them: each mirror's document becomes its component's,
// each occurrence moved to the component line and column the map gives or
// left out when it gives none, and every symbol naming a mirror renamed,
// in every document. It runs before the index is cached, so a reused or
// pulled index carries no mirror either.
func rewriteSvelteIndex(ctx context.Context, indexPath, dir string, ss *svelteShadows) (remapStats, error) {
	var st remapStats
	mirrors := ss.under(dir)
	if len(mirrors) == 0 {
		return st, nil
	}
	in, err := os.Open(filepath.Clean(indexPath))
	if err != nil {
		return st, err
	}
	defer func() { _ = in.Close() }()
	tmp, err := os.CreateTemp(filepath.Dir(indexPath), filepath.Base(indexPath)+".svelte-*")
	if err != nil {
		return st, err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	r := &shadowRenamer{mirrors: mirrors, cache: map[string]string{}}
	werr := scip.Rewrite(ctx, in, tmp, scip.Options{}, scip.Editor{
		Document: func(d *scippb.Document) bool {
			rel := path.Clean(filepath.ToSlash(d.GetRelativePath()))
			if s, ok := mirrors[rel]; ok {
				s.rewrite(d, strings.TrimSuffix(rel, ".ts"), r, &st)
				return true
			}
			for _, occ := range d.GetOccurrences() {
				occ.Symbol = r.symbol(occ.GetSymbol())
			}
			r.infos(d.GetSymbols())
			return true
		},
		External: func(si *scippb.SymbolInformation) { r.infos([]*scippb.SymbolInformation{si}) },
	})
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return st, fmt.Errorf("map the Svelte mirrors back to their components: %w", werr)
	}
	// Closed before the rename: Windows refuses to replace an open file.
	_ = in.Close()
	if err := os.Rename(tmp.Name(), indexPath); err != nil {
		return st, err
	}
	return st, nil
}
```

- [ ] **Step 4: Run the tests**

Run: `go test ./internal/pipeline/ -run 'TestMapName|TestMapSpan|TestScriptOnly|TestRewriteSvelte|TestSvelte2TSXOutput' -v 2>&1 | grep -E '^(--- |ok|FAIL)|mapped|reached'`
Expected: five `--- PASS`, final `ok`.

If `TestSvelte2TSXOutputMapsBackToTheLabelledLines` reports a labelled markup name "reached by no mapped name": **stop and report** with the failing names and the golden lines around them. It means svelte2tsx rewrites that text instead of copying it, and the exact-text rule correctly refuses it; loosening the rule (nearest segment, line-only matching) is exactly the misplacement the design forbids. If it reports a name mapped onto other text, that is a bug in `mapName`; fix it there.

- [ ] **Step 5: Lint**

Run: `go vet ./internal/pipeline/ && golangci-lint run ./internal/pipeline/`
Expected: no output.

- [ ] **Step 6: Commit**

```bash
git add internal/pipeline/svelteremap.go internal/pipeline/svelteremap_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "pipeline: map Svelte mirror occurrences to component lines, exact text only"
```

---

### Task 8: Running svelte2tsx and staging the mirrors

**Files:**
- Create: `internal/pipeline/svelteshadow.go`
- Test: `internal/pipeline/svelteshadow_test.go`

- [ ] **Step 1: Write the failing tests**

```go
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
	jobs []svelteJob
	ran  int
}

func (f *fakeNode) LookPath(file string) (string, error) {
	if file != "node" {
		return "", os.ErrNotExist
	}
	return filepath.Join(os.TempDir(), "graphlume-fake-bin", "node"), nil
}

func (f *fakeNode) Run(_ context.Context, c indexer.Command) (indexer.Result, error) {
	f.ran++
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
	ss, written := stageSvelteShadows(context.Background(), root, tsRoot, files, conv, nil)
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
	ss, written := stageSvelteShadows(context.Background(), root, tsRoot, files, conv, nil)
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
	ss, written := stageSvelteShadows(context.Background(), root, tsRoot, files, nil, nil)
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
	ss, written := stageSvelteShadows(context.Background(), root, tsRoot, files, nil, nil)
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
	ss, written := stageSvelteShadows(context.Background(), root, []indexer.Project{{Language: indexer.LangPython, Dir: "."}}, files, nil, nil)
	if len(written) != 0 || len(ss.byMirror) != 0 {
		t.Fatalf("staged %v outside any TypeScript project", written)
	}
}

func removeAll(paths []string) {
	for _, p := range paths {
		_ = os.Remove(p)
	}
}
```

- [ ] **Step 2: Run them to make sure they fail**

Run: `go test ./internal/pipeline/ -run TestStageSvelteShadows`
Expected: FAIL with `undefined: svelteJob`, `undefined: svelteConverter`, `undefined: stageSvelteShadows`, `undefined: svelte2tsxScript`.

- [ ] **Step 3: Write the implementation**

`internal/pipeline/svelteshadow.go`:

```go
package pipeline

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/sourcemap"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

//go:embed svelte2tsx.cjs
var svelte2tsxScript []byte

// maxSvelteBytes bounds a component read for conversion, and the TypeScript
// and the map read back for it.
const maxSvelteBytes = 4 << 20

// svelteConverter runs the pinned svelte2tsx with node.
type svelteConverter struct {
	runner  indexer.Runner
	node    string // absolute path of node
	module  string // svelte2tsx's package directory
	version string
	timeout time.Duration
}

// newSvelteConverter returns the converter when the plan found svelte2tsx
// installed and node is on PATH, and nil otherwise: components are then
// read as their <script> blocks only.
func newSvelteConverter(plan indexer.Plan, runner indexer.Runner, timeout time.Duration) *svelteConverter {
	if plan.Svelte2TSX.Path == "" {
		return nil
	}
	if runner == nil {
		runner = indexer.ExecRunner{}
	}
	node, err := runner.LookPath("node")
	if err != nil {
		return nil
	}
	return &svelteConverter{runner: runner, node: node, module: plan.Svelte2TSX.Path, version: plan.Svelte2TSX.Version, timeout: timeout}
}

// svelteJob is one line of the driver's manifest (svelte2tsx.cjs).
type svelteJob struct {
	N        int    `json:"n"`
	Filename string `json:"filename"`
	TS       bool   `json:"ts"`
}

type svelteInput struct {
	path string
	src  []byte
}

type svelteOutput struct {
	code []byte
	m    *sourcemap.Map
}

var svelteTSScript = regexp.MustCompile(`(?is)<script\b[^>]*\blang\s*=\s*["']?(?:ts|typescript)\b`)

// svelteIsTS reports whether a component's script is TypeScript, as
// svelte2tsx's isTsFile wants to be told.
func svelteIsTS(src []byte) bool { return svelteTSScript.Match(src) }

// convert runs svelte2tsx over the components in one node process, in a
// scratch directory outside the repository: node reads copies of the
// components and writes the TypeScript and the map of each. A component
// svelte2tsx refused is absent from the result. diag is node's first line.
func (c *svelteConverter) convert(ctx context.Context, comps []svelteInput) (map[string]svelteOutput, string, error) {
	work, err := os.MkdirTemp("", "graphlume-svelte2tsx-")
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = os.RemoveAll(work) }()
	if err := os.Mkdir(filepath.Join(work, "in"), 0o700); err != nil {
		return nil, "", err
	}
	jobs := make([]svelteJob, len(comps))
	for i, in := range comps {
		if err := os.WriteFile(filepath.Join(work, "in", strconv.Itoa(i)+".svelte"), in.src, 0o600); err != nil {
			return nil, "", err
		}
		jobs[i] = svelteJob{N: i, Filename: in.path, TS: svelteIsTS(in.src)}
	}
	manifest, err := json.Marshal(jobs)
	if err != nil {
		return nil, "", err
	}
	if err := os.WriteFile(filepath.Join(work, "manifest.json"), manifest, 0o600); err != nil {
		return nil, "", err
	}
	script := filepath.Join(work, "svelte2tsx.cjs")
	if err := os.WriteFile(script, svelte2tsxScript, 0o600); err != nil {
		return nil, "", err
	}
	res, err := c.runner.Run(ctx, indexer.Command{
		Path: c.node, Args: []string{script, c.module, work}, Dir: work, Env: os.Environ(), Timeout: c.timeout,
	})
	if err != nil {
		return nil, "", err
	}
	diag := firstLine(res.Diagnostic())
	if res.ExitCode != 0 {
		return nil, diag, fmt.Errorf("svelte2tsx exited %d", res.ExitCode)
	}
	out := map[string]svelteOutput{}
	for i, in := range comps {
		base := filepath.Join(work, "out", strconv.Itoa(i))
		code, cerr := readBounded(base + ".ts")
		raw, merr := readBounded(base + ".map.json")
		if cerr != nil || merr != nil {
			continue
		}
		m, perr := sourcemap.Parse(raw)
		if perr != nil || len(m.Sources) != 1 {
			continue
		}
		out[in.path] = svelteOutput{code: code, m: m}
	}
	return out, diag, nil
}

// readBounded reads a file the driver wrote, refusing one over maxSvelteBytes.
func readBounded(p string) ([]byte, error) {
	f, err := os.Open(filepath.Clean(p))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxSvelteBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxSvelteBytes {
		return nil, fmt.Errorf("%s is over %d bytes", p, maxSvelteBytes)
	}
	return b, nil
}

// stageSvelteShadows writes a mirror, <component>.svelte.ts, beside each
// Svelte component of the index inside a TypeScript project about to be
// indexed, and returns the mirrors with what is needed to map positions in
// them back to their components (rewriteSvelteIndex), and the files written,
// for the staging ledger. With svelte2tsx (conv non-nil) a mirror is the
// whole component as TypeScript, markup included; a component it could not
// convert, or every component when it is not installed, is mirrored as its
// <script> blocks in place.
//
// Only components in the index are mirrored, as notebooks are:
// index.exclude, .gitignore and the size limit have been applied to that
// list, and a component reached through a link is not read. A mirror is
// created with O_EXCL: a file already at its path is the user's, and that
// component then has no mirror.
func stageSvelteShadows(ctx context.Context, root string, projects []indexer.Project, files []model.File, conv *svelteConverter, log *slog.Logger) (*svelteShadows, []string) {
	ss := &svelteShadows{byMirror: map[string]*svelteShadow{}}
	var dirs []string
	for _, p := range projects {
		if p.Language == indexer.LangTypeScript {
			dirs = append(dirs, p.Dir)
		}
	}
	if len(dirs) == 0 {
		return ss, nil
	}
	var comps []svelteInput
	for _, f := range files {
		if !strings.HasSuffix(f.Path, ".svelte") || f.ParseStatus == model.ParseStatusSkipped || !underAny(f.Path, dirs) {
			continue
		}
		src, err := readRegular(root, f.Path, maxSvelteBytes)
		if err != nil || len(src) == 0 {
			continue
		}
		comps = append(comps, svelteInput{path: f.Path, src: src})
	}
	if len(comps) == 0 {
		return ss, nil
	}
	var done map[string]svelteOutput
	if conv != nil {
		out, diag, err := conv.convert(ctx, comps)
		switch {
		case err != nil && log != nil:
			log.Warn("svelte2tsx did not run; Svelte components are read as their <script> blocks only", "error", err, "output", diag)
		case len(out) < len(comps) && log != nil:
			log.Info("svelte2tsx could not convert some Svelte components; they are read as their <script> blocks only",
				"converted", len(out), "components", len(comps), "first", diag)
		}
		done = out
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return ss, nil
	}
	defer func() { _ = r.Close() }()
	var written []string
	for _, in := range comps {
		var s *svelteShadow
		var text []byte
		if c, ok := done[in.path]; ok {
			text, s = c.code, newSvelteShadow(in.path, in.src, c.code, c.m)
		} else if masked, ok := transformVueToTS(in.src); ok {
			text, s = masked, newSvelteShadow(in.path, nil, nil, nil)
		} else {
			continue
		}
		if !writeExclusive(r, s.Mirror, text) {
			continue
		}
		ss.byMirror[s.Mirror] = s
		written = append(written, filepath.Join(root, filepath.FromSlash(s.Mirror)))
	}
	return ss, written
}

// writeExclusive creates rel inside r holding text, refusing a path that
// already exists. A file it could not finish is removed.
func writeExclusive(r *os.Root, rel string, text []byte) bool {
	w, err := r.OpenFile(filepath.FromSlash(rel), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return false
	}
	_, werr := w.Write(text)
	if cerr := w.Close(); werr != nil || cerr != nil {
		_ = r.Remove(filepath.FromSlash(rel))
		return false
	}
	return true
}

// svelteNote says how a project's Svelte components were read, for the
// step's notes.
func svelteNote(mirrors map[string]*svelteShadow, st remapStats) []string {
	converted, masked := 0, 0
	for _, s := range mirrors {
		if s.Map != nil {
			converted++
		} else {
			masked++
		}
	}
	var notes []string
	if converted > 0 {
		notes = append(notes, fmt.Sprintf("%s read whole through svelte2tsx, markup included; %s that did not map back to a component line left out",
			countOf(converted, "Svelte component", "Svelte components"), countOf(st.Dropped, "compiler occurrence", "compiler occurrences")))
	}
	switch {
	case masked == 1:
		notes = append(notes, "1 Svelte component read as its <script> blocks only")
	case masked > 1:
		notes = append(notes, fmt.Sprintf("%d Svelte components read as their <script> blocks only", masked))
	}
	return notes
}

func countOf(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
```

- [ ] **Step 4: Run the tests**

Run: `go test ./internal/pipeline/ -run 'TestStageSvelteShadows' -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: five `--- PASS`, final `ok`.

- [ ] **Step 5: Lint**

Run: `go vet ./internal/pipeline/ && golangci-lint run ./internal/pipeline/`
Expected: no output. (`unused` will not flag `newSvelteConverter` or `svelteNote` once Task 9 wires them; if you lint between tasks and it does, continue to Task 9 rather than suppress.)

- [ ] **Step 6: Commit**

```bash
git add internal/pipeline/svelteshadow.go internal/pipeline/svelteshadow_test.go
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "pipeline: stage Svelte mirrors through svelte2tsx, <script>-only as the fallback"
```

---

### Task 9: Wire it into the compiler pass

**Files:**
- Modify: `internal/pipeline/compilerindex.go` (`cacheKeyVersion` line 39; after the `timeout` block ~line 208; the `mode` block ~line 290; staging ~line 338; results loop ~line 375)
- Modify: `internal/pipeline/compilerindex_vue.go` (remove `stageSvelteMirrors`)
- Modify: `internal/pipeline/compilerindex_vue_test.go` (remove `TestStageSvelteMirrors`)
- Modify: `internal/pipeline/compilerindex_test.go` (`fakeIndexers`)
- Create: `internal/pipeline/compilerindex_svelte_test.go`

- [ ] **Step 1: Let the fake scip-typescript report a mirror**

In `internal/pipeline/compilerindex_test.go`, add to `type fakeIndexers struct` (after `leaveTsconfig bool`):

```go
	// svelteMirror makes scip-typescript also report src/C.svelte.ts when it
	// exists as the indexer runs: one definition of x on line 1, columns 4
	// to 5, where `let x = 1;` puts it.
	svelteMirror bool
```

and in `Run`, replace

```go
	raw, err := proto.Marshal(idx)
	if err != nil {
		return res, err
	}
	return res, os.WriteFile(out, raw, 0o600)
```

with

```go
	if f.svelteMirror {
		if _, err := os.Stat(filepath.Join(c.Dir, "src", "C.svelte.ts")); err == nil {
			o := &scippb.Occurrence{Symbol: "scip-typescript npm proj 1.0.0 src/`C.svelte.ts`/x.", SymbolRoles: int32(scippb.SymbolRole_Definition)}
			o.SetSourceRange(scippb.Range{Start: scippb.Position{Line: 1, Character: 4}, End: scippb.Position{Line: 1, Character: 5}})
			idx.Documents = append(idx.Documents, &scippb.Document{
				RelativePath: "src/C.svelte.ts", Language: "typescript",
				PositionEncoding: scippb.PositionEncoding_UTF16CodeUnitOffsetFromLineStart,
				Occurrences:      []*scippb.Occurrence{o},
			})
		}
	}
	raw, err := proto.Marshal(idx)
	if err != nil {
		return res, err
	}
	return res, os.WriteFile(out, raw, 0o600)
```

- [ ] **Step 2: Write the failing end-to-end test**

`internal/pipeline/compilerindex_svelte_test.go`:

```go
package pipeline

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/proto"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// repoWithComponent writes a TypeScript project with one Svelte component,
// src/C.svelte, and a committed index of a.ts and the component.
func repoWithComponent(t *testing.T, component string) (string, *registry.Registry, int64) {
	t.Helper()
	root := t.TempDir()
	for p, content := range map[string]string{"package.json": `{"name":"proj"}`, "a.ts": "function hello() {\n}\n", "src/C.svelte": component} {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	db, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "auto", "cafe")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	files := []model.File{
		{Path: "a.ts", Language: "typescript", ContentHash: "v1"},
		{Path: "src/C.svelte", Language: "svelte", ContentHash: "s1"},
	}
	for i := range files {
		if _, err := w.AddFile(ctx, &files[i]); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	return root, reg, run.ID
}

func TestCompilerIndexersKeepNoSvelteMirrorInTheIndex(t *testing.T) {
	// No svelte2tsx under this HOME: the component gets the <script>-only
	// mirror, whose name must still never reach the index.
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	root, reg, runID := repoWithComponent(t, "<script lang=\"ts\">\nlet x = 1;\n</script>\n<p>{x}</p>\n")
	fake := &fakeIndexers{present: map[string]bool{"node": true, "scip-typescript": true}, svelteMirror: true}
	out := RunCompilerIndexers(ctx, reg, runID, CompilerIndexOptions{Root: root, Config: autoConfig(), Runner: fake})
	if out.Err != nil || len(out.Steps) != 1 || !out.Steps[0].Ran || out.Steps[0].Skipped != "" {
		t.Fatalf("steps %+v, err %v: want one run, imported", out.Steps, out.Err)
	}
	if _, err := os.Stat(filepath.Join(root, "src", "C.svelte.ts")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the mirror is still in the repository: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(root, ".graphlume", "scip", "typescript.scip"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(".svelte.ts")) {
		t.Error("the kept index names the mirror")
	}
	var idx scippb.Index
	if err := proto.Unmarshal(raw, &idx); err != nil {
		t.Fatal(err)
	}
	var doc *scippb.Document
	for _, d := range idx.GetDocuments() {
		if d.GetRelativePath() == "src/C.svelte" {
			doc = d
		}
	}
	if doc == nil || len(doc.GetOccurrences()) != 1 {
		t.Fatalf("documents %v: want src/C.svelte with its one occurrence", idx.GetDocuments())
	}
	if r, _ := doc.GetOccurrences()[0].SourceRange(); r.Start.Line != 1 || r.Start.Character != 4 || r.End.Character != 5 {
		t.Errorf("x at %v, want line 1 columns 4-5", r)
	}
	if notes := strings.Join(out.Steps[0].Notes, "\n"); !strings.Contains(notes, "1 Svelte component read as its <script> blocks only") {
		t.Errorf("notes %q: want how the component was read", notes)
	}
}
```

- [ ] **Step 3: Run it to make sure it fails**

Run: `go test ./internal/pipeline/ -run TestCompilerIndexersKeepNoSvelteMirrorInTheIndex`
Expected: FAIL: "the kept index names the mirror" (today the mirror is staged by `stageSvelteMirrors` and the index is cached as scip-typescript wrote it) and the notes assertion.

- [ ] **Step 4: Wire the converter, the cache key, the staging and the rewrite**

In `internal/pipeline/compilerindex.go`:

(a) Replace `const cacheKeyVersion = "2" // 2: inputs above the project (workspace roots) are keyed` with

```go
const cacheKeyVersion = "3" // 3: Svelte mirrors are mapped back to their components in the kept index
```

(b) Directly after

```go
	timeout := opts.Timeout
	if cfg.IndexerTimeout > 0 {
		timeout = cfg.IndexerTimeout
	} else if timeout <= 0 {
		timeout = DefaultCompilerIndexTimeout
	}
```

add

```go
	conv := newSvelteConverter(plan, opts.Runner, timeout)
```

(c) Replace

```go
			mode := plan.Runner
			if s.Project.Language == indexer.LangRust && !opts.AllowRepoBuild {
				// rust-analyzer reads less with build scripts and macros off:
				// an index from that mode must not satisfy a run that allows them.
				mode += "+no-build-scripts"
			}
```

with

```go
			mode := plan.Runner
			if s.Project.Language == indexer.LangRust && !opts.AllowRepoBuild {
				// rust-analyzer reads less with build scripts and macros off:
				// an index from that mode must not satisfy a run that allows them.
				mode += "+no-build-scripts"
			}
			if conv != nil && s.Project.Language == indexer.LangTypeScript && hasSvelteFiles(s.Project, files) {
				// Mirrors made by svelte2tsx prove what <script>-only mirrors
				// cannot: an index from one must not stand for the other.
				mode += "+svelte2tsx@" + conv.version
			}
```

(d) Replace

```go
		written = append(written, stageSvelteMirrors(opts.Root, toRunProjects(toRun))...)
```

with

```go
		shadows, staged := stageSvelteShadows(ctx, opts.Root, toRunProjects(toRun), files, conv, opts.Logger)
		written = append(written, staged...)
```

(e) In the results loop, replace

```go
			if e, ok := byKey[id]; ok {
				cs.Ran, cs.RunTime, cs.PeakRSS = true, e.Duration, e.PeakRSS
```

with

```go
			if e, ok := byKey[id]; ok {
				cs.Ran, cs.RunTime, cs.PeakRSS = true, e.Duration, e.PeakRSS
				if p.step.Project.Language == indexer.LangTypeScript {
					// Before the cache key: an index is kept only once it names
					// components, never the mirrors staged for them.
					st, rerr := rewriteSvelteIndex(ctx, e.IndexPath, p.step.Project.Dir, shadows)
					if rerr != nil {
						removeCachedIndex(dir, p.step.Project)
						cs.Skipped = "its index could not be mapped from the Svelte mirrors back to the components: " + firstLine(rerr.Error())
						continue
					}
					cs.Notes = append(cs.Notes, svelteNote(shadows.under(p.step.Project.Dir), st)...)
				}
```

(f) Add, after `func toRunProjects(...)`:

```go
// hasSvelteFiles reports whether the index has a Svelte component inside p.
func hasSvelteFiles(p indexer.Project, files []model.File) bool {
	for _, f := range files {
		if strings.HasSuffix(f.Path, ".svelte") && underAny(f.Path, []string{p.Dir}) {
			return true
		}
	}
	return false
}
```

- [ ] **Step 5: Remove the replaced staging**

In `internal/pipeline/compilerindex_vue.go`, delete `stageSvelteMirrors` and its comment (the block from `// stageSvelteMirrors writes temporary .svelte.ts mirror files alongside .svelte` to its closing `}`). In `internal/pipeline/compilerindex_vue_test.go`, delete `func TestStageSvelteMirrors(t *testing.T) { ... }` entirely (its cases are covered by `TestStageSvelteShadowsWithoutSvelte2TSX` and `TestStageSvelteShadowsLeavesAUserFileAlone`).

- [ ] **Step 6: Run the new test and the package**

Run: `go test ./internal/pipeline/ -run 'TestCompilerIndexers|TestStage|TestRewriteSvelte|TestSvelte2TSX' -v 2>&1 | grep -E '^(--- |ok|FAIL)'`
Expected: all `--- PASS`, final `ok`.

Run: `go test ./internal/pipeline/ ./internal/indexer/ ./internal/resolve/scip/ ./internal/sourcemap/ ./internal/cli/`
Expected: five `ok` lines.

- [ ] **Step 7: Lint and vet the whole module**

Run: `go vet ./... && golangci-lint run ./...`
Expected: no output.

- [ ] **Step 8: Commit**

```bash
git add internal/pipeline/
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "pipeline: Svelte components are indexed through svelte2tsx; no mirror reaches the index"
```

---

### Task 10: E1 acceptance on the sveltekit corpus repository

**Files:**
- Modify: `scripts/compat/notes.md` (the `sveltekit` bullet)

- [ ] **Step 1: Build and run the corpus repository, keeping the clone**

```bash
cd /Users/satyendra/Documents/AI-TOOLS/graphlume
go build -o /tmp/graphlume-e1 ./cmd/graphlume
rm -rf /tmp/compat-e1
COMPAT_KEEP=1 COMPAT_INIT_FLAGS="--yes --allow-repo-build" scripts/compat/run.sh -b /tmp/graphlume-e1 -w /tmp/compat-e1 sveltekit
grep -nE 'svelte2tsx|Svelte component' /tmp/compat-e1/raw/sveltekit/init.out
```

Expected: `exit 0`; the grep shows `Installed svelte2tsx 0.7.63` and a note `N Svelte components read whole through svelte2tsx, markup included; M compiler occurrences that did not map back to a component line left out`. If svelte2tsx was not installed or every component fell back to `<script>`-only, read `/tmp/compat-e1/raw/sveltekit/init.err` for the warning and stop.

- [ ] **Step 2: The share rose above 8%**

```bash
python3 -I scripts/compat/report.py /tmp/compat-e1/raw --out /tmp/compat-e1/out >/dev/null
python3 -I -c 'import json; r=[x for x in json.load(open("/tmp/compat-e1/out/results.json"))["results"] if x["id"]=="sveltekit"][0]; print(r["exact_percent"], r["relationships_exact"], r["relationships"])'
```

Expected: a first number above `8.0` (the record of 2026-11-29 is 8.0%, 2 of 25). If it is not above 8.0, stop and report the three numbers; do not relax the mapping rule to raise it.

- [ ] **Step 3: No mirror path anywhere in the index**

```bash
clone=/tmp/compat-e1/clone/sveltekit
db=$clone/.graphlume/index.db
git -C "$clone" ls-files | grep -E '\.svelte\.tsx?$' || echo "no .svelte.ts or .svelte.tsx file in the repository"
sqlite3 "$db" "SELECT count(*) FROM files WHERE path LIKE '%.svelte.ts' OR path LIKE '%.svelte.tsx';"
sqlite3 "$db" "SELECT count(*) FROM symbols WHERE fqn LIKE '%.svelte.ts%' OR fqn LIKE '%.svelte.tsx%';"
sqlite3 "$db" "SELECT count(*) FROM edges WHERE evidence_file LIKE '%.svelte.ts' OR evidence_file LIKE '%.svelte.tsx';"
find "$clone" -name '*.svelte.ts' -not -path '*/node_modules/*'
```

Expected: the repository has no such file of its own; the three counts are `0`; `find` prints nothing (no mirror left in the tree). If the repository does have a real `.svelte.ts` file, the expected counts are what that file alone contributes; say so in the commit message.

- [ ] **Step 4: Every compiler-proven edge in a component is on a line that spells its target**

```bash
sqlite3 -separator "$(printf '\t')" "$db" "SELECT e.evidence_file, e.evidence_line, d.name FROM edges e JOIN symbols d ON d.id = e.dst_id WHERE e.confidence = 'exact' AND e.evidence_file LIKE '%.svelte' AND e.index_run_id = (SELECT max(index_run_id) FROM edges) ORDER BY e.evidence_file, e.evidence_line" >/tmp/compat-e1/svelte-exact.tsv
python3 -I - "$clone" /tmp/compat-e1/svelte-exact.tsv <<'EOF'
import re, sys
root, rows = sys.argv[1], sys.argv[2]
n = bad = 0
for row in open(rows, encoding="utf-8"):
    path, line, name = row.rstrip("\n").split("\t")
    n += 1
    text = open(f"{root}/{path}", encoding="utf-8").read().split("\n")
    src = text[int(line) - 1] if 0 < int(line) <= len(text) else ""
    word = name.split(".")[-1]
    ok = re.search(r"(^|[^\w$])" + re.escape(word) + r"([^\w$]|$)", src) is not None
    bad += not ok
    print(("ok   " if ok else "CHECK") + f"  {path}:{line}  {word}  |  {src.strip()}")
print(f"{n} exact edges in .svelte files; {bad} on a line that does not spell the target's name")
EOF
```

Expected: at least one row (Step 2's rise came from somewhere), and the last line ends `0 on a line that does not spell the target's name`.

- [ ] **Step 5: Label the sample by hand**

Take every row of Step 4's output when there are 60 or fewer, otherwise 60 chosen with `shuf -n 60 /tmp/compat-e1/svelte-exact.tsv`. For each, open the component at that line and label it **correct** when the line references that target (by its name, or by the name an import gives it: a component's `default` export appears under its import name) and **wrong** otherwise. `CHECK` rows from Step 4 must each be labelled by hand this way.

Expected: zero rows labelled wrong. **One wrong row is a failure of the design's "never guessed" rule: stop, and fix `mapName` (with a test reproducing the row) before going on.**

- [ ] **Step 6: Correct the stale note**

In `scripts/compat/notes.md`, replace the bullet

```
- `sveltekit` reaches 8% because most of its code is in `.svelte` files, which the TypeScript compiler indexer does not read.
```

with (put Step 2's measured percentage in place of `P`, and Step 4's row count in place of `E`):

```
- `sveltekit` keeps most of its code in `.svelte` components, which scip-typescript reads through the TypeScript svelte2tsx makes of them (the pinned svelte2tsx, offered by init); every occurrence is mapped back to the component line through svelte2tsx's source map, and one that does not map to the same text is left out rather than placed. Measured 2026-11-29: P% compiler-proven (it was 8%); E exact edges in components, every one on a line that names its target.
```

- [ ] **Step 7: Commit**

```bash
git add scripts/compat/notes.md
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "compat: sveltekit is proved through svelte2tsx (P% from 8%), sample checked by hand"
```

(Write the measured `P` into the message, and the sample size and the zero wrong rows into the body.)

- [ ] **Step 8: Remove the kept clone**

Run: `rm -rf /tmp/compat-e1/clone`

---

### Task 11: A pseudo-terminal that answers "y"

**Files:**
- Create: `scripts/compat/tty_yes.py`
- Test: `scripts/compat/tty_yes_test.py`

- [ ] **Step 1: Write the failing test**

`scripts/compat/tty_yes_test.py`:

```python
#!/usr/bin/env python3
"""Tests tty_yes.py against a stand-in for graphlume init.

    python3 -I scripts/compat/tty_yes_test.py
"""
import os
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
DRIVER = os.path.join(HERE, "tty_yes.py")

# Asks two questions the way GraphLume does (no newline after the [Y/n]),
# the second in colour, then reports what it was told and how it was run.
ASKER = r'''
import os, sys
sys.stdout.write("Looking for the languages\n")
sys.stdout.write("  ? Install scip-typescript 0.3.14? [Y/n] "); sys.stdout.flush()
a = sys.stdin.readline().strip()
sys.stdout.write("first answer: %s\n" % a)
sys.stdout.write("\x1b[1m  ? Install rust-analyzer with rustup now?\x1b[0m [y/N] "); sys.stdout.flush()
b = sys.stdin.readline().strip()
sys.stdout.write("second answer: %s\n" % b)
sys.stdout.write("isatty=%s NO_COLOR=%s GRAPHLUME_ENRICH=%s\n" % (
    sys.stdin.isatty(), os.environ.get("NO_COLOR"), os.environ.get("GRAPHLUME_ENRICH")))
sys.stderr.write("time=now level=WARN msg=careful\n")
sys.exit(3)
'''


def read(d, name):
    with open(os.path.join(d, name), encoding="utf-8") as f:
        return f.read()


class TTYYesTest(unittest.TestCase):
    def test_answers_every_question_and_records_the_run(self):
        with tempfile.TemporaryDirectory() as raw, tempfile.TemporaryDirectory() as scripts:
            asker = os.path.join(scripts, "asker.py")
            with open(asker, "w", encoding="utf-8") as f:
                f.write(ASKER)
            p = subprocess.run([sys.executable, "-I", DRIVER, raw, "--", sys.executable, "-I", asker], timeout=60)
            self.assertEqual(p.returncode, 3)
            out = read(raw, "init.out")
            self.assertIn("first answer: y", out)
            self.assertIn("second answer: y", out)
            self.assertIn("isatty=True NO_COLOR=1 GRAPHLUME_ENRICH=foreground", out)
            self.assertNotIn("\x1b", out)
            answers = read(raw, "answers.txt").splitlines()
            self.assertEqual(len(answers), 2, answers)
            self.assertIn("[Y/n]", answers[0])
            self.assertIn("[y/N]", answers[1])
            self.assertIn("level=WARN", read(raw, "init.err"))
            self.assertRegex(read(raw, "time.txt"), r"^\d+\s+maximum resident set size")

    def test_usage(self):
        p = subprocess.run([sys.executable, "-I", DRIVER], capture_output=True, text=True, timeout=60)
        self.assertEqual(p.returncode, 2)
        self.assertIn("tty_yes.py <raw-dir> -- <command>", p.stderr)


if __name__ == "__main__":
    unittest.main()
```

- [ ] **Step 2: Run it to make sure it fails**

Run: `python3 -I scripts/compat/tty_yes_test.py`
Expected: FAIL (`can't open file '.../tty_yes.py'`, so `returncode` is 2, not 3; both tests fail).

- [ ] **Step 3: Write the driver**

`scripts/compat/tty_yes.py`:

```python
#!/usr/bin/env python3
"""Runs one command in a pseudo-terminal and answers every yes/no question
with "y", as a person who accepts every offer would.

    python3 -I scripts/compat/tty_yes.py <raw-dir> -- <command> [args...]

Writes into <raw-dir>:
  init.out     everything the command printed (stdout and stderr share the
               terminal), escape sequences removed
  init.err     the lines of it that are warnings or errors (level=WARN or
               level=ERROR), which report.py reads from there
  answers.txt  each question answered, one per line
  time.txt     the command's peak resident memory, in the line format of
               macOS /usr/bin/time -l, which report.py reads
Exits with the command's exit code.

The command runs with NO_COLOR=1, so prompts are plain text, and with
GRAPHLUME_ENRICH=foreground: at a terminal resolve otherwise leaves the
compiler indexers to a background process, and the record would be taken
before they finish.
"""
import os
import pty
import re
import select
import sys

QUESTION = re.compile(r"\[(Y/n|y/N)\]")
ESCAPE = re.compile(r"\x1b\[[0-9;?]*[A-Za-z]")
WARN = re.compile(r"level=(ERROR|WARN)")


def main(argv):
    if len(argv) < 4 or argv[2] != "--":
        sys.stderr.write(__doc__)
        return 2
    raw, cmd = argv[1], argv[3:]
    env = dict(os.environ, NO_COLOR="1", GRAPHLUME_ENRICH="foreground")
    pid, fd = pty.fork()
    if pid == 0:
        try:
            os.execvpe(cmd[0], cmd, env)
        except OSError as e:
            sys.stderr.write("tty_yes: cannot run %s: %s\n" % (cmd[0], e))
        os._exit(127)

    lines, answers, buf = [], [], ""
    status = usage = None

    def take(chunk):
        nonlocal buf
        buf += chunk
        parts = re.split(r"\r\n|\n|\r", buf)
        buf = parts.pop()
        lines.extend(ESCAPE.sub("", p) for p in parts)
        pending = ESCAPE.sub("", buf)
        if QUESTION.search(pending):
            answers.append(pending.strip())
            lines.append(pending)
            buf = ""
            os.write(fd, b"y\r")

    def read_some():
        try:
            return os.read(fd, 4096).decode("utf-8", "replace")
        except OSError:  # EIO: the command closed the terminal
            return ""

    while True:
        ready, _, _ = select.select([fd], [], [], 0.5)
        if ready:
            chunk = read_some()
            if not chunk:
                break
            take(chunk)
            continue
        done, st, ru = os.wait4(pid, os.WNOHANG)
        if done:
            status, usage = st, ru
            while select.select([fd], [], [], 0)[0]:
                chunk = read_some()
                if not chunk:
                    break
                take(chunk)
            break
    if buf:
        lines.append(ESCAPE.sub("", buf))
    if status is None:
        _, status, usage = os.wait4(pid, 0)
    os.close(fd)

    rss = usage.ru_maxrss if sys.platform == "darwin" else usage.ru_maxrss * 1024
    with open(os.path.join(raw, "init.out"), "w", encoding="utf-8") as f:
        f.write("\n".join(lines) + "\n")
    with open(os.path.join(raw, "init.err"), "w", encoding="utf-8") as f:
        f.write("".join(l + "\n" for l in lines if WARN.search(l)))
    with open(os.path.join(raw, "answers.txt"), "w", encoding="utf-8") as f:
        f.write("".join(a + "\n" for a in answers))
    with open(os.path.join(raw, "time.txt"), "w", encoding="utf-8") as f:
        f.write("%d  maximum resident set size\n" % rss)
    return os.waitstatus_to_exitcode(status)


if __name__ == "__main__":
    sys.exit(main(sys.argv))
```

The usage text in the docstring contains `tty_yes.py <raw-dir> -- <command>`, which `test_usage` looks for.

- [ ] **Step 4: Run the test**

Run: `python3 -I scripts/compat/tty_yes_test.py -v`
Expected: `test_answers_every_question_and_records_the_run ... ok`, `test_usage ... ok`, `OK`.

- [ ] **Step 5: Commit**

```bash
chmod +x scripts/compat/tty_yes.py scripts/compat/tty_yes_test.py
git add scripts/compat/tty_yes.py scripts/compat/tty_yes_test.py
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "compat: a pseudo-terminal driver that answers y to every question"
```

---

### Task 12: `COMPAT_TTY_YES=1` in run.sh, the mode in the record

**Files:**
- Modify: `scripts/compat/run.sh`
- Modify: `scripts/compat/report.py`

- [ ] **Step 1: Document the mode in run.sh's header**

In `scripts/compat/run.sh`, directly after the paragraph that ends `every offer, indexers installed and the repository's build allowed.`, add:

```sh
#
# COMPAT_TTY_YES=1 runs init in a pseudo-terminal (tty_yes.py beside this
# script) that answers "y" to every question, as a person who accepts every
# offer would: the pinned indexers, and also what --yes never accepts, the
# toolchains (Homebrew on macOS), rust-analyzer through rustup and repository
# builds. THOSE INSTALL ON THIS MACHINE, outside the throwaway HOME. The
# compiler pass runs in the foreground (GRAPHLUME_ENRICH=foreground) so the
# record is taken after it. Each repository's raw directory says which mode
# ran it (mode.txt) and, at a terminal, what was answered (answers.txt).
```

- [ ] **Step 2: Choose and record the mode**

Replace

```sh
printf '%s\n' "${COMPAT_INIT_FLAGS:-}" >"$work/init_flags.txt"
```

with

```sh
printf '%s\n' "${COMPAT_INIT_FLAGS:-}" >"$work/init_flags.txt"
mode=no-terminal
case ${COMPAT_TTY_YES:-} in 1) mode=tty-yes ;; esac
printf '%s\n' "$mode" >"$work/mode.txt"
```

- [ ] **Step 3: Give the terminal mode rustup's rust-analyzer proxy**

Replace

```sh
for t in node npm npx pnpm yarn corepack cargo rustc rustup; do
	p=$(command -v "$t" 2>/dev/null || true)
	[ -n "$p" ] && ln -sf "$p" "$work/shim/$t"
done
```

with

```sh
for t in node npm npx pnpm yarn corepack cargo rustc rustup; do
	p=$(command -v "$t" 2>/dev/null || true)
	[ -n "$p" ] && ln -sf "$p" "$work/shim/$t"
done
# A person who says yes to rust-analyzer gets it from rustup, behind the
# proxy rustup keeps beside cargo; with that proxy off PATH the yes could
# never take effect. Terminal mode only: the default run measures a checkout
# with no indexer, and a link left by an earlier terminal run is removed.
if [ "$mode" = tty-yes ] && [ -x "$CARGO_HOME/bin/rust-analyzer" ]; then
	ln -sf "$CARGO_HOME/bin/rust-analyzer" "$work/shim/rust-analyzer"
else
	rm -f "$work/shim/rust-analyzer"
fi
```

- [ ] **Step 4: Run init in the chosen mode**

Replace

```sh
	start=$(date +%s)
	set +e
	(cd "$repo" && nice -n 19 /usr/bin/time -l "$bin" init --index --indexers ${COMPAT_INIT_FLAGS:-} </dev/null >"$raw/init.out" 2>"$raw/init.err")
	echo $? >"$raw/exit_code.txt"
	set -e
	echo $(($(date +%s) - start)) >"$raw/wall_seconds.txt"
	# /usr/bin/time -l writes to the same stderr stream; keep its lines apart.
	grep -E 'maximum resident set size|real' "$raw/init.err" >"$raw/time.txt" || true
```

with

```sh
	start=$(date +%s)
	set +e
	if [ "$mode" = tty-yes ]; then
		# tty_yes.py writes init.out, init.err, answers.txt and time.txt.
		(cd "$repo" && nice -n 19 python3 -I "$here/tty_yes.py" "$raw" -- "$bin" init --index --indexers ${COMPAT_INIT_FLAGS:-})
		echo $? >"$raw/exit_code.txt"
	else
		(cd "$repo" && nice -n 19 /usr/bin/time -l "$bin" init --index --indexers ${COMPAT_INIT_FLAGS:-} </dev/null >"$raw/init.out" 2>"$raw/init.err")
		echo $? >"$raw/exit_code.txt"
		# /usr/bin/time -l writes to the same stderr stream; keep its lines apart.
		grep -E 'maximum resident set size|real' "$raw/init.err" >"$raw/time.txt" || true
	fi
	set -e
	echo "$mode" >"$raw/mode.txt"
	echo $(($(date +%s) - start)) >"$raw/wall_seconds.txt"
```

and change the progress line `	echo "   exit $(cat "$raw/exit_code.txt"), $(cat "$raw/wall_seconds.txt")s"` to

```sh
	echo "   exit $(cat "$raw/exit_code.txt"), $(cat "$raw/wall_seconds.txt")s, $mode"
```

- [ ] **Step 5: Check the script parses**

Run: `sh -n scripts/compat/run.sh && echo parsed`
Expected: `parsed`. If `shellcheck` is installed, also run `shellcheck scripts/compat/run.sh` and expect no new warnings compared with `git stash; shellcheck scripts/compat/run.sh; git stash pop`.

- [ ] **Step 6: Read the mode in report.py**

In `scripts/compat/report.py`:

(a) In `parse`, replace

```python
    r = dict(meta)
    if os.path.exists(os.path.join(raw, "clone.failed")):
```

with

```python
    r = dict(meta)
    r["mode"] = read(os.path.join(raw, "mode.txt")).strip() or "no-terminal"
    r["answers"] = [l for l in read(os.path.join(raw, "answers.txt")).splitlines() if l.strip()]
    if os.path.exists(os.path.join(raw, "clone.failed")):
```

(b) Above `def main():`, add

```python
MODES = {
    "no-terminal": "with no terminal (nothing is asked; only what the flags accept is installed)",
    "tty-yes": "at a pseudo-terminal answering y to every question, toolchains and repository builds included",
}


def ran_as(modes):
    return " and ".join(MODES.get(m, m) for m in modes) or MODES["no-terminal"]
```

(c) Replace

```python
    doc = dict(record_date=date, graphlume=version, init_flags=flags, results=results)
```

with

```python
    modes = sorted(set(r["mode"] for r in results))
    doc = dict(record_date=date, graphlume=version, init_flags=flags, modes=modes, results=results)
```

(d) Replace

```python
    lines = ["| Repository | Stack | Files | Indexed | Compilers | Exact | Time | Peak RSS |",
             "|---|---|---:|---|---|---:|---:|---:|"]
    for r in results:
        if not r.get("cloned"):
            lines.append("| %s | %s | - | clone failed | - | - | - | - |" % (r["id"], r["stack"]))
            continue
        lines.append("| %s | %s | %s | %s | %s | %s | %ss | %s |" % (
            r["id"], r["stack"], r["tracked_files"],
```

with

```python
    lines = ["| Repository | Stack | Mode | Files | Indexed | Compilers | Exact | Time | Peak RSS |",
             "|---|---|---|---:|---|---|---:|---:|---:|"]
    for r in results:
        if not r.get("cloned"):
            lines.append("| %s | %s | %s | - | clone failed | - | - | - | - |" % (r["id"], r["stack"], r["mode"]))
            continue
        lines.append("| %s | %s | %s | %s | %s | %s | %s | %ss | %s |" % (
            r["id"], r["stack"], r["mode"], r["tracked_files"],
```

(e) Replace

```python
              "Each run is `graphlume init --index --indexers%s` in a fresh shallow clone, with a throwaway home directory "
              "and a PATH that holds the language toolchains but none of the compiler indexers, so every indexer is "
              "downloaded by GraphLume itself. No agent registration, no hand fixes." % (len(results), (" " + flags) if flags else ""),
```

with

```python
              "Each run is `graphlume init --index --indexers%s` %s (the Mode column), in a fresh shallow clone, with a "
              "throwaway home directory and a PATH that holds the language toolchains but none of the compiler indexers, "
              "so every indexer is downloaded by GraphLume itself. No agent registration, no hand fixes." % (
                  len(results), (" " + flags) if flags else "", ran_as(modes)),
```

- [ ] **Step 7: Check the report still reads an existing record**

The old record has no `mode.txt`; it must read as `no-terminal`.

```bash
tmp=$(mktemp -d); mkdir -p "$tmp/raw/sveltekit"
printf '0\n' >"$tmp/raw/sveltekit/exit_code.txt"; printf '3\n' >"$tmp/raw/sveltekit/wall_seconds.txt"
printf 'Index:    READY\nFiles:    62\nRelationships: 25 (exact compiler-proven: 2)\n' >"$tmp/raw/sveltekit/status.txt"
python3 -I scripts/compat/report.py "$tmp/raw" --out "$tmp/out" | head -3
python3 -I -c 'import json,sys; d=json.load(open(sys.argv[1])); print(d["modes"], d["results"][0]["mode"])' "$tmp/out/results.json"
grep -c 'with no terminal' "$tmp/out/README.md"
```

Expected: the table header has a `Mode` column and the sveltekit row reads `| sveltekit | SvelteKit app | no-terminal | ...`; then `['no-terminal'] no-terminal`; then `1`.

- [ ] **Step 8: Commit**

```bash
git add scripts/compat/run.sh scripts/compat/report.py
git -c user.name="Satyendra Singh" -c user.email=hi@satyendra.dev commit -m "compat: COMPAT_TTY_YES=1 answers y at a terminal; each run records its mode"
```

---

### Task 13: E2 acceptance on the rust corpus repository

- [ ] **Step 1: Check the toolchain is present**

Run: `rustup component list --installed | grep -E '^rust-analyzer' ; command -v cargo`
Expected: a `rust-analyzer-...` line and a cargo path. If rust-analyzer is missing, the terminal run's "y" will run `rustup component add rust-analyzer` against your real `RUSTUP_HOME` (expected, and what the mode measures).

- [ ] **Step 2: The default mode is unchanged**

```bash
go build -o /tmp/graphlume-e2 ./cmd/graphlume
rm -rf /tmp/compat-e2-default
scripts/compat/run.sh -b /tmp/graphlume-e2 -w /tmp/compat-e2-default rust
cat /tmp/compat-e2-default/raw/rust/mode.txt
grep -n 'rust-analyzer' /tmp/compat-e2-default/raw/rust/init.out | head -3
test -e /tmp/compat-e2-default/shim/rust-analyzer && echo "LEAK" || echo "no rust-analyzer in the default shim"
```

Expected: `no-terminal`; rust-analyzer reported `not run` (not installed on this PATH), as in the 2026-11-29 record; `no rust-analyzer in the default shim`.

- [ ] **Step 3: The terminal mode indexes Rust with rust-analyzer**

```bash
rm -rf /tmp/compat-e2
COMPAT_TTY_YES=1 scripts/compat/run.sh -b /tmp/graphlume-e2 -w /tmp/compat-e2 rust
cat /tmp/compat-e2/raw/rust/mode.txt
cat /tmp/compat-e2/raw/rust/answers.txt
grep -n 'rust-analyzer' /tmp/compat-e2/raw/rust/init.out | head -5
python3 -I scripts/compat/report.py /tmp/compat-e2/raw --out /tmp/compat-e2/out >/dev/null
python3 -I -c 'import json; r=[x for x in json.load(open("/tmp/compat-e2/out/results.json"))["results"] if x["id"]=="rust"][0]; print(r["mode"], r["exact_percent"], sorted(set(c["outcome"] for c in r["compilers"] if c["tool"]=="rust-analyzer")))'
```

Expected: `tty-yes`; answers.txt lists each question asked (it may be empty when the component was already installed and nothing was offered); init.out shows `rust-analyzer ... ran in ...`; the last line is `tty-yes <a percentage above 0.0> ['ran']`. If rust-analyzer still reads `not run`, report the init.out lines around it; do not add `--yes` or change the `--yes` rule.

- [ ] **Step 4: Nothing to commit**

The records under `docs/verification/compat/` are regenerated by section F's gate run in both modes; this task only proves the mode works. Remove the work directories: `rm -rf /tmp/compat-e2 /tmp/compat-e2-default /tmp/compat-e1`.

---

## Self-review

**Spec coverage (design section E):**
- E1 "run the pinned svelte2tsx over `.svelte` files into the staging mirror with source maps": Tasks 3 (installable, findable), 4 (offered; plan knows it), 6 (driver), 8 (staging through it), 9 (wired). Mirror extension is `.svelte.ts` (correction 1).
- "run scip-typescript over the mirror": the existing TypeScript step reads the staged mirrors; Task 5 makes their `$lib` imports resolve in SvelteKit projects without a tsconfig.json (correction 7).
- "map every shadow occurrence back to the `.svelte` line through the source map; one that does not map back is dropped, never guessed": Tasks 1 (exact lookup only), 7 (exact text, whole word, both ends; drop otherwise), 9 (applied before caching).
- "no `.svelte.tsx` path may reach the index": Task 7 (byte-level check of the rewritten index, symbols included), Task 9 (end to end through `RunCompilerIndexers`), Task 10 Step 3 (SQL on the real index, `.ts` and `.tsx`).
- "sveltekit rises above 8%; zero misplaced on a hand-labelled sample": Task 10 Steps 2, 4, 5.
- "fixture-based tests: a tiny .svelte component with known symbol lines": Task 6 (`Counter.svelte`, labels), Task 7 (`TestSvelte2TSXOutputMapsBackToTheLabelledLines`), Task 8 (staging with the golden output).
- E2 "`COMPAT_TTY_YES=1` runs init in a pseudo-terminal answering every offer y, as first-run.py does": Tasks 11, 12 (driver modelled on `run_tty` in `scripts/first-run.py`, plus foreground enrichment, correction 8).
- "records the mode used": Task 12 (`mode.txt` per repository and per work dir; `report.py` column, JSON `modes`, README sentence).
- "the `--yes` rule is unchanged": no Go change in E2; Task 13 Step 2 checks the default run.
- "rust indexed with rust-analyzer when the toolchain is present": Task 12 Step 3 (proxy in the terminal shim, correction 9), Task 13 Step 3.

**Placeholder scan:** the only values filled in at execution time are measurements (Task 10's `P` and `E`, Task 7's svelte version in a provenance comment) and the golden files, which are generated by an exact command from the pinned tool.

**Type consistency:** `sourcemap.Segment` fields are `int32` throughout and compared with `scippb.Position` fields (`int32`) without conversion; `svelteShadow`, `svelteShadows.under`, `remapStats`, `shadowRenamer` are defined in Task 7 and used in Tasks 8 and 9; `svelteJob`, `svelteConverter`, `svelteOutput`, `svelteInput`, `stageSvelteShadows(ctx, root, projects, files, conv, log) (*svelteShadows, []string)`, `newSvelteConverter(plan, runner, timeout)`, `svelteNote(mirrors, st)` are defined in Task 8 and called with those signatures in Task 9; `Plan.SvelteProjects`/`Plan.Svelte2TSX`, `Svelte2TSXPin`, `NPMModuleDir`, `Pin.Library` are defined in Tasks 3 and 4 and used in Tasks 4 and 8; `svelteStandIn(projectDir, repoRoot, dir)` matches `workspaceStandIn`'s shape.
