package answercache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
)

// Package answercache keeps the answers a local page asks of one index.
//
// Most of what the portal shows is the same few questions asked of one index:
// the shell asks `overview` on every page load, the health screens ask their
// checks every time they are opened, and a person going back and forth between
// screens asks each of them again. Every one of those answers is a function of the index,
// the commit at HEAD and the arguments, and on a large index several of them
// take a second or more to compute. So they are computed once per index
// revision and kept, and the screens are answered from memory.
//
// Correctness rests on the revision: a string that changes whenever anything
// an answer is drawn from may have changed (see Options.Revision). Every call
// reads it first; when it differs from the one the cache was filled under, the
// cache is emptied before the call is answered. An answer is never served
// under a revision other than the one it was computed under.
//
// Security. A cached answer is served without asking the API again, so the
// cache must sit behind every check that decides who may ask. The UI hub
// guards the whole route (host, origin, token) before a request reaches it, and
// the API it wraps has no per-caller authorisation (a loopback, single-person
// server). The cache must never wrap an API that authorises per caller
// (tokens, roles, as `serve --http` does). As a second line, a request that carries any credential
// (credentialHeaders) is never answered from, or stored in, the cache, and
// every entry, warm-up ones included, is keyed under the one anonymous
// identity, so no answer can cross from one caller identity to another.
//
// Only tools that read the index and the history are kept (cacheableTools);
// a tool whose answer depends on the working tree, the session or the clock is
// always forwarded. A tool's own error (is_error) is never kept, so a failure
// is asked again next time.

// APIPrefix is where the tool API is mounted.
const APIPrefix = "/api/v1"

// RevisionHeader carries the revision an answer was computed under, so the
// page can tell when what it remembers is out of date.
const RevisionHeader = "X-Graphlume-Revision"

// CacheHeader says how a tool call was answered: "hit", "miss" or "bypass"
// (not cacheable, or no revision is known).
const CacheHeader = "X-Graphlume-Cache"

// credentialHeaders mark a request made as someone: it bypasses the cache.
var credentialHeaders = []string{"Authorization", "Proxy-Authorization", "Cookie", "X-Api-Key", "X-Auth-Token"}

// anonymous is the identity every cache entry belongs to; see the package
// security note. A cache that ever keyed by caller would put the caller here.
const anonymous = "anon"

// hasCredential reports whether r carries any credential.
func hasCredential(r *http.Request) bool {
	for _, h := range credentialHeaders {
		if r.Header.Get(h) != "" {
			return true
		}
	}
	_, _, basic := r.BasicAuth()
	return basic || r.URL.User != nil
}

// cacheableTools are the tools whose answer is a function of the index
// revision, HEAD and the arguments alone.
var cacheableTools = map[string]bool{
	"overview": true, "coverage": true, "blindspots": true, "hotspots": true, "deadcode": true,
	"structure": true, "folders": true, "endpoints": true, "tables": true, "events": true, "config": true,
	"graph": true, "tour": true, "adr": true, "definition": true, "outline": true, "owners": true,
	"explore": true, "callees": true,
	"busfactor": true, "knowledge": true, "communities": true, "arch": true, "policy": true,
	"lessons": true, "sbom": true, "licenses": true, "deps": true, "vulns": true, "references": true,
	"callers": true, "tests": true, "impact": true, "missed": true,
}

// briefTools are read-only tools whose answer depends on the machine, not the
// index (hooks, registrations), so no revision says when it changed. The page
// asks one in every header and on several screens at once; its answer is kept
// for briefTTL, which is as stale as the page's own header may be.
var briefTools = map[string]bool{"upkeep": true}

const briefTTL = 20 * time.Second

type briefAnswer struct {
	ans *cachedAnswer
	at  time.Time
}

// briefCall is one brief answer being computed; done closes when ans is set.
type briefCall struct {
	done chan struct{}
	ans  *cachedAnswer
}

const (
	maxCacheEntries = 512
	maxCacheBytes   = 48 << 20
	// maxEntryBytes keeps one huge answer from evicting everything else.
	maxEntryBytes = 8 << 20
	// maxRemembered bounds the calls re-asked after the revision changes.
	maxRemembered = 96
	// maxBodyBytes mirrors the API's own limit on arguments.
	maxBodyBytes = 1 << 20
	// computeTimeout bounds one answer computed for the cache, which runs on
	// after the person who asked has left the screen.
	computeTimeout = 2 * time.Minute
)

type cachedAnswer struct {
	status int
	ctype  string
	body   []byte
	used   time.Time
}

type flight struct {
	done chan struct{}
	ans  *cachedAnswer
}

type answerCache struct {
	api      http.Handler
	revision func(context.Context) string
	// base bounds every answer computed for the cache: when it ends (the
	// server behind api is closing), no new computation outlives it.
	base context.Context
	// seeds are the calls the warm-up asks.
	seeds []warmCall

	mu      sync.Mutex
	rev     string
	entries map[string]*cachedAnswer
	bytes   int
	flights map[string]*flight
	brief   map[string]briefAnswer // answers kept for a few seconds, by tool and arguments
	// briefFlight is the brief answer being computed, by key: callers that
	// miss while it runs wait for it instead of asking the tool again.
	briefFlight map[string]*briefCall
	recent      []warmCall             // most recent first, distinct
	askedAt     map[warmCall]time.Time // when a person last asked each remembered call
	rewarm      bool
	warmBusy    bool
	// bg counts the goroutines the cache started: the warm-up and revision
	// watcher, and each answer computed in the background. closing, once set
	// by Wait, makes the cache start no more of them.
	bg      sync.WaitGroup
	closing bool

	// quiet is how long the revision must stay unchanged before the cache is
	// warmed again; recentWindow is how recently a call must have been asked
	// to be asked again; idleAfter is how long without any tool call makes the
	// runtime idle, which is not warmed at all.
	quiet, recentWindow, idleAfter time.Duration
	changedAt, lastActive          time.Time
}

const (
	// rewarmQuiet keeps an agent's burst of edits from re-asking everything
	// after each one: the warm-up waits for the revision to settle.
	rewarmQuiet = 30 * time.Second
	// rewarmRecent limits the re-asked calls to those a person made lately.
	rewarmRecent = 10 * time.Minute
	// rewarmIdle leaves a runtime nobody is looking at alone.
	rewarmIdle = 5 * time.Minute
)

// warmCall is one tool call the warm-up asks.
type warmCall struct {
	Tool string
	Args string // canonical JSON
}

func newAnswerCache(api http.Handler, revision func(context.Context) string) *answerCache {
	return &answerCache{
		api: api, revision: revision, base: context.Background(),
		entries: map[string]*cachedAnswer{}, flights: map[string]*flight{},
		askedAt: map[warmCall]time.Time{},
		quiet:   rewarmQuiet, recentWindow: rewarmRecent, idleAfter: rewarmIdle,
		lastActive: time.Now(),
	}
}

// Cached wraps a tool API with the answer cache, for a server that serves its
// own page and routes (the UI hub mounts one per project). Tool calls are
// answered from the cache; every other path goes to api unchanged.
// The same rule applies: api must not authorise per caller. life bounds the
// warm-up, the revision watcher and every answer computed for the cache; end
// it, and Wait for the handler, before closing what api reads. opening is what the server's own page asks
// when it opens, as {tool, JSON arguments}: the warm-up asks those. A nil revision returns api as it is.
func Cached(life context.Context, api http.Handler, revision func(context.Context) string, before func(context.Context), opening [][2]string) http.Handler {
	if revision == nil {
		return api
	}
	c := newAnswerCache(api, revision)
	c.base = life
	c.seeds = make([]warmCall, 0, len(opening))
	for _, o := range opening {
		c.seeds = append(c.seeds, warmCall{Tool: o[0], Args: o[1]})
	}
	c.startWarm(life, before, nil)
	return c
}

// Wait returns once every goroutine Cached started for h has ended: the
// warm-up, the revision watcher and the answers computed in the background,
// each of which calls the API and so reads the index. End the life given to
// Cached first, then Wait, then close what the API reads: an answer still
// being computed after its server closed would open the index again, after
// the caller believed it was done with it. A handler Cached did not wrap
// (a nil revision) has nothing to wait for.
func Wait(h http.Handler) {
	if c, ok := h.(*answerCache); ok {
		c.mu.Lock()
		c.closing = true
		c.mu.Unlock()
		c.bg.Wait()
	}
}

// canonicalArgs re-encodes a JSON object with sorted keys, so two calls that
// differ only in key order or spacing share one entry. ok is false for a body
// that is not a JSON object; the API answers that itself.
func canonicalArgs(body []byte) (string, bool) {
	if len(bytes.TrimSpace(body)) == 0 {
		return "{}", true
	}
	var v map[string]any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil || v == nil {
		return "", false
	}
	if dec.More() {
		return "", false
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false) // a query with < or > keeps one spelling
	if err := enc.Encode(v); err != nil {
		return "", false
	}
	return strings.TrimSuffix(out.String(), "\n"), true
}

// currentRevision reads the revision and empties the cache when it moved.
func (c *answerCache) currentRevision(ctx context.Context) string {
	rev := c.revision(ctx)
	if rev == "" {
		return ""
	}
	c.mu.Lock()
	if rev != c.rev {
		changed := c.rev != ""
		c.rev = rev
		c.entries = map[string]*cachedAnswer{}
		c.bytes = 0
		c.flights = map[string]*flight{}
		if changed {
			c.rewarm = true
			c.changedAt = time.Now()
		}
	}
	c.mu.Unlock()
	return rev
}

// ServeHTTP answers a tool call from the cache when it can.
func (c *answerCache) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name, isCall := strings.CutPrefix(r.URL.Path, APIPrefix+"/tools/")
	if isCall {
		c.mu.Lock()
		c.lastActive = time.Now()
		c.mu.Unlock()
	}
	if isCall && r.Method == http.MethodPost && briefTools[name] && !hasCredential(r) {
		c.serveBrief(w, r, name)
		return
	}
	if !isCall || r.Method != http.MethodPost || !cacheableTools[name] || hasCredential(r) {
		w.Header().Set(CacheHeader, "bypass")
		c.api.ServeHTTP(w, r)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes+1))
	if err != nil || len(body) > maxBodyBytes {
		w.Header().Set(CacheHeader, "bypass")
		r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), r.Body))
		c.api.ServeHTTP(w, r)
		return
	}
	args, ok := canonicalArgs(body)
	rev := ""
	if ok {
		rev = c.currentRevision(r.Context())
	}
	if !ok || rev == "" {
		w.Header().Set(CacheHeader, "bypass")
		r.Body = io.NopCloser(bytes.NewReader(body))
		c.api.ServeHTTP(w, r)
		return
	}
	call := warmCall{Tool: name, Args: args}
	c.remember(call)
	fresh := strings.Contains(strings.ToLower(r.Header.Get("Cache-Control")), "no-cache")
	ans, how := c.answer(r.Context(), rev, call, r.Host, fresh)
	if ans == nil {
		// The request was cancelled while waiting; nobody reads this.
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	h := w.Header()
	if ans.ctype != "" {
		h.Set("Content-Type", ans.ctype)
	}
	h.Set(CacheHeader, how)
	h.Set(RevisionHeader, revisionToken(rev))
	w.WriteHeader(ans.status)
	_, _ = w.Write(ans.body)
}

// serveBrief answers a briefTools call from the last answer when it is
// younger than briefTTL, and otherwise asks api and keeps what it says. A
// tool's own error is never kept.
func (c *answerCache) serveBrief(w http.ResponseWriter, r *http.Request, name string) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes+1))
	args, ok := canonicalArgs(body)
	if err != nil || len(body) > maxBodyBytes || !ok {
		w.Header().Set(CacheHeader, "bypass")
		r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), r.Body))
		c.api.ServeHTTP(w, r)
		return
	}
	key := name + "\x00" + args
	c.mu.Lock()
	b, have := c.brief[key]
	c.mu.Unlock()
	how := "hit"
	ans := b.ans
	if noCache := strings.Contains(strings.ToLower(r.Header.Get("Cache-Control")), "no-cache"); noCache {
		how = "miss"
		ans = c.computeBrief(r.Context(), key, warmCall{Tool: name, Args: args}, r.Host)
	} else if !have || time.Since(b.at) > briefTTL {
		// Every page asks it in its header, so many miss at once when it
		// expires: one computation answers them all.
		how = "miss"
		c.mu.Lock()
		f, running := c.briefFlight[key]
		if !running {
			f = &briefCall{done: make(chan struct{})}
			if c.briefFlight == nil {
				c.briefFlight = map[string]*briefCall{}
			}
			c.briefFlight[key] = f
		}
		c.mu.Unlock()
		if !running {
			// Not tied to the request that started it: the others wait on it.
			ctx := c.base
			if ctx == nil {
				ctx = context.WithoutCancel(r.Context())
			}
			f.ans = c.computeBrief(ctx, key, warmCall{Tool: name, Args: args}, r.Host)
			c.mu.Lock()
			delete(c.briefFlight, key)
			c.mu.Unlock()
			close(f.done)
		}
		select {
		case <-f.done:
			ans = f.ans
		case <-r.Context().Done():
			return
		}
	}
	h := w.Header()
	if ans.ctype != "" {
		h.Set("Content-Type", ans.ctype)
	}
	h.Set(CacheHeader, how)
	w.WriteHeader(ans.status)
	_, _ = w.Write(ans.body)
}

// computeBrief asks api for a brief answer and keeps it when it may be kept.
func (c *answerCache) computeBrief(ctx context.Context, key string, call warmCall, host string) *cachedAnswer {
	ans := c.compute(ctx, call, host)
	if keepable(ans) {
		c.mu.Lock()
		if c.brief == nil {
			c.brief = map[string]briefAnswer{}
		}
		c.brief[key] = briefAnswer{ans: ans, at: time.Now()}
		c.mu.Unlock()
	}
	return ans
}

// answer returns the cached answer to call, or computes it once however many
// ask at the same time. The computation is not tied to the request that
// started it: a person who leaves the screen does not throw away an answer
// the next visit needs. It returns nil only when ctx ends first.
func (c *answerCache) answer(ctx context.Context, rev string, call warmCall, host string, fresh bool) (*cachedAnswer, string) {
	key := anonymous + "\x00" + call.Tool + "\x00" + call.Args
	c.mu.Lock()
	if c.closing {
		// Wait has begun: nothing more runs in the background.
		c.mu.Unlock()
		return c.compute(ctx, call, host), "bypass"
	}
	if rev != c.rev {
		// The revision moved between reading it and getting here; answer
		// this call without the cache rather than mix revisions.
		c.mu.Unlock()
		return c.compute(ctx, call, host), "bypass"
	}
	if e, ok := c.entries[key]; ok && !fresh {
		e.used = time.Now()
		c.mu.Unlock()
		return e, "hit"
	}
	f, ok := c.flights[key]
	if !ok {
		f = &flight{done: make(chan struct{})}
		c.flights[key] = f
		// Not the request's context: the flight is shared by every request
		// waiting on this key, and the first one hanging up must not cancel
		// the answer the others are waiting for. fill bounds itself with
		// computeTimeout.
		c.bg.Add(1)
		go func() { //nolint:gosec // G118: the flight is shared by every waiter, so it must not die with the first request's context; fill bounds itself with computeTimeout
			defer c.bg.Done()
			c.fill(rev, key, call, host, f)
		}()
	}
	c.mu.Unlock()
	select {
	case <-f.done:
		return f.ans, "miss"
	case <-ctx.Done():
		return nil, "miss"
	}
}

// fill computes one answer and keeps it when the tool did not report an error
// and the revision has not moved meanwhile.
func (c *answerCache) fill(rev, key string, call warmCall, host string, f *flight) {
	ctx, cancel := context.WithTimeout(c.base, computeTimeout)
	defer cancel()
	ans := c.compute(ctx, call, host)
	f.ans = ans
	c.mu.Lock()
	if c.flights[key] == f {
		delete(c.flights, key)
	}
	if rev == c.rev && keepable(ans) {
		if old, ok := c.entries[key]; ok {
			c.bytes -= len(old.body)
		}
		c.entries[key] = ans
		c.bytes += len(ans.body)
		c.evictLocked()
	}
	c.mu.Unlock()
	close(f.done)
}

// compute asks the API, in process.
func (c *answerCache) compute(ctx context.Context, call warmCall, host string) *cachedAnswer {
	req := httptest.NewRequest(http.MethodPost, APIPrefix+"/tools/"+call.Tool, strings.NewReader(call.Args)).WithContext(ctx)
	req.Host = host
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c.api.ServeHTTP(rec, req)
	return &cachedAnswer{
		status: rec.Code, ctype: rec.Header().Get("Content-Type"),
		body: rec.Body.Bytes(), used: time.Now(),
	}
}

// keepable: a whole 200 answer that is not the tool's own error.
func keepable(a *cachedAnswer) bool {
	if a == nil || a.status != http.StatusOK || len(a.body) > maxEntryBytes {
		return false
	}
	var head struct {
		IsError bool `json:"is_error"`
	}
	if json.Unmarshal(a.body, &head) != nil {
		return false
	}
	return !head.IsError
}

// evictLocked drops the least recently used answers until the cache is within
// its bounds.
func (c *answerCache) evictLocked() {
	for len(c.entries) > maxCacheEntries || c.bytes > maxCacheBytes {
		var oldKey string
		var oldest time.Time
		for k, e := range c.entries {
			if oldKey == "" || e.used.Before(oldest) {
				oldKey, oldest = k, e.used
			}
		}
		if oldKey == "" {
			return
		}
		c.bytes -= len(c.entries[oldKey].body)
		delete(c.entries, oldKey)
	}
}

// remember keeps the calls people made, newest first, so a change of revision
// can ask them again before anyone opens the screen.
func (c *answerCache) remember(call warmCall) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.askedAt == nil {
		c.askedAt = map[warmCall]time.Time{}
	}
	c.askedAt[call] = time.Now()
	for i, k := range c.recent {
		if k == call {
			if i == 0 {
				return
			}
			copy(c.recent[1:i+1], c.recent[:i])
			c.recent[0] = call
			return
		}
	}
	c.recent = append(c.recent, warmCall{})
	copy(c.recent[1:], c.recent)
	c.recent[0] = call
	if len(c.recent) > maxRemembered {
		delete(c.askedAt, c.recent[maxRemembered])
		c.recent = c.recent[:maxRemembered]
	}
}

// rewarmCallsLocked is what to ask after a revision change: the seed calls and
// the calls a person made within recentWindow, without repeats.
func (c *answerCache) rewarmCallsLocked(now time.Time) []warmCall {
	seen := map[warmCall]bool{}
	var calls []warmCall
	for _, s := range c.seeds {
		if args, ok := canonicalArgs([]byte(s.Args)); ok && cacheableTools[s.Tool] {
			k := warmCall{Tool: s.Tool, Args: args}
			if !seen[k] {
				seen[k] = true
				calls = append(calls, k)
			}
		}
	}
	for _, k := range c.recent {
		if !seen[k] && now.Sub(c.askedAt[k]) <= c.recentWindow {
			seen[k] = true
			calls = append(calls, k)
		}
	}
	return calls
}

// warm asks calls in the background, a few at a time, so that the first visit
// to each screen is answered from memory. It never delays a person's own
// request by more than the work it shares with it: a call a person makes
// while it runs joins the same computation.
func (c *answerCache) warm(ctx context.Context, calls []warmCall, workers int) {
	ch := make(chan warmCall)
	var wg sync.WaitGroup
	for range max(workers, 1) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for call := range ch {
				rev := c.currentRevision(ctx)
				if rev == "" {
					continue
				}
				_, _ = c.answer(ctx, rev, call, "127.0.0.1", false)
			}
		}()
	}
	for _, call := range calls {
		select {
		case ch <- call:
		case <-ctx.Done():
			close(ch)
			wg.Wait()
			return
		}
	}
	close(ch)
	wg.Wait()
}

// watch re-asks the remembered calls after the revision moves, so a screen
// opened after a re-index is as quick as before it. It polls the revision,
// which is cheap, every interval until ctx ends.
func (c *answerCache) watch(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		c.currentRevision(ctx)
		c.mu.Lock()
		now := time.Now()
		again := c.rewarm && !c.warmBusy
		var calls []warmCall
		if again && now.Sub(c.lastActive) > c.idleAfter {
			// Nobody is using this runtime: leave it cold; the next visit
			// computes what it needs.
			c.rewarm, again = false, false
		}
		if again && now.Sub(c.changedAt) < c.quiet {
			again = false // still changing; wait for it to settle
		}
		if again {
			c.rewarm = false
			c.warmBusy = true
			calls = c.rewarmCallsLocked(now)
		}
		c.mu.Unlock()
		if again {
			c.warm(ctx, calls, 2)
			c.mu.Lock()
			c.warmBusy = false
			c.mu.Unlock()
		}
	}
}

// revisionToken is the revision as the page sees it: short and opaque.
func revisionToken(rev string) string {
	sum := sha256.Sum256([]byte(rev))
	return hex.EncodeToString(sum[:8])
}
