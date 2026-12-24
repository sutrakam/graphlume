// Package discover reads Claude Code's own transcripts of a project and says
// which tool calls the hook shortened, and which it could have.
//
// It reads and reports; it stores nothing, sends nothing and prints no command,
// prompt or file contents: a command is named by its program and subcommand.
// Every saving is an estimate of bytes / 4, and is made by running the same
// code the hook runs on the result the transcript holds.
package discover

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sutrakam/graphlume/internal/compress"
	"github.com/sutrakam/graphlume/internal/hookindex"
	"github.com/sutrakam/graphlume/internal/hookledger"
	"github.com/sutrakam/graphlume/internal/hookrouter"
)

const (
	// maxLine is the longest transcript line read; a longer one is skipped.
	maxLine = 16 << 20
	// maxPending bounds the calls whose result has not been seen.
	maxPending = 4096
	// maxListed bounds each list of a report.
	maxListed = 20
	// minSaving is the smallest estimated saving, in bytes, worth a line.
	minSaving = 800
	// minGrepRepeat is how often one name is searched for in one session
	// before it is a loop.
	minGrepRepeat = 2
	// grepAnswer is about what the Grep guard answers with, in bytes.
	grepAnswer = 700
)

// Index is what a report asks the project's index.
type Index interface {
	Outline(ctx context.Context, path string) (*hookindex.File, error)
	Known(ctx context.Context, name string) (bool, error)
}

// Options says what to scan.
type Options struct {
	// Root is the project. Dirs are the transcript directories to read.
	Root string
	Dirs []string
	// Since drops earlier calls.
	Since  time.Time
	Config hookrouter.Config
	// Ledger is every row the hook wrote since then.
	Ledger []hookledger.Row
	// Index is the project's index, or nil.
	Index Index
	// HookRegistered says a Claude Code settings file names the hook, so a
	// command left unwrapped is not for want of registering it.
	HookRegistered bool
}

// Optimized is what the hook did, as the transcripts and the ledger agree.
type Optimized struct {
	Commands int64 `json:"commands"`
	Reads    int64 `json:"reads"`
	Greps    int64 `json:"greps"`
	// Saved is measured for commands, and for reads and greps the size of
	// what was not read less that of the answer.
	Saved int64 `json:"tokens_saved"`
}

// Family is a kind of command the hook did not shorten.
type Family struct {
	Command string `json:"command"`
	Calls   int64  `json:"calls"`
	Tokens  int64  `json:"output_tokens"`
	Saving  int64  `json:"estimated_tokens_saved"`
	// Configured is set when wrap_commands already has it: the hook was not
	// running, or a permission rule or mode kept it from wrapping.
	Configured bool   `json:"configured"`
	Suggestion string `json:"suggestion,omitempty"`
}

// Navigation is a Read or Grep habit the index could have answered.
type Navigation struct {
	Kind   string `json:"kind"` // read | grep
	Target string `json:"target"`
	Calls  int64  `json:"calls"`
	Tokens int64  `json:"result_tokens"`
	Saving int64  `json:"estimated_tokens_saved"`
}

// Report is what a scan found.
type Report struct {
	Repo         string `json:"repo"`
	Since        string `json:"since,omitempty"`
	Files        int    `json:"transcripts"`
	Calls        int64  `json:"tool_calls"`
	SkippedLines int64  `json:"skipped_lines"`
	Indexed      bool   `json:"indexed"`
	// HookRegistered is Options.HookRegistered.
	HookRegistered bool      `json:"hook_registered"`
	Already        Optimized `json:"already_optimized"`
	// Sources is where the text of the counted calls came from, the largest
	// first. Repeated is how much of it the same agent already had.
	Sources    []Source     `json:"sources"`
	Repeated   int64        `json:"repeated_tokens"`
	Shell      []Family     `json:"missed_shell"`
	Navigation []Navigation `json:"missed_navigation"`
	// Missed is the sum of every estimated saving, listed or not.
	Missed int64  `json:"estimated_tokens_missed"`
	Basis  string `json:"basis"`
}

const basis = "tokens are bytes / 4; a missed saving is an estimate from the result the transcript holds"

// Encode is the directory name Claude Code keeps a project's transcripts in.
func Encode(path string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, path)
}

// Dirs are the transcript directories of the project at root, under the Claude
// Code configuration directory claude. A project reached through a link can
// have one for each path.
func Dirs(claude, root string) []string {
	var out []string
	paths := []string{root}
	if real, err := filepath.EvalSymlinks(root); err == nil && real != root {
		paths = append(paths, real)
	}
	for _, p := range paths {
		d := filepath.Join(claude, "projects", Encode(p))
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			out = append(out, d)
		}
	}
	return out
}

// transcripts are the files of dir changed at or after since: the sessions',
// and those of the agents they started (<session>/subagents).
func transcripts(dir string, since time.Time) ([]string, error) {
	var out []string
	for _, pattern := range []string{"*.jsonl", filepath.Join("*", "subagents", "*.jsonl")} {
		m, err := filepath.Glob(filepath.Join(globEscape(dir), pattern))
		if err != nil {
			return nil, err
		}
		for _, p := range m {
			if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && !fi.ModTime().Before(since) {
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	return out, nil
}

func globEscape(p string) string {
	return strings.NewReplacer("[", "[[]", "*", "[*]", "?", "[?]").Replace(p)
}

type call struct {
	session, tool, target string
	whole                 bool // a Read of a whole file, a Grep nothing narrows
	chained               bool // a Bash command with more than one program in it
	counted               bool // only its size is of interest: the hook answered it, or could not
}

type scan struct {
	o       Options
	rep     *Report
	router  *hookrouter.Router
	rewrote map[[2]string]string // session, hash -> route
	seen    map[string]bool      // tool call ids, for transcripts that overlap
	pending map[string]call
	order   []string
	shell   map[string]*Family
	reads   map[string]*Navigation
	greps   map[[2]string]*Navigation // session, pattern
	files   map[string]*hookindex.File
	sources map[string]*Source
	shown   shownLines
}

// Scan reads the transcripts and reports.
func Scan(ctx context.Context, o Options) (*Report, error) {
	s := &scan{
		o: o, rep: &Report{Repo: o.Root, Indexed: o.Index != nil, HookRegistered: o.HookRegistered, Basis: basis, Shell: []Family{}, Navigation: []Navigation{}, Sources: []Source{}},
		router:  &hookrouter.Router{Root: o.Root, Config: o.Config, Binary: "graphlume"},
		rewrote: map[[2]string]string{}, seen: map[string]bool{}, pending: map[string]call{},
		shell: map[string]*Family{}, reads: map[string]*Navigation{}, greps: map[[2]string]*Navigation{}, files: map[string]*hookindex.File{},
	}
	if !o.Since.IsZero() {
		s.rep.Since = o.Since.UTC().Format(time.RFC3339)
	}
	for _, r := range o.Ledger {
		// A row with an exit code is a wrapped command's own, under a hash of
		// its words; the routing decision is the one that names the call.
		if r.ExitCode == nil && r.Route != hookledger.RoutePassthrough {
			s.rewrote[[2]string{hookledger.MainSession(r.Session), r.Hash}] = r.Route
		}
		s.rep.Already.Saved += saved(r)
	}
	for _, dir := range o.Dirs {
		files, err := transcripts(dir, o.Since)
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if err := s.file(ctx, f); err != nil {
				return nil, err
			}
			s.rep.Files++
		}
	}
	s.finish()
	return s.rep, nil
}

// saved is what a ledger row kept out of the context, in bytes until the end.
func saved(r hookledger.Row) int64 {
	switch {
	case r.ExitCode != nil, r.Route == hookledger.RouteRead, r.Route == hookledger.RouteGrep:
		return r.Raw - r.Compressed
	}
	return 0
}

func (s *scan) file(ctx context.Context, path string) error {
	f, err := os.Open(filepath.Clean(path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil // removed since it was listed
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	s.shown = shownLines{} // each transcript is one agent's, with a context of its own
	r := bufio.NewReaderSize(f, 64<<10)
	for {
		line, skipped, err := readLine(r)
		if skipped {
			s.rep.SkippedLines++
		} else if len(bytes.TrimSpace(line)) > 0 {
			s.line(ctx, line)
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// readLine reads one line into memory, or past it when it is too long.
func readLine(r *bufio.Reader) (line []byte, skipped bool, err error) {
	for {
		part, err := r.ReadSlice('\n')
		if !skipped {
			if line = append(line, part...); len(line) > maxLine {
				line, skipped = nil, true
			}
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, skipped, err
		}
	}
}

type record struct {
	Timestamp time.Time `json:"timestamp"`
	SessionID string    `json:"sessionId"`
	Message   struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type block struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
}

func (s *scan) line(ctx context.Context, line []byte) {
	if !bytes.Contains(line, []byte(`"tool_use`)) && !bytes.Contains(line, []byte(`"tool_result"`)) {
		// Nothing of interest; only a line that is not JSON at all is counted.
		if line = bytes.TrimSpace(line); line[0] != '{' || line[len(line)-1] != '}' {
			s.rep.SkippedLines++
		}
		return
	}
	if !utf8.Valid(line) {
		s.rep.SkippedLines++
		return
	}
	var rec record
	if json.Unmarshal(line, &rec) != nil {
		s.rep.SkippedLines++
		return
	}
	if !rec.Timestamp.IsZero() && rec.Timestamp.Before(s.o.Since) {
		return
	}
	var blocks []block
	if len(rec.Message.Content) == 0 || rec.Message.Content[0] != '[' || json.Unmarshal(rec.Message.Content, &blocks) != nil {
		return
	}
	for _, b := range blocks {
		switch b.Type {
		case "tool_use":
			s.use(hookledger.SessionKey(rec.SessionID), b)
		case "tool_result":
			if c, ok := s.pending[b.ToolUseID]; ok {
				delete(s.pending, b.ToolUseID)
				s.result(ctx, c, text(b.Content))
			}
		}
	}
}

// text is a tool result's text, whichever of its two forms it has.
func text(raw json.RawMessage) string {
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return str
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	return b.String()
}

func (s *scan) use(session string, b block) {
	if b.ID == "" || s.seen[b.ID] {
		return
	}
	var in struct {
		Command    string          `json:"command"`
		FilePath   string          `json:"file_path"`
		Pattern    string          `json:"pattern"`
		Offset     json.RawMessage `json:"offset"`
		Limit      json.RawMessage `json:"limit"`
		Pages      json.RawMessage `json:"pages"`
		Glob       json.RawMessage `json:"glob"`
		Type       json.RawMessage `json:"type"`
		Insens     bool            `json:"-i"`
		Background bool            `json:"run_in_background"`
	}
	c := call{session: session, tool: b.Name}
	switch b.Name {
	case "Bash", "Read", "Grep":
		if json.Unmarshal(b.Input, &in) != nil {
			return
		}
	default:
		return
	}
	none := func(raws ...json.RawMessage) bool {
		for _, r := range raws {
			if len(r) > 0 && string(r) != "null" {
				return false
			}
		}
		return true
	}
	switch b.Name {
	case "Bash":
		c.target, c.whole, c.chained = in.Command, !in.Background, hookrouter.Chained(in.Command)
	case "Read":
		c.target, c.whole = in.FilePath, none(in.Offset, in.Limit, in.Pages)
	case "Grep":
		c.target, c.whole = in.Pattern, none(in.Glob, in.Type) && !in.Insens
	}
	if c.target == "" {
		return
	}
	s.seen[b.ID] = true
	s.rep.Calls++
	route := s.rewrote[[2]string{session, hookledger.Hash(c.target)}]
	if route == "" && b.Name == "Read" {
		// The ledger names a file by FileKey; the transcript has the path as
		// the call gave it.
		route = s.rewrote[[2]string{session, hookledger.FileKey(s.o.Root, c.target)}]
	}
	switch route {
	case hookledger.RouteWrap, hookledger.RouteDiff:
		s.rep.Already.Commands++
		c.counted = true
	case hookledger.RouteRead:
		if c.whole {
			s.rep.Already.Reads++
			c.counted = true
		}
	case hookledger.RouteGrep:
		s.rep.Already.Greps++
		c.counted = true
	}
	c.counted = c.counted || !c.whole
	// A result that never comes (a call that was interrupted) must not hold
	// its place for ever.
	s.pending[b.ID] = c
	s.order = append(s.order, b.ID)
	if len(s.order) > maxPending {
		delete(s.pending, s.order[0])
		s.order = s.order[1:]
	}
}

func (s *scan) result(ctx context.Context, c call, out string) {
	s.where(c, out)
	if c.counted {
		return
	}
	switch c.tool {
	case "Bash":
		s.bash(c, out)
	case "Read":
		s.read(ctx, c, out)
	case "Grep":
		s.grep(ctx, c, out)
	}
}

func (s *scan) bash(c call, out string) {
	if len(out) < minSaving {
		return
	}
	cl := s.router.Classify(c.target)
	if !cl.Wrappable || cl.Family == "" {
		return
	}
	saving := int64(len(out) - len(compress.Run(out, compress.Options{MaxTokens: s.o.Config.MaxOutputTokens, Args: strings.Fields(cl.Family)})))
	if saving < minSaving {
		return
	}
	f := s.shell[cl.Family]
	if f == nil {
		f = &Family{Command: cl.Family, Configured: cl.Configured}
		s.shell[cl.Family] = f
	}
	f.Calls++
	f.Tokens += int64(len(out))
	f.Saving += saving
}

func (s *scan) read(ctx context.Context, c call, out string) {
	if s.o.Index == nil || strings.Count(out, "\n")+1 <= s.o.Config.ReadMinLines {
		return
	}
	f, ok := s.files[c.target]
	if !ok {
		f, _ = s.o.Index.Outline(ctx, c.target)
		s.files[c.target] = f
	}
	if f == nil || len(f.Symbols) == 0 {
		return
	}
	saving := int64(len(out) - hookrouter.OutlineBytes(f))
	if saving < minSaving {
		return
	}
	n := s.reads[f.Path]
	if n == nil {
		n = &Navigation{Kind: "read", Target: f.Path}
		s.reads[f.Path] = n
	}
	n.Calls++
	n.Tokens += int64(len(out))
	n.Saving += saving
}

func (s *scan) grep(ctx context.Context, c call, out string) {
	if s.o.Index == nil || !hookrouter.Identifier(c.target) {
		return
	}
	key := [2]string{c.session, c.target}
	n := s.greps[key]
	if n == nil {
		n = &Navigation{Kind: "grep", Target: c.target}
		if known, err := s.o.Index.Known(ctx, c.target); err != nil || !known {
			n.Kind = "" // remembered, so the index is asked once
		}
		s.greps[key] = n
	}
	n.Calls++
	n.Tokens += int64(len(out))
}

// finish turns bytes into tokens, sums and orders.
func (s *scan) finish() {
	rep := s.rep
	rep.Already.Saved /= 4
	s.finishSources()
	for _, f := range s.shell {
		f.Tokens, f.Saving = f.Tokens/4, f.Saving/4
		if !f.Configured {
			f.Suggestion = "add \"" + f.Command + "\" to wrap_commands in " + hookrouter.ConfigFile
		} else if rep.HookRegistered {
			f.Suggestion = "already in wrap_commands and the hook is registered: restart Claude Code if it has not been since, or see why a permission rule or mode (auto, plan) kept it out (graphlume doctor)"
		} else {
			f.Suggestion = "already in wrap_commands: register the hook (graphlume init --claude)"
		}
		rep.Shell = append(rep.Shell, *f)
	}
	for _, n := range s.reads {
		n.Tokens, n.Saving = n.Tokens/4, n.Saving/4
		rep.Navigation = append(rep.Navigation, *n)
	}
	merged := map[string]*Navigation{}
	for key, n := range s.greps {
		if n.Kind == "" || n.Calls < minGrepRepeat {
			continue
		}
		m := merged[key[1]]
		if m == nil {
			m = &Navigation{Kind: n.Kind, Target: n.Target}
			merged[key[1]] = m
		}
		m.Calls += n.Calls
		m.Tokens += n.Tokens
		// One answer does for all of a session's searches for the name.
		m.Saving += max(0, n.Tokens-grepAnswer)
	}
	for _, m := range merged {
		m.Tokens, m.Saving = m.Tokens/4, m.Saving/4
		rep.Navigation = append(rep.Navigation, *m)
	}
	for _, f := range rep.Shell {
		rep.Missed += f.Saving
	}
	for _, n := range rep.Navigation {
		rep.Missed += n.Saving
	}
	sort.Slice(rep.Shell, func(i, j int) bool {
		a, b := rep.Shell[i], rep.Shell[j]
		return a.Saving > b.Saving || a.Saving == b.Saving && a.Command < b.Command
	})
	sort.Slice(rep.Navigation, func(i, j int) bool {
		a, b := rep.Navigation[i], rep.Navigation[j]
		return a.Saving > b.Saving || a.Saving == b.Saving && a.Kind+a.Target < b.Kind+b.Target
	})
	rep.Shell = rep.Shell[:min(len(rep.Shell), maxListed)]
	rep.Navigation = rep.Navigation[:min(len(rep.Navigation), maxListed)]
}
