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

	"github.com/satyendrakumarsingh/graphlume/internal/childenv"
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
		Path: c.node, Args: []string{script, c.module, work}, Dir: work, Env: childenv.For("node", nil), Timeout: c.timeout,
	})
	diag := firstLine(res.Diagnostic())
	if err != nil {
		return nil, diag, err
	}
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

// sveltePrep is what convertSvelte made of the components, before anything
// is written to the repository.
type sveltePrep struct {
	// dirs are the TypeScript projects of the pass, comps the components
	// in them to mirror, and done what svelte2tsx made of each it converted.
	dirs  []string
	comps []svelteInput
	done  map[string]svelteOutput
	// convertFailed is set when svelte2tsx's process failed as a whole (it
	// could not start, crashed, was killed or timed out): the components
	// are mirrored <script>-only this time, and the index made of them must
	// not be kept under the svelte2tsx key. svelte2tsx refusing a component
	// is its answer for that text, not a failure.
	convertFailed bool
	// cancelled is set when the pass was cancelled while svelte2tsx ran:
	// nothing is staged.
	cancelled bool
}

// convertSvelte reads each Svelte component of the index inside a
// TypeScript project about to be indexed and, with svelte2tsx (conv
// non-nil), converts them in a scratch directory. It writes nothing to the
// repository, so the conversion, which may run for as long as an indexer,
// happens before anything is staged there (stageSvelteShadows).
//
// Only components in the index are read, as notebooks are: index.exclude,
// .gitignore and the size limit have been applied to that list, and a
// component reached through a link is not read.
func convertSvelte(ctx context.Context, root string, projects []indexer.Project, files []model.File, conv *svelteConverter, log *slog.Logger) sveltePrep {
	var p sveltePrep
	for _, pr := range projects {
		if pr.Language == indexer.LangTypeScript {
			p.dirs = append(p.dirs, pr.Dir)
		}
	}
	if len(p.dirs) == 0 {
		return p
	}
	for _, f := range files {
		if !strings.HasSuffix(f.Path, ".svelte") || f.ParseStatus == model.ParseStatusSkipped || !underAny(f.Path, p.dirs) {
			continue
		}
		src, err := readRegular(root, f.Path, maxSvelteBytes)
		if err != nil || len(src) == 0 {
			continue
		}
		p.comps = append(p.comps, svelteInput{path: f.Path, src: src})
	}
	if conv == nil || len(p.comps) == 0 {
		return p
	}
	out, diag, err := conv.convert(ctx, p.comps)
	if ctx.Err() != nil {
		p.cancelled = true
		return p
	}
	switch {
	case err != nil:
		p.convertFailed = true
		if log != nil {
			log.Warn("svelte2tsx did not run; Svelte components are read as their <script> blocks only", "error", err, "output", diag)
		}
	case len(out) < len(p.comps) && log != nil:
		log.Info("svelte2tsx could not convert some Svelte components; they are read as their <script> blocks only",
			"converted", len(out), "components", len(p.comps), "first", diag)
	}
	p.done = out
	return p
}

// stageSvelteShadows writes a mirror, <component>.svelte.ts, beside each
// component convertSvelte prepared, and returns the mirrors with what is
// needed to map positions in them back to their components
// (rewriteSvelteIndex), and the files written, for the staging ledger. A
// component svelte2tsx converted is mirrored whole as TypeScript, markup
// included; one it could not convert, or every one when it did not run, is
// mirrored as its <script> blocks in place. After a cancel nothing is
// written.
//
// A mirror is created with O_EXCL: a file already at its path is the
// user's, and that component then has no mirror.
func stageSvelteShadows(root string, p sveltePrep) (*svelteShadows, []string) {
	ss := &svelteShadows{byMirror: map[string]*svelteShadow{}, dirs: p.dirs}
	if p.cancelled || len(p.comps) == 0 {
		return ss, nil
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return ss, nil
	}
	defer func() { _ = r.Close() }()
	var written []string
	for _, in := range p.comps {
		var s *svelteShadow
		var text []byte
		if c, ok := p.done[in.path]; ok {
			text, s = c.code, newSvelteShadow(in.path, in.src, c.code, c.m)
		} else if masked, ok := transformVueToTS(in.src); ok {
			text, s = masked, newSvelteShadow(in.path, in.src, masked, nil)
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
			countOf(converted, "Svelte component", "Svelte components"), countOf(st.ConvertedDropped, "compiler occurrence", "compiler occurrences")))
	}
	if masked > 0 {
		note := countOf(masked, "Svelte component read as its <script> blocks only", "Svelte components read as their <script> blocks only")
		if dropped := st.Dropped - st.ConvertedDropped; dropped > 0 {
			// A line break TypeScript counts and GraphLume does not
			// (otherLineBreak) leaves such a mirror unplaced.
			them := "them"
			if masked == 1 {
				them = "it"
			}
			note += fmt.Sprintf("; %s that could not be placed in %s left out", countOf(dropped, "compiler occurrence", "compiler occurrences"), them)
		}
		notes = append(notes, note)
	}
	return notes
}

func countOf(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
