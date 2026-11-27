package context

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/sync/singleflight"

	"github.com/satyendrakumarsingh/graphlume/internal/capability"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/internal/slice"
)

// PromptMode selects when automatic prompt grounding runs.
type PromptMode string

const (
	PromptModeOff    PromptMode = "off"
	PromptModeAuto   PromptMode = "auto"
	PromptModeAlways PromptMode = "always"
)

// PromptOptions configures one GroundPrompt call.
type PromptOptions struct {
	RawPrompt   string
	Enabled     bool
	Mode        PromptMode
	MaxTokens   int
	Timeout     time.Duration
	IncludeDiff bool
	ScopeDir    string
	RepoRoot    string
	HeadSHA     string
	BuiltAtSHA  string
	// Changes, read when IncludeDiff is set, returns the tracked files
	// changed in the working tree and, when that list is older than this
	// call, a note saying how old. GroundPrompt calls it once the index
	// lookup is done, so a caller that starts its git read before calling
	// GroundPrompt has the read run beside the lookup, not ahead of it in
	// the same budget. It may wait for the read until ctx ends.
	Changes func(ctx context.Context) (files []string, note string)
	// FastColdStart uses targeted SQL/FTS queries (FindSymbolsByName + SearchFiles)
	// instead of loading the full repository catalogue, keeping cold CLI hooks < 50ms.
	FastColdStart    bool
	PolicyGuardrails []string
	// Semantic adds semantic seeds to the grounding pack (see
	// Request.Semantic). The fast cold-start path stays lexical.
	Semantic SemanticSearcher
	// Expand are the caller's guesses at identifier names (Request.Expand).
	// On the fast path a file only they find is a candidate when it holds
	// two of them, tagged discovery_mode=agent_expansion.
	Expand []string
}

// fastPromptSource is an optional fast lookup interface satisfied by *registry.Registry.
type fastPromptSource interface {
	FindSymbolsByName(ctx context.Context, runID int64, name, kind string, limit int) ([]registry.SymbolHit, error)
}

// GroundedSymbol is a resolved code entity attached to a grounded prompt.
type GroundedSymbol struct {
	Name      string `json:"name"`
	File      string `json:"file"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line,omitempty"`
	// Confidence is the relationship's, and empty for a symbol only
	// semantic search found: that is a discovery mode, never a confidence.
	Confidence string `json:"confidence,omitempty"`
	// DiscoveryMode is "semantic_seed" for a symbol only semantic search
	// found, "agent_expansion" for one only the caller's expand terms found
	// (see Item.DiscoveryMode).
	DiscoveryMode string `json:"discovery_mode,omitempty"`
}

// PromptSpec is the output of GroundPrompt.
type PromptSpec struct {
	Grounded       bool             `json:"grounded"`
	Reason         string           `json:"reason"`
	RawPrompt      string           `json:"raw_prompt"`
	GroundedPrompt string           `json:"grounded_prompt,omitempty"`
	IndexStale     bool             `json:"index_stale"`
	StaleWarning   string           `json:"stale_warning,omitempty"`
	Symbols        []GroundedSymbol `json:"symbols,omitempty"`
	Tests          []string         `json:"tests,omitempty"`
	DiffFiles      []string         `json:"diff_files,omitempty"`
	// DiffNote, when set, says the changed files are from an earlier read
	// of the working tree than this call's.
	DiffNote         string   `json:"diff_note,omitempty"`
	PolicyGuardrails []string `json:"policy_guardrails,omitempty"`
	// DoNotRead names the files grounding found but left out because they are
	// generated, vendored, lock or oversized files, each with why.
	DoNotRead []string `json:"do_not_read,omitempty"`
	// CachePrefixSHA256 is the SHA-256 of the grounded block's stable prefix:
	// the same for the same index and candidates in any order, so a client
	// can tell that a prompt-cache prefix still holds.
	CachePrefixSHA256 string `json:"cache_prefix_sha256,omitempty"`
	EstimatedTokens   int    `json:"estimated_tokens"`
	// Error carries the text of a lookup failure that made grounding fall
	// back to the raw prompt. Grounding fails open, so the prompt still goes
	// through, but the failure is reported rather than swallowed.
	Error string `json:"error,omitempty"`
}

// HookPayload returns a JSON payload suitable for IDE UserPromptSubmit hooks.
// When Grounded is false it returns an empty object so the hook is a no-op.
func (p PromptSpec) HookPayload() ([]byte, error) {
	if !p.Grounded || p.GroundedPrompt == "" {
		return []byte(`{}`), nil
	}
	payload := struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}{}
	payload.HookSpecificOutput.HookEventName = "UserPromptSubmit"
	payload.HookSpecificOutput.AdditionalContext = p.GroundedPrompt
	// The context is shown to the model as written: <graphlume_context> is
	// kept as is rather than escaped to \u003c, which is valid JSON but
	// unreadable in a hook log.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

var (
	promptFlight singleflight.Group
	fileLineRe   = regexp.MustCompile(`[A-Za-z0-9_./-]+\.[A-Za-z0-9]+:\d+`)
	// A tool counts as mentioned only when it is written as one: backticked,
	// after "graphlume", or as an MCP tool id. The bare words "context" and
	// "symbol" are ordinary English and say nothing about the prompt.
	mcpMentionRe = regexp.MustCompile("(?:`(?:context|impact|symbol|callers)`|\\bgraphlume\\s+(?:context|impact|symbol|callers)\\b|\\bmcp__graphlume)")
)

// alreadySpecific reports whether a raw prompt already names >=2 explicit
// file:line targets or explicitly references GraphLume tools.
func alreadySpecific(raw string) bool {
	if len(fileLineRe.FindAllString(raw, 3)) >= 2 {
		return true
	}
	return mcpMentionRe.MatchString(strings.ToLower(raw)) && len(fileLineRe.FindAllString(raw, 2)) >= 1
}

// underScope reports whether p is scope or inside it, by whole path
// segments: internal/cli does not contain internal/client.
func underScope(p, scope string) bool {
	scope = strings.TrimSuffix(scope, "/")
	if scope == "" || scope == "." {
		return true
	}
	return p == scope || strings.HasPrefix(p, scope+"/")
}

// sanitizePromptText strips ASCII control characters (except newline/tab) from
// untrusted repository paths or symbol names to block prompt injection.
func sanitizePromptText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\n' || r == '\t' {
			b.WriteRune(' ')
			continue
		}
		if r < 0x20 || r == 0x7f || !unicode.IsPrint(r) {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// GroundPrompt deterministically enriches a raw prompt using the GraphLume
// index while obeying opt-in toggles, token budgets, and strict timeouts.
func GroundPrompt(ctx context.Context, asm *Assembler, reg Registry, g Graph, runID int64, opts PromptOptions) (PromptSpec, error) {
	spec := PromptSpec{
		RawPrompt:        opts.RawPrompt,
		PolicyGuardrails: opts.PolicyGuardrails,
	}
	if strings.TrimSpace(opts.RawPrompt) == "" {
		spec.Reason = "empty_prompt"
		return spec, nil
	}
	if !opts.Enabled || opts.Mode == PromptModeOff {
		spec.Reason = "disabled"
		return spec, nil
	}
	if opts.Mode == "" {
		opts.Mode = PromptModeAuto
	}
	if opts.Mode == PromptModeAuto && alreadySpecific(opts.RawPrompt) {
		spec.Reason = "already_specific"
		return spec, nil
	}
	if reg == nil {
		spec.Reason = "index_unavailable"
		return spec, nil
	}
	if opts.MaxTokens <= 0 {
		opts.MaxTokens = 1200
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 200 * time.Millisecond
	}

	// One index lookup per distinct question, however many callers ask it
	// at once. The shared work runs on a context detached from every caller,
	// bounded by its own timeout, so one caller giving up does not fail the
	// others; each caller waits only as long as its own context allows. What
	// depends on the caller's working tree (HEAD, the changed files) is not
	// part of the lookup: each caller adds its own afterwards.
	key := promptFlightKey(runID, opts)
	ch := promptFlight.DoChan(key, func() (any, error) {
		runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), opts.Timeout)
		defer cancel()
		return lookupPrompt(runCtx, asm, reg, g, runID, opts)
	})
	select {
	case r := <-ch:
		if r.Err != nil {
			return spec, r.Err
		}
		found := r.Val.(PromptSpec).clone()
		found.PolicyGuardrails = opts.PolicyGuardrails
		markStale(&found, opts)
		if found.Reason != "" {
			// The lookup fell back already.
			return found, nil
		}
		return finishPrompt(ctx, found, opts), nil
	case <-ctx.Done():
		// This caller stopped waiting; the lookup goes on for the others.
		return fallBack(ctx, spec, ctx.Err()), nil
	}
}

// clone copies the slices of a spec, so callers that shared one lookup
// cannot see each other's changes.
func (p PromptSpec) clone() PromptSpec {
	p.Symbols = append([]GroundedSymbol(nil), p.Symbols...)
	p.Tests = append([]string(nil), p.Tests...)
	p.DiffFiles = append([]string(nil), p.DiffFiles...)
	p.PolicyGuardrails = append([]string(nil), p.PolicyGuardrails...)
	p.DoNotRead = append([]string(nil), p.DoNotRead...)
	return p
}

// fallBack records why grounding could not run: the time budget ran out, or
// the index lookup itself failed. The error text is kept either way.
func fallBack(ctx context.Context, spec PromptSpec, err error) PromptSpec {
	spec.Error = err.Error()
	if ctx.Err() != nil {
		spec.Reason = "timeout_fallback"
	} else {
		spec.Reason = "index_unavailable"
	}
	return spec
}

// noteError keeps the first lookup failure; later ones are usually the same
// cause (a cancelled context, a closed database) repeated.
func (p *PromptSpec) noteError(err error) {
	if err != nil && p.Error == "" {
		p.Error = err.Error()
	}
}

// promptFlightKey names one index lookup: the run, the repository root
// whose files a candidate must still exist in, and every option the lookup
// reads. HEAD, the changed files and the guardrails are not in it: each
// caller adds its own after the lookup. Each field is length-prefixed, so no
// two different questions can spell the same key.
func promptFlightKey(runID int64, opts PromptOptions) string {
	h := sha256.New()
	field := func(v string) { _, _ = fmt.Fprintf(h, "%d:%s|", len(v), v) }
	field("ground")
	field(strconv.FormatInt(runID, 10))
	field(opts.RepoRoot)
	field(strconv.Itoa(opts.MaxTokens))
	field(opts.Timeout.String())
	field(strconv.FormatBool(opts.FastColdStart))
	field(strconv.FormatBool(opts.Semantic != nil))
	field(filepath.ToSlash(strings.TrimSpace(opts.ScopeDir)))
	field(strings.TrimSpace(opts.RawPrompt))
	field(strconv.Itoa(len(opts.Expand)))
	for _, e := range opts.Expand {
		field(e)
	}
	field(strconv.Itoa(len(opts.PolicyGuardrails)))
	for _, g := range opts.PolicyGuardrails {
		field(g)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// fastLookupMaxNames bounds the exact-name lookups of the fast path; each is
// one indexed query.
const fastLookupMaxNames = 8

// fastLookupNames are the words of the prompt to look up as definition names,
// most specific first: the code-shaped identifiers, then plain words as
// typed ("Transaction", "save"). A plain word ParseTask keeps only as a
// low-weight term is still often the exact name of a class or method. A
// lower-case action verb ("fix", "change") is not looked up; a capitalised
// one ("Handle") is, since that is how a name is written in a sentence.
func fastLookupNames(raw string, intent Intent) []string {
	var out []string
	seen := map[string]bool{}
	add := func(n string) {
		if !seen[n] && len(out) < fastLookupMaxNames {
			seen[n] = true
			out = append(out, n)
		}
	}
	for _, id := range intent.Identifiers {
		add(id)
	}
	body, _ := liftQuoted(raw)
	for _, tok := range fields(body) {
		lower := strings.ToLower(tok)
		if len([]rune(tok)) < minTermRunes || stopwords[lower] || isAllDigits(lower) {
			continue
		}
		if taskVerbs[lower] && tok == lower {
			continue
		}
		add(tok)
	}
	return out
}

// markStale says when the index was built at another commit than HEAD.
func markStale(spec *PromptSpec, opts PromptOptions) {
	if opts.HeadSHA == "" || opts.BuiltAtSHA == "" || opts.HeadSHA == opts.BuiltAtSHA {
		return
	}
	spec.IndexStale = true
	shortHead := opts.HeadSHA
	if len(shortHead) > 7 {
		shortHead = shortHead[:7]
	}
	shortBuilt := opts.BuiltAtSHA
	if len(shortBuilt) > 7 {
		shortBuilt = shortBuilt[:7]
	}
	spec.StaleWarning = fmt.Sprintf("[Index stale: built at %s, HEAD is %s]", shortBuilt, shortHead)
}

// lookupPrompt finds the prompt's candidates and tests in the index. It sets
// Reason only when it falls back; the caller finishes a spec it found.
func lookupPrompt(ctx context.Context, asm *Assembler, reg Registry, g Graph, runID int64, opts PromptOptions) (PromptSpec, error) {
	spec := PromptSpec{RawPrompt: opts.RawPrompt}
	scope := filepath.ToSlash(strings.TrimSpace(opts.ScopeDir))

	if fast, ok := reg.(fastPromptSource); ok && opts.FastColdStart {
		intent := ParseTask(opts.RawPrompt)
		seenSym := make(map[string]bool)
		for _, id := range fastLookupNames(opts.RawPrompt, intent) {
			if len(spec.Symbols) >= 5 {
				break
			}
			hits, herr := fast.FindSymbolsByName(ctx, runID, id, "", 5)
			if herr != nil {
				spec.noteError(herr)
				continue
			}
			for _, hit := range hits {
				cleanPath := sanitizePromptText(filepath.ToSlash(hit.FilePath))
				if cleanPath == "" || !underScope(cleanPath, scope) {
					continue
				}
				if opts.RepoRoot != "" {
					if _, statErr := os.Stat(filepath.Join(opts.RepoRoot, filepath.FromSlash(cleanPath))); statErr != nil {
						continue
					}
				}
				key := fmt.Sprintf("%s:%s:%d", hit.Name, cleanPath, hit.StartLine)
				if seenSym[key] {
					continue
				}
				seenSym[key] = true
				spec.Symbols = append(spec.Symbols, GroundedSymbol{
					Name:       sanitizePromptText(hit.Name),
					File:       cleanPath,
					StartLine:  hit.StartLine,
					EndLine:    hit.EndLine,
					Confidence: hit.Confidence,
				})
				if len(spec.Symbols) >= 5 {
					break
				}
			}
		}

		// Any of the task's subject words, not all of them: an implicit
		// AND over every term, verbs included, made "fix the Transaction
		// class" match no file. bm25 still ranks files holding more of the
		// words first. Action verbs say what to do, not where.
		var qParts []string
		for _, t := range intent.Terms {
			if len(qParts) >= 4 {
				break
			}
			if t.Weight <= weightVerb {
				continue
			}
			qParts = append(qParts, t.Text)
		}
		if len(qParts) > 0 {
			matches, serr := reg.SearchFiles(ctx, strings.Join(qParts, " OR "), 8)
			if serr != nil {
				spec.noteError(serr)
			} else {
				for _, m := range matches {
					cleanPath := sanitizePromptText(filepath.ToSlash(m.Path))
					if cleanPath == "" || !underScope(cleanPath, scope) {
						continue
					}
					if capability.IsTestPath(cleanPath) {
						if len(spec.Tests) < 5 {
							spec.Tests = append(spec.Tests, cleanPath)
						}
						continue
					}
					if len(spec.Symbols) < 5 {
						key := fmt.Sprintf("%s:%s:%d", filepath.Base(cleanPath), cleanPath, 1)
						if !seenSym[key] {
							seenSym[key] = true
							spec.Symbols = append(spec.Symbols, GroundedSymbol{
								Name:       filepath.Base(cleanPath),
								File:       cleanPath,
								StartLine:  1,
								Confidence: "low",
							})
						}
					}
				}
			}
		}
		groundExpansion(ctx, reg, &spec, opts, scope, seenSym)
		if ctx.Err() != nil && len(spec.Symbols) == 0 && len(spec.Tests) == 0 {
			spec.Reason = "timeout_fallback"
			return spec, nil
		}
	} else {
		if asm == nil {
			asm = NewAssembler()
		}

		pack, err := asm.Assemble(ctx, reg, g, runID, Request{
			Task:     opts.RawPrompt,
			Semantic: opts.Semantic,
			Expand:   opts.Expand,
			Budget: Budget{
				MaxTokensEstimate: opts.MaxTokens,
				MaxFiles:          10,
			},
		})
		if err != nil {
			// Grounding fails open: the caller still gets the raw prompt,
			// with the reason and the error text, never a blocked prompt.
			return fallBack(ctx, spec, err), nil
		}

		for _, it := range pack.Items {
			cleanPath := sanitizePromptText(filepath.ToSlash(it.Path))
			if cleanPath == "" {
				continue
			}
			if !underScope(cleanPath, scope) {
				continue
			}
			if opts.RepoRoot != "" {
				if _, statErr := os.Stat(filepath.Join(opts.RepoRoot, filepath.FromSlash(cleanPath))); statErr != nil {
					continue
				}
			}
			cleanName := sanitizePromptText(it.Name)
			if it.Kind == "test" {
				if len(spec.Tests) < 5 {
					spec.Tests = append(spec.Tests, cleanPath)
				}
				continue
			}
			if len(spec.Symbols) < 5 {
				conf := it.Confidence
				if conf == "" && it.DiscoveryMode == "" {
					conf = "low"
				}
				spec.Symbols = append(spec.Symbols, GroundedSymbol{
					Name:          cleanName,
					File:          cleanPath,
					StartLine:     it.Line,
					Confidence:    conf,
					DiscoveryMode: it.DiscoveryMode,
				})
			}
		}
	}

	return spec, nil
}

// finishPrompt adds what the caller's working tree says to a spec the
// lookup found, and lays out the grounded block.
func finishPrompt(ctx context.Context, spec PromptSpec, opts PromptOptions) PromptSpec {
	if opts.IncludeDiff && opts.Changes != nil {
		files, note := opts.Changes(ctx)
		for _, df := range files {
			clean := sanitizePromptText(filepath.ToSlash(df))
			if clean == "" {
				continue
			}
			if opts.RepoRoot != "" {
				if _, statErr := os.Stat(filepath.Join(opts.RepoRoot, filepath.FromSlash(clean))); statErr != nil {
					continue
				}
			}
			if len(spec.DiffFiles) < 8 {
				spec.DiffFiles = append(spec.DiffFiles, clean)
			}
		}
		if len(spec.DiffFiles) > 0 {
			spec.DiffNote = sanitizePromptText(note)
		}
	}

	markDoNotRead(&spec, opts.RepoRoot)

	if len(spec.Symbols) == 0 && len(spec.Tests) == 0 && len(spec.DiffFiles) == 0 && !spec.IndexStale {
		spec.Reason = "no_matches"
		return spec
	}

	grounded, prefixSHA := formatGroundedBlock(spec, opts.MaxTokens)
	spec.Grounded = true
	spec.Reason = "grounded"
	spec.GroundedPrompt = grounded
	spec.CachePrefixSHA256 = prefixSHA
	spec.EstimatedTokens = (len(grounded) + 3) / 4
	return spec
}

// promptDoNotReadLimit bounds the do_not_read lines a grounded prompt carries.
const promptDoNotReadLimit = 5

// markDoNotRead classifies every file the grounding names. A candidate or
// test in a generated, vendored, lock or oversized file is taken out of the
// lists and named under do_not_read instead: pointing an agent at a file and
// telling it not to read that file would be two answers. Changed files stay
// listed, since the person changed them.
func markDoNotRead(spec *PromptSpec, root string) {
	seen := map[string]bool{}
	var infos []slice.FileInfo
	add := func(p string) {
		if seen[p] {
			return
		}
		seen[p] = true
		fi := slice.FileInfo{Path: p}
		if root != "" {
			if head, size, err := security.ReadHeadContained(root, p, 512); err == nil {
				fi.Head, fi.Size = head, size
			}
		}
		infos = append(infos, fi)
	}
	for _, s := range spec.Symbols {
		add(s.File)
	}
	for _, t := range spec.Tests {
		add(t)
	}
	for _, d := range spec.DiffFiles {
		add(d)
	}
	neg, total := slice.DoNotRead(infos, 0)
	if total == 0 {
		return
	}
	bad := make(map[string]bool, len(neg))
	for _, c := range neg {
		bad[c.FilePath] = true
		if len(spec.DoNotRead) < promptDoNotReadLimit {
			spec.DoNotRead = append(spec.DoNotRead, c.String())
		}
	}
	keptSyms := spec.Symbols[:0]
	for _, s := range spec.Symbols {
		if !bad[s.File] {
			keptSyms = append(keptSyms, s)
		}
	}
	spec.Symbols = keptSyms
	keptTests := spec.Tests[:0]
	for _, t := range spec.Tests {
		if !bad[t] {
			keptTests = append(keptTests, t)
		}
	}
	spec.Tests = keptTests
}

// promptGuardrail is the rule every grounded prompt carries.
const promptGuardrail = "Inspect named targets via outline/explore before full-repo grep."

// formatGroundedBlock lays the grounding out stable tiers first (see
// slice.PackCacheAligned) and fits it within maxTokens*4 bytes, dropping the
// lowest-priority lines first: policy guardrails, then the outline rule, then
// changed files, tests and candidates, each from its lowest-ranked end. The
// do_not_read lines and the stale banner are never dropped. It returns the
// block and the SHA-256 of its stable prefix.
func formatGroundedBlock(spec PromptSpec, maxTokens int) (string, string) {
	const open, closing = "<graphlume_context readonly=\"true\">\n", "</graphlume_context>"
	maxBytes := maxTokens * 4
	n := struct{ policy, rule, diff, tests, syms int }{
		len(spec.PolicyGuardrails), 1, len(spec.DiffFiles), len(spec.Tests), len(spec.Symbols),
	}
	for {
		in := slice.CachePackInput{DoNotRead: spec.DoNotRead}
		if n.rule > 0 {
			in.Rules = append(in.Rules, promptGuardrail)
		}
		for _, pg := range spec.PolicyGuardrails[:n.policy] {
			if clean := sanitizePromptText(pg); clean != "" {
				in.Rules = append(in.Rules, "policy: "+clean)
			}
		}
		for _, s := range spec.Symbols[:n.syms] {
			in.Structure = append(in.Structure, groundedCandidateLine(s))
		}
		for _, t := range spec.Tests[:n.tests] {
			in.Structure = append(in.Structure, "test: "+t)
		}
		if spec.StaleWarning != "" {
			in.Volatile = append(in.Volatile, spec.StaleWarning)
		}
		if spec.DiffNote != "" && n.diff > 0 {
			in.Volatile = append(in.Volatile, spec.DiffNote)
		}
		for _, d := range spec.DiffFiles[:n.diff] {
			in.Volatile = append(in.Volatile, "uncommitted: "+d)
		}
		out := slice.PackCacheAligned(in)
		text := open + out.FullText + closing
		if len(text) <= maxBytes {
			return text, out.PrefixSHA256
		}
		switch {
		case n.policy > 0:
			n.policy--
		case n.rule > 0:
			n.rule--
		case n.diff > 0:
			n.diff--
		case n.tests > 0:
			n.tests--
		case n.syms > 0:
			n.syms--
		default:
			// Only the never-dropped lines are left: over budget, but
			// complete about what it cannot drop.
			return text, out.PrefixSHA256
		}
	}
}

// groundedCandidateLine is one symbol of the grounding's structure section:
// its confidence, or for a symbol only semantic search found, its discovery
// mode instead.
func groundedCandidateLine(s GroundedSymbol) string {
	tag := "confidence=" + s.Confidence
	if s.Confidence == "" && s.DiscoveryMode != "" {
		tag = "discovery_mode=" + s.DiscoveryMode
	}
	return fmt.Sprintf("candidate: %s (%s:%d, %s)", s.Name, s.File, s.StartLine, tag)
}
