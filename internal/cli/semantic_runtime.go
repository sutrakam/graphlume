package cli

import (
	stdctx "context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	devctx "github.com/satyendrakumarsingh/graphlume/internal/context"
	"github.com/satyendrakumarsingh/graphlume/internal/phasetrace"
	"github.com/satyendrakumarsingh/graphlume/internal/pipeline"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic"
	"github.com/satyendrakumarsingh/graphlume/internal/semantic/fetch"
)

// semanticRuntime is the consented semantic model for one process, loaded
// at most once.
//
// It never touches the network: the model is read with fetch.Open, which
// reads the cache only. It FAILS OPEN: with no consent it is silently off;
// with consent but a missing, corrupt or mismatched model it is off with
// exactly one diagnostic for the life of the process, and every command
// carries on with lexical results. Nothing here can make `index`, `resolve`,
// `watch` or `serve` fail.
type semanticRuntime struct {
	consent  config.SemanticConsent
	cacheDir string
	// restrictions can refuse the model the consent names
	// (allowed_model_sha256), even one already in the cache.
	restrictions security.Restrictions
	lookup       func(id string) (semantic.Pin, bool)
	warn         func(msg string)

	once  sync.Once
	model *semantic.Model
	pin   semantic.Pin
	diag  string

	warnOnce sync.Once

	// deferred: this command's index passes publish without vectors, and
	// the embedding job writes them after (init). The model still loads,
	// for the job and for search.
	deferred bool
	// jobPath is the embedding job's progress file, which a full pass
	// closes once it has written every vector.
	jobPath string
	// models, when set, is the shared server's one copy of each model,
	// which every repository's runtime reads instead of decoding its own.
	models *semanticModels
}

// semanticModels holds one decoded copy of each semantic model for a
// process that serves many repositories (`serve --shared`). The consent is
// the user's, so every repository names the same pinned file; decoding it
// once per repository multiplied the largest allocation a server makes by
// the number of repositories it holds. Only a successful load is kept, so a
// model fetched after a failure is picked up by the next repository opened.
// Each runtime still checks its own repository's restrictions before it
// asks for the model.
type semanticModels struct {
	mu     sync.Mutex
	loaded map[string]*semantic.Model
}

func newSemanticModels() *semanticModels {
	return &semanticModels{loaded: map[string]*semantic.Model{}}
}

func (c *semanticModels) open(consent config.SemanticConsent, pin semantic.Pin, cacheDir string) (*semantic.Model, string, error) {
	key := pin.SHA256 + "\x00" + cacheDir
	c.mu.Lock()
	defer c.mu.Unlock()
	if m, ok := c.loaded[key]; ok {
		return m, "", nil
	}
	m, path, err := fetch.Open(consent, pin, cacheDir)
	if err == nil {
		c.loaded[key] = m
	}
	return m, path, err
}

// The models this build knows, as seams: tests pin a tiny committed model
// instead of the real asset, so the whole consent and download path runs
// against httptest with no multi-megabyte file.
var (
	lookupSemanticPin   = semantic.LookupPin
	semanticDefaultName = semantic.DefaultModelID
)

func newSemanticRuntime(consent config.SemanticConsent, cacheDir string, warn func(string)) *semanticRuntime {
	if warn == nil {
		warn = func(string) {}
	}
	return &semanticRuntime{consent: consent, cacheDir: cacheDir, lookup: lookupSemanticPin, warn: warn}
}

// semanticRuntime returns this command's runtime, built on first use from
// the user config's consent.
func (g *Global) semanticRuntime() *semanticRuntime {
	g.semOnce.Do(func() {
		log := g.Log()
		g.sem = newSemanticRuntime(g.cfg.Semantic, "", func(msg string) {
			log.Warn(msg)
		})
		g.sem.restrictions = g.cfg.Restrictions
		g.sem.deferred = g.embedDeferred
		g.sem.models = g.semModels
		if g.cfg.RepoRoot != "" {
			g.sem.jobPath = embedJobPath(g.DBPath())
		}
	})
	return g.sem
}

// useSemanticConsent replaces this command's consent and drops the runtime
// built from the old one, so the next use loads the model the new consent
// names. `init` and `semantic enable` call it after they record consent, so
// the index pass that follows in the same process embeds.
func (g *Global) useSemanticConsent(c config.SemanticConsent) {
	g.cfg.Semantic = c
	g.semOnce = sync.Once{}
	g.sem = nil
}

// Model returns the loaded model and its pin, or nil when semantic search is
// off for this process. The first failure is reported once through warn.
func (s *semanticRuntime) Model() (*semantic.Model, semantic.Pin) {
	if s == nil {
		return nil, semantic.Pin{}
	}
	s.once.Do(s.load)
	if s.model == nil && s.diag != "" {
		s.warnOnce.Do(func() { s.warn(s.diag) })
	}
	return s.model, s.pin
}

func (s *semanticRuntime) load() {
	if !s.consent.Enabled {
		return // never opted in: off, and nothing to say
	}
	if p := s.consent.CapProblem(); p != "" {
		s.diag = "semantic search is off: " + p + "; results are lexical only"
		return
	}
	id := strings.TrimSpace(s.consent.Model)
	if id == "" {
		id = semantic.DefaultModelID
	}
	pin, ok := s.lookup(id)
	if !ok {
		s.diag = fmt.Sprintf("semantic search is off: this build does not know the model %q your user config names; "+
			"results are lexical only (run `graphlume semantic enable`)", id)
		return
	}
	if err := fetch.Permitted(s.restrictions, pin); err != nil {
		s.diag = fmt.Sprintf("semantic search is off: %v; results are lexical only", err)
		return
	}
	// One read: the bytes checked against the pin are the bytes decoded, so
	// the file cannot be replaced between a check and a load.
	open := fetch.Open
	if s.models != nil {
		open = s.models.open
	}
	m, path, err := open(s.consent, pin, s.cacheDir)
	switch {
	case err == nil:
	case errors.Is(err, fetch.ErrNotConsented), errors.Is(err, fetch.ErrNotCached), errors.Is(err, fetch.ErrModelMismatch):
		s.diag = fmt.Sprintf("semantic search is off: %v; results are lexical only", err)
		return
	default:
		s.diag = fmt.Sprintf("semantic search is off: the cached model %s cannot be read (%v); results are lexical only "+
			"(run `graphlume semantic enable` to fetch it again)", path, err)
		return
	}
	s.model, s.pin = m, pin
}

// packSemantic is the searcher a context pack or prompt grounding seeds
// from: nil unless semantic search is on and the pack use is opted into,
// by the user config's semantic.experimental_context or, for one command,
// by --experimental-semantic. The recall gate (plan §8) failed for the
// context pack, so by default the pack stays lexical even with semantic
// search on; the search tool's hybrid mode, which passed, does not depend
// on this.
func (g *Global) packSemantic(reg *registry.Registry, experimental bool) devctx.SemanticSearcher {
	if !experimental && !g.cfg.Semantic.ExperimentalContext {
		return nil
	}
	return g.semanticRuntime().searcher(reg)
}

// searcher returns semantic search over reg's stored vectors with the
// loaded model, or nil (an untyped nil, so callers can test it) when
// semantic search is off for this process.
//
// The model is not decoded here: a server builds this at its handshake, and
// decoding a model costs time and memory a session that never searches by
// meaning should not pay. Only a cheap check runs (the model is known,
// permitted, and built in or cached at its pinned size); when it fails the
// searcher is nil, so search stays lexical by default and packs carry no
// semantic note, as with semantic search off, and the one diagnostic is
// warned now. The searcher loads the model on its first query, and a model
// that still cannot load (its bytes not the pinned hash) answers with
// devctx.ErrSemanticUnavailable, which every caller turns into the lexical
// result.
func (s *semanticRuntime) searcher(reg *registry.Registry) devctx.SemanticSearcher {
	if s == nil || reg == nil || !s.consent.Enabled || s.consent.CapProblem() != "" {
		return nil
	}
	if !s.present() {
		s.Model() // fails at once, without reading the model, and warns why
		return nil
	}
	return &lazySearcher{rt: s, reg: reg}
}

// present is the searcher's cheap check that the consented model can load:
// it is known to this build, permitted, and built in or cached at its pinned
// size. The model's bytes are not read.
func (s *semanticRuntime) present() bool {
	id := strings.TrimSpace(s.consent.Model)
	if id == "" {
		id = semantic.DefaultModelID
	}
	pin, ok := s.lookup(id)
	if !ok || fetch.Permitted(s.restrictions, pin) != nil {
		return false
	}
	return fetch.Present(s.consent, pin, s.cacheDir)
}

// lazySearcher is a semantic searcher that loads the runtime's model on its
// first query.
type lazySearcher struct {
	rt  *semanticRuntime
	reg *registry.Registry

	once  sync.Once
	index *devctx.SemanticIndex
}

var _ devctx.TestInclusiveSearcher = (*lazySearcher)(nil)

func (l *lazySearcher) open() (*devctx.SemanticIndex, error) {
	l.once.Do(func() {
		if m, pin := l.rt.Model(); m != nil {
			l.index = devctx.NewSemanticIndex(l.reg, m, pin.SHA256)
		}
	})
	if l.index == nil {
		return nil, fmt.Errorf("%w: no model is loaded", devctx.ErrSemanticUnavailable)
	}
	return l.index, nil
}

// SemanticSearch implements devctx.SemanticSearcher.
func (l *lazySearcher) SemanticSearch(ctx stdctx.Context, runID int64, query string, k int) ([]devctx.SemanticHit, error) {
	x, err := l.open()
	if err != nil {
		return nil, err
	}
	return x.SemanticSearch(ctx, runID, query, k)
}

// IncludingTests implements devctx.TestInclusiveSearcher.
func (l *lazySearcher) IncludingTests() devctx.SemanticSearcher { return lazyWithTests{l} }

type lazyWithTests struct{ l *lazySearcher }

func (w lazyWithTests) SemanticSearch(ctx stdctx.Context, runID int64, query string, k int) ([]devctx.SemanticHit, error) {
	x, err := w.l.open()
	if err != nil {
		return nil, err
	}
	return x.IncludingTests().SemanticSearch(ctx, runID, query, k)
}

// options is EmbedRun's configuration for the loaded model, or false when
// semantic search is off for this process or its index passes defer the
// vectors to the embedding job.
func (s *semanticRuntime) options() (pipeline.EmbedOptions, bool) {
	if s != nil && s.deferred {
		return pipeline.EmbedOptions{}, false
	}
	return s.embedOptions()
}

// embedOptions is options without the deferral: the embedding job's.
func (s *semanticRuntime) embedOptions() (pipeline.EmbedOptions, bool) {
	m, pin := s.Model()
	if m == nil {
		return pipeline.EmbedOptions{}, false
	}
	return pipeline.EmbedOptions{Model: m, ModelSHA256: pin.SHA256, MaxSymbols: s.consent.MaxSymbols}, true
}

// vectors is the writer an incremental pass embeds replaced files with, in
// the transaction that writes them, or nil when semantic search is off.
func (s *semanticRuntime) vectors() registry.VectorWriter {
	o, ok := s.options()
	if !ok {
		return nil
	}
	return pipeline.VectorWriter(o)
}

// stale reports whether semantic search is on and runID's vectors are not
// complete and current for this model: not this run's, another model's, or
// fewer (or more) than the run's eligible symbols within the cap. The last
// is what a pass that could not embed leaves (the model unreadable for that
// pass, a crash or a cancel), so the next pass repairs it even when no file
// changed.
func (s *semanticRuntime) stale(ctx stdctx.Context, reg *registry.Registry, runID int64) bool {
	o, ok := s.options()
	if !ok {
		return false
	}
	current, err := pipeline.VectorsCurrent(ctx, reg, runID, o)
	return err != nil || !current
}

// embed brings runID's vectors up to date when semantic search is on. A
// failure is reported once and never returned: the index it describes is
// already correct, and lexical search does not need the vectors.
func (s *semanticRuntime) embed(ctx stdctx.Context, reg *registry.Registry, runID int64) (pipeline.EmbedStats, bool) {
	o, ok := s.options()
	if !ok {
		return pipeline.EmbedStats{}, false
	}
	end := phasetrace.Begin("semantic", "embed vectors")
	st, err := pipeline.EmbedRun(ctx, reg, runID, o)
	end()
	if err != nil {
		if ctx.Err() == nil {
			s.warn(fmt.Sprintf("semantic vectors were not updated (%v); results stay lexical until the next pass", err))
		}
		return st, false
	}
	markVectorsComplete(s.jobPath, runID, st.Kept)
	return st, true
}
