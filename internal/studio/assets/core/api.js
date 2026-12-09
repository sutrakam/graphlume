// ask(tool, args, { signal }): the only way Studio reads data. Every figure on screen is a tool answer.
//   POST /api/v1/tools/<name>  with a JSON object  ->  { tool, text, result?, is_error }
// A screen's requests are cancelled for it when the route changes, network errors get one retry, and failures
// are typed so a screen can choose the right state.
//
// Speed (see "answers" below): identical requests in flight at once share one fetch; an answer the server says it
// keeps (header X-Studio-Cache) is remembered here too, under the index revision it was computed for (header
// X-Studio-Revision), so returning to a screen is answered without a round trip to the tool. Before a remembered
// answer is used the revision is read again (GET /api/v1/studio/revision, once per navigation): after a re-index
// nothing stale is shown. Failure types:
//   ToolNotRegisteredError  (404)  -> show EmptyState "Not available on this server"
//   NetworkError                   -> show ErrorState with Retry
//   ApiError                       -> any other non-2xx answer
//   AbortError (DOMException)      -> ignore: the person left the screen (use isAbort(err))

export class StudioError extends Error {
  /** @param {string} message @param {object} [info] { tool, args, status, cause } */
  constructor(message, info = {}) {
    super(message);
    this.name = new.target.name;
    this.tool = info.tool;
    this.args = info.args;
    this.status = info.status;
    if (info.cause !== undefined) this.cause = info.cause;
  }
}
export class ToolNotRegisteredError extends StudioError {}
export class NetworkError extends StudioError {}
export class ApiError extends StudioError {}

/** True for the error fetch throws when a request is aborted. */
export function isAbort(err) {
  return !!err && (err.name === 'AbortError' || err.code === 20);
}

// Studio is served at the server's root, or under a hub project at /p/<id>/studio/. In the second case
// every request goes to the same prefix, so it reaches that project's Studio and not the hub's own routes.
export const BASE = ((globalThis.location && globalThis.location.pathname) || '').match(/^\/p\/[^/]+\/studio(?=\/)/)?.[0] ?? '';
const TOOL_BASE = BASE + '/api/v1/tools/';
const CAPS_URL = BASE + '/api/v1/studio/capabilities';
const REVISION_URL = BASE + '/api/v1/studio/revision';

// ---- route scope: every request is cancelled when the route changes -------------------------

let routeController = new AbortController();

/** Abort every in-flight request of the previous view and return the signal for the next one. */
export function newRouteScope() {
  routeController.abort();
  routeController = new AbortController();
  revisionChecked = null; // read the revision again before a remembered answer is used on the next view
  return routeController.signal;
}

/** The signal of the current view. Requests made without an explicit signal use it. */
export function routeSignal() { return routeController.signal; }

function anySignal(signals) {
  const live = signals.filter(Boolean);
  if (live.length === 1) return live[0];
  const c = new AbortController();
  for (const s of live) {
    if (s.aborted) { c.abort(s.reason); return c.signal; }
    s.addEventListener('abort', () => c.abort(s.reason), { once: true });
  }
  return c.signal;
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function readJson(res) {
  const text = await res.text();
  if (!text) return {};
  try { return JSON.parse(text); } catch { return { text }; }
}

// ---- answers: shared in flight, remembered per index revision -------------------------------

/**
 * Tools the server keeps answers for (internal/studio/cache.go, cacheableTools). A request for one of them is not
 * aborted when the person leaves the screen: the server finishes it and keeps the answer whatever happens, so
 * aborting saves nothing, shows up as a failed request, and makes the next visit wait for the same work again.
 * Its answer lands here and the next visit is instant. Every other request is aborted when nobody waits for it.
 */
const KEPT = new Set(['overview', 'coverage', 'blindspots', 'hotspots', 'deadcode', 'structure', 'folders', 'endpoints',
  'tables', 'events', 'config', 'graph', 'tour', 'adr', 'definition', 'outline', 'owners', 'busfactor', 'knowledge',
  'communities', 'arch', 'policy', 'lessons', 'sbom', 'licenses', 'deps', 'vulns', 'references', 'callers', 'tests',
  'impact', 'missed', 'explore', 'callees']);
/** At most this many abandoned requests keep running; beyond it the oldest is aborted, so they never hold the browser's few connections. */
const MAX_ORPHANS = 4;
const ANSWER_TTL = 10 * 60_000;
const MAX_ANSWERS = 300;
const MAX_ANSWER_CHARS = 8_000_000;

/** key -> { rev, body, at, size }: the raw text of an answer, parsed afresh for each caller so no screen can change another's. */
const answers = new Map();
let answerChars = 0;
/** key -> shared fetch { promise, controller, waiters, orphanedAt } */
const inflight = new Map();
/** The revision the newest answer or check reported ('' when the server keeps no cache). */
let revision = null;
/** The revision check for the current view, or null when none was made since the route changed. */
let revisionChecked = null;

function keyOf(tool, args) {
  return tool + ' ' + stableJson(args || {});
}

function stableJson(v) {
  if (Array.isArray(v)) return '[' + v.map(stableJson).join(',') + ']';
  if (v && typeof v === 'object') return '{' + Object.keys(v).sort().map((k) => JSON.stringify(k) + ':' + stableJson(v[k])).join(',') + '}';
  return JSON.stringify(v === undefined ? null : v);
}

function noteRevision(rev) {
  if (typeof rev !== 'string') return;
  if (revision !== null && rev !== revision) { answers.clear(); answerChars = 0; }
  revision = rev;
}

/** The current revision, read at most once per navigation. Never rejects; null when it cannot be read. */
function checkRevision() {
  if (!revisionChecked) {
    revisionChecked = (async () => {
      try {
        const res = await globalThis.fetch(REVISION_URL, { headers: { Accept: 'application/json' }, credentials: 'same-origin' });
        if (!res || !res.ok) return null;
        const body = await readJson(res);
        if (body && typeof body.revision === 'string') { noteRevision(body.revision); return body.revision; }
      } catch { /* unknown: remembered answers are not used */ }
      return null;
    })();
  }
  return revisionChecked;
}

function remember(key, rev, text) {
  if (!rev || text.length > MAX_ANSWER_CHARS / 4) return;
  const old = answers.get(key);
  if (old) answerChars -= old.size;
  answers.set(key, { rev, body: text, at: Date.now(), size: text.length });
  answerChars += text.length;
  for (const [k, v] of answers) {
    if (answers.size <= MAX_ANSWERS && answerChars <= MAX_ANSWER_CHARS) break;
    answers.delete(k); answerChars -= v.size;
  }
}

/** A remembered answer for key that is still good for the current revision, or null. */
async function recalled(key) {
  const hit = answers.get(key);
  if (!hit || Date.now() - hit.at > ANSWER_TTL) return null;
  const rev = await checkRevision();
  if (!rev || rev !== hit.rev) return null;
  answers.delete(key); answers.set(key, hit); // most recently used last
  return hit.body;
}

/** Forget every remembered answer and in-flight share (tests; "Run checks again" uses `fresh` instead). */
export function resetAnswers() {
  answers.clear(); answerChars = 0; revision = null; revisionChecked = null;
  for (const f of inflight.values()) f.controller.abort();
  inflight.clear();
}

/** The raw exchange: { status, text, rev, kept }. Throws NetworkError, or AbortError when `signal` aborts. */
async function fetchAnswer(tool, args, signal, { retries, retryDelay, fresh }) {
  const url = TOOL_BASE + encodeURIComponent(tool);
  let attempt = 0;
  for (;;) {
    let res;
    try {
      const headers = { 'Content-Type': 'application/json', Accept: 'application/json' };
      if (fresh) headers['Cache-Control'] = 'no-cache';
      res = await globalThis.fetch(url, { method: 'POST', headers, body: JSON.stringify(args || {}), signal, credentials: 'same-origin' });
    } catch (err) {
      if (isAbort(err) || signal.aborted) throw err;
      if (attempt < retries) {
        attempt += 1;
        await sleep(retryDelay);
        if (signal.aborted) throw new DOMException('Aborted', 'AbortError');
        continue;
      }
      throw new NetworkError('Could not reach the Studio server.', { tool, args, cause: err });
    }
    let text;
    try { text = await res.text(); } catch (err) {
      if (isAbort(err) || signal.aborted) throw err;
      throw new NetworkError('The answer was cut off.', { tool, args, cause: err });
    }
    const header = (name) => (res.headers && typeof res.headers.get === 'function' ? res.headers.get(name) : null);
    const how = header('X-Studio-Cache');
    return { status: res.status, ok: res.ok, text: text || '', rev: header('X-Studio-Revision'), kept: how === 'hit' || how === 'miss' };
  }
}

/** One fetch per distinct request in flight, shared by every caller; see KEPT for what happens when they all leave. */
function shared(tool, args, key, opts) {
  let f = inflight.get(key);
  if (f && !opts.fresh && !f.controller.signal.aborted) return f;
  const controller = new AbortController();
  f = { controller, waiters: 0, orphanedAt: 0, promise: null };
  f.promise = fetchAnswer(tool, args, controller.signal, opts).then((raw) => {
    if (raw.ok && raw.kept && raw.rev) {
      noteRevision(raw.rev);
      if (!looksLikeToolError(raw.text)) remember(key, raw.rev, raw.text);
    }
    return raw;
  }).finally(() => { if (inflight.get(key) === f) inflight.delete(key); });
  f.promise.catch(() => {});
  inflight.set(key, f);
  return f;
}

function looksLikeToolError(text) {
  try { return !!JSON.parse(text).is_error; } catch { return true; }
}

/** A caller stopped waiting. A request nobody waits for is aborted, unless the server keeps its answer (KEPT). */
function release(f, tool, key) {
  f.waiters -= 1;
  if (f.waiters > 0) return;
  const abort = (x, k) => { if (inflight.get(k) === x) inflight.delete(k); x.controller.abort(); };
  if (!KEPT.has(tool)) { abort(f, key); return; }
  f.orphanedAt = Date.now();
  const orphans = [...inflight.entries()].filter(([, x]) => x.waiters <= 0 && x.orphanedAt).sort((a, b) => a[1].orphanedAt - b[1].orphanedAt);
  while (orphans.length > MAX_ORPHANS) { const [k, x] = orphans.shift(); abort(x, k); }
}

/** Resolve with `p`, or reject with an AbortError as soon as `signal` aborts. */
function raceAbort(p, signal) {
  if (signal.aborted) return Promise.reject(signal.reason instanceof Error && isAbort(signal.reason) ? signal.reason : new DOMException('Aborted', 'AbortError'));
  return new Promise((resolve, reject) => {
    const onAbort = () => reject(new DOMException('Aborted', 'AbortError'));
    signal.addEventListener('abort', onAbort, { once: true });
    p.then((v) => { signal.removeEventListener('abort', onAbort); resolve(v); },
      (e) => { signal.removeEventListener('abort', onAbort); reject(e); });
  });
}

function envelope(tool, args, status, ok, text, strict) {
  if (status === 404) throw new ToolNotRegisteredError('This tool is not registered on this server.', { tool, args, status: 404 });
  let body = {};
  if (text) { try { body = JSON.parse(text); } catch { body = { text }; } }
  if (!ok) {
    const given = body && (body.error && typeof body.error === 'object' ? body.error.message : body.error || body.message);
    const msg = typeof given === 'string' && given.length <= 300 ? given : 'The server answered ' + status + '.';
    throw new ApiError(msg, { tool, args, status });
  }
  const out = {
    tool: body.tool || tool,
    text: typeof body.text === 'string' ? body.text : '',
    result: body.result,
    is_error: !!body.is_error,
  };
  if (strict && out.is_error) throw new ApiError(out.text || 'The tool reported an error.', { tool, args, status });
  return out;
}

/**
 * Call a tool.
 * @param {string} tool tool name, for example 'definition'
 * @param {object} [args] JSON arguments
 * @param {{signal?: AbortSignal, retries?: number, retryDelay?: number, strict?: boolean, detached?: boolean, fresh?: boolean}} [opts]
 *   strict: throw ApiError when the tool answers is_error: true (default: return it)
 *   detached: do not cancel this request when the route changes (boot facts for the shell, the project name). Only an
 *   explicit `signal` can cancel it. Everything a screen asks stays attached, so leaving the screen still cancels it.
 *   fresh: ask the tool again rather than use a remembered answer, here or on the server ("Run checks again").
 * @returns {Promise<{tool: string, text: string, result: any, is_error: boolean}>}
 */
export async function ask(tool, args = {}, opts = {}) {
  const { retries = 1, retryDelay = 250, strict = false, fresh = false } = opts;
  const signal = anySignal([opts.signal, opts.detached ? undefined : routeController.signal]);
  if (signal.aborted) throw new DOMException('Aborted', 'AbortError');
  const key = keyOf(tool, args);
  if (!fresh && KEPT.has(tool) && answers.has(key)) {
    const text = await raceAbort(recalled(key), signal);
    if (text !== null) return envelope(tool, args, 200, true, text, strict);
  }
  const f = shared(tool, args, key, { retries, retryDelay, fresh });
  f.waiters += 1;
  f.orphanedAt = 0;
  let raw;
  try { raw = await raceAbort(f.promise, signal); } finally { release(f, tool, key); }
  return envelope(tool, args, raw.status, raw.ok, raw.text, strict);
}

/** The data of a tool answer: `result` when present, otherwise the text parsed as JSON, otherwise the text. */
export function dataOf(answer) {
  if (!answer) return undefined;
  if (answer.result !== undefined && answer.result !== null) return answer.result;
  const t = answer.text;
  if (typeof t === 'string') { try { return JSON.parse(t); } catch { return t; } }
  return t;
}

/** Plain-words summary of a failure for ErrorState: { title, text }. */
export function describeError(err) {
  if (err instanceof ToolNotRegisteredError) return { title: 'Not available on this server', text: 'This server does not offer the tool this screen needs.' };
  if (err instanceof NetworkError) return { title: 'Could not reach the server', text: 'Check that GraphLume is still running, then try again.' };
  if (err instanceof ApiError) return { title: 'The server could not answer', text: err.message };
  return { title: 'Something went wrong', text: err && err.message ? String(err.message) : 'Unknown error.' };
}

// ---- capabilities ---------------------------------------------------------------------------

/** Used when the probe fails, so the shell still renders and every optional feature shows "Not available". */
export const NO_CAPABILITIES = Object.freeze({ ok: false, tools: [], writes: false, phases: {}, raw: null });

/** Accepts arrays or objects for tools and phases, snake or camel names, and normalises. */
export function normalizeCapabilities(raw) {
  if (!raw || typeof raw !== 'object') return { ...NO_CAPABILITIES };
  const toolsRaw = raw.tools ?? raw.registered_tools ?? raw.registeredTools ?? [];
  const tools = Array.isArray(toolsRaw)
    ? toolsRaw.map((t) => (typeof t === 'string' ? t : t && t.name)).filter(Boolean)
    : Object.keys(toolsRaw).filter((k) => toolsRaw[k]);
  const phasesRaw = raw.phases ?? raw.backend_phases ?? raw.backendPhases ?? {};
  const phases = {};
  if (Array.isArray(phasesRaw)) phasesRaw.forEach((p) => { phases[p] = true; });
  else for (const k of Object.keys(phasesRaw)) phases[k] = !!phasesRaw[k];
  const writes = !!(raw.writes ?? raw.writes_enabled ?? raw.writesEnabled ?? raw.allow_writes);
  return { ok: true, tools, writes, phases, raw };
}

let capsPromise = null;

/** Capabilities of this server, fetched once per page load and cached. Never rejects. */
export function capabilities({ refresh = false } = {}) {
  if (capsPromise && !refresh) return capsPromise;
  capsPromise = (async () => {
    try {
      const res = await globalThis.fetch(CAPS_URL, { headers: { Accept: 'application/json' }, credentials: 'same-origin' });
      if (!res.ok) return { ...NO_CAPABILITIES };
      return normalizeCapabilities(await readJson(res));
    } catch {
      return { ...NO_CAPABILITIES };
    }
  })();
  return capsPromise;
}

/** Forget the cached probe (tests). */
export function resetCapabilities() { capsPromise = null; }

/** True when the server registered `tool`. When the probe failed this is false. */
export function hasTool(caps, tool) { return !!caps && caps.tools.includes(tool); }
/** True when a backend phase (structure, store, events, compare, identity) is present. */
export function hasPhase(caps, phase) { return !!caps && !!caps.phases[phase]; }
/** True when writes are on. Controls that write render only when this is true. */
export function writesEnabled(caps) { return !!caps && caps.writes; }
