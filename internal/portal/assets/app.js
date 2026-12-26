/*
  GraphLume portal.

  THE PAGE HAS NO DATA ROUTES OF ITS OWN for anything a tool answers. It shows
  the answer to a tool call on /api/v1/tools/{name}: the same tools, arguments
  and answers an agent gets. A page and an agent therefore cannot disagree, and
  the "ask your agent the same thing" command beside each answer is the call
  that produced it. What no tool answers (savings, settings, and the reports
  and commands in pages.js) comes from the command of the same name, read-only.

  One consequence shapes the code: every tool returns the same envelope
  ({summary, items, notes, truncated}), so one renderer draws every answer and
  a view is mostly a list of which tools to call.

  No inline script or style anywhere: the Content-Security-Policy forbids both.
  Dimensions are set through the DOM, which it permits.
*/

import { pageKey } from './pagekey.js'; // first: it adds the page key to every request
import { mapView } from './map.js';
import { extraPages } from './pages.js';

/* Relative on purpose: the hub serves this page at /p/<id>/ for each attached
   index, and the same files must ask that index. The hub's own routes are
   absolute: they are the same for every project. */
const API = 'api/v1';
const HUB = '/api/v1/hub';

// ---------------------------------------------------------------- dom

/* h builds an element. A string child is text, never markup, so nothing read
   from the index can be interpreted as HTML. */
function h(tag, attrs, ...kids) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k === 'class') node.className = v;
    else if (k === 'text') node.textContent = v;
    else if (k.startsWith('on')) node.addEventListener(k.slice(2), v);
    else node.setAttribute(k, v === true ? '' : v);
  }
  for (const kid of kids.flat(Infinity)) {
    if (kid == null || kid === false) continue;
    node.append(kid.nodeType ? kid : document.createTextNode(String(kid)));
  }
  return node;
}
const $ = (sel, root = document) => root.querySelector(sel);
const view = () => $('#view');

/* A table cell holds one line and ends in an ellipsis when it does not fit.
   The full text stays reachable: every cut cell gets it as its tooltip, once
   the page has settled and whenever it changes. */
function titleCutCells() {
  for (const el of view().querySelectorAll('td, th, td a, td span, .name')) {
    if (el.title || el.querySelector('*') && el.tagName === 'TD') continue;
    if (el.scrollWidth > el.clientWidth + 1 || el.scrollHeight > el.clientHeight + 1) el.title = el.textContent.trim();
  }
}
let titleTimer = 0;
new MutationObserver(() => { clearTimeout(titleTimer); titleTimer = setTimeout(titleCutCells, 200); })
  .observe(document.querySelector('#view') || document.body, { childList: true, subtree: true });

function toast(message) {
  const t = $('#toast');
  t.textContent = message;
  t.classList.add('on');
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => t.classList.remove('on'), 1600);
}

// ---------------------------------------------------------------- api

const CALL_TIMEOUT_MS = 30000;

// call asks one tool. It ends after CALL_TIMEOUT_MS with an error naming the
// tool and the wait, so a stalled answer never leaves a page waiting. The
// caller's own signal still cancels it, and that cancel stays an AbortError.
async function call(tool, args = {}, { signal } = {}) {
  const ctl = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; ctl.abort(); }, CALL_TIMEOUT_MS);
  const onAbort = () => ctl.abort();
  if (signal) {
    if (signal.aborted) ctl.abort(); else signal.addEventListener('abort', onAbort, { once: true });
  }
  try {
    return await callOnce(tool, args, ctl.signal);
  } catch (e) {
    if (timedOut && e && e.name === 'AbortError') {
      const err = new Error(`${tool} did not answer within ${CALL_TIMEOUT_MS / 1000} s.`);
      err.code = 'timeout';
      throw err;
    }
    throw e;
  } finally {
    clearTimeout(timer);
    if (signal) signal.removeEventListener('abort', onAbort);
  }
}

async function callOnce(tool, args, signal) {
  const res = await fetch(`${API}/tools/${tool}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
    body: JSON.stringify(args),
    signal,
  });
  noteRevision(res);
  if (!res.ok) {
    let body = null;
    try { body = await res.json(); } catch { /* keep the status */ }
    if (body && body.detached) throw new DetachedError(body);
    // The tool endpoint nests its message; the hub's own errors do not.
    const message = (body && (body.error && body.error.message || (typeof body.error === 'string' && body.error)))
      || `The server answered ${res.status}.`;
    const err = new Error(message);
    err.status = res.status;
    // The hub names its refusals at the top level ({code, fix}: schema_outdated,
    // no_index); the tool endpoint inside error ({error: {code}}).
    err.code = (body && (body.code || (body.error && body.error.code))) || '';
    err.fix = (body && body.fix) || '';
    err.schema = (body && body.schema) || null;
    if (SCHEMA_CODES.has(err.code)) upgradeBanner(err);
    throw err;
  }
  const body = await res.json();
  // Report tools answer in the common envelope: the command's own fields are
  // report.evidence. The page reads them at the top, as it always did.
  const result = body.result || {};
  const evidence = result.report && result.report.evidence;
  const flat = evidence && typeof evidence === 'object' && !Array.isArray(evidence) ? evidence : {};
  return { tool, args, text: body.text, failed: body.is_error, ...flat, ...result };
}

/* ask is call, remembered for as long as the reader stays on one page. A tab
   change redraws the page, and a page that follows a route to forty tables
   must not ask forty questions again to show the next tab. render() empties
   this when the reader moves to another page, so nothing outlives its page.

   Some answers change only when the index is rebuilt: what is indexed, how
   complete it is, the inventories, the rankings. Those are kept for the
   index revision (kept, below) and shared by every page, so Home and Health
   ask coverage once between them, and two parts of one page asking at once
   share the request in flight. refreshIndexState empties kept when the
   revision changes. A failure, or an answer that failed, is never kept. */
const asked = new Map();

/* The server keys its own answer cache on what the index looks like on disk
   (the index file and its write-ahead log, the project configuration, HEAD),
   and names that state in every cached answer's X-Graphlume-Revision header.
   An incremental `graphlume index` changes it without a new index revision,
   so kept is keyed on the header, not on overview's index_revision: the page
   forgets its kept answers whenever the server's view moves. */
let seenRevision = null;
function noteRevision(res) {
  const rev = res.headers.get('X-Graphlume-Revision');
  if (!rev) return;
  if (seenRevision != null && rev !== seenRevision) {
    kept.clear();
    staleBanner();
  }
  seenRevision = rev;
}

/* The index moved under this page. A toast would be gone in two seconds, so
   the page says it in a banner that stays until the reader reloads. The time
   is the first change seen; later changes do not move it. */
function staleBanner() {
  const b = $('#stale-banner');
  if (!b || !b.hidden) return;
  const at = new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  b.replaceChildren(h('p', null,
    h('strong', { text: `Index changed at ${at}. ` }),
    'Answers on this page may be from before. ',
    h('button', { class: 'btn', type: 'button', text: 'Reload', onclick: () => location.reload() })));
  b.hidden = false;
}
const PER_REVISION = new Set(['overview', 'coverage', 'blindspots', 'hotspots', 'deadcode', 'endpoints', 'tables']);
const kept = new Map();
const keptKey = (tool, args) => `${tool} ${JSON.stringify(args)}`;
function keep(tool, args = {}) {
  const key = keptKey(tool, args);
  if (!kept.has(key)) {
    kept.set(key, call(tool, args).then(
      (a) => { if (a.failed) kept.delete(key); return a; },
      (err) => { kept.delete(key); throw err; }));
  }
  return kept.get(key);
}
function ask(tool, args = {}) {
  if (PER_REVISION.has(tool)) return keep(tool, args);
  const key = `${tool} ${JSON.stringify(args)}`;
  if (!asked.has(key)) {
    asked.set(key, call(tool, args).then(
      (a) => { if (a.failed) asked.delete(key); return a; },
      (err) => { asked.delete(key); throw err; }));
  }
  return asked.get(key);
}

/* each runs fn over items a few at a time and keeps the results in order. The
   server answers one question in milliseconds; forty at once would still make
   every other part of the page wait behind them. */
async function each(items, fn, width = 6) {
  const out = new Array(items.length);
  let next = 0;
  const worker = async () => {
    while (next < items.length) { const i = next++; out[i] = await fn(items[i], i); }
  };
  await Promise.all(Array.from({ length: Math.min(width, items.length) }, worker));
  return out;
}

/* A tool that could not answer says so in text: a code, what went wrong, and a
   hint written for a model. A person is shown what went wrong. */
function toolFailure(answer) {
  const lines = String(answer.text || '').split('\n').map((l) => l.trim())
    .filter((l) => l && !l.startsWith('===') && !l.startsWith('error_code:') && !l.startsWith('hint:') && !l.startsWith('The SOURCE EVIDENCE below'));
  return lines.join(' ') || 'The tool gave no reason.';
}

/* must turns an answer that says it failed into an error. call() does not
   throw for one, and its items are empty, so a page that counts or lists them
   would show a failure as "none". Every reader that does not draw the failure
   itself (emptyState, answerBlock) takes its answer through must, read or
   sqlRows, and lets failure() say what went wrong. */
function must(answer) {
  if (!answer || !answer.failed) return answer;
  const err = new Error(toolFailure(answer));
  err.code = 'tool_error';
  err.answer = answer;
  throw err;
}
const read = (tool, args = {}) => ask(tool, args).then(must);

/* sqlRows runs one read-only statement through the graph tool. The rows are
   objects keyed by column; capped says the answer stopped at its limit, so a
   count of these rows is the least it can be. */
const SQL_ROWS = 200;
async function sqlRows(query, limit = SQL_ROWS) {
  const a = must(await call('graph', { query, limit }));
  const rows = structuredRows(a);
  rows.capped = !!a.truncated || rows.length >= limit;
  return rows;
}

/* allPages reads a list the tool pages, to its end or to READ_MOST rows. The
   result says how many rows there are (total) and whether these are all of
   them (whole); a page that draws a conclusion from a missing row checks it.
   tick hears how many rows have been read. */
const PAGE_ROWS = 200;
const READ_MOST = 4000;
async function allPages(tool, args = {}, tick) {
  const first = await read(tool, { ...args, limit: PAGE_ROWS });
  const items = [...(first.items || [])];
  const page = first.page || {};
  let total = Math.max(typeof page.total === 'number' ? page.total : 0, items.length);
  let next = page.next_offset || 0;
  while (next && items.length < READ_MOST) {
    if (tick) tick(items.length, total);
    const more = await read(tool, { ...args, limit: PAGE_ROWS, offset: next });
    items.push(...(more.items || []));
    next = (more.page || {}).next_offset || 0;
    if (!(more.items || []).length) break;
  }
  total = Math.max(total, items.length);
  const whole = !next && items.length >= total;
  return { ...first, args, items, total, whole, page: null, next_cursor: '', truncated: !whole,
    truncated_reason: whole ? '' : `the first ${items.length} of ${total} rows were read` };
}
const notFound = (answer) => answer.failed && /error_code: not_found/.test(answer.text || '');

/* The command a person can hand to their agent, or run, for the same answer. */
function commandFor(tool, args) {
  const parts = Object.entries(args).filter(([, v]) => v !== '' && v != null && v !== false)
    .map(([k, v]) => (/^[\w./:@-]+$/.test(String(v)) ? `${k}=${v}` : `${k}='${String(v).replace(/'/g, "'\\''")}'`));
  return `graphlume tool call ${tool}${parts.length ? ' ' + parts.join(' ') : ''}`;
}

// ---------------------------------------------------------------- vocabulary

/* The four tiers, in the reader's words. The tool says exact/high/medium/low;
   a person deciding whether to act needs to know what each lets them do. */
const TIERS = {
  exact:  { label: 'proven',      use: 'A compiler proved it. Safe to act on without checking.' },
  high:   { label: 'very likely', use: 'Bound from the syntax tree and imports. Act on it; it is rarely wrong.' },
  medium: { label: 'uncertain',   use: 'One of several candidates. Check it before relying on it.' },
  low:    { label: 'a guess',     use: 'A name match only. Do not act on it alone.' },
};

function tierMark(confidence) {
  const t = TIERS[confidence];
  if (!t) return h('span', { class: 'kindtag', text: 'not graded' });
  return h('span', { class: 'tier', title: t.use },
    h('span', { class: `sw fill-${confidence}`, 'aria-hidden': 'true' }), t.label);
}

const KIND_WORDS = {
  changed: 'changed here', reached: 'within reach',
  calls: 'calls', references: 'refers to', imports: 'imports', subtype: 'built on it', supertype: 'builds on',
  changes_with: 'changes with', file: 'file', test: 'test',
  endpoint: 'route', table: 'table', reads: 'reads it', writes: 'writes to it', depends_on: 'is built on it',
  exposes: 'is served by',
};
const kindWord = (k) => KIND_WORDS[k] || String(k || '').replace(/_/g, ' ');

// ---------------------------------------------------------------- components

function copyable(text) {
  return h('div', { class: 'cmd' },
    h('code', { text }),
    h('button', { type: 'button', onclick: async () => {
      try { await navigator.clipboard.writeText(text); toast('Copied'); }
      catch { toast('Copy failed. Select the text instead.'); }
    } }, 'Copy'));
}

/* Four kinds of thing have a page: a symbol, a file, a route and a table. Every
   name anywhere in the portal is a link to the page of the thing it names, so
   the reader never types a name the page has already shown them. */
const enc = encodeURIComponent;
/* withQuery adds the parts of an address after the "?", leaving out the empty ones. */
function withQuery(base, query) {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(query)) if (v) p.set(k, v);
  const qs = p.toString();
  return qs ? `${base}?${qs}` : base;
}
const symbolHref = (name, path, more = {}) => withQuery(`#/s/${enc(name)}`, { path, ...more });
const fileHref = (path) => `#/f/${String(path).split('/').map(enc).join('/')}`;
const routeHref = (signature, at, more = {}) => withQuery(`#/r/${enc(signature)}`, { at, ...more });
const tableHref = (name, more = {}) => withQuery(`#/t/${enc(name)}`, more);
const pathHref = (from, to, fromPath, toPath) => withQuery('#/path', { from, to, from_path: fromPath, to_path: toPath });

/* TOP_LEVEL reads the name the index gives the code of a file that sits
   outside every definition: a script's statements, a module's import-time
   calls, a package initialiser. It is a caller like any function, and its page
   is the file's own. Written in the syntax JavaScript and Go share, so the Go
   tests can run it against the name the index really writes. */
const TOP_LEVEL = /^\(top level of (.+)\)$/;

function symbolLink(name, path, line) {
  const top = TOP_LEVEL.exec(name);
  if (top) return h('a', { class: 'name', href: fileHref(top[1]), text: name });
  return h('a', { class: 'name', href: symbolHref(name, path, { line: line ? String(line) : '' }), text: name });
}
function fileLink(path, line) {
  return h('a', { class: 'where', href: fileHref(path) }, breakablePath(line ? `${path}:${line}` : path));
}

/* A place in a table: the file and line on one line that is never cut, the
   folder under it, muted, cut from the left when it is long, so the end of
   the path (the part that tells files apart) stays. The whole place is the
   title. fileLink stays for prose, where the path may wrap. */
function whereCell(path, line) {
  const p = String(path);
  const slash = p.lastIndexOf('/');
  const file = slash >= 0 ? p.slice(slash + 1) : p;
  const dir = slash >= 0 ? p.slice(0, slash + 1) : './';
  const place = line ? `${p}:${line}` : p;
  return h('a', { class: 'where where-cell', href: fileHref(p), title: place },
    h('span', { class: 'where-file', text: line ? `${file}:${line}` : file }),
    // The trailing mark keeps the final '/' at the end in a right-to-left box.
    h('span', { class: 'where-dir', text: `${dir}\u200e` }));
}

/* A path may break after each '/' or '_' and nowhere else. A table column then
   takes the room of its longest word rather than of the whole path, and the
   last column stays on screen; a path is never split inside a word. */
function breakablePath(text) {
  return breakAfter(text, /(?<=[\/_])/);
}

/* A qualified name may break after each '.', '#', '::' or '_' and nowhere
   else, so Class.method wraps between the two and a snake_case name between
   its words, never inside a word. */
function breakableName(text) {
  return breakAfter(text, /(?<=\.|#|::|_)/);
}

function breakAfter(text, at) {
  const out = [];
  for (const part of String(text).split(at)) out.push(part, h('wbr'));
  out.pop();
  return out;
}

/* The page a row's name leads to, or nothing when the name is not one thing:
   "A -> B" (a hop on a route), a person, a call the index could not connect. */
function hrefFor(item, path) {
  const name = item.name || '';
  const top = TOP_LEVEL.exec(name);
  if (top) return fileHref(top[1]);
  if ((item.kind === 'file' || item.kind === 'changes_with') && item.path) return fileHref(item.path);
  if (item.kind === 'endpoint') return routeHref(name, item.path);
  if (item.kind === 'table') return tableHref(name);
  if (['hop', 'person', 'unresolved_call'].includes(item.kind)) return '';
  return /^[\w$.#:<>~-]+$/.test(name) ? symbolHref(name, path) : '';
}

function nameCell(item, path) {
  const name = item.name || '(unnamed)';
  // A candidate row is one of several definitions sharing a name. Its link
  // carries the path and line that select it, which the name alone cannot.
  const href = item.kind === 'candidate' && item.path
    ? symbolHref(name, item.path, { line: item.line ? String(item.line) : '' })
    : hrefFor(item, path);
  return href ? h('a', { class: 'name', href }, breakableName(name)) : h('span', { class: 'name' }, breakableName(name));
}

/* itemsTable draws rows of one answer. `relationship` and `why` are column
   headings; either can be turned off where it would repeat itself down the
   whole column. On a file's own page every row is in that file, so lineOnly
   shows the line and not the path again. */
function itemsTable(items, { showWhy = true, relationship = 'Relationship', why = 'How it was found', pathOnName = false, lineOnly = false, whyLink = null, graded: gradedOverride } = {}) {
  const graded = gradedOverride === undefined ? items.some((i) => i.confidence) : gradedOverride;
  return h('div', { class: 'table-wrap' }, h('table', null,
    h('thead', null, h('tr', null,
      h('th', { text: 'Name' }), relationship && h('th', { text: relationship }),
      graded && h('th', { text: 'How sure' }),
      h('th', { text: lineOnly ? 'Line' : 'Where' }),
      showWhy && h('th', { text: why }))),
    h('tbody', null, items.map((i) => h('tr', null,
      h('td', null, whyLink && whyLink(i)
        ? h('div', { class: 'name-why' }, nameCell(i, pathOnName ? i.path : ''),
          h('a', { class: 'why-link', href: whyLink(i), title: 'How the one reaches the other, hop by hop' }, 'why?'))
        : nameCell(i, pathOnName ? i.path : '')),
      relationship && h('td', null, h('span', { class: 'kindtag', text: kindWord(i.kind) })),
      graded && h('td', null, i.confidence ? tierMark(i.confidence) : ''),
      h('td', null, lineOnly ? h('span', { class: 'where', text: i.line || '' }) : (i.path ? whereCell(i.path, i.line) : '')),
      showWhy && h('td', null, h('span', { class: 'why', text: i.why || '' })))))));
}

/* REACH_SENTENCE reads the counts and the risk out of impact's
   summary. Written in the syntax JavaScript and Go share, so the Go tests can
   run it against the summaries the tool really writes. */
const REACH_SENTENCE = /(\d+) direct, (\d+) indirect\b[\s\S]*?\bRisk (\w+)( or higher)?(?: \(([^)]*)\))?/;

/* caveatFor says in one plain line why a symbol's figures are not the whole
   story, with the tool's own explanation folded beneath it. */
const CAVEATS = {
  incomplete: 'Not every use is recorded, so these are the least the numbers could be.',
  unverified: 'Some of these uses may be bound to the wrong definition. Check them before relying on them.',
  low: 'Most uses in this language could not be connected, so this is a small part of them.',
  none: 'Nothing in this language could be connected, so the index cannot say what uses it.',
  unknown: 'The index did not say how complete these numbers are, so treat them as a lower bound.',
};
function caveatFor(level, why) {
  const line = CAVEATS[level] || 'The index cannot stand behind these numbers.';
  return [h('p', { text: line }), why && h('details', null, h('summary', { text: 'Why' }), h('p', { text: why }))];
}

/* Notes that say what an answer cannot see come first: they change how far
   the rows above can be trusted, and everything else is detail. */
const isLimit = (n) => /^Cut short:|NOT VISIBLE|LOWER BOUND|COVERAGE|INCOMPLETE FOR|PROBABLY NOT|not proof|cannot see|could not be determined|unresolved|truncat|left out|not ranked|excluded|not listed|static (read|scan)|\bonly\b/i.test(n);

function limitsNote(answer) {
  const notes = [...(answer.notes || [])];
  if (answer.truncated && answer.truncated_reason) notes.unshift('Cut short: ' + answer.truncated_reason + '.');
  const page = answer.page || {};
  const cut = answer.truncated && answer.truncated_reason ? notes.shift()
    : answer.truncated ? 'Cut short: there are more rows than are shown.'
      : page.next_offset ? `Cut short: these are the first ${page.next_offset} of ${page.total ?? 'more'} rows.` : '';
  const limits = [cut, ...notes.filter(isLimit)].filter(Boolean);
  const rest = notes.filter((n) => !isLimit(n));
  const box = h('div', { class: 'note caution' }, h('h3', { text: 'What this answer cannot see' }));
  if (!limits.length) {
    box.append(h('p', { text: 'The index reported no gaps for this answer. An empty list still means nothing was found, never that nothing exists.' }));
  }
  const shown = limits.slice(0, 2);
  const hidden = limits.slice(2).concat(rest);
  shown.forEach((n) => box.append(h('p', { text: n })));
  if (hidden.length) {
    const more = h('button', { class: 'linklike', type: 'button', onclick: () => {
      hidden.forEach((n) => box.insertBefore(h('p', { text: n }), more));
      more.remove();
    } }, `Show ${hidden.length} more note${hidden.length > 1 ? 's' : ''}`);
    box.append(more);
  }
  return box;
}

function askNote(answer) {
  return h('div', { class: 'note' },
    h('h3', { text: 'Ask your agent the same thing' }),
    h('p', { text: `It gets this answer from one call to ${answer.tool}.` }),
    copyable(commandFor(answer.tool, answer.args)));
}

function loading(what) {
  return h('div', { class: 'state' }, h('p', { class: 'busy', text: what }));
}

/* A part of a page that could not be read: what failed, the server's words,
   and a Retry that draws the page again (failed answers are never kept, so it
   asks again). A command is suggested only when the server named the cause it
   fixes; a 500 is not a missing index. */
function failure(what, err, retry = () => render()) {
  if (err instanceof DetachedError) return detachedCard(err);
  if (SCHEMA_CODES.has(err.code)) {
    return h('div', { class: 'state' }, h('p', { text: `${what} cannot be read until the index and GraphLume agree: see the note at the top of the page.` }));
  }
  return h('div', { class: 'state bad' },
    h('h2', { text: `${what} could not be loaded` }),
    h('p', { text: err.message }),
    err.code === 'hub_login' && [h('p', { text: 'Run this in a terminal, then press Retry:' }), copyable(err.fix || 'graphlume ui --open')],
    err.code === 'no_index' && [h('p', { text: 'This project has no index yet. Run this in the project, then press Retry:' }), copyable(err.fix || 'graphlume index')],
    err.code === 'index_corrupt' && [h('p', { text: 'This project\u2019s index cannot be read. Run this in the project (init keeps the damaged file as a backup), then press Retry:' }), copyable(err.fix || 'graphlume init && graphlume index')],
    err.code === 'path_missing' && [h('p', { text: 'This project\u2019s directory has moved or been deleted. Move it back and press Retry, or remove it from the hub:' }), err.fix && copyable(err.fix)],
    h('div', { class: 'actions' }, h('button', { class: 'btn quiet', type: 'button', onclick: retry }, 'Retry')));
}

/* An index whose schema this build cannot read: built by an older GraphLume
   (schema_outdated: upgrade it in place with graphlume migrate, which takes a
   second, not a re-index) or by a newer one (schema_newer: the fix is a
   sentence, shown as it is). Every request fails the same way, so the page
   says it once, at the top, and each section points at it. The hub's 409
   names the fix in `fix` and the versions in `schema` (contract: audit plan
   4); the versions are read from the answer, never assumed. */
const SCHEMA_CODES = new Set(['schema_outdated', 'schema_newer']);
function upgradeBanner(err) {
  const b = $('#banner');
  if (!b || !b.hidden) return;
  const s = err.schema || {};
  const versions = s.have != null && s.want != null ? ` (index schema v${s.have}; this GraphLume reads v${s.want})` : '';
  if (err.code === 'schema_newer') {
    b.replaceChildren(
      h('p', null, h('strong', { text: `This index was built by a newer GraphLume${versions}. ` }), err.fix || 'Use the GraphLume that built it.'));
  } else {
    b.replaceChildren(
      h('p', null, h('strong', { text: `This index was built by an older GraphLume${versions}. ` }),
        'Upgrade it in place (it takes about a second, nothing is re-indexed), then reload this page:'),
      copyable(err.fix || 'graphlume migrate'));
  }
  b.hidden = false;
}

/* An answer with no rows. The tool's own summary and notes say what that means
   and what to try; this adds nothing of its own. */
function emptyState(answer) {
  // A tool that failed has no summary. Drawing that as "Nothing found" would
  // turn "the question could not be asked" into "the answer is none".
  if (answer.failed) {
    return h('div', { class: 'state bad' },
      h('h2', { text: 'This question could not be answered' }),
      h('p', { text: toolFailure(answer) }),
      h('p', { text: 'Nothing can be concluded from this: it is a failure to answer, not an empty answer.' }));
  }
  return h('div', { class: 'state' },
    h('h2', { text: answer.summary || 'Nothing found' }),
    (answer.notes || []).slice(0, 2).map((n) => h('p', { text: n })));
}

/* A page's own empty state: what is missing, why, and what to do about it. */
function nothing(title, ...lines) {
  return h('div', { class: 'state' }, h('h2', { text: title }), lines.filter(Boolean).map((l) => (l.nodeType ? l : h('p', { text: l }))));
}

/* What an answer found, without the caveat the tool puts in front of it.
   For an agent the summary opens "INCOMPLETE — <why>. <what was found>", so
   the warning cannot be missed. On a page the aside beside the rows states
   the same warning in full, and printing it above the rows as well buried the
   sentence that introduces them. The caveat is removed only when it is the
   reliability lead verbatim, so nothing the aside does not say is dropped. */
function foundLine(answer) {
  const summary = answer.summary || '';
  const lead = (answer.reliability || {}).lead || '';
  const m = /^[A-Z]+ — /.exec(summary);
  if (!m || !lead || !summary.startsWith(m[0] + lead)) return summary;
  return summary.slice(m[0].length + lead.length).trim() || summary;
}

/* answerBlock draws one tool's answer: its sentence, its rows, its limits. */
function answerBlock(answer, opts = {}) {
  const items = answer.items || [];
  // With rows, the summary introduces them. Without, the summary IS the
  // answer and is shown once, as the heading of the empty state.
  const main = items.length
    ? h('div', null, h('p', { class: 'sub', text: foundLine(answer) }), itemsTable(items, opts))
    : h('div', null, emptyState(answer));
  if (items.length && answer.next_cursor && answer.tool) main.append(loadMore(answer, items, opts, main));
  return h('div', { class: 'with-aside' }, main, h('aside', null, limitsNote(answer), askNote(answer), opts.aside));
}

/* loadMore is the button under an answer the tool paged: it asks the same
   question again with the answer's next_cursor and adds the rows to the table
   above it. The cursor is the tool's own, so the page never works out an
   offset; when an answer carries no further cursor the button goes away. */
function loadMore(answer, items, opts, main) {
  const graded = items.some((i) => i.confidence);
  let cursor = answer.next_cursor;
  const button = h('button', { class: 'btn quiet page-more', type: 'button' }, 'Load more');
  const status = h('p', { class: 'sub', role: 'status', 'aria-live': 'polite' });
  button.addEventListener('click', async () => {
    button.disabled = true;
    status.textContent = '';
    try {
      const next = await call(answer.tool, { ...answer.args, cursor });
      if (next.failed) throw new Error(next.summary || 'The next rows could not be read.');
      const rows = itemsTable(next.items || [], { ...opts, graded }).querySelectorAll('tbody tr');
      main.querySelector('tbody').append(...rows);
      cursor = next.next_cursor;
      if (!cursor) { button.remove(); return; }
      button.disabled = false;
    } catch (err) {
      status.textContent = `The next rows could not be loaded: ${err.message}`;
      button.disabled = false;
    }
  });
  return h('div', null, button, status);
}

/* section loads a tool and replaces its own placeholder with the answer. */
function invariantsBanner(answer) {
  const list = answer && Array.isArray(answer.invariants) ? answer.invariants : [];
  if (!list.length) return null;
  return h('div', { class: 'note' },
    h('h3', { text: `Graph-Anchored Invariants (${list.length})` }),
    h('ul', null, list.map((inv) =>
      h('li', null,
        h('span', { class: `badge ${inv.severity === 'block' ? 'caution' : ''}`, text: (inv.severity || 'warn').toUpperCase() }),
        ' ',
        h('strong', { text: inv.title }),
        inv.target_key ? h('span', { class: 'sub', text: ` (${inv.target_key})` }) : null,
        inv.body ? h('div', { class: 'sub', text: inv.body }) : null,
      ))));
}

function liveSection(title, tool, args, opts = {}) {
  const body = h('div', null, loading(`Reading ${title.toLowerCase()}`));
  ask(tool, args)
    .then((answer) => body.replaceChildren(...[invariantsBanner(answer), answerBlock(answer, opts)].filter(Boolean)))
    .catch((err) => body.replaceChildren(failure(title, err)));
  return h('section', { class: 'section' }, h('h2', { text: title }), opts.intro && h('p', { class: 'sub', text: opts.intro }), body);
}

function taskRows(rows) {
  return h('ul', { class: 'rows' }, rows.map(([href, title, detail]) =>
    h('li', null, h('a', { class: 'row-link', href }, h('span', { class: 't', text: title }), h('span', { class: 's', text: detail })))));
}

// ---------------------------------------------------------------- recents

const RECENT_KEY = 'graphlume.recent';
/* Recents belong to one project. The hub serves every project from one
   origin, so a single key carried one project's symbols onto another's Home,
   where their links name things that project may not define. A page without
   a /p/<id>/ path (an export) keeps the plain key. */
const recentKey = () => (currentProject() ? `${RECENT_KEY}:${currentProject()}` : RECENT_KEY);
/* Each entry is [label, address]. An entry saved before files, routes and
   tables had pages is a bare symbol name, and is read as one. */
function recents() {
  let saved = [];
  try { saved = JSON.parse(localStorage.getItem(recentKey())) || []; } catch { /* nothing remembered */ }
  return saved.map((e) => (Array.isArray(e) ? e : [e, symbolHref(e)])).filter(([label, href]) => label && String(href).startsWith('#/'));
}
function remember(label, href = symbolHref(label)) {
  try {
    const next = [[label, href], ...recents().filter(([, other]) => other !== href)].slice(0, 6);
    localStorage.setItem(recentKey(), JSON.stringify(next));
  } catch { /* storage is a convenience; the page works without it */ }
}

// ---------------------------------------------------------------- views

function homeView() {
  const project = $('#project').textContent;
  // Each line of the index's state is asked for and drawn on its own. One of
  // the three checks takes seconds on a large index, and holding the other
  // two back for it would leave the reader looking at a spinner for facts
  // that arrived at once.
  const count = (n) => Number(n).toLocaleString('en-US');
  const statusRow = (tool, href, waiting, title, detail) => {
    const li = h('li', { class: 'plain-row busy', text: waiting });
    read(tool).then((a) => {
      li.className = '';
      // A failed answer has nothing to count; the words about how an answer
      // was shortened are for an agent, so the figure is read after them.
      if (a.failed) throw new Error(toolFailure(a));
      const found = foundLine(a);
      li.replaceChildren(h('a', { class: 'row-link', href },
        h('span', { class: 't', text: title(found) || found }),
        h('span', { class: 's', text: detail })));
    }).catch(() => {
      li.className = 'plain-row';
      li.replaceChildren(`${waiting}: could not be read. `, h('button', { class: 'linklike', type: 'button', onclick: () => render() }, 'Retry'));
    });
    return li;
  };
  const attention = h('ul', { class: 'rows' },
    statusRow('overview', '#/explore', 'Counting what is indexed', (t) => {
      const m = /(\d+) files, (\d+) symbols, (\d+) relationships/.exec(t);
      return m && `${count(m[1])} files, ${count(m[2])} definitions and ${count(m[3])} relationships are indexed`;
    }, 'See the routes it exposes and the tables it uses.'),
    statusRow('coverage', '#/doctor', 'Measuring how complete the index is', (t) => {
      const m = /\(([\d.]+)%\)/.exec(t);
      return m && `${Math.round(Number(m[1]))}% of the references the index could connect are connected`;
    }, 'Every answer here is only as complete as this. The rest are listed as what the index could not see.'),
    statusRow('blindspots', '#/blindspots', 'Looking for what the index could not see', (t) => {
      const m = /^(at least )?(\d+)/i.exec(t);
      return m && `${m[1] ? 'At least ' : ''}${plural(m[2], 'thing')} the index could not see`;
    }, 'Mostly calls into libraries. Each kind is listed with what fixes it.'));

  // A language whose references are mostly unbound answers callers and
  // impact from guesses. Say which, and what raises them to proof.
  ask('coverage').then((a) => {
    const weak = (a.items || []).filter((i) => i.kind === 'language' && /below the floor/.test(i.why || '') && !/compiler-checked by/.test(i.why || ''));
    if (!weak.length) return;
    attention.append(h('li', null, h('a', { class: 'row-link', href: '#/doctor' },
      h('span', { class: 't', text: `${weak.map((i) => i.name).join(', ')}: most references are not bound yet` }),
      h('span', { class: 's', text: 'Answers about callers and impact in these languages are guesses. Install their compiler indexers (graphlume indexers list shows which), then run graphlume resolve.' }))));
  }).catch(() => {});

  const recent = recents();
  return [
    h('h1', { class: 'page-title', text: `What do you want to know about ${project}?` }),
    h('p', { class: 'lede', text: 'Search for a function, a type, a file, a route or a table. Each has a page that shows what uses it and what to check before you change it.' }),
    h('div', { class: 'actions' },
      h('button', { class: 'btn', type: 'button', onclick: () => $('#q').focus() }, 'Search the code'),
      h('a', { class: 'btn quiet', href: '#/change' }, 'Plan a change')),

    h('section', { class: 'section' },
      h('h2', { text: 'Ask it as a picture' }),
      h('p', { class: 'sub', text: 'Each question opens the Map set up to answer it. Every line on it is a tool answer, marked with how sure it is.' }),
      h('div', { class: 'qgrid' }, [
        ['#/map', 'How is the code wired together?', 'Directories, then files, then the functions inside one, with the relationships between them.', 'graph'],
        ['#/map?v=impact', 'What could break if I change this?', 'Rings of what a change reaches, nearest first, each marked with its weakest link.', 'impact'],
        ['#/map?v=flow', 'What does an entry point call?', 'The calls from a route handler or any function, laid out by the layer they live in.', 'graph'],
        ['#/map?v=matrix', 'Which parts depend on which?', 'A matrix of who uses whom, with the pairs that use each other marked.', 'graph'],
        ['#/map?v=risk', 'Where is the risky code?', 'Files that change most, sized by how big they are, hatched where one person holds them.', 'hotspots'],
        ['#/map?v=communities', 'Which files belong together?', 'Groups of files bound more to each other than to the rest.', 'communities'],
      ].map(([href, q, what, tool]) => h('a', { class: 'qcard', href },
        h('span', { class: 'qq', text: q }), h('span', { class: 'qs', text: what }), h('span', { class: 'qw', text: `answered by ${tool}` }))))),

    suggestedSection(),

    recent.length && h('section', { class: 'section' },
      h('h2', { text: 'Pick up where you left off' }),
      h('ul', { class: 'rows' }, recent.map(([label, href]) => h('li', { class: 'plain-row' }, h('a', { class: 'name', href, text: label }))))),

    h('section', { class: 'section' }, h('h2', { text: 'The state of this index' }), attention),

    h('section', { class: 'section' },
      h('h2', { text: 'How to read an answer' }),
      h('p', { class: 'sub', text: 'Every relationship is marked with how it was established. The mark tells you what you can do with it.' }),
      h('ul', { class: 'legend' }, Object.entries(TIERS).map(([key, t]) => h('li', null,
        h('span', { class: `sw fill-${key}`, 'aria-hidden': 'true' }),
        h('span', { class: 'lab', text: t.label }),
        h('span', { class: 'use', text: t.use }))))),

    h('section', { class: 'section' },
      h('h2', { text: 'Start from a task' }),
      h('div', { class: 'cols' },
        taskRows([['#/change', 'Plan a change safely', 'The edits in order, the callers to update and the tests that guard each.'],
          ['#/health', 'Find what to clean up', 'Where change concentrates, and what looks unused.']]),
        taskRows([['#/explore', 'See the routes and tables', 'The routes this service exposes and the tables it uses.'],
          ['#/health', 'Check what the index missed', 'Calls it could not connect, and how to connect them.']]),
        taskRows([['#/agents', 'Connect your coding agent', 'One command for Claude Code, Cursor and the rest.'],
          ['#/agents', 'See what each tool costs', 'The context every exposed tool spends, per request.']]))),
    tourSection(),
  ];
}

/* Questions to start from: context asked with no task answers with up to 8
   questions the index itself raises (names its references could not settle,
   files much of the code goes through, definitions nothing connects to,
   communities that refer outward more than inward). Each row names the
   signal behind it; it is a place to look, not a finding. */
const QUESTION_SIGNALS = {
  ambiguous_edges: 'Ambiguous references',
  bridge: 'Central file',
  isolated_symbol: 'Isolated definition',
  low_cohesion_community: 'Loosely held community',
};

function suggestedSection() {
  const out = h('div', null);
  const show = () => out.replaceChildren(pending(ask('context'), 'the suggested questions', suggestedBody, show));
  show();
  return h('section', { class: 'section', 'aria-label': 'Questions to start from' },
    h('h2', { text: 'Questions to start from' }),
    h('p', { class: 'sub', text: 'Drawn from what the index holds, mixed by kind. Each names the signal it came from: a place to look, not a finding.' }),
    out);
}

function suggestedBody(a) {
  if (a.failed) return emptyState(a);
  const rows = (a.items || []).filter((i) => i.kind === 'suggested_question');
  if (!rows.length) return nothing('No question to suggest', ...(a.notes || []).slice(-1));
  return h('ol', { class: 'suggested' }, rows.map((q) => {
    const why = q.why || '';
    const cut = why.indexOf(': ');
    const signal = cut > 0 ? why.slice(0, cut) : '';
    const evidence = cut > 0 ? why.slice(cut + 2) : why;
    return h('li', null,
      h('span', { class: 'qk', text: QUESTION_SIGNALS[signal] || signal || 'Signal' }),
      h('span', { class: 'qq', text: q.name || '' }),
      h('span', { class: 'qe', text: evidence }),
      q.path && h('a', { class: 'name', href: fileHref(q.path), text: q.path }));
  }));
}

/* A reading order for an unfamiliar codebase (tour): entry points first,
   each followed by what it calls. It walks every entry point, so it is asked
   for on a button rather than on every visit to Home. */
function tourSection() {
  const out = h('div', null,
    h('p', { class: 'sub', text: 'Entry points first (routes with a handler, main functions), each followed by what it calls, from relationships the index holds. Nothing is guessed.' }));
  const show = () => out.replaceChildren(pending(ask('tour', { limit: 6, depth: 2, width: 4 }), 'a reading order', tourBody, show));
  out.append(h('div', { class: 'actions' }, h('button', { class: 'btn quiet', type: 'button', onclick: show }, 'Show a reading order')));
  return h('section', { class: 'section', 'aria-label': 'Find your way around' }, h('h2', { text: 'Find your way around' }), out);
}

function tourBody(a) {
  if (a.failed) return emptyState(a);
  const stops = a.stops || [];
  if (!stops.length) return nothing('No entry point was found', a.summary || '');
  const at = (where) => { const m = /^(.*):(\d+)$/.exec(where || ''); return m ? [m[1], m[2]] : [where || '', '']; };
  return withAside(h('ol', { class: 'tour' }, stops.map((s) => {
    const [p, l] = at(s.where);
    return h('li', null,
      h('div', { class: 'tour-entry' }, symbolLink(s.entry, p, l), ' ', p ? whereCell(p, l) : ''),
      (s.routes || []).length ? h('p', { class: 'sub', text: `Serves ${s.routes.join(', ')}` }) : null,
      (s.steps || []).length ? h('ul', { class: 'tour-steps' }, s.steps.map((st) => h('li', { class: `depth-${Math.min(st.depth || 1, 3)}` },
        tierMark(st.confidence), ' ', h('span', { class: 'name', text: st.name }), ' ', h('span', { class: 'why', text: `called at ${st.called_at}` })))) : null);
  })), askNote(a));
}

/* A symbol is found by its exact name, as the symbol tool finds it, so a name
   typed in the wrong case finds no definition. The names that differ only in
   case are looked up through the graph tool (read-only, the same as every
   other page) and offered as such: never presented as the answer. Only a
   plain identifier is looked up, so nothing typed is ever put in the query. */
const IDENT = /^[A-Za-z_$][A-Za-z0-9_$]*$/;
async function caseVariants(q) {
  if (!IDENT.test(q) || q.length > 80) return [];
  const sql = `SELECT DISTINCT name FROM symbols WHERE index_run_id = (SELECT id FROM index_runs WHERE committed = 1) AND lower(name) = lower('${q}') AND name <> '${q}' ORDER BY name LIMIT 3`;
  return (await sqlRows(sql, 3)).map((r) => r.name).filter(Boolean);
}
async function variantDefinitions(q) {
  const names = await caseVariants(q);
  const found = await Promise.all(names.map((n) => call('symbol', { name: n }).then(must)));
  return names.map((name, i) => ({ name, items: found[i].items || [] })).filter((v) => v.items.length);
}

/* similarNames is the section of a search that is not about the exact name:
   definitions whose names start with the query, or, when none do, resemble it
   (a typo, a substring). The tool pages them by offset, in pages of its own
   size (it takes no limit); the button asks for the next page and the section
   says plainly that these are candidates. A failure is the caller's to show. */
const namesLike = (q, match, offset) => call('symbol', { name: q, match, ...(offset ? { offset } : {}) }).then(must);
async function similarNames(q, exactNames) {
  const ask = (match, offset) => namesLike(q, match, offset);
  let match = 'prefix';
  let first = await ask(match, 0);
  if (!(first.items || []).length) {
    match = 'fuzzy';
    first = await ask(match, 0);
  }
  const notExact = (i) => !(exactNames.has(i.name) && i.name === q);
  const firstItems = (first.items || []).filter(notExact);
  if (!firstItems.length) return null;
  const head = (cols) => h('thead', null, h('tr', null, ...cols.map((c) => h('th', { text: c }))));
  const row = (i) => h('tr', null,
    h('td', null, nameCell(i, i.path)),
    h('td', null, h('span', { class: 'kindtag', text: kindWord(i.kind) })),
    h('td', null, i.path ? fileLink(i.path, i.line) : ''));
  const body = h('tbody', null, firstItems.map(row));
  const status = h('p', { class: 'sub', role: 'status', 'aria-live': 'polite' });
  let next = (first.page || {}).next_offset || 0;
  const more = h('button', { class: 'btn quiet page-more', type: 'button', text: 'Show more names' });
  more.hidden = !next;
  more.addEventListener('click', async () => {
    more.disabled = true;
    status.textContent = '';
    try {
      const got = await ask(match, next);
      body.append(...(got.items || []).filter(notExact).map(row));
      next = (got.page || {}).next_offset || 0;
      more.hidden = !next;
    } catch (err) {
      status.textContent = `The next names could not be loaded: ${err.message}`;
    }
    more.disabled = false;
  });
  return h('section', { class: 'section', id: 'similar-names' },
    h('h2', { text: match === 'prefix' ? `Names starting with ${q}` : `Names resembling ${q}` }),
    h('p', { class: 'sub', text: match === 'prefix'
      ? 'Definitions whose names begin with what you typed, without regard to case.'
      : 'No name begins with that. These are close in spelling: a prefix, a substring or a typo away. Candidates, not the name you asked for.' }),
    h('div', { class: 'table-wrap' }, h('table', null, head(['Name', 'Kind', 'Where']), body)),
    more, status);
}

function searchView({ q }) {
  const results = h('div', null, loading(`Searching for ${q}`));
  // A query with a slash or a dot and no space may be a file's path. Asking
  // for the file is how the page learns whether there is one.
  const pathLike = /[/.]/.test(q) && !/\s/.test(q);
  Promise.allSettled([call('symbol', { name: q }).then(must), call('search', { query: q, limit: 15 }).then(must),
    pathLike ? call('outline', { path: q }) : Promise.reject(new Error('not a path'))])
    .then(async ([exact, text, file]) => {
      const out = [];
      // A question that failed is not a question answered with nothing. Each
      // is said on its own, and the page then never says "not found".
      const failures = [];
      if (exact.status === 'rejected') failures.push(['The definitions', exact.reason]);
      if (text.status === 'rejected') failures.push(['The text search', text.reason]);
      const defs = exact.status === 'fulfilled' ? (exact.value.items || []) : [];
      const hits = text.status === 'fulfilled' ? (text.value.items || []) : [];
      if (file.status === 'fulfilled' && !file.value.failed) {
        out.push(h('section', { class: 'section' },
          h('h2', { text: 'A file at this path' }),
          h('ul', { class: 'rows' }, h('li', null, h('a', { class: 'row-link', href: fileHref(q) },
            h('span', { class: 't', text: q }),
            h('span', { class: 's', text: 'What it holds, how often it changes and what changes with it.' }))))));
      }
      if (defs.length) {
        // A route and a table are found by their exact names like anything
        // else, and each row leads to the page for its own kind of thing.
        out.push(h('section', { class: 'section' },
          h('h2', { text: `Defined as ${q}` }),
          h('div', { class: 'table-wrap' }, h('table', null,
            h('thead', null, h('tr', null, h('th', { text: 'Name' }), h('th', { text: 'Kind' }), h('th', { text: 'Where' }))),
            h('tbody', null, defs.map((i) => h('tr', null,
              h('td', null, nameCell({ ...i, name: i.name || q }, i.path)),
              h('td', null, h('span', { class: 'kindtag', text: kindWord(i.kind) })),
              h('td', null, i.path ? fileLink(i.path, i.line) : ''))))))));
      }
      if (hits.length) {
        out.push(h('section', { class: 'section' },
          h('h2', { text: 'Mentioned in' }),
          h('p', { class: 'sub', text: 'Files whose text matches. A text match is not a relationship: it says the words appear, nothing more.' }),
          h('ul', { class: 'rows' }, hits.map((i) => h('li', { class: 'plain-row' },
            i.path ? fileLink(i.path) : h('span', { class: 'name', text: i.name || '' }),
            i.why && h('span', { class: 'why', text: ' ' + i.why }))))));
      }
      const orFail = (what, fallback) => (err) => { failures.push([what, err]); return fallback; };
      const similar = await similarNames(q, new Set(defs.map((i) => i.name || q))).catch(orFail('Names like it', null));
      if (similar) out.push(similar);
      const variants = defs.length ? [] : await variantDefinitions(q).catch(orFail('Names in another case', []));
      variants.forEach((v) => {
        out.push(h('section', { class: 'section' },
          h('h2', { text: `Defined as ${v.name}` }),
          h('p', { class: 'sub', text: `Nothing is named ${q} exactly. ${v.name} differs only in capitalisation; names are matched exactly.` }),
          h('div', { class: 'table-wrap' }, h('table', null,
            h('thead', null, h('tr', null, h('th', { text: 'Name' }), h('th', { text: 'Kind' }), h('th', { text: 'Where' }))),
            h('tbody', null, v.items.map((i) => h('tr', null,
              h('td', null, nameCell({ ...i, name: i.name || v.name }, i.path)),
              h('td', null, h('span', { class: 'kindtag', text: kindWord(i.kind) })),
              h('td', null, i.path ? fileLink(i.path, i.line) : ''))))))));
      });
      if (failures.length) {
        // One cause fails every question the same way: it is shown once.
        const once = [...new Map(failures.map((f) => [f[1].message, f])).values()];
        out.push(...(out.length ? once : once.slice(0, 1)).map(([what, err]) => failure(out.length ? what : 'This search', err)));
      } else if (!out.length) {
        out.push(emptyState(exact.value));
        out.push(h('p', { class: 'sub', text: 'Names are matched exactly, including case. Try the exact name of a function or type, a file\'s whole path, a route as it is written (GET /users), a table\'s name, or a word that appears in the code.' }));
      }
      results.replaceChildren(...out);
    });
  return [h('h1', { class: 'page-title', text: `Results for ${q}` }), results];
}

const SYMBOL_TABS = [
  { id: 'callers', label: 'Callers', tool: 'callers', arg: 'name', floor: true, lede: 'What calls it. Each row is a call site.' },
  { id: 'calls', label: 'Calls', tool: 'callees', arg: 'name', floor: true, lede: 'What it calls, inside this repository.' },
  { id: 'reach', label: 'What could break', tool: 'impact', arg: 'symbol', floor: true, lede: 'Everything a change to it can reach, nearest first.' },
  { id: 'tests', label: 'Tests', tool: 'tests', arg: 'symbol', lede: 'Tests that reach it. Run the ones found through a call first.' },
  { id: 'types', label: 'Type hierarchy', tool: 'implementations', arg: 'name', lede: 'What it implements or extends, and what is built on it.' },
  { id: 'owners', label: 'Owners', tool: 'owners', arg: 'symbol', lazy: true, lede: 'Who has recently changed the code a change to it reaches, and how many people hold its own file. Names only, never addresses.' },
];

// The symbol page's own requests share one signal. Each draw of the page
// aborts the previous draw's, so an answer that is still in flight for a
// symbol the reader has left never lands on the page that replaced it.
let symbolRun = null;

function symbolView({ name, path, line, tab = 'callers', floor = '' }) {
  if (symbolRun) symbolRun.abort();
  const run = new AbortController();
  symbolRun = run;
  const { signal } = run;
  remember(name, symbolHref(name, path, { line }));
  const header = h('div', { class: 'symbol-head' }, h('p', { class: 'crumb busy', text: 'Looking it up' }));
  const verdict = h('p', { class: 'verdict' });
  const caveat = h('div', { class: 'verdict-note' });
  // A tab change redraws the page; the header, verdict and caveat above the
  // tabs are the same answers, so hold their heights until they are filled
  // again, and the tabs do not jump down when the answers arrive.
  if (render.last === `s/${name}`) {
    for (const [now, was] of [[header, $('#view .symbol-head')], [verdict, $('#view .verdict')], [caveat, $('#view .verdict-note')]]) {
      if (was && was.offsetHeight > 0) { now.style.minHeight = `${was.offsetHeight}px`; now.classList.add('is-held'); }
    }
  }
  const panel = h('div', { role: 'tabpanel', id: 'tabpanel' });
  const cache = new Map();

  // The tool lists the definitions of a shared name a page at a time. When the
  // one this page is about is not on the first page, its file is asked for.
  const looked = call('symbol', { name }).then(must).then((a) => {
    const here = (a.items || []).some((i) => !path || (i.path || '').includes(path));
    if (here || !(a.page || {}).next_offset) return a;
    return call('symbol', { name, within: path }).then(must).then((b) => ({ ...a, items: [...(b.items || []), ...(a.items || [])] }));
  });
  const defined = looked.then((a) => {
    const inPath = (a.items || []).filter((i) => !path || (i.path || '').includes(path));
    return inPath.find((i) => !line || String(i.line) === String(line)) || inPath[0] || (a.items || [])[0] || null;
  }).catch(() => null);
  looked.then((a) => {
    const inPath = (a.items || []).filter((i) => !path || (i.path || '').includes(path));
    const def = inPath.find((i) => !line || String(i.line) === String(line)) || inPath[0] || (a.items || [])[0];
    // A table and a route are also found by name, and each has a page made
    // for it. The tag says so, where a reader landing here would look.
    const own = def && def.kind === 'table' ? h('a', { class: 'tag', href: tableHref(name) }, 'See what reads and writes this table')
      : def && def.kind === 'endpoint' ? h('a', { class: 'tag', href: routeHref(name, def.path) }, 'See what this route reaches') : null;
    const serves = h('span', { class: 'tags' });
    header.replaceChildren(...[
      h('p', { class: 'crumb' }, def ? fileLink(def.path, def.line) : 'Not found in the index',
        def && def.path && def.kind !== 'table' && ' ', def && def.path && def.kind !== 'table' && h('a', { class: 'src-open', href: sourceHref(def.path, def.line), text: 'Read the source' })),
      h('div', { class: 'entity' }, h('h1', { text: name }), def && def.kind && h('span', { class: 'tag', text: kindWord(def.kind) }),
        (a.items || []).length > 1 && h('span', { class: 'tag', text: `${a.items.length}${(a.page || {}).next_offset ? '+' : ''} definitions share this name` }), own, serves),
      def && path && !(def.path || '').includes(path) && h('p', { class: 'sub', text: `Nothing named ${name} is in ${path} now. This is the one in ${def.path}.` }),
      invariantsBanner(a),
    ].filter(Boolean));
    if (!def) verdict.textContent = 'Not found in the index.';
    // A function that answers a route says so, and leads to the route's page.
    if (def) {
      // The tool lists 50 routes a page; ask for the ones this function's name appears in.
      ask('endpoints', { query: name, limit: 200 }).then((eps) => {
        const mine = (eps.items || []).map(endpointOf).filter((e) => e.handler === name && (e.handlerPath === def.path));
        serves.replaceChildren(...mine.slice(0, 3).map((e) => h('a', { class: 'tag', href: routeHref(e.signature, e.path) }, `Answers ${e.signature}`)));
      }).catch(() => { /* the tag is an extra; the page stands without it */ });
    }
  }).catch((err) => header.replaceChildren(failure('This symbol', err)));

  // Every tab's answer is asked for at once. Each is a few milliseconds, and
  // it puts a count on each tab, so the reader sees the size of an answer
  // before choosing to read it. The promises are kept and reused by the tab.
  // Every one of these tools takes path and line, so the definition the page
  // is about is the definition each tab asks about. A name shared by several
  // definitions comes back as a list of them to choose from.
  const selector = () => {
    const a = {};
    if (path) a.path = path;
    if (line) a.line = Number(line);
    return a;
  };
  // Only the open tab asks for its rows. The others ask for their count
  // (count_only), so a symbol with thousands of callers does not send the rows
  // of five tabs to be read one. A tab opened later fetches its own body.
  const preload = (t, rows) => call(t.tool, { [t.arg]: name, ...selector(), ...(rows ? {} : { count_only: true }) }, { signal });
  const withRows = new Set();
  for (const t of SYMBOL_TABS) {
    if (t.lazy) continue;
    const rows = t.id === tab;
    if (rows) withRows.add(t.id);
    cache.set(t.id, preload(t, rows));
  }

  // The one-sentence answer: the judgement from impact, and how many
  // tests reach the symbol. It stays one sentence whatever the index can vouch
  // for. When it cannot vouch for the numbers, the sentence says how (at
  // least, or recorded), a line under it says why in plain words, and the
  // tool's own explanation is one click away; the reach tab's "What this
  // answer cannot see" lists every reason. Printing the tool's whole first
  // line as the heading put eighty words where one sentence belongs.
  Promise.allSettled([cache.get('reach'), cache.get('tests')]).then(([reach, tests]) => {
    if (reach.status !== 'fulfilled') return;
    const r = reach.value;
    const rel = r.reliability || {};
    const level = rel.level || 'unknown'; // no level is not a good one
    // "45 direct, 535 indirect; at least 6 more ... Risk moderate or higher (...)":
    // the counts and the risk can have a clause between them.
    const m = REACH_SENTENCE.exec(r.summary || '');
    if (!m || level === 'none') {
      if (!verdict.textContent) verdict.textContent = 'The index cannot say what a change to it would reach.';
      caveat.replaceChildren(...caveatFor(level, rel.lead || r.summary || ''));
      return;
    }
    const [, direct, indirect, risk, orHigher, riskWhy] = m;
    const floor = level === 'incomplete' || level === 'low';
    const atLeast = floor ? 'at least ' : '';
    const parts = ['Used directly by ', h('b', { text: `${atLeast}${direct} symbol${direct === '1' ? '' : 's'}` }),
      '. A change can reach ', h('b', { text: `${atLeast}${plural(Number(direct) + Number(indirect), 'symbol')}` })];
    const n = tests.status === 'fulfilled' ? ((tests.value.page || {}).total ?? (tests.value.items || []).length) : 0;
    if (n) parts.push(', and ', h('b', { text: `${n}${tests.value.truncated ? '+' : ''} test${n === 1 ? '' : 's'}` }), ' reach it');
    parts.push(risk === 'unknown' ? '. Its risk could not be judged.' : `. Risk is ${risk}${orHigher ? ' or higher' : ''}.`);
    verdict.replaceChildren(...parts);
    if (level !== 'good') caveat.replaceChildren(...caveatFor(level, rel.lead || ''));
    else if (orHigher && riskWhy) caveat.replaceChildren(h('p', { text: `The risk is a floor: ${riskWhy}.` }));
  });

  const countSlots = new Map(SYMBOL_TABS.map((t) => [t.id, h('span', { class: 'c', id: `count-${t.id}` })]));
  const tabs = h('div', { class: 'tabs', role: 'tablist', 'aria-label': `Views of ${name}` },
    SYMBOL_TABS.map((t) => h('button', {
      role: 'tab', type: 'button', id: `tab-${t.id}`, 'aria-controls': 'tabpanel',
      'aria-selected': String(t.id === tab), tabindex: t.id === tab ? '0' : '-1',
      onclick: () => go({ tab: t.id }),
    }, t.label, countSlots.get(t.id))));
  for (const t of SYMBOL_TABS) {
    if (!cache.has(t.id)) continue;
    cache.get(t.id).then((a) => {
      // The slot is this draw's own element, not looked up by id: an answer
      // that arrives after the page was redrawn writes into a detached node.
      const slot = countSlots.get(t.id);
      if (signal.aborted) return;
      // The counted total when the tool gives one; a list of candidates is not
      // a count of anything.
      // A refusal because the name has no definition of the kind the tab is
      // about (kind_not_indexed) counted nothing either, and a 0 there reads as
      // an answer.
      if (a.failed || a.outcome === 'ambiguous_name' || a.outcome === 'kind_not_indexed') slot.textContent = '?';
      else if (t.id === 'callers' && a.page && typeof a.page.total === 'number') {
        // A row is a call site; a caller can call from several. Callers are
        // counted only when every call site is in hand, so a count from part
        // of them never reads as the whole.
        const total = a.page.total;
        const items = a.items || [];
        const sites = `${total} call site${total === 1 ? '' : 's'}`;
        // Prefer the server's count (plan 1 Task 9 adds `caller_counts`
        // {callers, call_sites}); fall back to counting a complete page.
        const cc = a.caller_counts;
        const callers = cc && typeof cc.callers === 'number' ? cc.callers
          : items.length >= total && !a.truncated ? new Set(items.map((i) => `${i.name}\u0000${i.path}`)).size : 0;
        slot.textContent = callers ? `${sites} · ${callers} caller${callers === 1 ? '' : 's'}` : sites;
      }
      else if (a.page && typeof a.page.total === 'number') slot.textContent = String(a.page.total);
      else slot.textContent = `${(a.items || []).length}${a.truncated ? '+' : ''}`;
    }).catch(() => { if (!signal.aborted) countSlots.get(t.id).textContent = '?'; });
  }
  // Arrow keys move between tabs, as the tab pattern expects.
  tabs.addEventListener('keydown', (e) => {
    if (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') return;
    const i = SYMBOL_TABS.findIndex((t) => t.id === tab);
    const next = SYMBOL_TABS[(i + (e.key === 'ArrowRight' ? 1 : SYMBOL_TABS.length - 1)) % SYMBOL_TABS.length];
    go({ tab: next.id }, true);
  });

  function go(change, focusTab) {
    const p = new URLSearchParams();
    if (path) p.set('path', path);
    if (line) p.set('line', line);
    const next = { tab, floor, ...change };
    if (next.tab !== 'callers') p.set('tab', next.tab);
    if (next.floor) p.set('floor', next.floor);
    const qs = p.toString();
    sessionStorage.setItem('graphlume.focusTab', focusTab ? next.tab : '');
    location.hash = `#/s/${encodeURIComponent(name)}${qs ? '?' + qs : ''}`;
  }

  const spec = SYMBOL_TABS.find((t) => t.id === tab) || SYMBOL_TABS[0];
  const args = { [spec.arg]: name, ...selector() };
  // The same four levels as the map's control (map.js drawBar): proven only,
  // at least very likely, at least uncertain, everything. 'low' is everything.
  const level = floor === 'low' ? '' : floor;
  if (spec.floor && level) args.min_confidence = level;

  const FLOORS = [['exact', 'Proven only'], ['high', `≥ ${TIERS.high.label}`], ['medium', `≥ ${TIERS.medium.label}`], ['', 'All']];
  const filter = spec.floor && h('div', { class: 'seg', role: 'group', 'aria-label': 'Which relationships to show' },
    FLOORS.map(([value, label]) => h('button', {
      type: 'button', title: TIERS[value || 'low'].use, 'aria-pressed': String(level === value), onclick: () => go({ floor: value }),
    }, label)));

  panel.setAttribute('aria-labelledby', `tab-${spec.id}`);
  panel.append(h('div', { class: 'panel-head' }, h('p', { text: spec.lede }), filter), loading('Reading the index'));
  // Unfiltered, the tab shows the answer already fetched for its count.
  // A row on Callers or Calls links to the route that connects it to this
  // symbol (trace, on the Path Explorer): "why does this call that?".
  const isSymbol = (i) => hrefFor(i, i.path).startsWith('#/s/');
  const whyFor = {
    callers: (i) => (isSymbol(i) ? pathHref(i.name, name, i.path, path) : ''),
    calls: (i) => (isSymbol(i) ? pathHref(name, i.name, path, i.path) : ''),
  };
  (level || !withRows.has(spec.id) ? call(spec.tool, args) : cache.get(spec.id))
    .then((a) => { panel.lastChild.replaceWith(spec.id === 'owners' ? ownersPanel(a, defined) : answerBlock(a, { whyLink: whyFor[spec.id] })); })
    .catch((err) => { panel.lastChild.replaceWith(failure(spec.label, err)); });

  queueMicrotask(() => {
    const want = sessionStorage.getItem('graphlume.focusTab');
    if (want) { sessionStorage.removeItem('graphlume.focusTab'); const b = $(`#tab-${want}`); if (b) b.focus(); }
  });
  return [header, verdict, caveat, tabs, panel];
}

/* Owners: the people owners names (who changed what a change here reaches)
   and the bus factor of the definition's own file (busfactor). */
function ownersPanel(a, defined) {
  if (a.failed || !(a.items || []).length) return answerBlock(a);
  const w = a.history_window || {};
  const window = w.commits
    ? `From ${plural(w.commits, 'commit')}${w.from ? ` between ${w.from} and ${w.to}` : ''}${w.partial ? ', where the history was cut short' : ''}.`
    : '';
  const bus = h('div', { class: 'note' }, h('h3', { text: 'Bus factor of its file' }), h('p', { class: 'busy', text: 'Reading the history of its file' }));
  defined.then((def) => {
    if (!def || !def.path) { bus.lastChild.replaceWith(h('p', { text: 'The definition was not found, so its file could not be measured.' })); return null; }
    return read('busfactor', { path: def.path, files: true, min_commits: 1, limit: 1 }).then((b) => {
      const row = (b.items || [])[0];
      bus.lastChild.replaceWith(h('p', { text: row ? `${def.path}: ${row.why}` : `${def.path} has too few commits to measure.` }));
    });
  }).catch((err) => bus.lastChild.replaceWith(h('p', { text: `Its file could not be measured. ${err.message}` })));
  return h('div', { class: 'with-aside' },
    h('div', null, h('p', { class: 'sub', text: `${foundLine(a)} ${window}`.trim() }), itemsTable(a.items, { relationship: false, why: 'What they changed' })),
    h('aside', null, bus, limitsNote(a), askNote(a)));
}

// ---------------------------------------------------------------- a file, a route, a table

/*
  tabbed draws the facets of one thing: a tab for each, with its count, and the
  panel of the one chosen. The tab is kept in the address, so a reload and the
  back button return to it.

  A tab is { id, label, lede, count, panel }. count is a promise of the figure
  on the tab; panel builds the chosen tab's content. Both read through ask(),
  so the count and the panel are one question, asked once.
*/
function tabbed(base, params, tabs, label) {
  const current = tabs.find((t) => t.id === params.tab) || tabs[0];
  const go = (id, focus) => {
    const p = new URLSearchParams(params);
    if (id === tabs[0].id) p.delete('tab'); else p.set('tab', id);
    try { sessionStorage.setItem('graphlume.focusTab', focus ? id : ''); } catch { /* focus stays where it was */ }
    location.hash = withQuery(base, Object.fromEntries(p));
  };
  const list = h('div', { class: 'tabs', role: 'tablist', 'aria-label': label }, tabs.map((t) => {
    const figure = h('span', { class: 'c' });
    // A count that could not be read is a question mark, never a blank or a 0.
    Promise.resolve(t.count).then((n) => { if (n != null) figure.textContent = String(n); }).catch(() => { figure.textContent = '?'; });
    return h('button', {
      role: 'tab', type: 'button', id: `tab-${t.id}`, 'aria-controls': 'tabpanel',
      'aria-selected': String(t === current), tabindex: t === current ? '0' : '-1', onclick: () => go(t.id),
    }, t.label, figure);
  }));
  // Arrow keys move between tabs, as the tab pattern expects.
  list.addEventListener('keydown', (e) => {
    if (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') return;
    const i = tabs.indexOf(current);
    go(tabs[(i + (e.key === 'ArrowRight' ? 1 : tabs.length - 1)) % tabs.length].id, true);
  });
  const panel = h('div', { role: 'tabpanel', id: 'tabpanel', 'aria-labelledby': `tab-${current.id}` },
    h('div', { class: 'panel-head' }, h('p', { text: current.lede })), current.panel());
  queueMicrotask(() => {
    let want = '';
    try { want = sessionStorage.getItem('graphlume.focusTab'); sessionStorage.removeItem('graphlume.focusTab'); } catch { /* nothing to restore */ }
    const button = want && $(`#tab-${want}`);
    if (button) button.focus();
  });
  return [list, panel];
}

/* pending holds a place until a promise settles, then shows what draw makes
   of the value. `what` names the thing in the sentence a reader sees. */
function pending(promise, what, draw, retry) {
  const box = h('div', null, loading(`Reading ${what}`));
  promise.then((value) => box.replaceChildren(...[draw(value)].flat().filter(Boolean)))
    .catch((err) => box.replaceChildren(failure(what.charAt(0).toUpperCase() + what.slice(1), err, retry)));
  return box;
}

const withAside = (main, ...notes) => h('div', { class: 'with-aside' }, h('div', null, main), h('aside', null, notes));
const note = (title, ...kids) => h('div', { class: 'note' }, h('h3', { text: title }),
  kids.filter(Boolean).map((k) => (k.nodeType ? k : h('p', { text: k }))));
// nounFor is a list's plural noun, or its singular when the list holds one.
const nounFor = (n, nouns) => (Number(n) !== 1 ? nouns : nouns.replace(/ies$/, 'y').replace(/(ch|sh|x|ss)es$/, '$1').replace(/([^s])s$/, '$1'));
const plural = (n, one, many = one + 's') => `${Number(n).toLocaleString('en-US')} ${Number(n) === 1 ? one : many}`;
const count = (answer, rows) => (answer.failed ? '?' : `${rows.length}${answer.truncated ? '+' : ''}`);

/* A metric card, as the Index Health and Tool Activity pages draw them. */
const metric = (value, label, sub = '', tone = 'val-ink') => h('div', { class: 'metric-card' },
  h('div', { class: `card-val ${tone}`, text: String(value) }),
  h('div', { class: 'card-lbl', text: label }),
  sub && h('div', { class: 'card-sub', text: sub }));

/* A table of plain cells, for answers that are not the item envelope (the
   report tools answer with their command's own JSON). */
function simpleTable(headings, rows) {
  return h('div', { class: 'table-wrap' }, h('table', null,
    h('thead', null, h('tr', null, headings.map((c) => h('th', { text: c })))),
    h('tbody', null, rows.map((cells) => h('tr', { class: 'row-52' }, cells.map((c) => h('td', null, c)))))));
}

/* A list a report tool answered whole, shown a page at a time with the same
   sentence and button pagedInventory uses, so no page shows the first rows
   of a list as if they were all of it. */
const FIRST_ROWS = 50;
function clientPaged(rows, noun, draw) {
  const count = h('p', { class: 'sub page-count', role: 'status', 'aria-live': 'polite' });
  const more = h('button', { class: 'btn quiet page-more', type: 'button' }, `Load ${MORE_ROWS} more`);
  const slot = h('div');
  let shown = 0;
  const show = (n) => {
    shown = Math.min(rows.length, n);
    slot.replaceChildren(draw(rows.slice(0, shown)));
    count.textContent = `Showing ${shown.toLocaleString('en-US')} of ${rows.length.toLocaleString('en-US')} ${nounFor(rows.length, noun)}`;
    more.hidden = shown >= rows.length;
  };
  more.addEventListener('click', () => show(shown + MORE_ROWS));
  show(FIRST_ROWS);
  return h('div', null, count, slot, more);
}

/* endpointOf reads one row of endpoints. The tool names the function
   that answers a route in a sentence, "handler: name (file)". When it names
   none, the route is real and only its function is unknown. */
function endpointOf(item) {
  // "handler: name (file) · runs first: a, b · not in the OpenAPI spec": the
  // parts after the first are remarks, and any of them can be absent. A
  // handler written in place is named by its line, "(inline handler line 24)".
  const [first, ...remarks] = String(item.why || '').split(' · ');
  const m = /^handler: (\(inline handler line \d+\)|\S+)(?: \(([^)]+)\))?$/.exec(first);
  const before = remarks.map((r) => /^(?:runs first|guards, in order): ([^;]+)/.exec(r)).filter(Boolean).map((r) => r[1]);
  const unbound = /^no handler recorded: (.+)$/.exec(first);
  const spaceIdx = (item.name || '').indexOf(' ');
  const method = spaceIdx > 0 ? item.name.slice(0, spaceIdx) : 'ANY'; // no verb stated: never guess one
  const routePath = spaceIdx > 0 ? item.name.slice(spaceIdx + 1) : (item.name || '');
  return {
    method,
    routePath,
    signature: item.name || '',
    declPath: item.path || '',
    declLine: item.line,
    // Where the route is declared, under the names the route and file pages read.
    path: item.path || '',
    line: item.line,
    handler: m ? m[1] : '', // empty reads as "not recorded", never as a link
    handlerPath: m && m[2] ? m[2] : (item.path || ''),
    confidence: item.confidence || '',
    guards: m ? before.join(', ') : '',
    // Why no function is linked: an inline handler, or one handed on to a wrapper.
    unbound: unbound ? unbound[1].replace(/^(an inline handler), .*/, '$1').replace(/^the route hands (\S+) to the framework.*/, 'wrapped by $1') : '',
  };
}

/* Some questions take a name and no file. When several definitions share the
   name, the one in this file is asked for by its full name instead. */
function exactName(name, path) {
  return ask('symbol', { name }).then((a) => {
    const items = a.items || [];
    const here = items.find((i) => i.path === path);
    return items.length > 1 && here && here.fqn ? here.fqn : name;
  }).catch(() => name);
}

// ---------------------------------------------------------------- following calls

/* How many pairs a page follows before it is asked to. Each is one question to
   the index; a service with three hundred routes should not be asked three
   hundred questions because someone opened a page. */
const FOLLOW_LIMIT = 40;
const TIER_ORDER = ['low', 'medium', 'high', 'exact'];

/* follow asks, for each pair, whether the index can walk from one thing to the
   other through the calls it connected: the question trace answers. Pairs
   that ask the same question (every route one handler answers) share it.
   tick reports progress, so the reader watches a count and not a spinner.

   Each row comes back with a chain, or without one, or with unchecked: the
   reason the question was not answered. A row that was not checked is not a
   row without a route, and no page counts it as one. */
function follow(pairs, tick) {
  let done = 0;
  return each(pairs, async (pair) => {
    let found;
    try { found = await traceTo(pair.args); } catch (err) { found = { answer: null, unchecked: err.message }; }
    done += 1;
    if (tick) tick(done, pairs.length);
    return { ...pair, ...found, chain: chainOf(found.answer) };
  });
}

/* traceTo asks trace one question. A name several definitions share is
   answered with the definitions and no route. When the page knows which one
   it means (the function in the handler's file, the definitions that are
   tables), each of those is asked about by its path and line; otherwise the
   question stays unanswered and says so. */
const TRACE_PLACES = 12;
async function traceTo(args) {
  const answer = await read('trace', args);
  if (answer.outcome !== 'ambiguous_name') return { answer };
  const side = /\bfrom_path\b/.test(answer.summary || '') ? 'from' : 'to';
  const unchecked = `${args[side]} names several definitions, and which one is meant could not be told.`;
  if (args[`${side}_line`]) return { answer: null, unchecked };
  const places = (answer.items || []).filter((i) => (side === 'to' ? /^table\b/.test(i.why || '') : i.path === args.from_path));
  if (!places.length || places.length > TRACE_PLACES || (side === 'from' && places.length > 1)) return { answer: null, unchecked };
  const found = [];
  for (const p of places) {
    const got = await traceTo({ ...args, [`${side}_path`]: p.path, [`${side}_line`]: p.line });
    if (chainOf(got.answer)) return got;
    found.push(got);
  }
  return found.find((f) => f.unchecked) || found[0];
}

/* chainOf turns the hops of the first, shortest route into the names along it,
   the weakest link, and how the last step touches its target. Only a hop,
   "a -> b", is part of a route: any other row is something else the tool said. */
function chainOf(answer) {
  if (!answer || answer.failed) return null;
  const all = (answer.items || []).filter((x) => / -> /.test(x.name || ''));
  const first = all.filter((x) => /^route 1,/.test(x.why || ''));
  const hops = first.length ? first : all;
  if (!hops.length) return null;
  // A hop into an implementation writes "Store.Create ()" and
  // "Store.Create (store.go)"; the name is the part before the brackets.
  const bare = (n) => String(n || '').replace(/(\S) \([^()]*\)$/, '$1');
  const names = [];
  hops.forEach((x, i) => {
    const [from, to] = String(x.name || '').split(' -> ');
    if (i === 0) names.push(bare(from));
    names.push(bare(to));
  });
  const tiers = hops.map((x) => x.confidence).filter(Boolean).sort((a, b) => TIER_ORDER.indexOf(a) - TIER_ORDER.indexOf(b));
  return { names, weakest: tiers[0] || '', access: hops[hops.length - 1].kind || '' };
}

/* The chain as a reader follows it: each function a link to its page, the
   table at the end a link to the table's page unless this is that page. */
function chainCell(chain, { tableAtEnd = true } = {}) {
  const last = chain.names.length - 1;
  return h('span', { class: 'chain' }, chain.names.map((n, i) => [
    i > 0 && h('span', { class: 'arrow', text: ' → ' }),
    i === last ? (tableAtEnd ? h('a', { class: 'name', href: tableHref(n), text: n }) : h('span', { class: 'name', text: n })) : symbolLink(n),
  ]));
}

const ACCESS_WORDS = { reads: 'reads it', writes: 'writes to it', calls: 'calls it' };
const accessWord = (kind) => ACCESS_WORDS[kind] || kindWord(kind);

const followCaveat = 'A chain is followed only through calls the index connected, and at most six calls deep. One call it could not connect breaks the chain, so a missing row is not proof of no connection.';

function followAsk(sample, per) {
  return note('Ask your agent the same thing',
    `It gets this by calling trace once for each ${per}.`,
    sample && copyable(commandFor('trace', sample)));
}

/* askedOnce keeps the first FOLLOW_LIMIT different questions among the pairs,
   and every pair that asks one of them, unless the reader asked for all. */
function askedOnce(pairs, all) {
  if (all) return pairs;
  const questions = new Set();
  return pairs.filter((p) => {
    const q = JSON.stringify(p.args);
    if (!questions.has(q) && questions.size >= FOLLOW_LIMIT) return false;
    questions.add(q);
    return true;
  });
}

/* The figure for a followed list: "?" while nothing was found and something
   was left unchecked, "3+" when more may be found. */
const foundCount = (n, partial) => (partial ? (n ? `${n}+` : '?') : String(n));

/* What was not checked, in one line, with the reason the index gave. */
const uncheckedLine = (rows, noun) => rows.length > 0
  && h('p', { class: 'sub', text: `${plural(rows.length, noun)} could not be checked: ${rows[0].unchecked}` });

/* A count that fills in as a follow proceeds. */
function progress(noun) {
  const line = h('p', { class: 'sub busy', text: `Checking each ${noun}` });
  return { line, tick: (done, total) => { line.textContent = `Checked ${done} of ${total} ${noun}s`; } };
}

// ---------------------------------------------------------------- file page

/* The history tool ranks files. Asked about one file, its note on how to read
   a ranking has nothing to say, and is left out. */
const withoutRankingNote = (a) => ({ ...a, notes: (a.notes || []).filter((n) => !/^The score orders this list/.test(n)) });

/* fileHistory reads this file's own row out of hotspots: how much it
   holds, how much leans on it, how often it changes. */
function fileHistory(answer, path) {
  const row = (answer.items || []).find((i) => i.kind === 'file' && i.path === path);
  const span = (/last (\d+) commit/.exec(answer.summary || '') || [])[1] || '';
  if (!row) return { span };
  const m = /(\d+) commit\(s\), ([^,]+), (\d+) symbol\(s\), (\d+) inbound relationship\(s\)(?:, last changed (\S+))?/.exec(row.why || '');
  return { span, found: true, raw: row.why || '', commits: m && m[1], definitions: m && m[3], uses: m && m[4], last: m && m[5] };
}

/*
  changePartners finds the files committed together with one file.

  The history tool names partners only for the files it ranks, and only
  partners inside the folder it was asked about. Asked about one file alone it
  can therefore name none. So the question is put to the whole repository
  first, then to each folder on the way down to the file, and the widest search
  that ranks this file is the one shown. The page says which that was, because
  a search of one folder cannot see a partner outside it.
*/
async function changePartners(path) {
  const folders = path.split('/').slice(0, -1);
  const scopes = ['', ...folders.map((_, i) => `${folders.slice(0, i + 1).join('/')}/`)];
  let answer = null;
  for (const scope of scopes) {
    answer = withoutRankingNote(await read('hotspots', { ...(scope ? { path: scope } : {}), limit: 50, include_tests: true }));
    const items = answer.items || [];
    const at = items.findIndex((i) => i.kind === 'file' && i.path === path);
    let end = at + 1;
    while (at >= 0 && end < items.length && items[end].kind === 'changes_with') end += 1;
    // A file at the very end of an answer that was cut short may have lost
    // its partners with the rest; the next, narrower search will hold them.
    if (at >= 0 && !(answer.truncated && end === items.length)) {
      return { answer, scope, found: true, partners: items.slice(at + 1, end) };
    }
  }
  return { answer, scope: '', found: false, partners: [] };
}

/* The file's one-sentence answer: how much it holds, how much leans on it and
   how often it changes. All three figures are the history tool's. */
function fileSentence(f) {
  if (!f.found) {
    return [`No history to show for this file. The history covers files that hold definitions and were changed in the last ${f.span || 'few hundred'} commits.`];
  }
  if (!f.commits) return [f.raw];
  const them = f.definitions === '1' ? 'it' : 'them';
  return ['Holds ', h('b', { text: plural(f.definitions, 'definition') }), '. ',
    ...(Number(f.uses) ? [`Code in other files uses ${them} in `, h('b', { text: plural(f.uses, 'place') }), '. ']
      : [`Nothing in another file is known to use ${them}. `]),
    'Changed in ', h('b', { text: `${f.commits} of the last ${plural(f.span, 'commit')}` }), f.last ? `, most recently on ${f.last}.` : '.'];
}

/* Words that open a line of code in most languages and name nothing. */
const NOT_NAMES = new Set(('package import from export default return func function def class struct interface type const var let '
  + 'public private protected static final void async await new this self extends implements string int bool error nil null true false')
  .split(' '));

/* Names in a file's opening lines that the index confirms are defined in that
   file become links to their pages. Each word is put to the index, and only an
   exact name defined in this file is linked, so no link here is a guess. */
function linkDefinitions(code, text, path, done) {
  const lines = text.split('\n').filter((l) => !/^\s*(\/\/|#|\*|\/\*|--|"""|''')/.test(l));
  const words = [...new Set(lines.join('\n').match(/[A-Za-z_][\w]{2,}/g) || [])].filter((w) => !NOT_NAMES.has(w)).slice(0, 30);
  each(words, (w) => ask('symbol', { name: w })
    .then((a) => ((a.items || []).some((i) => i.path === path) ? w : null)).catch(() => null))
    .then((found) => {
      const names = found.filter(Boolean);
      if (names.length) {
        const parts = text.split(new RegExp(`\\b(${names.join('|')})\\b`));
        code.replaceChildren(...parts.map((part, i) => (i % 2 ? symbolLink(part, path) : part)));
      }
      done(names.length);
    });
}

/* How the file opens. The outline tool returns its first lines and stops, and
   the page says so in the place the reader would otherwise assume the rest. */
function outlinePanel(a, path, next) {
  if (a.failed) return answerBlock(a, { aside: next });
  const text = String(((a.items || [])[0] || {}).excerpt || '');
  const cut = /… \(truncated\)\s*$/.test(text);
  const body = text.replace(/\n?… \(truncated\)\s*$/, '');
  const shown = body.split('\n').length;
  const code = h('code', { text: body });
  const linked = h('p', { class: 'sub' });
  linkDefinitions(code, body, path, (n) => {
    if (n) {
      linked.textContent = n === 1 ? 'One name in these lines is defined in this file. It is a link to its page.'
        : `${n} names in these lines are defined in this file. Each is a link to its page.`;
    }
  });
  const limits = cut ? { ...a, notes: [`Cut short: only the first ${shown} lines of the outline are returned.`, ...(a.notes || [])] } : a;
  return withAside([
    h('pre', { class: 'outline', tabindex: '0', role: 'region', 'aria-label': `The start of ${path}` }, code),
    linked,
    cut && h('p', { class: 'sub', text: `These are its first ${shown} lines. The answer stops there, so what the file defines further down is not listed on this page. This prints all of it:` }),
    cut && copyable(`graphlume outline ${path}`),
  ], limitsNote(limits), askNote(a), next);
}

function partnersPanel(found, next) {
  const a = found.answer;
  const rows = found.partners.map((p) => {
    const m = /in (\d+) of its (\d+) commit/.exec(p.why || '');
    return h('tr', null, h('td', null, fileLink(p.path)),
      h('td', null, h('span', { class: 'why', text: m ? `${m[1]} of the ${plural(m[2], 'commit')} that changed this file` : (p.why || '') })));
  });
  const where = found.scope
    ? `Only files under ${found.scope} were searched: that is the widest search in which this file is ranked. A partner outside that folder would not appear.`
    : 'The whole repository was searched.';
  const main = !found.found
    ? nothing('No change partners to show for this file',
      'Partners are worked out only for the files that change most, and this file is not among them in the repository or in its own folder. Either no recent commit touched it, or it holds no definitions, or many files near it change more often.',
      'This prints the ranking for its folder:', copyable(`graphlume hotspots --include-tests${a && a.args.path ? ` --path ${a.args.path}` : ''}`))
    : rows.length
      ? [h('div', { class: 'table-wrap' }, h('table', null,
        h('thead', null, h('tr', null, h('th', { text: 'File' }), h('th', { text: 'Changed together in' }))), h('tbody', null, rows))),
      h('p', { class: 'sub', text: where })]
      : nothing('No file changes together with this one often enough to list',
        'It was committed on its own, or with a different set of files each time.', where,
        'Commits that touch a great many files at once are left out: they pair everything with everything.');
  return withAside(main, limitsNote(found.scope ? { ...a, notes: [`Only files under ${found.scope} were searched.`, ...(a.notes || [])] } : a), askNote(a), next);
}

function unusedPanel(a, rows, next) {
  if (a.failed) return answerBlock(a, { aside: next });
  const main = rows.length
    ? itemsTable(rows, { relationship: 'Kind', why: 'Why it is listed', pathOnName: true, lineOnly: true })
    : a.truncated ? nothing('Nothing unused was found so far', 'The answer was cut short, so this file may hold more than was looked at.')
      : nothing('Everything defined here is used somewhere, as far as the index can tell',
        'Nothing in this file is without a caller in the index. That says the index found a use for each definition, not that every use is a good one.');
  return withAside(main, limitsNote(a), askNote(a), next);
}

function fileRoutesPanel(a, rows, next) {
  const main = rows.length ? [!a.whole && h('p', { class: 'sub', text: `The first ${rows.length} of ${a.total} are shown.` }), routesTable(rows)]
    : nothing('No route is declared in this file or answered from it',
      (a.items || []).length ? 'The index found routes elsewhere in this repository.' : (a.notes || [])[0],
      h('p', null, h('a', { href: '#/explore', text: 'See every route the index found' })));
  return withAside(main, limitsNote(a), askNote(a), next);
}

/* The source of one file, as the index stored it: redacted when it was
   indexed, read from the index and not from the working copy. Lines are
   numbered, each number is a link that marks the line (?line=N), and a long
   file is read a window at a time. */
const SOURCE_WINDOW = 400;
const sourceHref = (path, line) => withQuery(fileHref(path), { tab: 'source', line: line ? String(line) : '' });

/* Open in an editor. The page may build a link for a fixed set of editor
   schemes and for a path under the repository root, nothing else: a scheme
   outside the set, an absolute path or one that climbs out with `..` yields no
   link. The choice is the reader's, kept in this browser. */
const EDITOR_KEY = 'graphlume.editor';
const EDITORS = { vscode: 'VS Code', cursor: 'Cursor', idea: 'IntelliJ IDEA' };

function editorLink(scheme, root, path, line) {
  if (!Object.prototype.hasOwnProperty.call(EDITORS, scheme)) return '';
  if (typeof root !== 'string' || typeof path !== 'string' || !path) return '';
  if (!(root.startsWith('/') || /^[A-Za-z]:[\\/]/.test(root))) return '';
  if (path.startsWith('/') || /[\\\u0000]/.test(path) || path.split('/').some((seg) => seg === '..' || seg === '')) return '';
  const base = root.replace(/[\\/]+$/, '');
  const abs = `${base}/${path}`;
  const n = Number(line) > 0 ? Math.floor(Number(line)) : 0;
  if (scheme === 'idea') return `idea://open?file=${encodeURIComponent(abs)}${n ? `&line=${n}` : ''}`;
  return `${scheme}://file/${abs.split('/').map(encodeURIComponent).join('/')}${n ? `:${n}` : ''}`;
}

function editorScheme() {
  let v = '';
  try { v = localStorage.getItem(EDITOR_KEY) || ''; } catch { /* nothing remembered */ }
  return Object.prototype.hasOwnProperty.call(EDITORS, v) ? v : '';
}

function setEditorScheme(v) {
  const next = Object.prototype.hasOwnProperty.call(EDITORS, v) ? v : '';
  try { if (next) localStorage.setItem(EDITOR_KEY, next); else localStorage.removeItem(EDITOR_KEY); } catch { /* applied, not remembered */ }
}
window.editorLink = editorLink; // the editor-link spec drives these directly
window.editorScheme = editorScheme;
window.setEditorScheme = setEditorScheme;

/* The bar over a source view: which editor, and a link that opens the file at
   the marked line. It shows only when the hub knows where the project is. */
function editorBar(path, line) {
  const here = (hub.projects || []).find((p) => p.id === hub.current);
  const root = here && here.path;
  if (!root) return null;
  const open = h('a', { class: 'src-open' });
  const refresh = () => {
    const href = editorLink(editorScheme(), root, path, line);
    if (href) { open.href = href; open.textContent = 'Open in editor'; open.hidden = false; } else { open.removeAttribute('href'); open.hidden = true; }
  };
  const pick = h('select', { id: 'editor-pick', 'aria-label': 'Editor to open files in',
    onchange: () => { setEditorScheme(pick.value); refresh(); } },
    h('option', { value: '', text: 'No editor' }),
    ...Object.entries(EDITORS).map(([k, label]) => h('option', { value: k, text: label })));
  pick.value = editorScheme();
  refresh();
  return h('div', { class: 'src-foot' }, h('label', { for: 'editor-pick', text: 'Open in ' }), pick, ' ', open);
}

async function fetchSource(path, from, to) {
  const res = await fetch(`${API}/source?${new URLSearchParams({ path, from: String(from), to: String(to) })}`, { headers: { Accept: 'application/json' } });
  noteRevision(res);
  if (!res.ok) {
    let body = null;
    try { body = await res.json(); } catch { /* keep the status */ }
    const err = new Error((body && (typeof body.error === 'string' ? body.error : body.error && body.error.message)) || `The server answered ${res.status}.`);
    err.status = res.status;
    throw err;
  }
  return res.json();
}

function sourcePanel(path, line) {
  const target = Number(line) > 0 ? Number(line) : 0;
  const rows = h('div', { class: 'src', role: 'region', 'aria-label': `Source of ${path}`, tabindex: '0' });
  const foot = h('div', { class: 'src-foot' });
  const bar = editorBar(path, target);
  const box = h('div', null, bar, rows, foot);
  const draw = (answer) => {
    for (const l of answer.lines) {
      rows.append(h('div', { class: `src-line${l.n === target ? ' on' : ''}`, id: `L${l.n}` },
        h('a', { class: 'src-n', href: sourceHref(path, l.n), 'aria-label': `Line ${l.n}`, text: String(l.n) }),
        h('code', { class: 'src-t', text: l.text })));
    }
    foot.replaceChildren();
    if (answer.to < answer.total_lines) {
      foot.append(h('button', { type: 'button', class: 'btn', text: `Show more (${answer.to} of ${answer.total_lines} lines shown)`,
        onclick: () => more(answer.to + 1) }));
    } else {
      foot.append(h('p', { class: 'sub', text: `${plural(answer.total_lines, 'line')}, as the index stored it. A secret the index kept out is not shown.` }));
    }
  };
  const more = (from) => {
    foot.replaceChildren(loading('Reading the source'));
    fetchSource(path, from, from + SOURCE_WINDOW - 1).then(draw)
      .catch((err) => foot.replaceChildren(failure('The source', err, () => more(from))));
  };
  // Open at the marked line, with some of what comes before it.
  const start = target > 40 ? target - 40 : 1;
  fetchSource(path, start, Math.max(start + SOURCE_WINDOW - 1, target + 40)).then((answer) => {
    draw(answer);
    const at = target && rows.querySelector('.on');
    if (at) at.scrollIntoView({ block: 'center' });
  }).catch((err) => box.replaceChildren(err.status === 404
    ? nothing('No stored text for this file', 'The index holds no text for it: it may be too large, binary or withheld by policy. The working copy is not shown here.')
    : failure('The source', err, () => render())));
  return box;
}

function fileView({ path, ...params }) {
  const slash = path.lastIndexOf('/');
  remember(path, fileHref(path));

  // Five questions, asked at once and drawn as each answers. The history is
  // read from git and can take seconds; nothing else waits for it.
  const history = read('hotspots', { path, include_tests: true }).then(withoutRankingNote);
  const partners = changePartners(path);
  const outline = ask('outline', { path });
  const unused = ask('deadcode', { path, min_certainty: 'possible', include_exported: true, limit: 50 });
  // Routes declared in this file, not the first page of every route in the repository.
  const routes = allPages('endpoints', { within: path });
  const unusedHere = (a) => (a.items || []).filter((i) => i.path === path);
  const routesHere = (a) => (a.items || []).filter(isRoute).map(endpointOf).filter((e) => e.path === path || e.handlerPath === path);

  const verdict = h('p', { class: 'verdict busy', text: 'Reading its history' });
  history.then((a) => { verdict.className = 'verdict'; verdict.replaceChildren(...fileSentence(fileHistory(a, path))); })
    .catch((err) => { verdict.className = 'verdict'; verdict.textContent = `Its history could not be read. ${err.message}`; });

  const next = note('Before you change this file',
    'What uses a definition, which tests reach it and who last changed it are answered for one definition at a time. Follow a name on this page, or search for the one you will touch.',
    h('p', null, h('a', { href: '#/change', text: 'Plan a change to one definition' })));
  const tabs = [
    { id: 'top', label: 'Start of the file',
      lede: 'How the file opens, with the bodies of its functions removed: what it says it is and what it brings in.',
      panel: () => pending(outline, 'the start of the file', (a) => outlinePanel(a, path, next)) },
    { id: 'with', label: 'Changes with', count: partners.then((f) => (f.found ? f.partners.length : '')),
      lede: 'Files usually committed together with this one, whether or not any code connects them. Check them when you change it.',
      panel: () => pending(partners, 'what changes with it', (f) => partnersPanel(f, next)) },
    { id: 'unused', label: 'Looks unused', count: unused.then((a) => count(a, unusedHere(a))),
      lede: 'Definitions here that nothing in the index calls. That is a reason to look, never proof: search for the name before deleting anything.',
      panel: () => pending(unused, 'what looks unused', (a) => unusedPanel(a, unusedHere(a), next)) },
    { id: 'routes', label: 'Routes', count: routes.then((a) => count(a, routesHere(a))),
      lede: 'Routes declared in this file, and routes answered by a function in it.',
      panel: () => pending(routes, 'the routes', (a) => fileRoutesPanel(a, routesHere(a), next)) },
    // The source route is the hub's: `graphlume view` and `serve --http` have none.
    ...(hub.on ? [{ id: 'source', label: 'Source',
      lede: 'The file as the index stored it, with line numbers. A secret the index kept out is not shown, and this is not the working copy.',
      panel: () => sourcePanel(path, params.line) }] : []),
  ];

  const body = h('div', null, verdict, tabbed(fileHref(path), params, tabs, `Views of ${path}`));
  // The file is read from the working copy. One that is not there has no page.
  outline.then((a) => {
    if (!notFound(a)) return;
    const stem = path.slice(slash + 1).replace(/\.[^.]+$/, '');
    body.replaceChildren(nothing(`No file at ${path}`,
      'A path is read exactly as written, from the top of the repository, in the working copy as it is now. A file that was renamed or deleted is not here.',
      h('p', null, h('a', { href: `#/search?q=${enc(stem)}`, text: `Search for ${stem}` }))));
  }).catch(() => {});

  return [
    h('p', { class: 'crumb', text: slash < 0 ? 'At the top of the repository' : path.slice(0, slash + 1) }),
    h('div', { class: 'entity' }, h('h1', { text: path.slice(slash + 1) }), h('span', { class: 'tag', text: 'file' })),
    body,
  ];
}

/* The endpoints tool lists other rows beside the routes: what guards one, what
   an inline handler calls, an operation only the OpenAPI spec names. */
const isRoute = (i) => !i.kind || i.kind === 'endpoint' || i.kind === 'ui_route';

/* Routes as a table: the route, the function that answers it, where it is
   declared. Used wherever routes are listed. */
function routesTable(endpoints) {
  return h('div', { class: 'table-wrap' }, h('table', null,
    h('thead', null, h('tr', null, h('th', { text: 'Route' }), h('th', { text: 'Answered by' }), h('th', { text: 'Declared at' }))),
    h('tbody', null, endpoints.map((e) => h('tr', null,
      h('td', null, h('a', { class: 'name', href: routeHref(e.signature, e.path), text: e.signature })),
      h('td', null, e.handler ? symbolLink(e.handler, e.handlerPath) : h('span', { class: 'why', text: e.unbound || 'not recorded' })),
      h('td', null, e.path ? fileLink(e.path, e.line) : ''))))));
}

/* Chains as a table: the thing at the far end of each, how the chain touches
   the table, its weakest link, and the calls along the way. */
function chainsTable(heading, rows, firstCell, chainOptions) {
  return h('div', { class: 'table-wrap' }, h('table', null,
    h('thead', null, h('tr', null, h('th', { text: heading }), h('th', { text: 'Nearest use' }), h('th', { text: 'How sure' }), h('th', { text: 'By way of' }))),
    h('tbody', null, rows.map((r) => h('tr', null,
      h('td', null, firstCell(r)),
      h('td', null, h('span', { class: 'kindtag', text: accessWord(r.chain.access) })),
      h('td', null, r.chain.weakest ? tierMark(r.chain.weakest) : ''),
      h('td', null, chainCell(r.chain, chainOptions)))))));
}

/* The margin beside a followed list: what following cannot see, and the call. */
function followNotes(rows, per) {
  const sample = ((rows.find((r) => r.chain) || rows[0] || {}).answer) || null;
  return [limitsNote(sample ? { ...sample, notes: [followCaveat, ...(sample.notes || [])] } : { notes: [followCaveat] }),
    followAsk(sample && sample.args, per)];
}

// ---------------------------------------------------------------- route page

function routeView({ signature, at = '', ...params }) {
  const header = h('div', null, h('p', { class: 'crumb busy', text: 'Looking it up' }));
  const verdict = h('p', { class: 'verdict' });
  const body = h('div', null);
  const title = () => h('div', { class: 'entity' }, h('h1', { text: signature }), h('span', { class: 'tag', text: 'route' }));

  // Only this route. A short one ("GET /") is part of many others, so every
  // page of the matches is read before the page says there is none.
  allPages('endpoints', { query: signature }).then((eps) => {
    const all = (eps.items || []).filter(isRoute).map(endpointOf);
    const e = all.find((x) => x.signature === signature && (!at || x.path === at)) || all.find((x) => x.signature === signature);
    if (!e) {
      header.replaceChildren(title());
      body.replaceChildren(nothing(`No route written ${signature} is in the index`,
        'A route is matched as it is written in the code, method first: GET /users/{id}.',
        (eps.notes || [])[0],
        h('p', null, h('a', { href: '#/explore', text: 'See every route the index found' }))));
      return;
    }
    remember(signature, routeHref(signature, e.path));
    header.replaceChildren(h('p', { class: 'crumb' }, 'Declared at ', fileLink(e.path, e.line)), title());
    if (!e.handler) {
      verdict.textContent = 'The index found this route, but not the function that answers it.';
      body.replaceChildren(nothing('Nothing to follow from here',
        e.unbound === 'an inline handler'
          ? 'The route is real. Its handler is a function written in place, with no name of its own, so there is nothing to link and what it calls, the tables it reaches and the tests that cover it cannot be worked out from here.'
          : /^wrapped by /.test(e.unbound || '')
            ? `The route is real. It hands ${e.unbound.slice('wrapped by '.length)} to the framework, a wrapper or a mounted handler the index did not follow to a function, so what it calls, the tables it reaches and the tests that cover it cannot be worked out.`
            : 'The route is real. The way it is declared did not name a function the index could tie to it, so what it calls, the tables it reaches and the tests that cover it cannot be worked out.',
        h('p', null, 'Read the declaration at ', fileLink(e.path, e.line), '.')));
      return;
    }
    drawRoute(e, params, verdict, body);
  }).catch((err) => { header.replaceChildren(title()); body.replaceChildren(failure('This route', err)); });

  return [header, verdict, body];
}

/* The route's one-sentence answer, said as its parts arrive: who answers it at
   once, then what that function reaches, then whether a test covers it. */
function routeSentence(e, said) {
  const parts = ['Answered by ', symbolLink(e.handler, e.handlerPath), '.', e.guards && ` It runs ${e.guards} first.`];
  if (said.reach != null && said.partial) {
    parts.push(said.reach ? ' It reaches at least ' : ' ', h('b', { text: said.reach ? plural(said.reach, 'table') : 'Not every table was checked' }), said.reach ? '; not every table was checked.' : ', so it may reach one.');
  } else if (said.reach != null) {
    parts.push(' It reaches ', h('b', { text: said.reach ? plural(said.reach, 'table') : 'no table' }), said.reach ? '.' : ' the index can follow it to.');
  }
  if (said.tests) {
    const t = said.tests;
    parts.push(' ', h('b', { text: t.n ? `${t.n}${t.more ? '+' : ''} test${t.n === 1 ? '' : 's'}` : 'No test' }),
      !t.n ? ' is known to reach it.' : t.proven ? ' reach it.' : ' may cover it; none is tied to it by a call.');
  }
  return parts;
}

/* The tables a route's function can get to. Each is one question to the index,
   so the panel counts them off as they are answered. */
function reachedTablesPanel(e, tables, followed, meter, next) {
  const box = h('div', null, meter.line);
  Promise.all([tables, followed]).then(([t, rows]) => {
    const total = t.total;
    const hits = rows.filter((r) => r.chain);
    const unchecked = rows.filter((r) => r.unchecked);
    const checked = rows.length - unchecked.length;
    const calls = h('p', null, h('a', { href: symbolHref(e.handler, e.handlerPath, { tab: 'calls' }), text: `See what ${e.handler} calls` }));
    const main = !total ? nothing('The index found no database tables in this repository', (t.notes || [])[0])
      : !hits.length && checked < total ? nothing(checked ? `None of the ${plural(checked, 'table')} checked is within reach of ${e.handler}` : `Whether ${e.handler} reaches a table could not be checked`,
        `${plural(total - checked, 'table')} of ${total} ${total - checked === 1 ? 'was' : 'were'} not checked, so this is not a “none”.`, calls)
      : !hits.length ? nothing(`No table is within reach of ${e.handler}, as far as the index can follow`, followCaveat, calls)
        : [h('p', { class: 'sub', text: `${hits.length} of the ${plural(checked, 'table')} checked. Only the shortest chain to each is shown, so a table reached by a read here may also be written to by a longer one.` }),
          chainsTable('Table', hits, (r) => h('a', { class: 'name', href: tableHref(r.table), text: r.table }))];
    box.replaceChildren(withAside([main,
      rows.length < total && h('p', { class: 'sub' }, `The ${rows.length} most used tables were checked, of ${total}. `,
        h('a', { href: routeHref(e.signature, e.path, { tab: 'tables', all: '1' }), text: `Check all ${total}` })),
      uncheckedLine(unchecked, 'table'),
    ], followNotes(rows, 'table'), next));
  }).catch((err) => box.replaceChildren(failure('The tables it reaches', err)));
  return box;
}

function drawRoute(e, params, verdict, body) {
  const calls = ask('callees', { name: e.handler, path: e.handlerPath });
  const tests = exactName(e.handler, e.handlerPath).then((symbol) => ask('tests', { symbol }));
  const tables = allPages('tables');
  const meter = progress('table');
  const followed = tables.then((t) => follow(askedOnce(t.items
    .map((i) => ({ table: i.name, args: { from: e.handler, from_path: e.handlerPath, to: i.name } })), params.all), meter.tick));
  const reached = Promise.all([tables, followed]).then(([t, rows]) => ({
    n: rows.filter((r) => r.chain).length, partial: rows.length < t.total || rows.some((r) => r.unchecked) }));

  const said = { reach: null, partial: false, tests: null };
  const say = () => verdict.replaceChildren(...routeSentence(e, said));
  say();
  reached.then((r) => { said.reach = r.n; said.partial = r.partial; say(); }).catch(() => {});
  tests.then((a) => {
    if (a.failed) return;
    const proven = /(\d+) proven by a call/.exec(a.summary || '');
    said.tests = { n: (a.items || []).length, more: a.truncated, proven: proven ? Number(proven[1]) > 0 : false };
    say();
  }).catch(() => {});

  const next = note('Before you change it',
    'The function that answers the route is where a change lands. Its page lists what calls it and everything a change to it can reach.',
    h('p', null, h('a', { href: `#/change?symbol=${enc(e.handler)}`, text: `Plan a change to ${e.handler}` })),
    'Settings the route reads and events it sends are not on this page: no tool lists them for one route yet. These print them for the whole repository:',
    copyable('graphlume config'), copyable('graphlume events'));
  const tabs = [
    { id: 'calls', label: 'What it calls', count: calls.then((a) => count(a, a.items || [])),
      lede: `What ${e.handler} calls directly, inside this repository. Each row is a call site.`,
      panel: () => pending(calls, 'what it calls', (a) => answerBlock(a, { aside: next })) },
    { id: 'tables', label: 'Tables it reaches', count: reached.then((r) => foundCount(r.n, r.partial)),
      lede: `The tables ${e.handler} can get to by following calls, and the shortest chain to each.`,
      panel: () => reachedTablesPanel(e, tables, followed, meter, next) },
    { id: 'tests', label: 'Tests', count: tests.then((a) => count(a, a.items || [])),
      lede: `Tests that reach ${e.handler}. One found through a call is evidence; one found by its name or its place in the tree is a candidate.`,
      panel: () => pending(tests, 'the tests', (a) => answerBlock(a, { aside: next })) },
  ];
  body.replaceChildren(...tabbed(routeHref(e.signature), { ...params, at: e.path }, tabs, `Views of ${e.signature}`));
}

// ---------------------------------------------------------------- table page

/* An answer that only lists the definitions sharing the name (ambiguous_name)
   has rows, but none of them is a use: counting them stopped the search for the
   declaration the statements hang on. */
const touches = (answer) => (answer && !answer.failed && answer.outcome !== 'ambiguous_name' ? (answer.items || []) : []);

/* A table's statements could not be listed: the question failed, or it was
   only answered with the definitions sharing the name. */
const unlisted = (answer) => !!answer && (answer.failed || answer.outcome === 'ambiguous_name');

/* What reads and writes a table is asked of the table as the index recorded
   it. A name can be declared in several files (a migration, a test fixture)
   and the statements hang on one of them; if the first has none, the others
   are tried before the page says there are none. A table nothing here declares
   has no list at all, and the answer is null. */
async function tableUses(name, declared) {
  const places = (await declared).items || [];
  if (!places.length) return { answer: null, path: '' };
  let best = { answer: await ask('references', { name, limit: 200 }), path: '' };
  for (const p of places.slice(0, 40)) {
    if (touches(best.answer).length) break;
    const answer = await ask('references', { name, path: p.path, ...(p.line ? { line: p.line } : {}), limit: 200 });
    if (touches(answer).length) best = { answer, path: p.path };
  }
  return best;
}

/* The table's one-sentence answer: the counts are tables' own. */
function tableSentence(row, routes, partial = false) {
  const m = /(\d+) read\(s\), (\d+) write\(s\); (.*)/.exec(row.why || '');
  if (!m) return [row.why || ''];
  const parts = [h('b', { text: plural(m[1], 'statement') }), ` read${m[1] === '1' ? 's' : ''} it and `,
    h('b', { text: m[2] }), ` write${m[2] === '1' ? 's' : ''} to it. `,
    /^declared/.test(m[3]) ? 'It is declared in this repository.' : 'Nothing here declares it, so another service most likely owns it.'];
  if (partial) {
    parts.push(' ', h('b', { text: routes ? `At least ${plural(routes, 'route')}` : 'Not every route was checked' }), !routes ? ', so one may lead to it.' : routes === 1 ? ' leads to it.' : ' lead to it.');
  } else if (routes != null) {
    parts.push(' ', h('b', { text: routes ? plural(routes, 'route') : 'No route' }), routes === 1 ? ' leads to it.' : routes ? ' lead to it.' : ' is known to lead to it.');
  }
  return parts;
}

/* One side of a table's use: what writes to it, or what reads it. */
function usesPanel(name, kind, emptyTitle, u, t, next) {
  const search = h('p', null, h('a', { href: `#/search?q=${enc(name)}`, text: `Search the code for ${name}` }));
  if (!u.answer) {
    return withAside(nothing('Used here, declared somewhere else',
      'Nothing in this repository declares this table, so the index has a count of the statements that name it and no list of the code behind them. That is the usual shape of a service reading a database another service owns.',
      search), limitsNote(t), askNote(t), next);
  }
  if (unlisted(u.answer)) return answerBlock(u.answer, { aside: next });
  const rows = touches(u.answer).filter((i) => i.kind === kind);
  const main = rows.length
    ? [u.answer.truncated && h('p', { class: 'sub', text: `The answer stops at ${touches(u.answer).length} rows, shared between readers and writers, so some are missing from this list.` }),
      itemsTable(rows, { relationship: '', why: 'Statement' })]
    : nothing(emptyTitle, 'Only statements written out in the code are recognised. One built by a query library, or put together far from where it runs, is not visible to the index.', search);
  return withAside(main, limitsNote({ ...u.answer, notes: [...(u.answer.notes || []), ...(t.notes || [])] }), askNote(u.answer), next);
}

/* The routes whose function can get to this table. */
function leadingRoutesPanel(name, followed, meter, next) {
  const box = h('div', null, meter.line);
  followed.then((f) => {
    const hits = f.rows.filter((r) => r.chain);
    const unchecked = f.rows.filter((r) => r.unchecked);
    const checked = f.rows.length - unchecked.length;
    const main = !(f.total + f.blind) ? nothing('The index found no routes in this repository', f.notes[0])
      : !hits.length && (f.partial || f.blind) ? nothing(checked ? `None of the ${plural(checked, 'route')} checked leads to this table` : 'Whether a route leads to this table could not be checked',
        `${plural(f.total - checked + f.blind, 'route')} of ${f.total + f.blind} ${f.total - checked + f.blind === 1 ? 'was' : 'were'} not checked, so this is not a “none”.`, followCaveat)
      : !hits.length ? nothing('No route is known to lead to this table', followCaveat,
        'Tables are also reached from scheduled jobs, command-line tools and tests. Those are in the lists of what reads and writes it.')
        : chainsTable('Route', hits, (r) => h('a', { class: 'name', href: routeHref(r.endpoint.signature, r.endpoint.path), text: r.endpoint.signature }), { tableAtEnd: false });
    box.replaceChildren(withAside([main,
      f.rows.length < f.total && h('p', { class: 'sub' }, `The first ${f.rows.length} routes were checked, of ${f.total}. `,
        h('a', { href: tableHref(name, { tab: 'routes', all: '1' }), text: `Check all ${f.total}` })),
      uncheckedLine(unchecked, 'route'),
      f.listed < f.all && h('p', { class: 'sub', text: `The index lists ${f.all} rows of routes; the first ${f.listed} were read.` }),
      f.blind > 0 && h('p', { class: 'sub', text: `${plural(f.blind, 'route')} could not be followed: the index did not record the function that answers ${f.blind === 1 ? 'it' : 'them'}.` }),
    ], followNotes(f.rows, 'route'), next));
  }).catch((err) => box.replaceChildren(failure('The routes that reach it', err)));
  return box;
}

/* declaredCount: the declarations of a table, with "+" when more pages follow. */
const declaredCount = (a) => `${(a.items || []).length}${(a.page || {}).next_offset ? '+' : ''}`;

function declaredPanel(d, rest, next) {
  const places = d.items || [];
  const main = places.length
    ? [h('ul', { class: 'rows' }, places.map((p) => h('li', { class: 'plain-row' }, fileLink(p.path, p.line)))),
      rest.length > 0 && h('h3', { class: 'minor', text: 'Built on it' }),
      rest.length > 0 && itemsTable(rest, { relationship: '', why: 'Statement' })]
    : nothing('Nothing in this repository declares this table',
      'It is named by statements here and created somewhere else, most likely by the service that owns the database.');
  return withAside(main, limitsNote(d), askNote(d), next);
}

function tableView({ name, ...params }) {
  const usage = read('tables', { table: name });
  const declared = read('symbol', { name, kind: 'table' });
  const meter = progress('route');
  const routes = allPages('endpoints', {}, (done, total) => { meter.line.textContent = `Read ${done} of ${total} routes`; });
  const uses = tableUses(name, declared);
  uses.catch(() => { /* each reader of this promise reports the failure where it shows */ });
  const known = (t) => (t.items || []).find((i) => String(i.name).toLowerCase() === name.toLowerCase());
  const rowsOf = (kind) => uses.then((u) => (unlisted(u.answer) ? '?' : u.answer ? count(u.answer, touches(u.answer).filter((i) => i.kind === kind)) : ''));

  const followed = Promise.all([routes, usage]).then(([r, t]) => {
    if (!known(t)) return { rows: [], total: 0, blind: 0, listed: 0, all: 0, partial: false, notes: [] };
    const all = r.items.filter(isRoute).map(endpointOf);
    const withHandler = all.filter((e) => e.handler);
    /* `to` is the table's name alone. When other definitions share the name,
       traceTo asks about each declaration of the table in turn, so a route
       that reaches any of them counts. */
    const pairs = askedOnce(withHandler.map((e) => ({ endpoint: e, args: { from: e.handler, from_path: e.handlerPath, to: name } })), params.all);
    return follow(pairs, meter.tick).then((rows) => ({ rows, total: withHandler.length, blind: all.length - withHandler.length,
      listed: r.items.length, all: r.total, partial: !r.whole || rows.length < withHandler.length || rows.some((x) => x.unchecked), notes: r.notes || [] }));
  });
  const leading = followed.then((f) => ({ n: f.rows.filter((r) => r.chain).length, partial: f.partial }));

  const verdict = h('p', { class: 'verdict busy', text: 'Counting what touches it' });
  const body = h('div', null);
  const next = note('Before you change a column',
    'Check everything that writes to it first, then everything that reads it. A statement put together while the program runs may be missing from both lists.',
    copyable(`graphlume db table ${name}`));
  const side = (kind, what, emptyTitle) => () => pending(Promise.all([uses, usage]), what, ([u, t]) => usesPanel(name, kind, emptyTitle, u, t, next));
  const tabs = [
    { id: 'writers', label: 'Written by', count: rowsOf('writes'),
      lede: 'Code that inserts, updates or deletes rows. This is the list to check before changing a column.',
      panel: side('writes', 'what writes to it', 'Nothing in the index writes to this table') },
    { id: 'readers', label: 'Read by', count: rowsOf('reads'), lede: 'Code that selects from it.',
      panel: side('reads', 'what reads it', 'Nothing in the index reads this table') },
    { id: 'routes', label: 'Routes that reach it', count: leading.then((l) => foundCount(l.n, l.partial)),
      lede: 'Routes whose function can get to this table by following calls, and the shortest chain from each.',
      panel: () => leadingRoutesPanel(name, followed, meter, next) },
    { id: 'declared', label: 'Declared in', count: declared.then(declaredCount),
      lede: 'Where the table is created or altered: migrations, schema files and test fixtures.',
      panel: () => pending(Promise.all([declared, uses]), 'where it is declared',
        ([d, u]) => declaredPanel(d, touches(u.answer).filter((i) => i.kind === 'depends_on'), next)) },
  ];

  usage.then((t) => {
    const row = known(t);
    verdict.className = 'verdict';
    if (!row) {
      verdict.textContent = '';
      body.replaceChildren(nothing(`No table called ${name} is in the index`, (t.notes || [])[0],
        h('p', null, h('a', { href: '#/explore', text: 'See the tables the index found' }))));
      return;
    }
    remember(name, tableHref(name));
    verdict.replaceChildren(...tableSentence(row, null));
    leading.then((l) => verdict.replaceChildren(...tableSentence(row, l.n, l.partial))).catch(() => {});
    body.replaceChildren(...tabbed(tableHref(name), params, tabs, `Views of ${name}`));
  }).catch((err) => { verdict.className = 'verdict'; verdict.textContent = ''; body.replaceChildren(failure('This table', err)); });

  return [
    h('p', { class: 'crumb', text: 'Database table' }),
    h('div', { class: 'entity' }, h('h1', { text: name }), h('span', { class: 'tag', text: 'table' })),
    verdict, body,
  ];
}

// ---------------------------------------------------------------- explore

function exploreView() {
  const routes = allPages('endpoints');
  const tables = allPages('tables');
  // A list read to its end is shown a page at a time, with its count.
  const paged = (a, rows, noun, draw) => [clientPaged(rows, noun, draw),
    !a.whole && h('p', { class: 'sub', text: `The first ${a.items.length} of ${a.total} rows were read.` })];
  const section = (title, intro, body) => h('section', { class: 'section' }, h('h2', { text: title }), h('p', { class: 'sub', text: intro }), body);
  return [
    h('h1', { class: 'page-title', text: 'How this codebase is laid out' }),
    h('p', { class: 'lede', text: 'What it exposes and what it stores. Every route, function, file and table here leads to its own page.' }),
    section('Routes it exposes', 'Each HTTP route the index found, with the function that answers it. Open a route to see the tables it reaches and the tests that cover it.',
      pending(routes, 'the routes', (a) => {
        const rows = a.items.filter(isRoute).map(endpointOf);
        return withAside(rows.length ? paged(a, rows, 'routes', routesTable) : emptyState(a), limitsNote(a), askNote(a));
      })),
    section('Tables it uses', 'Each table the code reads or writes, most used first. Open a table to see what reads it, what writes to it and the routes that lead there.',
      pending(tables, 'the tables', (a) => {
        const rows = a.items || [];
        if (!rows.length) return withAside(emptyState(a), limitsNote(a), askNote(a));
        return withAside(paged(a, rows, 'tables', (some) => h('div', { class: 'table-wrap' }, h('table', null,
          h('thead', null, h('tr', null, h('th', { text: 'Table' }), h('th', { class: 'num', text: 'Statements that read it' }),
            h('th', { class: 'num', text: 'Statements that write to it' }), h('th', { text: 'Declared' }))),
          h('tbody', null, some.map((i) => {
            const m = /(\d+) read\(s\), (\d+) write\(s\); (.*)/.exec(i.why || '');
            return h('tr', null,
              h('td', null, h('a', { class: 'name', href: tableHref(i.name), text: i.name })),
              h('td', { class: 'num', text: m ? m[1] : '' }), h('td', { class: 'num', text: m ? m[2] : '' }),
              h('td', null, h('span', { class: 'why', text: m ? (/^declared/.test(m[3]) ? 'in this repository' : 'somewhere else') : (i.why || '') })));
          }))))), limitsNote(a), askNote(a));
      })),
  ];
}

function changeView({ symbol = '', base = '', head = '', task = '' }) {
  // Two ways in, because a change arrives two ways: as a branch someone has
  // already written, or as one thing someone is about to touch.
  const baseInput = h('input', { type: 'search', id: 'change-base', value: base || 'main', autocomplete: 'off', spellcheck: 'false',
    'aria-label': 'The branch or commit the change starts from', placeholder: 'main' });
  const branchForm = h('form', { class: 'search', role: 'search', onsubmit: (e) => {
    e.preventDefault();
    const v = baseInput.value.trim();
    if (v) location.hash = `#/change?base=${encodeURIComponent(v)}`;
  } }, baseInput);

  const symbolInput = h('input', { type: 'search', id: 'change-symbol', value: symbol, autocomplete: 'off', spellcheck: 'false',
    'aria-label': 'The function, method or type you intend to change', placeholder: 'A function, method or type' });
  const symbolForm = h('form', { class: 'search', role: 'search', onsubmit: (e) => {
    e.preventDefault();
    const v = symbolInput.value.trim();
    if (v) location.hash = `#/change?symbol=${encodeURIComponent(v)}`;
  } }, symbolInput);
  const taskInput = h('input', { type: 'search', id: 'change-task', value: task, autocomplete: 'off', spellcheck: 'false',
    'aria-label': 'The task, in a sentence', placeholder: 'For example: add retry to the payment capture' });
  const taskForm = h('form', { class: 'search', role: 'search', onsubmit: (e) => {
    e.preventDefault();
    const v = taskInput.value.trim();
    if (v) location.hash = `#/change?task=${encodeURIComponent(v)}`;
  } }, taskInput);

  const out = [
    h('h1', { class: 'page-title', text: 'What does a change put at risk?' }),
    h('p', { class: 'lede', text: 'Review a branch that is already written, or plan a change to one thing before you make it.' }),
    h('div', { class: 'cols' },
      h('div', { class: 'note' }, h('h3', { text: 'Review a branch' }),
        h('p', { text: 'Everything from this branch or commit up to the current HEAD. Press Enter to run.' }), branchForm),
      h('div', { class: 'note' }, h('h3', { text: 'Plan a change to one thing' }),
        h('p', { text: 'The edits in order, the callers to update and the tests that guard each. Press Enter to run.' }), symbolForm),
      h('div', { class: 'note' }, h('h3', { text: 'Brief this task' }),
        h('p', { text: 'The files to start in, the tests to run first and the files not to open, before you write a line. Press Enter to run.' }), taskForm)),
  ];
  if (base) {
    const args = { base };
    if (head) args.head = head;
    out.push(liveSection(`What ${base}..${head || 'HEAD'} puts at risk`, 'changes', args, {
      intro: 'Changed symbols first, then the tests that reach them, then the other code within reach. Run the tests listed here before anything else.',
    }));
    out.push(h('section', { class: 'section' }, h('h2', { text: 'Put this on the pull request' }),
      h('p', { class: 'sub', text: 'The same analysis as a comment on the pull request, from CI.' }),
      copyable(`graphlume --json impact --base ${base} --head ${head || 'HEAD'} > impact.json && graphlume report pr --impact impact.json`)));
  }
  if (symbol) {
    out.push(liveSection(`Plan for ${symbol}`, 'plan', { symbol }));
    out.push(liveSection('Tests to run first', 'tests', { symbol }));
  }
  if (task) out.push(briefSection(task));
  return out;
}

/* A brief before coding, from scope: where to start, what to run, what not to
   open. The page and an agent ask the same tool, so they get the same brief. */
function briefSection(task) {
  return h('section', { class: 'section', 'aria-label': `Brief for ${task}` },
    h('h2', { text: `Brief: ${task}` }),
    pending(ask('scope', { task }), 'the brief', (a) => {
      if (a.failed) return emptyState(a);
      const items = a.items || [];
      const files = items.filter((i) => i.kind === 'file');
      const tests = items.filter((i) => i.kind === 'test');
      const st = a.stable_context || {};
      const skip = st.do_not_read || [];
      const skipTotal = st.do_not_read_total ?? skip.length;
      const fact = (figure, label) => h('div', { class: 'fact' }, h('b', { text: String(figure) }), h('span', { text: label }));
      const main = h('div', null,
        h('div', { class: 'facts' }, fact(files.length, 'files to start in'), fact(tests.length, 'tests to run first'), fact(skipTotal, 'files not to open')),
        files.length
          ? [h('h3', { class: 'brief-h', text: 'Start in these files' }), itemsTable(files, { relationship: false, why: 'Why this file' })]
          : nothing('No file matched this task', ...(a.notes || []).slice(0, 2)),
        tests.length
          ? [h('h3', { class: 'brief-h', text: 'Run these tests first' }), itemsTable(tests, { relationship: false, why: 'What they test' })]
          : h('p', { class: 'sub', text: 'No test was found for the entry points. That is unresolved, not absent: the index may not bind the calls that reach them.' }),
        skip.length > 0 && [h('h3', { class: 'brief-h', text: 'Do not open these in full' }),
          h('p', { class: 'sub page-count', text: `Showing ${skip.length} of ${skipTotal} ${nounFor(skipTotal, 'files')}` }),
          h('ul', { class: 'rows' }, skip.map((s) => h('li', { class: 'plain-row' }, h('span', { class: 'where', text: s }))))],
        (st.hotspots || []).length > 0 && [h('h3', { class: 'brief-h', text: 'Hotspots among them' }),
          h('ul', { class: 'rows' }, st.hotspots.map((s) => h('li', { class: 'plain-row' }, h('span', { class: 'why', text: s }))))]);
      return withAside(main, limitsNote(a), askNote(a),
        note('Then build the context', 'The files and definitions to read for the same task, within a token budget.', copyable(`graphlume context ${JSON.stringify(task)}`)));
    }));
}

/*
  Coverage is the figure every other answer depends on, so it is drawn as
  figures a person can read at a glance, not as the sentence the tool writes
  for a model. The sentence is still there, under "Show the detail".
*/
function coverageSection() {
  const body = h('div', null, loading('Measuring how complete the index is'));
  ask('coverage').then((a) => {
    const m = /resolved (\d+) of (\d+)[^(]*\(([\d.]+)%\); (\d+) ambiguous, (\d+) matched no definition/.exec(a.summary || '');
    if (!m) { body.replaceChildren(answerBlock(a)); return; }
    const n = (v) => Number(v).toLocaleString('en-US');
    const fact = (figure, label) => h('div', { class: 'fact' }, h('b', { text: figure }), h('span', { text: label }));
    body.replaceChildren(h('div', { class: 'with-aside' },
      h('div', null,
        h('p', { class: 'verdict' }, h('b', { text: `${Math.round(Number(m[3]))}%` }),
          ' of the references this index could connect to a definition are connected.'),
        h('div', { class: 'facts' },
          fact(n(m[1]), 'connected to a definition'),
          fact(n(m[4]), 'matched several definitions, so none was chosen'),
          fact(n(m[5]), 'point outside this repository, mostly into libraries')),
        h('p', { class: 'sub', text: 'A compiler index connects most of the rest and turns very likely into proven.' }),
        copyable('graphlume indexers install --yes --out-dir .graphlume/scip')),
      h('aside', null, limitsNote(a), askNote(a))));
  }).catch((err) => body.replaceChildren(failure('Coverage', err)));
  return h('section', { class: 'section' }, h('h2', { text: 'How complete the index is' }),
    h('p', { class: 'sub', text: 'Every other answer in this portal is only as complete as this.' }), body);
}

function healthView() {
  return [
    h('h1', { class: 'page-title', text: 'Where this codebase needs attention' }),
    h('p', { class: 'lede', text: 'Three lists, most useful first: where change concentrates, what looks unused, and what the index could not see.' }),
    coverageSection(),
    liveSection('Hotspots', 'hotspots', {}, { intro: 'Files that are both large and changed often. A row marked "changes with" names a file usually committed with the one above it, whether or not any code connects them.' }),
    liveSection('Unused code', 'deadcode', {}, { intro: 'Definitions nothing calls, checked against the source text as well as the graph. Only the ones with every other explanation ruled out are listed.' }),
    liveSection('What the index could not see', 'blindspots', {}, { intro: 'Each kind of gap, with what fixes it.' }),
  ];
}

const defaultProfile = (p) => (p && (p.tools || []).length ? ` The default profile (${p.name}) exposes ${p.tools.length}: ${p.tools.join(', ')}.` : '');

function agentsView() {
  const table = h('div', null, loading('Reading the tool list'));
  toolList().then((body) => {
    const tools = body.tools || [];
    const max = Math.max(...tools.map((t) => t.estimated_tokens), 1);
    table.replaceChildren(
      h('p', { class: 'sub', text: `${plural(tools.length, 'tool')}, about ${body.total_estimated_tokens.toLocaleString('en-US')} tokens of description per request when all are exposed.${defaultProfile(body.default_profile)}` }),
      h('div', { class: 'table-wrap' }, h('table', { class: 'locked-table' },
        h('colgroup', null,
          h('col', { class: 'col-20' }),
          h('col', { class: 'col-30' }),
          h('col', { class: 'col-50' })),
        h('thead', null, h('tr', null, h('th', { text: 'Tool' }), h('th', { text: 'Context cost per request' }), h('th', { text: 'What it returns' }))),
        h('tbody', null, tools.map((t) => {
          const bar = h('span', { class: 'bar' });
          bar.style.width = `${Math.round((t.estimated_tokens / max) * 64)}px`;
          return h('tr', { class: 'row-52' },
            h('td', null, h('span', { class: 'name', text: t.name })),
            h('td', null, bar, `${t.estimated_tokens} tokens`),
            h('td', null, h('span', { class: 'why clamp', text: (t.description || '').split('. ')[0] + '.' })));
        })))));
  }).catch((err) => table.replaceChildren(failure('The tool list', err)));

  const way = (title, detail, command) => h('div', { class: 'note' }, h('h3', { text: title }), h('p', { text: detail }), copyable(command));
  return [
    h('h1', { class: 'page-title', text: 'Connect a coding agent' }),
    h('p', { class: 'lede', text: 'The same tools reach an agent four ways. Pick the one your agent can use.' }),
    h('section', { class: 'section' }, h('h2', { text: 'Four ways in' }), h('div', { class: 'cols' },
      way('Agents on this machine', 'Claude Code, Cursor, Codex and most others. Configures each one it finds.', 'graphlume install --rules'),
      way('Agents that need a URL', 'ChatGPT, Android Studio. Serves MCP over HTTP, with a token.', 'graphlume serve --http 127.0.0.1:7788'),
      way('Anything that calls HTTP', 'Plain JSON, with an OpenAPI document at /api/v1/openapi.json.', 'curl -H "Authorization: Bearer $GRAPHLUME_MCP_TOKEN" -d \'{"name":"ParseConfig"}\' http://127.0.0.1:7788/api/v1/tools/callers'),
      way('A shell and nothing else', 'Aider, a CI step, a script.', 'graphlume tool call callers name=ParseConfig'))),
    handoffSection(),
    claudeSection(),
    h('section', { class: 'section' }, h('h2', { text: 'What each tool costs' }),
      h('p', { class: 'sub', text: 'Every tool an agent can see spends context on every request, whether or not it is used. Expose the smallest set that covers the work.' }), table),
    h('section', { class: 'section' }, h('h2', { text: 'See what an agent asked' }),
      h('p', { class: 'sub', text: 'This page cannot list recent calls yet: the record of them is a file on this machine, and no tool reads it back. Until one does, turn the record on and read the file.' }),
      h('div', { class: 'cols' },
        way('Turn the record on', 'Every call an agent makes is added as one line: the tool, what it asked, how long it took and how large the answer was. The question is recorded and never the answer.', 'graphlume serve --audit-log .graphlume/audit.jsonl'),
        way('Read the latest calls', 'Each line is one call, newest last.', 'tail -n 20 .graphlume/audit.jsonl'))),
  ];
}

/* The handoff capsule: what this session changed, who calls it, the tests to
   run and what the index could not map, within a token budget. The next
   agent's first message is the capsule; the page builds it and copies it. */
function handoffSection() {
  const budget = h('input', { type: 'number', min: '100', max: '20000', step: '100', value: '1500', class: 'mp-input',
    'aria-label': 'Token budget for the capsule' });
  const goal = h('input', { type: 'text', class: 'mp-input', 'aria-label': 'What the session is for', placeholder: 'Optional, e.g. finish the retry work' });
  const base = h('input', { type: 'text', class: 'mp-input', 'aria-label': 'Compare the working tree against this revision',
    placeholder: 'Optional; default: the indexed commit' });
  const out = h('div', null, h('p', { class: 'sub', text: 'Nothing built yet. Building reads the working tree and the index; it changes neither.' }));
  const build = () => {
    const args = { budget: Number(budget.value) || 1500 };
    if (goal.value.trim()) args.goal = goal.value.trim();
    if (base.value.trim()) args.base = base.value.trim();
    out.replaceChildren(pending(call('handoff', args), 'the capsule', (a) => {
      if (a.failed) return emptyState(a);
      const c = a.handoff || {};
      const fact = (figure, label) => h('div', { class: 'fact' }, h('b', { text: String(figure) }), h('span', { text: label }));
      return withAside(h('div', null,
        h('div', { class: 'facts' },
          fact((c.changed_symbols || []).length, 'changed definitions'),
          fact((c.changed_files || []).length, 'changed files'),
          fact(`${c.estimated_tokens ?? '?'} / ${c.budget_tokens ?? args.budget}`, 'tokens used of the budget')),
        c.index_stale && h('p', { class: 'note caution', text: 'The index is older than the working tree. Re-index before handing over, or the next agent reads stale callers.' }),
        h('p', { class: 'sub', text: `Line mapping: ${c.line_mapping || 'unknown'}. Paste the capsule as the next session's first message.` }),
        copyable(a.summary || '')),
        limitsNote({ ...a, notes: [...(c.caveats || []), ...(a.notes || [])] }), askNote(a));
    }, build));
  };
  const form = h('form', { class: 'handoff-form', onsubmit: (e) => { e.preventDefault(); build(); } },
    h('label', null, 'Budget (tokens)', budget), h('label', null, 'Goal', goal), h('label', null, 'Base', base),
    h('button', { type: 'submit', class: 'btn' }, 'Build the capsule'));
  return h('section', { class: 'section', 'aria-label': 'Hand this session to the next agent' },
    h('h2', { text: 'Hand this session to the next agent' }),
    h('p', { class: 'sub', text: 'A capsule of this session: the definitions it changed, their callers, the tests to run and what the index could not map. The same tree and index give the same capsule.' }),
    form, out);
}

// ---------------------------------------------------------------- inventory views

/* Rows as objects keyed by column, for the statements this page writes, whose
   columns all have different names. A reader's own statement can name one
   column twice, so the SQL page reads the answer's rows by position. */
function structuredRows(ans) {
  if (!ans || !Array.isArray(ans.columns) || !Array.isArray(ans.rows)) return [];
  const cols = ans.columns;
  return ans.rows.map((vals) => {
    const row = {};
    cols.forEach((c, i) => {
      const v = vals[i];
      row[c] = v == null ? 'NULL' : String(v);
    });
    return row;
  });
}

function pathView({ from = '', to = '', from_path = '', to_path = '' } = {}) {
  // How one symbol reaches another, from the trace tool: the shortest routes,
  // hop by hop, each hop with its file, line and confidence.
  const fromIn = h('input', { type: 'search', id: 'path-src', value: from, autocomplete: 'off', spellcheck: 'false',
    'aria-label': 'The symbol the route starts at', placeholder: 'From, for example a route handler' });
  const toIn = h('input', { type: 'search', id: 'path-tgt', value: to, autocomplete: 'off', spellcheck: 'false',
    'aria-label': 'The symbol the route should reach', placeholder: 'To, for example the function that writes a table' });
  const form = h('form', { class: 'search', role: 'search', onsubmit: (e) => {
    e.preventDefault();
    const f = fromIn.value.trim();
    const t = toIn.value.trim();
    if (f && t) location.hash = `#/path?from=${encodeURIComponent(f)}&to=${encodeURIComponent(t)}`;
  } }, fromIn, toIn, h('button', { type: 'submit', class: 'top-action-btn', text: 'Trace route' }));
  const head = [
    h('h1', { class: 'page-title', text: 'Path Explorer (A → B)' }),
    h('p', { class: 'lede', text: 'How one symbol reaches another: the shortest routes between them, hop by hop, each with its file, line and how sure the index is.' }),
    form,
  ];
  if (!from || !to) {
    return [...head, nothing('Name two symbols',
      'For example, the handler of a route and the function that writes a table. When a name matches several definitions, the answer lists them so you can choose one.')];
  }
  const args = { from, to };
  if (from_path) args.from_path = from_path;
  if (to_path) args.to_path = to_path;
  return [...head, pending(ask('trace', args), 'the routes', (a) => answerBlock(a, { relationship: 'Hop', why: 'Where it sits' }))];
}

/* The changed side of the diff view: the changed symbols grouped by file,
   each file opening the text the index stored for it (redacted when it was
   indexed, never the working copy) so the code sits beside what it reaches.
   Whole stored files, not hunks; with the range ending at the working tree
   or the index, that text may predate the edits that made a symbol changed. */
function changedHunks(changed, live, total) {
  const byFile = new Map();
  for (const c of changed) {
    const key = c.path || '(no file)';
    if (!byFile.has(key)) byFile.set(key, []);
    byFile.get(key).push(c);
  }
  const files = [...byFile].map(([path, syms]) => {
    const body = h('div', { class: 'hunk-src' });
    let loaded = false;
    const box = h('details', { class: 'hunk-file', ontoggle: (e) => {
      if (!e.target.open || loaded || path === '(no file)') return;
      loaded = true;
      body.append(sourcePanel(path, 0));
    } },
      h('summary', null, h('code', { text: path }), ` ${plural(syms.length, 'changed symbol')}`),
      h('ul', { class: 'hunk-syms' }, ...syms.map((c) => h('li', null, h('code', { text: c.fqn || c.name }), h('span', { class: 'sub', text: ` ${c.why || ''}` })))),
      body);
    return box;
  });
  return h('section', { class: 'section diff-changed', role: 'region', 'aria-label': 'Changed files' },
    h('h2', { text: 'What changed' }),
    h('p', { class: 'sub', text: 'Each file opens its stored source, as the index holds it.' }),
    ...(total > changed.length ? [h('p', { class: 'sub', text: `The first ${changed.length} of ${plural(total, 'changed symbol')} are listed here.` })] : []),
    ...(live ? [h('p', { class: 'sub', text: 'The range ends at uncommitted edits: the stored source may predate them, so it shows the file as last indexed, not the diff.' })] : []),
    ...(files.length ? files : [h('p', { class: 'sub', text: 'No indexed symbol changed in this range.' })]));
}

/* The figures of a range, from the sentence the changes tool writes about the
   whole of it; the rows are only its first page. An answer without that
   sentence did not analyse the range, and there is no figure to show. */
const CHANGES_SENTENCE = /changes (\d+) symbol\(s\) in (\d+) file\(s\) and can reach (\d+) more, (\d+) of them tests\./;
function rangeFigures(a) {
  const m = CHANGES_SENTENCE.exec(a.summary || '');
  if (!m) return null;
  // The reason names a page that was cut and a walk that was cut; only the
  // second makes the figures lower bounds.
  const walk = String(a.truncated_reason || '').replace(/^showing rows [^;]*(; )?/, '');
  const more = walk ? '+' : '';
  const n = (v) => Number(v).toLocaleString('en-US') + more;
  return { changed: Number(m[1]), reached: n(m[3] - m[4]), tests: n(m[4]), cut: walk };
}

function prImpactView({ base = '', head = '' } = {}) {
  // A commit range, read from the index: what it changed, what depends on
  // that, and which tests reach it. Nothing here is drawn without an answer.
  const start = base || 'HEAD~1';
  const end = head || 'HEAD';
  const baseInput = h('input', { type: 'search', id: 'impact-base', value: start, autocomplete: 'off', spellcheck: 'false',
    'aria-label': 'The branch or commit the change starts from', placeholder: 'main' });
  const headInput = h('input', { type: 'search', id: 'impact-head', value: end, autocomplete: 'off', spellcheck: 'false',
    'aria-label': 'The branch or commit the change ends at', placeholder: 'HEAD' });
  const form = h('form', { class: 'search', role: 'search', onsubmit: (e) => {
    e.preventDefault();
    const b = baseInput.value.trim();
    const hd = headInput.value.trim() || 'HEAD';
    if (b) location.hash = `#/impact?base=${encodeURIComponent(b)}&head=${encodeURIComponent(hd)}`;
  } }, baseInput, headInput, h('button', { type: 'submit', class: 'top-action-btn', text: 'Analyse range' }));

  // The worktree switch: end the range at what is edited and not yet committed.
  const live = end.toUpperCase() === 'WORKTREE';
  // STAGED, like WORKTREE, ends the range past the last commit. The CI
  // command cannot name either: the impact command reads git revisions, and
  // a CI job only ever sees what was committed, so it ends at HEAD.
  const uncommitted = live || end.toUpperCase() === 'STAGED';
  const ciHead = uncommitted ? 'HEAD' : end;
  const worktree = h('input', { type: 'checkbox', id: 'impact-worktree', checked: live || undefined, onchange: (e) => {
    const b = baseInput.value.trim() || start;
    location.hash = `#/impact?base=${encodeURIComponent(b)}&head=${e.target.checked ? 'WORKTREE' : 'HEAD'}`;
  } });
  const answer = ask('changes', { base: start, head: end });
  const card = (value, label, sub, tone) => h('div', { class: 'metric-card' },
    h('div', { class: `card-val ${tone}`, text: value }),
    h('div', { class: 'card-lbl', text: label }),
    h('div', { class: 'card-sub', text: sub }));

  return [
    h('h1', { class: 'page-title', text: 'PR Blast Radius & Diff Impact' }),
    h('p', { class: 'lede', text: `What ${start}..${end} changed, the code that depends on it, and the tests that reach it, read from the index.` }),
    form,
    h('label', { class: 'sub impact-worktree' }, worktree, ' Include edits not yet committed (head=WORKTREE)'),
    pending(answer, 'the impact of this range', (a) => {
      if (a.failed) return emptyState(a);
      const items = a.items || [];
      const f = rangeFigures(a);
      const cards = (changed, reached, tests, risk) => h('div', { class: 'metric-cards' },
        card(changed, 'Changed symbols', 'Defined in the changed files', 'val-ink'),
        card(reached, 'Code within reach', 'Depends on a changed symbol', f ? 'val-accent' : 'val-ink'),
        card(tests, 'Tests that reach it', 'Run these before merging', f ? 'val-good' : 'val-ink'),
        card(risk ? `${risk[1]}/100` : '—', 'Highest risk', 'The maximum over the changed symbols, never a total', risk && Number(risk[1]) >= 60 ? 'val-caution' : 'val-ink'));
      if (!f && !items.length) {
        return h('div', null, cards('—', '—', '—', null),
          nothing('This range was not analysed', a.summary, ...(a.notes || []).slice(0, 2),
            'A range is read from git and needs two commits: in a repository with one commit there is nothing before HEAD to compare with, and without git there is no range at all.'));
      }
      return h('div', null,
        f ? cards(f.changed.toLocaleString('en-US'), f.reached, f.tests, /\((\d+)\/100/.exec(a.summary || '')) : cards('—', '—', '—', null),
        f && f.cut && h('p', { class: 'note caution', text: `The figures after “changed” are the least they could be: ${f.cut}.` }),
        h('div', { class: 'diff-split' },
          changedHunks(items.filter((i) => i.kind === 'changed'), uncommitted, f ? f.changed : 0),
          h('div', { class: 'diff-reach' }, answerBlock(a, { relationship: 'Role', why: 'Why it is listed' }))),
        h('section', { class: 'section' }, h('h2', { text: 'Put this on the pull request' }),
          h('p', { class: 'sub', text: uncommitted
            ? 'The same analysis as a comment on the pull request, from CI. CI sees only what is committed, so the command ends at HEAD: commit the edits first.'
            : 'The same analysis as a comment on the pull request, from CI.' }),
          copyable(`graphlume --json impact --base ${start} --head ${ciHead} > impact.json && graphlume report pr --impact impact.json`)));
    }),
  ];
}

/* An inventory the tool pages: the first rows, a sentence that says how much
   of the whole they are, a filter the tool applies, and a button that asks
   for the next rows by offset. A page never shows part of a list as if it
   were all of it. */
const MORE_ROWS = 200;
function pagedInventory({ tool, noun, controls, filterArgs, head, row, onAnswer, kept }) {
  // A control named for the address (data-param) starts from what the address
  // says and is written back to it when the reader changes it.
  const named = kept ? controls.filter((c) => c.dataset.param) : [];
  for (const c of named) {
    c.value = kept.params[c.dataset.param] || '';
    if (c.tagName === 'SELECT' && c.selectedIndex < 0) c.selectedIndex = 0;
  }
  const remember = () => { if (kept && box.isConnected) keepInAddress(kept.route, { ...kept.params, ...Object.fromEntries(named.map((c) => [c.dataset.param, c.value.trim()])) }); };
  const tbody = h('tbody');
  const count = h('p', { class: 'sub page-count', role: 'status', 'aria-live': 'polite' });
  const more = h('button', { class: 'btn quiet page-more', type: 'button', hidden: true }, `Load ${MORE_ROWS} more`);
  const table = h('div', { class: 'table-wrap' }, h('table', { class: 'locked-table' }, head, tbody));
  const box = h('div', null, loading(`Reading the ${noun}`));
  const problem = h('p', { class: 'sub', role: 'status', 'aria-live': 'polite' });
  let shown = 0;
  let next = 0;
  let asking = 0;
  async function load(fresh) {
    const mine = ++asking;
    more.disabled = true;
    problem.textContent = '';
    try {
      const a = await ask(tool, { ...filterArgs(), ...(fresh ? {} : { offset: next, limit: MORE_ROWS }) });
      if (!fresh) must(a);
      if (mine !== asking) return; // a newer filter was asked for; its answer draws
      if (fresh && onAnswer) onAnswer(a);
      const items = a.items || [];
      if (fresh) { tbody.replaceChildren(); shown = 0; }
      if (fresh && !items.length) { box.replaceChildren(emptyState(a)); return; }
      tbody.append(...items.map(row));
      shown += items.length;
      // The item envelope pages under `page`; an answer paged at the top level
      // ({limit, offset, total, truncated}, as plan 2 pages the CLI's JSON) is
      // read the same way, so its count is still the whole.
      const page = a.page || {};
      const total = typeof page.total === 'number' ? page.total : typeof a.total === 'number' ? a.total : shown;
      next = page.next_offset || (!a.page && a.truncated && shown < total ? (a.offset || 0) + items.length : 0);
      count.textContent = `Showing ${shown.toLocaleString('en-US')} of ${total.toLocaleString('en-US')} ${nounFor(total, noun)}${
        a.truncated && !next && shown >= total ? '; the answer was cut short, so there are more' : ''}`;
      more.hidden = !next;
      more.disabled = false;
      if (fresh) box.replaceChildren(count, table, more, problem);
    } catch (err) {
      if (mine !== asking) return;
      // The rows already read are still right: keep them, and say what is missing.
      if (fresh) { box.replaceChildren(failure(`The ${noun}`, err)); return; }
      problem.textContent = `The next ${noun} could not be loaded: ${err.message}`;
      more.disabled = false;
    }
  }
  more.addEventListener('click', () => load(false));
  let wait = 0;
  const refilter = () => { clearTimeout(wait); wait = setTimeout(() => { remember(); load(true); }, 250); };
  for (const c of controls) c.addEventListener(c.tagName === 'SELECT' ? 'change' : 'input', refilter);
  load(true);
  return [h('form', { class: 'inv-filter', role: 'search', onsubmit: (e) => { e.preventDefault(); remember(); load(true); } }, controls), box];
}

/* The names of the tools this project's server registers, asked once per page
   load. A page whose tool is conditional (estate) asks before it calls. */
const toolList = () => fetch(`${API}/tools`, { headers: { Accept: 'application/json' } })
  .then((r) => { if (!r.ok) throw new Error(`The server answered ${r.status}.`); return r.json(); });
let toolNamesAsked = null;
function toolNames() {
  if (!toolNamesAsked) {
    toolNamesAsked = toolList()
      .then((b) => new Set((b.tools || []).map((t) => t.name)))
      .catch((err) => { toolNamesAsked = null; throw err; });
  }
  return toolNamesAsked;
}

/* The estate: repositories read together, each from its own index (estate:
   in .graphlume.yml). The estate tool exists only when one is configured and
   readable; without it the page says how to set one up, or why the file
   could not be read (upkeep reads it). */
function estateView({ action = 'links', symbol = '' } = {}) {
  const body = h('div', null, loading('Looking for an estate'));
  toolNames().then((names) => {
    if (names.has('estate')) { body.replaceChildren(...estateBody(action, symbol)); return null; }
    return read('upkeep').then((u) => body.replaceChildren(estateMissing(u.estate || {})));
  }).catch((err) => body.replaceChildren(failure('The estate', err)));
  return [
    h('h1', { class: 'page-title', text: 'Estate' }),
    h('p', { class: 'lede', text: 'Several repositories read together: calls from one into another, tables more than one of them touches, and who calls a function from outside its own repository.' }),
    body,
  ];
}

function estateMissing(e) {
  if (e.configured && e.error) {
    return h('div', { class: 'state bad' },
      h('h2', { text: 'The estate file could not be read' }),
      h('p', { text: e.error }),
      h('p', { text: 'Fix the file, then restart the portal so it reads it again:' }),
      copyable('graphlume ui stop && graphlume ui'));
  }
  return nothing(`No estate is configured for ${hub.current || $('#project').textContent}`,
    'An estate lists the repositories to read together, each by the path of its index. Write one in this repository, for example estate.yml:',
    copyable('members:\n  - name: payments\n    index: ../payments/.graphlume/index.db\n  - name: ledger\n    index: ../ledger/.graphlume/index.db'),
    'Name it in .graphlume.yml, then restart the portal:',
    copyable('estate: estate.yml'),
    copyable('graphlume ui stop && graphlume ui'));
}

const ESTATE_ACTIONS = [['links', 'Links between repositories'], ['callers', 'Callers from anywhere'], ['impact', 'What depends on it']];
function estateBody(action, symbol) {
  const go = (next) => { location.hash = withQuery('#/estate', next); };
  const seg = h('div', { class: 'seg', role: 'group', 'aria-label': 'What to ask the estate' },
    ESTATE_ACTIONS.map(([id, label]) => h('button', {
      type: 'button', 'aria-pressed': String(action === id), onclick: () => go({ action: id === 'links' ? '' : id, symbol }),
    }, label)));
  const cellOf = (i) => h('td', null, h('span', { class: 'name', text: i.name || '' }), i.path ? whereCell(i.path, i.line) : '');
  if (action === 'links') {
    const floor = h('select', { 'aria-label': 'Lowest confidence', class: 'inv-method' },
      [['', 'Every row'], ['high', `≥ ${TIERS.high.label}`], ['exact', 'Proven only']].map(([v, t]) => h('option', { value: v, text: t })));
    return [seg, ...pagedInventory({
      tool: 'estate', noun: 'links', controls: [floor],
      filterArgs: () => ({ action: 'links', ...(floor.value ? { min_confidence: floor.value } : {}) }),
      head: [h('thead', null, h('tr', null, ['From', 'To', 'How sure', 'Why'].map((c) => h('th', { text: c }))))],
      row: (i) => h('tr', { class: 'row-52' }, cellOf(i),
        h('td', null, h('span', { class: 'name', text: String(i.fqn || '').split(' -> ').pop() || kindWord(i.kind) })),
        h('td', null, tierMark(i.confidence)),
        h('td', null, h('span', { class: 'why', text: i.why || '' }))),
    })];
  }
  const input = h('input', { type: 'search', class: 'mp-input', value: symbol, 'aria-label': 'Symbol as member:name',
    placeholder: 'member:name, for example payments-core:Gateway.Charge' });
  const form = h('form', { class: 'inv-filter', role: 'search', onsubmit: (e) => {
    e.preventDefault();
    const v = input.value.trim();
    if (v) go({ action, symbol: v });
  } }, input, h('button', { type: 'submit', class: 'top-action-btn', text: 'Ask' }));
  if (!symbol) return [seg, form, nothing('Name a symbol', 'Write it as member:name, with the member as the estate file names it.')];
  return [seg, form, ...pagedInventory({
    tool: 'estate', noun: action === 'callers' ? 'callers' : 'dependants', controls: [],
    filterArgs: () => ({ action, symbol }),
    head: [h('thead', null, h('tr', null, ['Name', 'How sure', 'Why'].map((c) => h('th', { text: c }))))],
    row: (i) => h('tr', { class: 'row-52' }, cellOf(i), h('td', null, tierMark(i.confidence)), h('td', null, h('span', { class: 'why', text: i.why || '' }))),
  })];
}

/* Dependencies: what the manifests declare and how much of it is imported,
   checked against advisories the reader supplies (nothing is downloaded),
   their licences from files on this machine, and the SBOM. Each tab is one
   report tool, asked when its tab is open. */
function depsView(params) {
  const declared = ask('deps');
  const tabs = [
    { id: 'declared', label: 'Declared', lede: 'Every dependency a manifest declares, with how many indexed files import it.',
      count: declared.then((a) => (must(a).dependencies || []).length), panel: () => pending(declared, 'the declared dependencies', depsDeclaredPanel) },
    { id: 'vulns', label: 'Advisories', lede: 'Declared dependencies checked against OSV advisories you supply. Nothing is downloaded.',
      count: null, panel: () => vulnsPanel(params.advisories || '') },
    { id: 'licences', label: 'Licences', lede: 'The licence of each dependency, read from files already on this machine.',
      count: null, panel: () => pending(ask('licenses'), 'the licences', licencesPanel) },
    { id: 'sbom', label: 'SBOM', lede: 'A CycloneDX bill of materials of the declared dependencies.',
      count: null, panel: () => pending(ask('sbom'), 'the bill of materials', sbomPanel) },
  ];
  return [
    h('h1', { class: 'page-title', text: 'Dependencies' }),
    h('p', { class: 'lede', text: 'What this repository depends on, what it actually imports, what advisories say about it and under which licences.' }),
    ...tabbed('#/deps', params, tabs, 'Dependency views'),
  ];
}

function depsDeclaredPanel(a) {
  if (a.failed) return emptyState(a);
  const all = a.dependencies || [];
  if (!all.length) return withAside(nothing('No dependency manifest is indexed', a.summary || 'go.mod, package.json, pom.xml, build.gradle, requirements.txt, pyproject.toml and Cargo.toml are read.'), askNote(a));
  const notImported = (d) => !d.Indirect && d.Importers === 0;
  const unused = h('input', { type: 'checkbox' });
  const box = h('div');
  const draw = () => {
    const rows = unused.checked ? all.filter(notImported) : all;
    box.replaceChildren(clientPaged(rows, 'dependencies', (page) => simpleTable(
      ['Package', 'Version', 'Ecosystem', 'Scope', 'Declared in', 'Imported by'], page.map((d) => [
        h('span', { class: 'name', text: d.Name }), h('span', { text: d.Version || '—' }), h('span', { class: 'tag', text: d.Ecosystem }),
        h('span', { text: d.Scope || '—' }), d.Manifest ? whereCell(d.Manifest, d.Line) : '',
        h('span', { class: 'why', text: d.Indirect ? 'indirect (the manifest says so)' : plural(d.Importers, 'file') })]))));
  };
  unused.addEventListener('change', draw);
  draw();
  const runtime = all.filter((d) => d.Scope === 'runtime').length;
  const idle = all.filter(notImported).length;
  return withAside(h('div', null,
    h('div', { class: 'metric-cards' },
      metric(all.length, 'Declared', 'In every manifest the index read'),
      metric(runtime, 'Runtime', `${all.length - runtime} for development or tests`),
      metric(idle, 'Not imported', 'No indexed file imports them', idle ? 'val-caution' : 'val-good')),
    h('label', { class: 'mp-check' }, unused, 'Only the ones no indexed file imports'), box),
    limitsNote(a), askNote(a));
}

function vulnsPanel(advisories) {
  const input = h('input', { type: 'search', class: 'mp-input', value: advisories, 'aria-label': 'Advisory files in this repository',
    placeholder: 'security/osv.json, or a directory of OSV files' });
  const form = h('form', { class: 'inv-filter', role: 'search', onsubmit: (e) => {
    e.preventDefault();
    location.hash = withQuery('#/deps', { tab: 'vulns', advisories: input.value.trim() });
  } }, input, h('button', { type: 'submit', class: 'top-action-btn', text: 'Check' }));
  const paths = advisories.split(',').map((s) => s.trim()).filter(Boolean);
  return h('div', null, form, pending(ask('vulns', paths.length ? { advisories: paths } : {}), 'the advisory check', vulnsBody));
}

const REACH_WORDS = {
  referenced: 'used: a symbol it names is referenced', imported_symbol_use_unknown: 'imported; use not known',
  import_use_unknown: 'not known', not_imported: 'not imported',
};
function vulnsBody(a) {
  if (a.failed) return emptyState(a);
  if (a.checked === false) {
    return withAside(nothing('No advisories were given, so nothing was checked',
      `${plural(a.declared_dependencies || 0, 'declared dependency', 'declared dependencies')} would be. This is not a clean result.`,
      ...(a.how_to_obtain_advisories || []),
      copyable('graphlume vulns --advisories security/osv.json')), askNote(a));
  }
  const findings = a.findings || [];
  const s = a.summary || {};
  const affected = s.affected ?? findings.length;
  return withAside(h('div', null,
    h('div', { class: 'metric-cards' },
      metric(affected, 'Affected', 'Declared versions an advisory covers', affected ? 'val-bad' : 'val-good'),
      metric(s.referenced ?? 0, 'Used', 'A symbol the advisory names is referenced'),
      metric(s.not_affected ?? 0, 'Not affected', 'Compared and cleared')),
    findings.length
      ? clientPaged(findings, 'findings', (rows) => simpleTable(['Advisory', 'Package', 'Declared in', 'Fixed in', 'Used here'], rows.map((f) => {
        const p = f.package || {};
        return [h('span', { class: 'name', text: [f.advisory, f.severity].filter(Boolean).join(' · ') }),
          h('span', { class: 'name', text: `${p.name || ''} ${p.version || ''}`.trim() }),
          p.manifest ? whereCell(p.manifest, p.line) : '',
          h('span', { class: 'why', text: (f.fixed_in || []).join(', ') || 'no fix listed' }),
          h('span', { class: 'why', text: REACH_WORDS[(f.reachability || {}).state] || 'not known' })];
      })))
      : nothing('No declared dependency is affected', 'By the advisories given. An advisory you did not supply was not checked.')),
    limitsNote({ ...a, notes: [...(a.caveats || []), ...(a.notes || [])] }), askNote(a));
}

function licencesPanel(a) {
  if (a.failed) return emptyState(a);
  const rows = a.dependencies || [];
  if (!rows.length) return withAside(nothing('No dependency manifest is indexed', 'So there are no licences to report.'), askNote(a));
  const cat = (a.summary || {}).by_category || {};
  const copyleft = (cat.weak_copyleft || 0) + (cat.strong_copyleft || 0);
  return withAside(h('div', null,
    h('div', { class: 'metric-cards' },
      metric(cat.permissive || 0, 'Permissive'),
      metric(copyleft, 'Copyleft', `${cat.strong_copyleft || 0} strong`, cat.strong_copyleft ? 'val-caution' : 'val-ink'),
      metric(cat.unknown || 0, 'Unknown', 'No licence found on this machine', cat.unknown ? 'val-caution' : 'val-good')),
    clientPaged(rows, 'licences', (page) => simpleTable(['Package', 'Licence', 'Category', 'Found in'], page.map((d) => [
      h('span', { class: 'name', text: `${d.name} ${d.version || ''}`.trim() }), h('span', { text: d.license }),
      h('span', { class: 'tag', text: String(d.category || '').replace('_', ' ') }),
      h('span', { class: 'why', text: d.source === 'unknown' ? (d.reason || 'not found') : [d.source, d.path].filter(Boolean).join(': ') })])))),
    limitsNote({ ...a, notes: [a.note].filter(Boolean) }), askNote(a));
}

function sbomPanel(a) {
  if (a.failed) return emptyState(a);
  const comps = a.components || [];
  if (!comps.length) return withAside(nothing('The SBOM lists no component', 'The index holds no declared dependency.'), askNote(a));
  return withAside(h('div', null,
    h('p', { class: 'sub', text: `CycloneDX ${a.specVersion || ''}: ${plural(comps.length, 'component')}. Packages only a lockfile names are not listed.` }),
    clientPaged(comps, 'components', (page) => simpleTable(['Component', 'Version', 'Package URL'], page.map((c) => [
      h('span', { class: 'name', text: c.name }), h('span', { text: c.version || '—' }), h('span', { class: 'where', text: c.purl || '' })]))),
    h('p', { class: 'sub', text: 'Write the whole document to a file:' }), copyable('graphlume sbom > sbom.cdx.json')),
    askNote(a));
}

/* Settings: the configuration in force for this project, each value with the
   layer that decided it (user config, the repository's .graphlume.yml, or the
   default), and what was held back from the repository's layer. Read-only. */
async function fetchSettings() {
  const res = await fetch(`${API}/config`, { headers: { Accept: 'application/json' } });
  noteRevision(res);
  if (!res.ok) {
    let body = null;
    try { body = await res.json(); } catch { /* keep the status */ }
    const err = new Error((body && (typeof body.error === 'string' ? body.error : body.error && body.error.message)) || `The server answered ${res.status}.`);
    err.status = res.status;
    throw err;
  }
  return res.json();
}
const LAYER_WORDS = { user: 'Your user config', repo: 'This repository (.graphlume.yml)', default: 'Default' };
function settingsView() {
  // The config route is the hub's: `graphlume view` and `serve --http` have none.
  if (!hub.on) {
    return [h('h1', { class: 'page-title', text: 'Settings' }),
      nothing('Settings are shown by the hub',
        'This page is served without a hub, which is what reads the configuration. Run this in the project and open it there to see the values in force:',
        copyable('graphlume ui'))];
  }
  return [
    h('h1', { class: 'page-title', text: 'Settings' }),
    h('p', { class: 'lede', text: 'The values in force for this project and where each one comes from. This page only reads them: change a value in your user config or in .graphlume.yml.' }),
    pending(fetchSettings(), 'the settings', (a) => [
      (a.warnings || []).length
        ? h('section', { class: 'section', 'aria-label': 'Held back' },
          h('h2', { text: 'Held back' }),
          h('ul', { class: 'warns' }, a.warnings.map((w) => h('li', { class: 'sev-caution', text: w }))))
        : null,
      h('section', { class: 'section', 'aria-label': 'Effective values' },
        h('h2', { text: 'Effective values' }),
        simpleTable(['Setting', 'Value', 'Set by'], (a.values || []).map((v) => [h('code', { text: v.key }), v.value || '(empty)', LAYER_WORDS[v.layer] || v.layer]))),
    ], () => render()),
  ];
}

/* Policy & CI: the rules this repository declares for itself (policy: and
   architecture: in .graphlume.yml), checked the way CI checks them, by the
   same commands. Read-only: nothing here gates or changes anything. */
function policyView({ base = '' } = {}) {
  const baseIn = h('input', { type: 'search', id: 'policy-base', value: base, autocomplete: 'off', spellcheck: 'false',
    'aria-label': 'Compare from this revision', placeholder: 'Base revision (default: origin/main, main or master)' });
  const form = h('form', { class: 'search', role: 'search', onsubmit: (e) => {
    e.preventDefault();
    const v = baseIn.value.trim();
    location.hash = v ? `#/policy?base=${encodeURIComponent(v)}` : '#/policy';
  } }, baseIn);
  const args = base ? { base } : {};
  const section = (title, ...kids) => h('section', { class: 'section', 'aria-label': title }, h('h2', { text: title }), kids);
  return [
    h('h1', { class: 'page-title', text: 'Policy & CI' }),
    h('p', { class: 'lede', text: 'The rules this repository declares for itself, checked as CI checks them: against the change from a base revision, and the committed index.' }),
    form,
    section('Policy check', pending(ask('policy', args), 'the policy check', (a) => policyBody(a, args))),
    section('Architecture',
      h('p', { class: 'sub' }, 'Which declared components call which, and the calls a rule forbids. ', h('a', { href: '#/map?arch=1' }, 'Show them on the map')),
      pending(ask('arch', {}), 'the architecture', archBody)),
    section('What each rule checks', pending(ask('overview'), 'the declared rules', rulesBody)),
    section('Put it in CI',
      h('p', { class: 'sub', text: 'The same check as SARIF for GitHub code scanning. It exits 2 when an error-severity rule is broken.' }),
      copyable(`graphlume policy check${base ? ` --base ${base}` : ''} --format sarif --out policy.sarif`)),
  ];
}

const sevMark = (severity) => h('span', { class: `sev ${/^(error|high|critical)$/.test(severity) ? 'sev-bad' : 'sev-caution'}`, text: severity || 'error' });

function policyBody(a, args) {
  if (a.failed) return emptyState(a);
  const evaluated = a.evaluated || [];
  if (!evaluated.length) {
    return withAside(nothing('No policy is declared',
      'This repository has no policy: block in .graphlume.yml, so the check evaluated no rule. Every rule type, with an example block:',
      copyable('graphlume policy explain')), askNote(a));
  }
  const violations = a.violations || [];
  const range = `${a.base_rev || args.base || 'base'}..${a.head_rev || 'HEAD'}`;
  const errors = a.errors || 0;
  const warnings = a.warnings || 0;
  return withAside(h('div', null,
    h('p', { class: 'verdict' }, h('b', { text: a.passed === false ? 'Failed' : 'Passed' }),
      ` for ${range}: ${plural(errors, 'error')}, ${plural(warnings, 'warning')} from ${plural(evaluated.length, 'rule type')} checked.`),
    h('div', { class: 'metric-cards' },
      metric(errors, 'Errors', 'Fail the check (exit 2)', errors ? 'val-bad' : 'val-good'),
      metric(warnings, 'Warnings', 'Reported; do not fail', warnings ? 'val-caution' : 'val-good'),
      metric(evaluated.length, 'Rule types', evaluated.join(', '), 'val-accent')),
    violations.length
      ? clientPaged(violations, 'violations', (rows) => simpleTable(['Rule', 'Severity', 'Where', 'What', 'How sure'], rows.map((v) => [
        h('span', { class: 'tag', text: v.rule || '' }), sevMark(v.severity),
        v.path ? whereCell(v.path, v.line) : h('span', { class: 'muted', text: 'no single file' }),
        h('span', { class: 'why', text: v.message || '' }), tierMark(v.confidence)])))
      : h('p', { class: 'sub', text: `No rule is broken between ${range}.` })),
    limitsNote(a), askNote(a));
}

function archBody(a) {
  if (a.failed) return emptyState(a);
  if (!a.architecture_declared) {
    return withAside(nothing('No architecture is declared',
      a.note || 'Add an architecture: block to .graphlume.yml: components by path, and rules saying which may not call which.',
      copyable('graphlume policy explain')), askNote(a));
  }
  const comps = a.components || [];
  const crossings = a.crossings || [];
  const violations = a.violations || [];
  return withAside(h('div', null,
    h('div', { class: 'metric-cards' },
      metric(comps.length, 'Components', comps.map((c) => c.name).join(', ')),
      metric(violations.length, 'Forbidden calls', `${plural(a.rules_evaluated || 0, 'rule')} checked`, violations.length ? 'val-bad' : 'val-good'),
      metric(a.unassigned_symbols ?? '—', 'Outside every component', 'Definitions no component includes')),
    h('h3', { class: 'brief-h', text: 'Calls between components' }),
    crossings.length
      ? clientPaged(crossings, 'crossings', (rows) => simpleTable(['From', 'To', 'Calls', 'Allowed', 'Weakest link'], rows.map((c) => [
        h('span', { class: 'name', text: c.from }), h('span', { class: 'name', text: c.to }), h('span', { text: String(c.count) }),
        h('span', { class: `sev ${c.violation ? 'sev-bad' : 'sev-good'}`, text: c.violation ? 'forbidden' : 'allowed' }),
        tierMark(c.weakest_confidence)])))
      : h('p', { class: 'sub', text: 'No component calls another.' }),
    violations.length > 0 && [h('h3', { class: 'brief-h', text: 'Forbidden calls' }),
      clientPaged(violations, 'forbidden calls', (rows) => simpleTable(['Rule', 'Call', 'Where', 'How sure'], rows.map((v) => [
        h('span', { class: 'tag', text: v.rule_id }),
        h('span', { class: 'why', text: `${v.from_symbol} (${v.from_component}) ${String(v.kind || 'reaches').toLowerCase()} ${v.to_symbol} (${v.to_component})` }),
        v.file_path ? whereCell(v.file_path, v.line) : '', tierMark(v.confidence)])))]),
    limitsNote(a), askNote(a));
}

function rulesBody(a) {
  if (a.failed) return emptyState(a);
  const p = (a.rules || {}).policy || {};
  const rules = p.rules || [];
  if (!rules.length) return nothing('No rule is configured', 'Every rule type, what it checks and an example block:', copyable('graphlume policy explain'));
  return h('div', null,
    h('ul', { class: 'rows' }, rules.map((r) => h('li', { class: 'plain-row' }, h('b', { text: r.name }), ' ', h('span', { class: 'why', text: r.summary })))),
    p.source && h('p', { class: 'sub', text: `Read from ${p.source}.` }));
}

function endpointsView(params) {
  const method = h('select', { 'data-param': 'method', 'aria-label': 'Method', class: 'inv-method' },
    ['', 'GET', 'POST', 'PUT', 'PATCH', 'DELETE'].map((m) => h('option', { value: m, text: m || 'Any method' })));
  const text = h('input', { type: 'search', class: 'mp-input', 'data-param': 'q', 'aria-label': 'Filter routes by path or handler', placeholder: 'Filter by path or handler, e.g. /payments' });
  return [
    h('h1', { class: 'page-title', text: 'HTTP Endpoints & API Surface' }),
    h('p', { class: 'lede', text: 'Every HTTP route the index found, with the function that answers it and where it is declared.' }),
    pagedInventory({
      tool: 'endpoints',
      noun: 'routes',
      kept: { route: 'endpoints', params },
      controls: [method, text],
      filterArgs: () => ({ ...(method.value ? { method: method.value } : {}), ...(text.value.trim() ? { query: text.value.trim() } : {}) }),
      head: [
        h('colgroup', null, h('col', { class: 'col-10' }), h('col', { class: 'col-30' }), h('col', { class: 'col-25' }), h('col', { class: 'col-25' }), h('col', { class: 'col-10' })),
        h('thead', null, h('tr', null,
          h('th', { text: 'Method' }), h('th', { text: 'Route Path' }), h('th', { text: 'Handler Function' }),
          h('th', { text: 'Source File & Line' }), h('th', { text: 'Confidence' }))),
      ],
      row: (item) => {
        // What guards a route or what its inline handler calls is listed under
        // it, and is not a route of its own.
        if (!isRoute(item)) {
          return h('tr', { class: 'row-52' }, h('td', null, h('span', { class: 'kindtag', text: kindWord(item.kind) })),
            h('td', null, h('span', { class: 'name', text: item.name || '' })), h('td', null, h('span', { class: 'why', text: item.why || '' })),
            h('td', null, item.path ? whereCell(item.path, item.line) : ''), h('td', null, tierMark(item.confidence)));
        }
        const r = endpointOf(item);
        return h('tr', { class: 'row-52' },
          h('td', null, h('span', { class: 'tag', text: r.method })),
          h('td', null, h('a', { class: 'name', href: routeHref(r.signature, r.declPath) }, breakableName(r.routePath))),
          h('td', null, r.handler ? symbolLink(r.handler, r.handlerPath) : h('span', { class: 'why', text: r.unbound || 'not recorded' })),
          h('td', null, whereCell(r.declPath, r.declLine)),
          h('td', null, tierMark(r.confidence)));
      },
    }),
  ];
}

function tablesInventoryView(params) {
  const text = h('input', { type: 'search', class: 'mp-input', 'data-param': 'q', 'aria-label': 'Filter tables by name', placeholder: 'Filter by table name, e.g. payments' });
  return [
    h('h1', { class: 'page-title', text: 'Database Tables & Storage Surface' }),
    h('p', { class: 'lede', text: 'Relational tables, document collections, and storage stores accessed by repository queries and mutations.' }),
    pagedInventory({
      tool: 'tables',
      noun: 'tables',
      kept: { route: 'tables', params },
      controls: [text],
      filterArgs: () => (text.value.trim() ? { query: text.value.trim() } : {}),
      head: [
        h('colgroup', null, h('col', { class: 'col-30' }), h('col', { class: 'col-15' }), h('col', { class: 'col-15' }), h('col', { class: 'col-25' }), h('col', { class: 'col-15' })),
        h('thead', null, h('tr', null,
          h('th', { text: 'Table Name' }), h('th', { class: 'num', text: 'Reading Statements' }), h('th', { class: 'num', text: 'Writing Statements' }),
          h('th', { text: 'Declaration' }), h('th', { text: 'Action' }))),
      ],
      row: (i) => {
        const m = /(\d+) read\(s\), (\d+) write\(s\); (.*)/.exec(i.why || '');
        return h('tr', { class: 'row-52' },
          h('td', null, h('a', { class: 'name', href: tableHref(i.name) }, breakableName(i.name))),
          h('td', { class: 'num', text: m ? m[1] : '—' }),
          h('td', { class: 'num', text: m ? m[2] : '—' }),
          h('td', null, h('span', { class: 'why', text: m ? (/^declared/.test(m[3]) ? 'in this repository' : 'used but not declared here: probably owned by another service') : (i.why || '') })),
          h('td', null, h('button', { type: 'button', class: 'top-action-btn', onclick: () => { location.hash = tableHref(i.name); }, text: 'Inspect' })));
      },
    }),
  ];
}

function eventsInventoryView() {
  const answer = ask('events');
  const site = (x) => h('div', { class: 'site' },
    h('div', null, symbolLink(x.symbol_name || x.symbol_fqn, x.file_path, x.line), ' ', tierMark(x.confidence)),
    h('div', null, fileLink(x.file_path, x.line)));
  /* A busy topic has dozens of sites; the first few show and the rest open on
     demand, so a row stays about as tall as its neighbours. */
  const SHOWN = 2;
  const sites = (list) => (list && list.length)
    ? h('div', null, list.slice(0, SHOWN).map(site),
        list.length > SHOWN && h('details', { class: 'more-sites' },
          h('summary', { text: `${list.length - SHOWN} more` }),
          list.slice(SHOWN).map(site)))
    : h('span', { class: 'why', text: 'none in this index' });
  return [
    h('h1', { class: 'page-title', text: 'Event Bus & Messaging Topology' }),
    h('p', { class: 'lede', text: 'Topics the code publishes to or consumes from (Kafka, RabbitMQ, SQS, SNS, Pub/Sub, JMS), with the function and line of every producer and consumer.' }),
    pending(answer, 'the event topics', (a) => {
      if (a.failed) return emptyState(a);
      const topics = a.topics || [];
      if (!topics.length) return nothing('No event topics found in this index', a.note);
      return h('div', { class: 'with-aside' },
        h('div', { class: 'table-wrap' },
          h('table', { class: 'locked-table' },
            h('colgroup', null,
              h('col', { class: 'col-25' }),
              h('col', { class: 'col-10' }),
              h('col', { class: 'col-30' }),
              h('col', { class: 'col-30' })),
            h('thead', null,
              h('tr', null,
                h('th', { text: 'Topic' }),
                h('th', { text: 'Broker' }),
                h('th', { text: 'Producers' }),
                h('th', { text: 'Consumers' }))),
            h('tbody', null,
              topics.map((t) => h('tr', { class: 'row-52' },
                h('td', null, h('strong', { text: t.topic })),
                h('td', null, h('span', { class: 'tag', text: t.broker })),
                h('td', null, sites(t.producers)),
                h('td', null, sites(t.consumers))
              ))
            )
          )
        ),
        h('aside', null,
          h('div', { class: 'note caution' }, h('h3', { text: 'What this answer cannot see' }), h('p', { text: a.note || '' })),
          askNote(a)));
    })
  ];
}

/* One finding's reason: "[severity] what -> how to fix it". */
function blindspotReason(why) {
  const m = /^\[(\w+)\] ([\s\S]*?)(?: -> ([\s\S]*))?$/.exec(why || '');
  if (!m) return h('span', { class: 'why', text: why || '' });
  return [h('span', { class: 'why', text: m[2] }), m[3] && h('div', { class: 'sub', text: `Fix: ${m[3]}` })];
}
const BLINDSPOT_KINDS = {
  unresolved_call: 'Calls and references it could not bind', untested_critical: 'Critical code no test reaches',
  unmapped_endpoint: 'Routes without a handler', orphan_table: 'Tables nothing uses',
  missing_config: 'Configuration read and never set', unparsed_file: 'Files it could not parse',
};
function blindspotsView() {
  const blindspots = allPages('blindspots');
  return [
    h('h1', { class: 'page-title', text: 'Code Intelligence Blindspots' }),
    h('p', { class: 'lede', text: 'Where the index cannot see: calls it could not bind, critical code no test reaches, routes without a handler, tables nothing uses, config read but never set, and files it could not parse.' }),
    pending(blindspots, 'the blindspots', (a) => {
      const items = a.items;
      if (!items.length) return withAside(nothing('No blind spots were found', 'An empty list means none was found, never that none exists.'), limitsNote(a), askNote(a));
      // The tool stops looking after so many findings of one kind, and says so.
      const stop = Number((/stopped at (\d+) findings each/.exec(a.summary || '') || [])[1]) || 0;
      const short = `search stops at ${stop} findings of one kind, so a kind that shows ${stop} may have more`;
      const kinds = new Map();
      for (const i of items) kinds.set(i.kind, [...(kinds.get(i.kind) || []), i]);
      const least = (n) => (stop && n >= stop ? `at least ${n}` : String(n));
      return withAside([
        h('p', { class: 'verdict' }, h('b', { text: `${stop ? 'At least ' : ''}${plural(a.total, 'blind spot')}` }), ` in ${plural(kinds.size, 'kind')}.`),
        stop > 0 && h('p', { class: 'sub', text: `The ${short}.` }),
        [...kinds].map(([kind, rows]) => h('section', { class: 'section', 'aria-label': BLINDSPOT_KINDS[kind] || kindWord(kind) },
          h('h2', { text: `${BLINDSPOT_KINDS[kind] || kindWord(kind)} · ${least(rows.length)}` }),
          clientPaged(rows, 'findings', (page) => h('div', { class: 'table-wrap open-rows' },
            h('table', { class: 'locked-table' },
              h('colgroup', null, h('col', { class: 'col-25' }), h('col', { class: 'col-25' }), h('col', { class: 'col-50' })),
              h('thead', null, h('tr', null, ['Name', 'Where', 'Why, and what fixes it'].map((c) => h('th', { text: c })))),
              h('tbody', null, page.map((i) => h('tr', null,
                h('td', null, h('strong', null, breakableName(i.name || ''))),
                h('td', null, i.path ? whereCell(i.path, i.line) : h('span', { class: 'muted', text: 'no single file' })),
                h('td', null, blindspotReason(i.why)))))))))),
      ], limitsNote(stop && !a.truncated ? { ...a, truncated: true, truncated_reason: `the ${short}` } : a), askNote(a));
    })
  ];
}

/* Which commit an index describes, against the one checked out: the same, a
   different one, or not known (no git here, or no commit recorded). Not known
   is neither of the other two, and re-indexing does not change it. */
function headState(p) {
  if (p.head_matches_build) return { moved: false, text: 'The commit checked out now', tone: 'val-good' };
  if (p.built_at_sha && p.head_sha) {
    return p.freshness === 'current'
      ? { moved: true, text: 'HEAD has moved since; the files on disk still match the index', tone: 'val-good' }
      : { moved: true, text: 'HEAD has moved since: run graphlume index', tone: 'val-caution' };
  }
  return { moved: false, unknown: true, tone: 'val-ink',
    text: p.built_at_sha ? 'HEAD could not be read, so whether it has moved is not known'
      : 'No commit was recorded, so it cannot be compared with HEAD. Without git this is normal' };
}

function doctorView() {
  // The state of the index, read from the index. The environment checks
  // (runtime, SQLite, the graph's invariants) need the command line.
  const overview = ask('overview');
  const card = (value, label, sub, tone) => h('div', { class: 'metric-card' },
    h('div', { class: `card-val ${tone}`, text: value }),
    h('div', { class: 'card-lbl', text: label }),
    h('div', { class: 'card-sub', text: sub }));
  return [
    h('h1', { class: 'page-title', text: 'Index health' }),
    h('p', { class: 'lede', text: 'What this index holds, which commit it describes and how complete its references are, read from the index itself.' }),
    pending(overview, 'the index state', (a) => {
      if (a.failed) return emptyState(a);
      const m = /(\d+) files, (\d+) symbols, (\d+) relationships/.exec(a.summary || '') || [];
      const p = a.provenance || {};
      const headings = Number((/(\d+) Markdown headings? are indexed/.exec((a.notes || []).join(' ')) || [])[1]) || 0;
      const built = (p.built_at_sha || '').slice(0, 7) || '—';
      return h('div', { class: 'metric-cards' },
        card(m[1] || '—', 'Files', 'Indexed in this repository', 'val-ink'),
        // Headings are searched by name and are in the symbols table, so a
        // count made there, or on the map, is larger by them.
        card(m[2] || '—', 'Symbols', headings ? `Definitions; ${plural(headings, 'document heading')} ${headings === 1 ? 'is' : 'are'} counted apart` : 'Definitions the index holds', 'val-accent'),
        card(m[3] || '—', 'Relationships', 'Calls, references, reads and writes', 'val-ink'),
        card(built, 'Built from', headState(p).text, headState(p).tone));
    }),
    liveSection('How complete the index is', 'coverage', {}, { intro: 'Every other answer in this portal is only as complete as this.' }),
    runsSection(),
    keepCurrentSection(),
    (() => {
      const box = h('div', null, loading('Checking skipped and partial files'));
      const sql = "SELECT path, parse_status, size_bytes, COALESCE(parse_error,'') AS parse_error, count(*) OVER () AS total FROM files WHERE index_run_id = (SELECT id FROM index_runs WHERE committed = 1) AND parse_status <> 'ok' ORDER BY size_bytes DESC LIMIT 200";
      sqlRows(sql).then((rows) => {
        if (!rows.length) {
          box.replaceChildren(h('p', { class: 'sub', text: 'All discovered files parsed cleanly (0 skipped or partial).' }));
          return;
        }
        const total = Number(rows[0].total);
        box.replaceChildren(...[total > rows.length && h('p', { class: 'sub', text: `${plural(total, 'file')} in all; the largest ${rows.length} are listed.` }),
          clientPaged(rows, 'files', (page) => h('div', { class: 'table-wrap' },
            h('table', { class: 'locked-table' },
              h('thead', null, h('tr', null, ['Path', 'Status', 'Size', 'Reason'].map((c) => h('th', { class: c === 'Size' ? 'num' : '', text: c })))),
              h('tbody', null, page.map((r) => h('tr', { class: 'row-52' },
                h('td', null, fileLink(r.path)),
                h('td', null, h('span', { class: 'badge', text: r.parse_status })),
                h('td', { class: 'num', text: `${Math.round((Number(r.size_bytes) || 0) / 1024)} KB` }),
                h('td', null, h('span', { class: 'why', text: r.parse_error || '—' }))))))))].filter(Boolean));
      }).catch((err) => box.replaceChildren(failure('Parse gaps', err)));
      return h('section', { class: 'section' },
        h('h2', { text: 'Skipped, oversized & syntax-recovered files' }),
        h('p', { class: 'sub', text: 'Files in the committed index that were not parsed whole, largest first.' }),
        box);
    })(),
    h('section', { class: 'section' },
      h('h2', { text: 'The full check' }),
      h('p', { class: 'sub', text: 'The runtime, SQLite and full-text search, the config files, and the graph\'s invariants (no dangling edges, no unproven exact claims) are checked from a shell.' }),
      copyable('graphlume doctor --verify-index')),
    h('section', { class: 'section' },
      h('h2', { text: 'How this portal is served' }),
      h('ul', null,
        h('li', { text: 'The index is opened read-only, and every figure comes from the same tools an agent calls.' }),
        h('li', { text: 'It listens on a loopback address only, and refuses a request whose Host header names another machine.' }),
        h('li', { text: 'Its Content-Security-Policy loads nothing from another origin: default-src \'none\'; script-src \'self\'; style-src \'self\'.' }))),
  ];
}

function keepCurrentSection() {
  return h('section', { class: 'section', 'aria-label': 'How this index is kept current' },
    h('h2', { text: 'How this index is kept current' }),
    pending(ask('upkeep'), 'how this index is kept current', (u) => {
      if (u.failed) return emptyState(u);
      const k = u.keep_current || {};
      const p = u.compiler_proof || {};
      const hooks = k.hooks || {};
      const by = { hooks: 'git hooks', watch: 'graphlume watch', 'hooks+watch': 'git hooks and graphlume watch' }[k.mode];
      const mark = (on, yes, no) => h('span', { class: `sev ${on ? 'sev-good' : 'sev-caution'}`, text: on ? yes : no });
      return h('div', null,
        h('p', { class: 'verdict' }, by ? ['Kept current by ', h('b', { text: by }), '.'] : [h('b', { text: 'Kept current by nothing yet.' }), ' It changes only when graphlume index runs.']),
        h('ul', { class: 'rows' },
          ['post_commit', 'post_merge', 'post_checkout'].map((name) => h('li', { class: 'plain-row' },
            mark(hooks[name], 'installed', 'not installed'), ` git ${name.replace('_', '-')} hook`)),
          h('li', { class: 'plain-row' }, mark(k.watchers, `${k.watchers} running`, 'not running'), ' graphlume watch')),
        k.mode === 'none' && [h('p', { class: 'sub', text: 'Either keeps every answer here current without a manual re-index:' }), copyable('graphlume hooks install'), copyable('graphlume watch')],
        proofBox(p));
    }));
}

/* Raise accuracy (U-7): the hub starts this project's `graphlume enrich`, the
   command resolve starts at a terminal, and the section follows it. Progress
   is upkeep's compiler_proof, read every two seconds while it runs (and for up
   to 15 s after a start, until the run appears). Offered only by a hub that
   says it can (health: enrich). Each box keeps its own timer and stops once
   it has left the page, so a section drawn again never shares or cancels
   another box's poll. */

async function enrichStart(id) {
  const res = await fetch(`${HUB}/projects/${encodeURIComponent(id)}/enrich`, {
    method: 'POST', headers: hubHeaders(),
  });
  let body = {};
  try { body = await res.json(); } catch { /* the status says enough */ }
  if (!res.ok) throw hubWriteError(res, body);
  return body;
}

function proofProgress(p) {
  const steps = p.steps || [];
  const mark = (s) => (s === 'done' || s === 'reused' ? 'sev-good' : s === 'failed' ? 'sev-caution' : '');
  return h('div', { role: 'status', 'aria-live': 'polite' },
    h('p', { class: 'sub', text: `Compiler proof: ${p.summary || 'no compiler enrichment has run for this index'}.` }),
    p.running && h('progress', { max: p.total || 1, value: p.done || 0, 'aria-label': `${p.done || 0} of ${p.total || 0} indexers done` }),
    steps.length > 0 && h('ul', { class: 'rows proof-steps' }, steps.map((st) => h('li', { class: 'plain-row' },
      h('span', { class: `sev ${mark(st.status)}`, text: st.status }), ` ${st.indexer} on ${st.project}`))));
}

function proofBox(first) {
  const box = h('div', { class: 'proof-box' });
  let since = 0; let seen = !!first.running; let running = !!first.running; let timer = 0; let misses = 0;
  // A read that fails during a run says nothing about the run: ask again,
  // waiting twice as long after each failure in a row (up to 30 s).
  const again = () => {
    if (running || (!seen && Date.now() - since < 15000)) timer = setTimeout(follow, Math.min(2000 * 2 ** misses, 30000));
  };
  const follow = () => {
    clearTimeout(timer);
    if (!box.isConnected) return;
    call('upkeep').then((u) => {
      if (!box.isConnected) return;
      if (u.failed) { misses += 1; again(); return; }
      misses = 0;
      const p = u.compiler_proof || {};
      running = !!p.running; seen = seen || running;
      draw(p); drawProofPill(p);
      again();
    }, () => { if (box.isConnected) { misses += 1; again(); } });
  };
  const draw = (p) => {
    const can = hub.on && hub.enrich && hub.current && !p.running;
    box.replaceChildren(...[proofProgress(p),
      can && h('button', { type: 'button', class: 'top-action-btn', text: 'Raise accuracy', onclick: async (e) => {
        e.target.disabled = true; e.target.textContent = 'Starting…';
        try {
          const out = await enrichStart(hub.current);
          toast(out.queued ? 'Compiler proof is queued; it starts when the running one finishes.' : out.already_running ? 'Compiler proof is already running; it runs again for the latest changes.' : 'Compiler proof started.');
          since = Date.now(); seen = false; misses = 0; follow();
        } catch (err) { e.target.disabled = false; e.target.textContent = 'Raise accuracy'; toast(err.message); }
      } }),
      can && h('p', { class: 'why', text: 'Runs the compiler indexers installed for this project in the background; what they prove becomes exact.' }),
      (p.interrupted || p.phase === 'failed') && copyable('graphlume resolve')].filter(Boolean));
  };
  draw(first);
  again();
  return box;
}

function claudeSection() {
  return h('section', { class: 'section', 'aria-label': 'Claude Code on this machine' },
    h('h2', { text: 'Claude Code on this machine' }),
    pending(ask('upkeep'), 'the Claude Code set-up', (u) => {
      if (u.failed) return emptyState(u);
      const c = u.claude_code || {};
      const registered = (c.mcp || {}).status === 'ok';
      const line = (label, chk, fix) => h('li', { class: 'plain-row' },
        h('span', { class: `sev ${chk.status === 'ok' ? 'sev-good' : 'sev-caution'}`, text: chk.status === 'ok' ? 'set up' : 'not set up' }), ` ${label}`,
        chk.detail && h('span', { class: 'why', text: ` · ${chk.detail}` }),
        chk.status !== 'ok' && copyable(fix));
      return h('div', null,
        h('p', { class: 'verdict' }, h('b', { text: registered ? 'Claude Code: registered' : 'Claude Code: not registered' }),
          registered ? '. It can call these tools in this repository.' : '. It cannot call these tools here until GraphLume is registered.'),
        h('ul', { class: 'rows' },
          line('MCP registration', c.mcp || {}, 'graphlume install'),
          line('Status line (prompt cache)', c.status_line || {}, 'graphlume statusline install')),
        h('p', { class: 'sub', text: 'Read from the Claude Code settings files on this machine; nothing is changed. The full check, with the tool list digest:' }),
        copyable('graphlume doctor --claude'));
    }));
}

/* What changed between two runs of this index (rundiff). One index usually
   holds one run: each re-index replaces the last, and an incremental update
   rewrites its run in place. Then there is nothing inside it to compare, and
   the section gives the command that compares two index files. */
const RUN_LIST = "SELECT id, COALESCE(git_revision,'') AS rev, status, committed FROM index_runs ORDER BY id";
function runsSection() {
  return h('section', { class: 'section', 'aria-label': 'What changed between runs' },
    h('h2', { text: 'What changed between runs' }),
    h('p', { class: 'sub', text: 'Facts, not lines: definitions added, removed or moved; relationships added, removed or re-graded; routes and tables.' }),
    pending(sqlRows(RUN_LIST), 'the indexed runs', (runs) => {
      const committed = runs.find((r) => r.committed === '1') || runs[runs.length - 1];
      if (runs.length < 2) {
        const at = committed ? ` (run ${committed.id}${committed.rev ? ` at ${committed.rev.slice(0, 7)}` : ''})` : '';
        return nothing(`This index holds one run${at}`,
          'Each re-index replaces the run before it, so there is no earlier run inside this index. To compare two commits, index the other one in its own worktree and compare the two index files:',
          copyable(`git worktree add ../at-base main && (cd ../at-base && graphlume init && graphlume index)\ngraphlume diff --from-index ../at-base/.graphlume/index.db --from $(git -C ../at-base rev-parse HEAD) --to ${committed ? committed.id : 1}`));
      }
      const older = runs.filter((r) => r !== committed);
      const pick = h('select', { class: 'inv-method', 'aria-label': 'Compare from run' },
        older.map((r) => h('option', { value: r.id, text: `run ${r.id}${r.rev ? ` · ${r.rev.slice(0, 7)}` : ''} · ${r.status}` })));
      pick.value = older[older.length - 1].id;
      const out = h('div');
      const show = () => out.replaceChildren(pending(ask('rundiff', { from: pick.value, to: committed.id }), 'the comparison', runDiffBody, show));
      pick.addEventListener('change', show);
      show();
      return h('div', null, h('label', { class: 'inline-label' }, `Compare run ${committed.id} with `, pick), out);
    }));
}

const CHANGE_WORDS = {
  symbol_added: 'added', symbol_removed: 'removed', symbol_moved: 'moved', symbol_orphaned: 'lost its last caller',
  edge_added: 'added', edge_removed: 'removed', edge_confidence_changed: 're-graded',
  endpoint_added: 'added', endpoint_removed: 'removed', endpoint_handler_changed: 'handler changed',
  table_access_added: 'gained access', table_access_removed: 'lost access', table_access_changed: 'access changed',
};
function runDiffBody(a) {
  if (a.failed) return emptyState(a);
  const syms = a.symbols || [];
  const caveats = a.caveats || {};
  const notes = [...(caveats.notes || []),
    ...(a.truncations || []).map((t) => `${t.section}: ${t.shown} of ${t.total} shown, ordered by ${t.ordered_by}.`)];
  if (!caveats.comparable) notes.unshift('NOT VISIBLE: the two runs are not fully comparable, so an absence may be an indexing gap rather than a deletion.');
  return withAside(h('div', null,
    h('div', { class: 'metric-cards' },
      metric(syms.length, 'Definitions', 'added, removed or moved'),
      metric((a.edges || []).length, 'Relationships', 'added, removed or re-graded'),
      metric((a.endpoints || []).length, 'Routes', 'added, removed or re-bound'),
      metric((a.tables || []).length, 'Tables', 'readers or writers changed')),
    syms.length
      ? clientPaged(syms, 'definition changes', (rows) => simpleTable(['Change', 'Definition', 'Where'], rows.map((c) => {
        const f = c.to || c.from || {};
        const line = f.start && f.start.line;
        return [h('span', { class: 'tag', text: CHANGE_WORDS[c.change] || c.change }),
          f.name ? symbolLink(f.name, f.path, line) : h('span', { class: 'name', text: (c.key || {}).fqn || '' }),
          f.path ? whereCell(f.path, line) : ''];
      })))
      : nothing('No definition changed')),
    limitsNote({ ...a, notes }), askNote(a));
}

function mcpFeedView() {
  const stats = ask('stats');
  const ms = (v) => (v == null ? '—' : `${Math.round(v)} ms`);
  const card = (value, label, sub, tone) => h('div', { class: 'metric-card' },
    h('div', { class: `card-val ${tone}`, text: value }),
    h('div', { class: 'card-lbl', text: label }),
    h('div', { class: 'card-sub', text: sub }));
  return [
    h('h1', { class: 'page-title', text: 'Tool Activity' }),
    h('p', { class: 'lede', text: hub.on
      ? 'The questions this portal has asked about this project since its server started: how many, how long they took, how large the answers were and what failed.'
      : 'The questions asked of this server since it started, by this portal and by anything else connected to it: how many, how long they took, how large the answers were and what failed.' }),
    hub.on && h('p', { class: 'sub' }, 'Agents ask through servers of their own, so their calls are not counted here. ',
      h('a', { href: '#/savings', text: 'Savings' }), ' shows them when their server keeps an audit log (', h('code', { text: 'graphlume serve --audit-log' }), ').'),
    pending(stats, 'the session stats', (a) => {
      if (a.failed) return emptyState(a);
      const st = a.session_stats || {};
      const tools = (st.tools || []).slice().sort((x, y) => (y.calls || 0) - (x.calls || 0));
      const defs = st.tool_definitions || {};
      const body = tools.length
        ? h('div', { class: 'table-wrap' },
          h('table', { class: 'locked-table' },
            h('colgroup', null,
              h('col', { class: 'col-20' }),
              h('col', { class: 'col-10' }),
              h('col', { class: 'col-15' }),
              h('col', { class: 'col-15' }),
              h('col', { class: 'col-20' }),
              h('col', { class: 'col-10' }),
              h('col', { class: 'col-10' })),
            h('thead', null,
              h('tr', null,
                h('th', { text: 'Tool' }),
                h('th', { class: 'num', text: 'Calls' }),
                h('th', { class: 'num', text: 'Average' }),
                h('th', { class: 'num', text: 'Slowest' }),
                h('th', { class: 'num', text: 'Answer tokens (est.)' }),
                h('th', { class: 'num', text: 'Empty' }),
                h('th', { class: 'num', text: 'Errors' }))),
            h('tbody', null,
              tools.map((t) => h('tr', { class: 'row-52' },
                h('td', null, h('span', { class: 'tag', text: t.tool })),
                h('td', { class: 'num', text: String(t.calls || 0) }),
                h('td', { class: 'num', text: ms(t.calls ? t.duration_ms / t.calls : null) }),
                h('td', { class: 'num', text: ms(t.slowest_ms) }),
                h('td', { class: 'num', text: String(t.estimated_result_tokens || 0) }),
                h('td', { class: 'num', text: String(t.empty_answers || 0) }),
                h('td', { class: 'num', text: String((t.tool_errors || 0) + (t.protocol_errors || 0)) })
              ))
            )
          ))
        : nothing('No tool calls yet', 'A call appears here as soon as a page of this portal asks a question.');
      return h('div', null,
        h('div', { class: 'metric-cards' },
          card(String(st.calls || 0), 'Tool calls', `since ${st.since || 'start'}`, 'val-ink'),
          card(String(st.failures || 0), 'Failures', st.cancelled ? `not counting ${plural(st.cancelled, 'call')} cancelled when a page was left` : 'calls that could not be answered', (st.failures || 0) > 0 ? 'val-caution' : 'val-good'),
          card(String(st.estimated_result_tokens || 0), 'Answer tokens (est.)', 'bytes / 4, no tokenizer', 'val-accent'),
          card(String(defs.estimated_tokens_per_request || 0), 'Schema tokens per request', `${plural(defs.tools || 0, 'tool')}, ${defs.profile || ''} profile`, 'val-ink')),
        h('div', { class: 'with-aside' }, body,
          h('aside', null, limitsNote(a), askNote(a))));
    })
  ];
}

/* Savings: what GraphLume kept out of the agents' context in this project,
   from the ledger its Claude Code hook writes (`graphlume gain` prints the
   same). The page asks again every few seconds while it is in front, so a
   saving shows as it happens. Every figure keeps its basis beside it: what is
   measured, what is an upper bound, and what GraphLume's own answers cost. */
const SAVINGS_EVERY = [['5000', 'Live (every 5 s)'], ['60000', 'Every minute'], ['0', 'Paused']];
const SAVINGS_DAYS = [['1', 'Last day'], ['7', 'Last 7 days'], ['30', 'Last 30 days'], ['90', 'Last 90 days']];
const SAVINGS_KEY = 'graphlume.savings.every';

async function fetchSavings(days) {
  const res = await fetch(`${API}/savings?days=${days}`, { headers: { Accept: 'application/json' }, cache: 'no-store' });
  if (!res.ok) {
    let body = null;
    try { body = await res.json(); } catch { /* keep the status */ }
    const err = new Error((body && (typeof body.error === 'string' ? body.error : body.error && body.error.message)) || `The server answered ${res.status}.`);
    err.status = res.status;
    throw err;
  }
  return res.json();
}

function savingsView(params) {
  const heading = h('h1', { class: 'page-title', text: 'Savings' });
  if (!hub.on) {
    return [heading, nothing('Savings are shown by the hub',
      'This page is served without a hub, which is what reads the savings ledger. Run this in the project and open it there, or print the figures in a terminal:',
      copyable('graphlume ui'), copyable('graphlume gain'))];
  }
  const num = (n) => Number(n || 0).toLocaleString('en-US');
  const size = (b) => (b < 1024 ? `${num(b)} B` : b < 1048576 ? `${(b / 1024).toFixed(1)} KB` : `${(b / 1048576).toFixed(1)} MB`);
  const pick = (label, options, value) => h('label', null, label,
    h('select', { class: 'mp-input' }, options.map(([v, t]) => h('option', { value: v, text: t, selected: v === value }))));
  let every = '5000';
  try { every = localStorage.getItem(SAVINGS_KEY) || every; } catch { /* the default will do */ }
  if (!SAVINGS_EVERY.some(([v]) => v === every)) every = '5000';
  const days = SAVINGS_DAYS.some(([v]) => v === params.days) ? params.days : '7';
  const daysIn = pick('Period', SAVINGS_DAYS, days);
  const everyIn = pick('Refresh', SAVINGS_EVERY, every);
  const state = h('span', { class: 'sub savings-state', text: '' });
  const body = h('div', null, loading('Reading the savings ledger'));
  let timer = 0; let drawn = ''; let misses = 0; let asked = 0;

  const tone = (n) => (n > 0 ? 'val-good' : n < 0 ? 'val-caution' : 'val-ink');

  function chart(byDay, n) {
    // One bar for each day of the period, also those nothing happened on. The
    // period is the last n times 24 hours, so it begins part-way through a
    // day: that day has a bar too, and the bars add up to the total. A day the
    // server reports outside them (its clock is in another zone) is drawn as well.
    const have = new Map((byDay || []).map((d) => [d.date, d.tokens_saved]));
    for (let i = n; i >= 0; i -= 1) {
      const d = new Date(); d.setHours(12, 0, 0, 0); d.setDate(d.getDate() - i);
      const key = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
      if (!have.has(key)) have.set(key, 0);
    }
    const list = [...have].sort(([a], [b]) => (a < b ? -1 : 1));
    const most = Math.max(...list.map(([, v]) => Math.abs(v)), 1);
    const said = list.filter(([, v]) => v).map(([d, v]) => `${d}: ${num(v)}`).join('; ') || 'none on any day';
    return h('section', { class: 'section' }, h('h2', { text: 'Tokens saved per day' }),
      h('div', { class: 'savings-bars', role: 'img', 'aria-label': `Tokens saved per day. ${said}.` }, list.map(([d, v]) => {
        const bar = h('span', { class: `savings-bar${v < 0 ? ' neg' : ''}`, title: `${d}: ${num(v)} tokens` });
        bar.style.height = v ? `${Math.max(3, Math.round(Math.abs(v) / most * 100))}%` : '0';
        return h('span', { class: 'savings-day' }, bar);
      })),
      h('div', { class: 'savings-axis sub' }, h('span', { text: list[0][0] }), list.length > 1 && h('span', { text: list[list.length - 1][0] })),
      h('p', { class: 'sub', text: `The period is the last ${plural(n * 24, 'hour')}, so its first day is only the part inside it.` }));
  }

  function draw(r) {
    const lines = [['Shortened commands', r.wrapped_commands], ['Reads answered with less', r.read_guard],
      ['Repeated output left out', r.repeated_output], ['Answers added to searches', r.grep_guard], ['Kept output read back', r.kept_output_read_back]].filter(([, l]) => l && (l.events || l.searched_anyway));
    const changed = (r.hook_decisions || 0) - (r.passed_through || 0);
    const own = r.mcp ? Math.round(r.mcp.result_bytes / 4) : null;
    const symbols = r.symbol_reads || {};
    return [
      h('div', { class: 'metric-cards' },
        metric(num(r.today_tokens_saved), 'Tokens saved today', 'net, since midnight', tone(r.today_tokens_saved)),
        metric(num(r.total_tokens_saved), r.days === 1 ? 'In the last day' : `In the last ${r.days} days`, `${size(r.total_raw_bytes)} became ${size(r.total_compressed_bytes)}`, tone(r.total_tokens_saved)),
        // A call that was shortened can also have had repeated output left
        // out, and the ledger does not say which ones: the two are never added.
        metric(r.hook_decisions ? `${num(changed)} of ${num(r.hook_decisions)}` : '—', 'Calls shortened or answered', !r.hook_decisions ? 'the hook recorded no decision in this period'
          : ((r.repeated_output || {}).events || 0) > 0
            ? `the others ran as they were; repeated output was left out of ${plural(r.repeated_output.events, 'call')}, some of them the same ones` : 'the others ran as they were', 'val-ink'),
        own === null ? metric('—', 'GraphLume\u2019s own answers', 'counted when the server keeps an audit log', 'val-ink')
          : metric(num(own), 'GraphLume\u2019s own answers', `tokens in ${plural(r.mcp.calls, 'call')}: a cost, not taken off`, 'val-accent')),
      (r.gaps || []).length > 0 && h('section', { class: 'section' }, h('h2', { text: 'What holds savings back' }),
        h('ul', { class: 'rows' }, r.gaps.map((g) => h('li', { class: 'plain-row' },
          h('span', { class: 't', text: `${g.what.charAt(0).toUpperCase()}${g.what.slice(1)}.` }), ' ', h('span', { class: 'sub', text: g.do }))))),
      chart(r.by_day, r.days),
      h('section', { class: 'section' }, h('h2', { text: 'Where it was saved' }),
        lines.length ? h('div', { class: 'savings-table' }, simpleTable(['Source', 'Calls', 'Before', 'After', 'Tokens saved', 'How it is counted'], lines.map(([name, l]) => [
          h('span', { class: 'name', text: name }), h('span', { text: num(l.events) }), h('span', { text: size(l.raw_bytes) }),
          h('span', { text: size(l.compressed_bytes + (l.follow_up_read_bytes || 0)) }), h('span', { text: num(l.tokens_saved) }), h('span', { class: 'sub', text: l.basis })])))
          : nothing('Nothing saved in this period', 'A shortened command or a Read answered from the index shows here a few seconds after it happens.'),
        symbols.events > 0 && h('p', { class: 'sub', text: `Not added: ${plural(symbols.events, 'definition')} read by name in ${size(symbols.compressed_bytes)}, from files of ${size(symbols.raw_bytes)}. That is the most that could have been read instead.` })),
      (r.recent || []).length > 0 && h('section', { class: 'section' }, h('h2', { text: 'Latest' }),
        h('div', { class: 'savings-table' }, simpleTable(['When', 'What', 'Before', 'After', 'Tokens saved'], r.recent.map((c) => [
          h('span', { text: new Date(c.time).toLocaleString('en-US', { dateStyle: 'medium', timeStyle: 'medium' }) }), h('span', { text: `GraphLume ${c.what}` }),
          h('span', { text: size(c.raw_bytes) }), h('span', { text: size(c.shown_bytes) }), h('span', { text: num(c.tokens_saved) })])))),
      h('p', { class: 'sub', text: 'Tokens are bytes divided by 4, not a tokenizer\u2019s count, and are text kept out of the conversation, not a bill. The ledger is a file in this project; nothing is sent.' }),
    ].flat().filter(Boolean);
  }

  function next() {
    clearTimeout(timer);
    const wait = Number(everyIn.querySelector('select').value);
    if (wait && !document.hidden) timer = setTimeout(load, misses ? Math.min(wait * 2 ** misses, 60000) : wait);
  }
  function load() {
    clearTimeout(timer);
    if (asked && !body.isConnected) { document.removeEventListener('visibilitychange', seen); return; }
    const mine = asked += 1;
    fetchSavings(daysIn.querySelector('select').value).then((r) => {
      if (mine !== asked || !body.isConnected) return;
      misses = 0;
      // Drawn only when something changed, so a selection or the reader's
      // place in a table is not lost every few seconds.
      const { as_of: _, ...rest } = r;
      const now = JSON.stringify(rest);
      if (now !== drawn) { drawn = now; body.replaceChildren(...draw(r)); }
      state.textContent = `Updated ${new Date().toLocaleTimeString('en-US')}`;
      next();
    }, (err) => {
      if (mine !== asked || !body.isConnected) return;
      misses += 1;
      if (drawn) state.textContent = 'The last update failed; the figures are from before it.';
      else body.replaceChildren(failure('the savings', err, load));
      next();
    });
  }
  const seen = () => { if (!document.hidden) load(); };
  document.addEventListener('visibilitychange', seen);
  daysIn.addEventListener('change', () => { keepInAddress('savings', { days: daysIn.querySelector('select').value }); load(); });
  everyIn.addEventListener('change', () => {
    try { localStorage.setItem(SAVINGS_KEY, everyIn.querySelector('select').value); } catch { /* kept for this visit */ }
    load();
  });
  load();
  return [heading,
    h('p', { class: 'lede', text: 'What GraphLume kept out of your agents\u2019 context in this project, as it happens, and what is holding it back.' }),
    h('div', { class: 'savings-controls' }, daysIn, everyIn, state), body];
}

function sqlQueryView() {
  const queryIn = h('input', {
    type: 'text',
    class: 'term-input',
    value: "SELECT kind, count(*) AS count FROM symbols WHERE index_run_id = (SELECT max(id) FROM index_runs WHERE status IN ('ready','degraded')) GROUP BY kind ORDER BY count DESC LIMIT 10",
    placeholder: 'Enter read-only SQL query (e.g. SELECT * FROM symbols LIMIT 10)...'
  });
  const resultBox = h('div', { id: 'sql-result-container' });

  // Only the last query run may draw: the default query's answer can arrive
  // after the answer to one the reader typed meanwhile.
  let latest = 0;
  async function execute(sql) {
    const seq = ++latest;
    resultBox.replaceChildren(h('p', { class: 'sub', text: 'Executing query against graph index...' }));
    try {
      const LIMIT = 200;
      const a = await ask('graph', { query: sql, limit: LIMIT });
      if (seq !== latest) return;
      if (a.failed) { resultBox.replaceChildren(emptyState(a)); return; }
      // By position: two columns of one statement can have the same name.
      const cols = a.columns || [];
      const rows = (a.rows || []).map((vals) => cols.map((_, i) => (vals[i] == null ? 'NULL' : String(vals[i]))));
      if (!rows.length) {
        resultBox.replaceChildren(h('p', { class: 'sub', text: 'The query returned no rows.' }));
        return;
      }
      const numeric = cols.map((_, i) => rows.every((r) => /^\d+$/.test(r[i])));
      resultBox.replaceChildren(
        rows.length >= LIMIT ? h('p', { class: 'note caution', text: `Only the first ${LIMIT} rows are shown; the query may return more. Add a LIMIT or narrow the WHERE clause.` }) : '',
        h('div', { class: 'table-wrap' },
          h('table', { class: 'locked-table' },
            h('thead', null,
              h('tr', null, cols.map((c, i) => h('th', { class: numeric[i] ? 'num' : '', text: c })))),
            h('tbody', null,
              rows.map((r) => h('tr', { class: 'row-52' },
                r.map((v, i) => h('td', { class: numeric[i] ? 'num' : '' }, h('span', { class: 'name', text: v })))
              ))
            )
          )
        )
      );
      toast('SQL query executed successfully');
    } catch (err) {
      if (seq !== latest) return;
      resultBox.replaceChildren(h('div', { class: 'note caution' }, h('h3', { text: 'SQL Error' }), h('p', { text: err.message })));
    }
  }

  const form = h('form', {
    class: 'search',
    onsubmit: (e) => {
      e.preventDefault();
      execute(queryIn.value.trim());
    }
  }, queryIn, h('button', { type: 'submit', class: 'top-action-btn', text: 'Execute SQL' }));

  execute(queryIn.value);

  return [
    h('h1', { class: 'page-title', text: 'SQL Query' }),
    h('p', { class: 'lede', text: 'Run guarded, read-only SQL queries directly against SQLite graph tables (symbols, edges, files, runs, invariants).' }),
    form,
    resultBox
  ];
}

function invariantsView() {
  const box = h('div', null, loading('Loading graph-anchored invariants'));
  const filters = ['all', 'approved', 'pending', 'stale', 'rejected'];
  let activeFilter = 'all';

  const card = (value, label, sub, tone) => h('div', { class: 'metric-card' },
    h('div', { class: `card-val ${tone}`, text: String(value) }),
    h('div', { class: 'card-lbl', text: label }),
    h('div', { class: 'card-sub', text: sub }));

  const sql = "SELECT id, target_kind, target_key, title, body, severity, status, proposed_by, COALESCE(approved_by,'') AS approved_by FROM invariants ORDER BY CASE status WHEN 'pending' THEN 1 WHEN 'stale' THEN 2 WHEN 'approved' THEN 3 ELSE 4 END, CASE severity WHEN 'block' THEN 3 WHEN 'warn' THEN 2 ELSE 1 END DESC, created_at ASC LIMIT 200";

  // The figures count every invariant; the list holds the first 200 of them.
  const countSql = 'SELECT status, severity, count(*) AS n FROM invariants GROUP BY status, severity';
  Promise.all([sqlRows(sql), sqlRows(countSql)]).then(([rows, groups]) => {
    const counts = { approved: 0, pending: 0, stale: 0, block: 0 };
    let total = 0;
    for (const g of groups) {
      total += Number(g.n);
      if (counts[g.status] !== undefined) counts[g.status] += Number(g.n);
      if (g.severity === 'block' && g.status === 'approved') counts.block += Number(g.n);
    }

    const draw = () => {
      const shown = activeFilter === 'all' ? rows : rows.filter((r) => r.status === activeFilter);
      const filterRow = h('div', { class: 'pills' }, filters.map((f) =>
        h('button', {
          type: 'button',
          class: `pill ${activeFilter === f ? 'active' : ''}`,
          text: f.charAt(0).toUpperCase() + f.slice(1),
          onclick: () => { activeFilter = f; draw(); },
        })));

      const table = shown.length
        ? h('div', { class: 'table-wrap' },
          h('table', { class: 'locked-table' },
            h('thead', null, h('tr', null,
              ['Status', 'Severity', 'Target', 'Constraint', 'Provenance'].map((c) => h('th', { text: c })))),
            h('tbody', null, shown.map((r) => h('tr', { class: 'row-52' },
              h('td', null, h('span', { class: 'badge', text: r.status })),
              h('td', null, h('span', { class: `badge ${r.severity === 'block' ? 'caution' : ''}`, text: r.severity })),
              h('td', null, h('span', { class: 'name', text: `${r.target_kind}: ${r.target_key}` })),
              h('td', null, h('strong', { text: r.title }), h('div', { class: 'sub', text: r.body })),
              h('td', null, h('div', { class: 'sub', text: r.approved_by ? `approved by ${r.approved_by}` : `proposed by ${r.proposed_by}` }),
                (r.status === 'pending' || r.status === 'stale') ? copyable(`graphlume invariant approve ${r.id}`) : null))))))
        : h('div', { class: 'note' },
          h('h3', { text: 'No invariants match this filter' }),
          h('p', { text: 'Add a graph-anchored invariant from the CLI so MCP tools deliver it just-in-time:' }),
          copyable('graphlume invariant add --target "pkg/file.go::Fn" --title "Constraint" --body "Details" --severity block'));

      box.replaceChildren(
        h('div', { class: 'metric-cards' },
          card(counts.approved, 'Approved', 'Injected into MCP context', 'val-good'),
          card(counts.pending, 'Pending Review', 'Awaiting human approval', counts.pending ? 'val-caution' : 'val-ink'),
          card(counts.stale, 'Stale', 'Symbol AST changed', counts.stale ? 'val-caution' : 'val-ink'),
          card(counts.block, 'Blocking Rules', 'Active severity=block', 'val-accent')),
        filterRow,
        total > rows.length ? h('p', { class: 'sub', text: `The first ${rows.length} of ${total} invariants are listed, those waiting for a decision first; the filter works on these.` }) : '',
        table);
    };
    draw();
  }).catch((err) => box.replaceChildren(failure('Invariants', err)));

  return [
    h('h1', { class: 'page-title', text: 'Graph-Anchored Invariants' }),
    h('p', { class: 'lede', text: 'Human-approved architectural constraints attached to stable repo, module, file, and symbol keys. Approved rules are delivered just-in-time in MCP tool responses (capped at 5 items / 1.5 KB).' }),
    box,
  ];
}

const KEY_STATES = { undeclared: ['read, declared nowhere', 'sev-bad'], unread: ['declared, never read', 'sev-caution'], declared: ['declared and read', 'sev-good'] };
function configInfraView(params) {
  const state = h('select', { 'data-param': 'state', 'aria-label': 'Key state', class: 'inv-method' },
    [['', 'Every key'], ['undeclared', 'Read but declared nowhere'], ['unread', 'Declared, never read'], ['declared', 'Declared and read']]
      .map(([v, t]) => h('option', { value: v, text: t })));
  const text = h('input', { type: 'search', class: 'mp-input', 'data-param': 'q', 'aria-label': 'Filter keys by name', placeholder: 'Filter by key name, e.g. DATABASE' });
  const cards = h('div', { class: 'metric-cards' });
  return [
    h('h1', { class: 'page-title', text: 'Configuration Keys & Infrastructure' }),
    h('p', { class: 'lede', text: 'Configuration keys the code reads and the files declare (names only, never values), and the deployment units the manifests describe.' }),
    cards,
    h('section', { class: 'section' }, h('h2', { text: 'Configuration & Environment Keys' }),
      pagedInventory({
        tool: 'config', noun: 'keys', controls: [state, text], kept: { route: 'config', params },
        filterArgs: () => ({ ...(state.value ? { status: state.value } : {}), ...(text.value.trim() ? { query: text.value.trim() } : {}) }),
        onAnswer: (a) => {
          const m = /(\d+) configuration key\(s\): (\d+) read but declared nowhere, (\d+) declared and never read, (\d+) declared and read/.exec(a.summary || '');
          if (!m) return;
          cards.replaceChildren(
            metric(m[1], 'Keys', 'Declared or read anywhere'),
            metric(m[2], 'Read, declared nowhere', 'A service needing one fails at start-up', Number(m[2]) ? 'val-bad' : 'val-good'),
            metric(m[3], 'Declared, never read', 'Dead configuration, or a lookup the scan cannot see', Number(m[3]) ? 'val-caution' : 'val-good'));
        },
        head: [
          h('colgroup', null, h('col', { class: 'col-25' }), h('col', { class: 'col-15' }), h('col', { class: 'col-25' }), h('col', { class: 'col-35' })),
          h('thead', null, h('tr', null, ['Key', 'State', 'Where', 'Detail'].map((c) => h('th', { text: c })))),
        ],
        row: (i) => {
          const st = /^(undeclared|unread|declared):/.exec(i.why || '');
          const [word, tone] = KEY_STATES[st ? st[1] : 'declared'];
          return h('tr', { class: 'row-52' },
            h('td', null, h('span', { class: 'name', text: i.name })),
            h('td', null, h('span', { class: `sev ${tone}`, text: word })),
            h('td', null, i.path ? whereCell(i.path, i.line) : ''),
            h('td', null, h('span', { class: 'why', text: (i.why || '').replace(/^[a-z]+: /, '') })));
        },
      })),
    infraSection(),
  ];
}

/* Deployment units. No tool lists them yet (parity P3: infra), so this reads
   them with the graph tool's read-only SQL, as the page always has. */
function infraSection() {
  const box = h('div', null, loading('Reading the deployment units'));
  const sql = "SELECT u.name, u.unit_type, f.path, count(*) OVER () AS total FROM infra_units u JOIN files f ON f.id = u.file_id WHERE u.index_run_id = (SELECT id FROM index_runs WHERE committed = 1) ORDER BY u.unit_type ASC, u.name ASC LIMIT 200";
  sqlRows(sql).then((rows) => {
    if (!rows.length) { box.replaceChildren(h('p', { class: 'sub', text: 'No deployment or infrastructure unit is recorded in this index.' })); return; }
    const total = Number(rows[0].total);
    box.replaceChildren(...[total > rows.length && h('p', { class: 'sub', text: `${total} units in all; the first ${rows.length} are listed.` }),
      clientPaged(rows, 'units', (page) => simpleTable(['Unit', 'Kind', 'Manifest'], page.map((r) => [
        h('span', { class: 'name', text: r.name }), h('span', { class: 'tag', text: r.unit_type }), fileLink(r.path)])))].filter(Boolean));
  }).catch((err) => box.replaceChildren(failure('The deployment units', err)));
  return h('section', { class: 'section' }, h('h2', { text: 'Deployment & Infrastructure Units' }), box);
}

// ---------------------------------------------------------------- hub

/* The portal is served by a hub that holds several indexes, one per path:
   /p/<id>/. The hub's routes list the registered indexes and attach or detach
   them; that list (~/.graphlume/hub.json) is the only thing the page can
   change. A page opened without a hub (an export) has none of this, and every
   hub call below fails quietly. */
class DetachedError extends Error {
  constructor(body) {
    super(body.error || 'This index is not attached to the hub.');
    this.project = body.project || '';
    // The hub offers attach (body.attach, already quoted for a shell) only
    // for a project the registry has.
    this.registered = body.registered !== false;
    this.attach = body.attach || '';
  }
}

/* The hub token guards everything the hub answers with project data, and its
   writes (attach, detach, cleanup, enrich). No route returns it, and the page
   never holds it: the link `graphlume ui` prints (?hub_token=…) or the
   one-time code `graphlume ui --open` opens is traded by the hub for an
   HttpOnly session cookie that every same-origin request carries. Should an
   address still show the token (a page restored from history), it is taken
   out of the address here. */
function dropHubTokenFromAddress() {
  const params = new URLSearchParams(location.search);
  if (!params.has('hub_token')) return;
  params.delete('hub_token');
  const q = params.toString();
  history.replaceState(history.state, '', location.pathname + (q ? `?${q}` : '') + location.hash);
}
dropHubTokenFromAddress();
try { localStorage.removeItem('graphlume.hub_token'); } catch { /* nothing kept */ }

const hub = { on: false, authorised: false, enrich: false, version: '', canStop: false, projects: [], current: currentProject(),
  listed: false, // the list of projects was read; without it none can be called unregistered
  login: false }; // the hub refused this page's session

const hubHeaders = (extra = {}) => ({ Accept: 'application/json', ...extra });

/* What a refused write says: a 403 is a missing or stale token, which only
   the link `graphlume ui` prints can mend. */
function hubWriteError(res, body) {
  if (res.status === 403 || res.status === 401) return new Error('This page cannot make changes: open the link `graphlume ui` printed (or run `graphlume ui --open`), then try again.');
  return new Error(body.error || `The hub answered ${res.status}.`);
}

/* An ID as one shell word, as the hub's ShellQuote does. */
function shellQuote(s) {
  return /^[A-Za-z0-9_.,:\/@%+=-]+$/.test(s) ? s : `'${String(s).replace(/'/g, `'\\''`)}'`;
}

/* The hub process: its version, and Stop and Restart. A hub cannot start
   itself again, so Restart stops it and gives the command that does. */
function hubControls() {
  const box = h('section', { class: 'section hub-controls' });
  const say = (text, ...more) => box.replaceChildren(h('h2', { text: 'This hub' }), h('p', { class: 'sub', role: 'status', text }), ...more);
  const stop = async (restart) => {
    try {
      const res = await fetch(`${HUB}/stop`, { method: 'POST', headers: hubHeaders() });
      if (!res.ok) throw new Error(res.status === 403 ? 'the page has no hub token; open it from the URL graphlume ui printed' : `the hub answered ${res.status}`);
      hub.canStop = false;
      say(restart ? 'The hub is stopping. Run this in a terminal to start it again.' : 'The hub has stopped. Run graphlume ui to start it again.',
        copyable('graphlume ui'));
    } catch (err) {
      toast(`Could not stop the hub: ${err.message}`);
    }
  };
  box.append(h('h2', { text: 'This hub' }),
    h('p', { class: 'sub', text: `Hub version ${hub.version || 'unknown'}. After upgrading the command-line tool, restart the hub so it runs the same version.` }),
    h('div', { class: 'row-actions' },
      h('button', { type: 'button', class: 'quiet-btn', id: 'hub-stop', text: 'Stop hub', onclick: () => stop(false) }),
      h('button', { type: 'button', class: 'quiet-btn', id: 'hub-restart', text: 'Restart hub', onclick: () => stop(true) })));
  return box;
}

function currentProject() {
  const m = /^\/p\/([^/]+)\//.exec(location.pathname);
  return m ? decodeURIComponent(m[1]) : '';
}

const projectHref = (id) => `/p/${encodeURIComponent(id)}/`;

async function hubInit() {
  const res = await fetch(HUB, { headers: hubHeaders() });
  if (!res.ok) return;
  const info = await res.json();
  if (!info.hub) return;
  hub.on = true;
  hub.authorised = !!info.authorised;
  hub.enrich = !!info.enrich;
  hub.version = info.version || '';
  hub.canStop = !!info.can_stop;
  await hubLoad();
}

async function hubLoad() {
  const res = await fetch(`${HUB}/projects`, { headers: { Accept: 'application/json' } });
  hub.login = res.status === 401;
  if (!res.ok) throw new Error(`The hub answered ${res.status}.`);
  hub.projects = (await res.json()).projects || [];
  hub.listed = true;
  renderHubSelect();
}

async function hubChange(id, attach) {
  const res = await fetch(`${HUB}/projects/${encodeURIComponent(id)}`, {
    method: attach ? 'POST' : 'DELETE',
    headers: hubHeaders(),
  });
  let body = {};
  try { body = await res.json(); } catch { /* the status says enough */ }
  if (!res.ok) throw hubWriteError(res, body);
  hub.projects = body.projects || hub.projects;
  renderHubSelect();
}

function renderHubSelect() {
  const sel = $('#hub-project');
  if (!sel || !hub.on) return;
  const attached = hub.projects.filter((p) => p.attached);
  const opts = attached.map((p) => h('option', { value: p.id, text: p.name === p.id ? p.id : `${p.name} (${p.id})` }));
  if (hub.current && !attached.some((p) => p.id === hub.current)) {
    opts.unshift(h('option', { value: hub.current, text: `${hub.current} (detached)` }));
  }
  if (!hub.current) opts.unshift(h('option', { value: '', text: 'Choose an index…' }));
  opts.push(h('option', { value: '#indexes', text: 'Manage indexes…' }));
  sel.replaceChildren(...opts);
  sel.value = hub.current;
  sel.hidden = false;
  const chip = $('#project');
  if (chip) chip.hidden = true;
}

const hubSelect = $('#hub-project');
if (hubSelect) hubSelect.addEventListener('change', () => {
  const v = hubSelect.value;
  if (v === '#indexes') { hubSelect.value = hub.current; location.hash = '#/indexes'; return; }
  if (v && v !== hub.current) location.href = projectHref(v) + location.hash;
});

/* The hub was started again since this page got its session, or never gave it
   one: it answers nothing about any project. That says nothing about the
   project, and the address is kept so a reload returns to it. */
function loginCard() {
  return h('div', { class: 'state bad login-card' },
    h('h2', { text: 'The hub does not know this page any more' }),
    h('p', { text: 'It was restarted, or this page was opened without the link graphlume ui prints. Run this in a terminal to open the portal with a new session, then press Retry here to return to this address:' }),
    copyable('graphlume ui --open'),
    h('div', { class: 'actions' }, h('button', { class: 'btn quiet', type: 'button', onclick: () => location.reload() }, 'Retry')));
}

function detachedCard(err) {
  const id = err.project;
  if (!err.registered) {
    return h('div', { class: 'state detached-card' },
      h('h2', { text: `${id || 'This index'} is not a registered project` }),
      h('p', { text: 'No index with this ID is in the registry. Pick an index from the list at the top, or see them all:' }),
      copyable('graphlume ui projects'));
  }
  return h('div', { class: 'state detached-card' },
    h('h2', { text: `${id || 'This index'} is not attached to the hub` }),
    h('p', { text: 'Its index is untouched. Add it back to see it here, or pick another index from the list at the top.' }),
    hub.on && id && h('p', null, h('button', { type: 'button', class: 'top-action-btn', text: 'Add it back', onclick: async (e) => {
      e.target.disabled = true;
      try { await hubChange(id, true); location.href = projectHref(id); } catch (x) { e.target.disabled = false; toast(x.message); }
    } })),
    copyable(err.attach || `graphlume ui attach ${id ? shellQuote(id) : '<id>'}`));
}

/* Cleanup of a registered project, from the Indexes page. The hub says what
   GraphLume holds in each project; a preview lists exactly what a cleanup would
   do; applying runs that preview and nothing else. Only the project-level parts
   are offered here: what every project shares (the coding-agent registrations,
   ~/.graphlume) is left to `graphlume clean --everything`. */
const clean = { on: false, rows: {}, parts: [], sel: new Set(), preset: 'detach', custom: new Set(), plan: null, result: null, busy: false, error: '' };

const CLEAN_PARTS = {
  processes: 'The project’s own watch and serve processes',
  claude: 'GraphLume’s hook and status line in .claude/settings (your own hooks stay)',
  hooks: 'Git hooks',
  guidance: 'GraphLume’s blocks in CLAUDE.md, AGENTS.md and .cursorrules',
  ignore: 'The .graphlume/tee/ line in .gitignore and .claudeignore',
  mcp: 'Project MCP configs (.mcp.json, .cursor/mcp.json)',
  index: 'The index (.graphlume/)',
  cache: 'The compiler index cache',
  registry: 'The registry entry: the project leaves this list',
};
const CLEAN_PRESETS = [
  { id: 'detach', label: 'Detach from tools, keep the index', parts: ['processes', 'claude', 'hooks', 'guidance', 'ignore', 'mcp'] },
  { id: 'index', label: 'Delete the index and its cache only', parts: ['index', 'cache'] },
  { id: 'all', label: 'Everything GraphLume put in the project', parts: Object.keys(CLEAN_PARTS) },
  { id: 'custom', label: 'Choose the parts' },
];

function cleanPartsChosen() {
  const preset = CLEAN_PRESETS.find((x) => x.id === clean.preset);
  return preset && preset.parts ? preset.parts : [...clean.custom];
}

async function cleanLoad() {
  const res = await fetch(`${HUB}/clean`, { headers: { Accept: 'application/json' } });
  if (!res.ok) { clean.on = false; return; }
  const body = await res.json();
  clean.on = true;
  clean.parts = body.parts || Object.keys(CLEAN_PARTS);
  clean.rows = Object.fromEntries((body.projects || []).map((r) => [r.id, r]));
  for (const id of [...clean.sel]) if (!clean.rows[id]) clean.sel.delete(id);
}

async function cleanPost(path, body) {
  const res = await fetch(`${HUB}/clean/${path}`, {
    method: 'POST',
    headers: hubHeaders({ 'Content-Type': 'application/json' }),
    body: JSON.stringify(body),
  });
  let out = {};
  try { out = await res.json(); } catch { /* the status says enough */ }
  if (!res.ok) throw hubWriteError(res, out);
  return out;
}

const cleanNames = () => [...clean.sel].map((id) => (clean.rows[id] || { name: id }).name);

/* What the person types to confirm a cleanup that deletes an index. */
function cleanPhrase() {
  const ids = [...clean.sel];
  return ids.length === 1 ? cleanNames()[0] : `clean ${ids.length} projects`;
}

function cleanPanel(redraw, reload) {
  const reset = () => { clean.plan = null; clean.result = null; clean.error = ''; redraw(); };
  if (clean.result) return cleanResultView(redraw, reload);
  if (!clean.sel.size) {
    return [h('p', { class: 'sub clean-hint', text: 'Tick the projects to clean, or use Clean… on a row. Nothing is removed until you have seen what would be.' })];
  }
  const names = cleanNames();
  const head = h('h2', { text: `Clean ${clean.sel.size} project${clean.sel.size === 1 ? '' : 's'}` });
  const who = h('p', { class: 'sub', text: names.join(', ') });
  if (clean.plan) return [h('section', { class: 'section clean-panel', role: 'region', 'aria-label': 'Cleanup preview' }, head, who, cleanPlanView(redraw, reload, reset))];
  const choice = h('fieldset', { class: 'clean-presets' }, h('legend', { text: 'What to clean' }),
    CLEAN_PRESETS.map((x) => h('label', { class: 'clean-choice' },
      h('input', { type: 'radio', name: 'clean-preset', value: x.id, checked: clean.preset === x.id, onchange: () => { clean.preset = x.id; clean.plan = null; redraw(); } }),
      h('span', { text: x.label }))));
  const parts = h('ul', { class: 'clean-parts' }, (clean.parts.length ? clean.parts : Object.keys(CLEAN_PARTS)).map((part) => {
    const chosen = cleanPartsChosen().includes(part);
    return h('li', null, h('label', null,
      h('input', { type: 'checkbox', checked: chosen, disabled: clean.preset !== 'custom', 'aria-label': part, onchange: (e) => {
        if (e.target.checked) clean.custom.add(part); else clean.custom.delete(part);
        clean.plan = null; redraw();
      } }),
      h('code', { text: part }), ' ', h('span', { class: 'muted', text: CLEAN_PARTS[part] || '' })));
  }));
  const preview = h('button', { type: 'button', class: 'top-action-btn', disabled: clean.busy || !cleanPartsChosen().length, text: clean.busy ? 'Reading…' : 'Preview what would be removed', onclick: async () => {
    clean.busy = true; clean.error = ''; redraw();
    try { clean.plan = await cleanPost('plan', { projects: [...clean.sel], parts: cleanPartsChosen() }); }
    catch (err) { clean.error = err.message; }
    clean.busy = false; redraw();
  } });
  return [h('section', { class: 'section clean-panel', role: 'region', 'aria-label': 'Cleanup' }, head, who, choice, parts,
    clean.error && h('p', { class: 'clean-error', role: 'alert', text: clean.error }),
    h('div', { class: 'clean-actions' }, preview,
      h('button', { type: 'button', class: 'quiet-btn', text: 'Clear selection', onclick: () => { clean.sel.clear(); reset(); redrawRows(); } })))];
}

let redrawRows = () => {};

function cleanPlanView(redraw, reload, reset) {
  const projects = clean.plan.projects || [];
  const total = projects.reduce((n, p) => n + (p.actions || []).length, 0);
  const deletes = projects.some((p) => (p.actions || []).some((a) => a.part === 'index'));
  const list = h('div', { class: 'clean-plan' }, projects.map((p) => h('div', { class: 'clean-plan-project' },
    h('h3', { text: p.name }), h('p', { class: 'why', text: p.path }),
    p.skipped ? h('p', { class: 'muted', text: `Skipped: ${p.skipped}.` })
      : (p.actions || []).length ? h('ul', null, p.actions.map((a) => h('li', null, h('code', { text: a.part }), ' ', a.text)))
        : h('p', { class: 'muted', text: 'Nothing to clean for these parts: it is already clean.' }))));
  const back = h('button', { type: 'button', class: 'quiet-btn', text: 'Back', onclick: () => { clean.plan = null; redraw(); } });
  if (!total) return h('div', null, list, h('div', { class: 'clean-actions' }, back));
  const phrase = cleanPhrase();
  const go = h('button', { type: 'button', class: 'top-action-btn clean-go', disabled: deletes || clean.busy, text: `Clean ${projects.length} project${projects.length === 1 ? '' : 's'}`, onclick: async (e) => {
    // Without an index to delete, a second click within five seconds is the
    // confirmation, as on Remove.
    if (!deletes && e.target.dataset.armed !== '1') {
      e.target.dataset.armed = '1'; e.target.textContent = 'Click again to clean';
      setTimeout(() => { if (e.target.isConnected) { delete e.target.dataset.armed; e.target.textContent = `Clean ${projects.length} project${projects.length === 1 ? '' : 's'}`; } }, 5000);
      return;
    }
    clean.busy = true; clean.error = ''; redraw();
    try {
      clean.result = await cleanPost('apply', { plan_id: clean.plan.plan_id });
      clean.sel.clear();
      await Promise.all([hubLoad(), cleanLoad()]);
    } catch (err) { clean.error = err.message; clean.plan = null; }
    clean.busy = false; redraw(); reload();
  } });
  const confirm = deletes && h('label', { class: 'clean-confirm' },
    h('span', { text: 'This deletes an index. To confirm, type ' }), h('code', { text: phrase }),
    h('input', { type: 'text', autocomplete: 'off', spellcheck: 'false', 'aria-label': `Type ${phrase} to confirm`, oninput: (e) => { go.disabled = clean.busy || e.target.value.trim() !== phrase; } }));
  return h('div', null, list, clean.error && h('p', { class: 'clean-error', role: 'alert', text: clean.error }),
    confirm, h('div', { class: 'clean-actions' }, go, back));
}

function cleanResultView(redraw, reload) {
  const r = clean.result;
  const failed = (r.projects || []).filter((p) => p.error);
  return [h('section', { class: 'section clean-panel', role: 'region', 'aria-label': 'Cleanup result', 'aria-live': 'polite' },
    h('h2', { text: failed.length ? 'Cleaned, with problems' : 'Cleaned' }),
    h('ul', { class: 'clean-result' }, (r.projects || []).map((p) => h('li', null,
      h('strong', { text: p.name }), ' ',
      p.error ? h('span', { class: 'clean-error', text: `not cleaned completely: ${p.error}` })
        : p.skipped ? h('span', { class: 'muted', text: `skipped: ${p.skipped}` })
          : h('span', { class: 'muted', text: `${(p.actions || []).length} thing${(p.actions || []).length === 1 ? '' : 's'} removed` })))),
    h('p', { class: 'sub', text: 'To set a project up again, run this in it:' }), copyable('graphlume init --index --yes --claude'),
    hub.current && (r.projects || []).some((p) => p.id === hub.current) && !(clean.rows[hub.current])
      ? h('p', null, 'The project you were viewing is no longer registered. ', h('a', { href: '/', text: 'Back to the hub' }), '.') : null,
    h('div', { class: 'clean-actions' }, h('button', { type: 'button', class: 'quiet-btn', text: 'Done', onclick: () => { clean.result = null; redraw(); reload(); } })))];
}

function indexesView() {
  const box = h('div', null, loading('Reading the registry…'));
  const panelBox = h('div', { class: 'clean-box' });
  const reload = () => hubLoad().then(cleanLoad).catch(() => {}).then(() => { draw(); renderPanel(); });
  const renderPanel = () => { panelBox.replaceChildren(...(clean.on ? cleanPanel(renderPanel, reload) : [])); };
  redrawRows = () => draw();
  const draw = () => {
    if (!hub.on) {
      box.replaceChildren(nothing('No hub',
        'This page is not served by the GraphLume hub, so there are no indexes to manage here.',
        'Run graphlume ui in an indexed repository to open it through the hub.'));
      return;
    }
    const ps = hub.projects;
    if (!ps.length) {
      box.replaceChildren(nothing('No indexes yet',
        'Register a repository by running graphlume init --index in it; it then appears here.'));
      return;
    }
    const button = (p) => {
      if (p.status !== 'indexed' && !p.attached) {
        return h('code', { class: 'fix', text: p.status === 'not indexed' ? `graphlume index  (in ${p.path})` : 'directory is gone' });
      }
      const attach = !p.attached;
      return h('button', { type: 'button', class: attach ? 'top-action-btn' : 'quiet-btn', text: attach ? 'Add' : 'Remove', onclick: async (e) => {
        // Taking an index off the hub is undone with Add and leaves the index
        // as it is, but it ends this page, so it asks once: a second click
        // within five seconds does it.
        if (!attach && e.target.dataset.armed !== '1') {
          e.target.dataset.armed = '1';
          e.target.textContent = 'Click again to remove';
          e.target.setAttribute('aria-label', `Click again to remove ${p.name} from the hub; its index is kept`);
          setTimeout(() => { if (e.target.isConnected) { delete e.target.dataset.armed; e.target.textContent = 'Remove'; e.target.removeAttribute('aria-label'); } }, 5000);
          return;
        }
        e.target.disabled = true;
        try {
          await hubChange(p.id, attach);
          if (!attach && p.id === hub.current) { location.href = '/'; return; }
          toast(attach ? `${p.id} added` : `${p.id} removed`);
          draw();
        } catch (err) { e.target.disabled = false; toast(err.message); }
      } });
    };
    const holds = (p) => {
      const r = clean.rows[p.id];
      if (!r) return h('td', { text: '—' });
      if (r.refused) return h('td', null, h('span', { class: 'muted', title: r.refused, text: 'not cleanable' }));
      const n = (r.present || []).length;
      const size = r.index_bytes ? `${(r.index_bytes / 1048576).toFixed(r.index_bytes > 10485760 ? 0 : 1)} MB` : '';
      return h('td', null, h('span', { title: (r.present || []).join(', ') || 'nothing', text: n ? plural(n, 'part') : 'nothing' }), n > 0 && size && h('span', { class: 'fresh', text: size }));
    };
    const pick = (p) => h('td', { class: 'pick' }, h('input', { type: 'checkbox', 'data-id': p.id, 'aria-label': `Select ${p.name} for cleanup`, checked: clean.sel.has(p.id), onchange: (e) => {
      if (e.target.checked) clean.sel.add(p.id); else clean.sel.delete(p.id);
      clean.plan = null; clean.result = null; renderPanel();
    } }));
    const cleanBtn = (p) => clean.on && h('button', { type: 'button', class: 'quiet-btn clean-row-btn', text: 'Clean…', 'aria-label': `Clean ${p.name}`, onclick: () => {
      clean.sel = new Set([p.id]); clean.plan = null; clean.result = null; draw(); renderPanel();
      panelBox.scrollIntoView({ block: 'nearest' }); const first = panelBox.querySelector('input,button'); if (first) first.focus();
    } });
    // The id is what a terminal command takes. It is the name, unless two
    // projects share one; then the column is worth its width.
    const ids = ps.some((p) => p.id !== p.name);
    const row = (p) => h('tr', null,
      clean.on && pick(p),
      // The path sits under the name, cut from its start: two projects of one
      // name differ at the end of theirs.
      h('td', { class: 'c-name' }, p.attached && p.status === 'indexed'
        ? h('a', { class: 'name', href: projectHref(p.id), text: p.name })
        : h('span', { class: 'name', text: p.name }),
      h('span', { class: 'idx-path', title: p.path || '' }, h('bdi', { text: p.path || '—' }))),
      ids && h('td', null, h('code', { class: 'name', text: p.id })),
      h('td', null, h('span', { class: `hub-status s-${p.status.replace(/\s+/g, '-')}`, text: p.status }),
        p.status === 'indexed' && h('span', { class: 'fresh', text: [
          p.head_matches === false ? 'HEAD moved' : null,
          p.pending_updates ? 'updates pending' : null,
          p.watcher_running ? 'watcher running' : 'no watcher'].filter(Boolean).join(' · ') })),
      h('td', { text: p.last_indexed_at ? new Date(p.last_indexed_at).toLocaleString(undefined, { dateStyle: 'short', timeStyle: 'short' }) : '—' }),
      h('td', { title: (p.languages || []).join(', '), text: (p.languages || []).join(', ') || '—' }),
      clean.on && holds(p),
      h('td', null, h('div', { class: 'row-actions' }, button(p), cleanBtn(p))));
    const attached = ps.filter((p) => p.attached);
    const available = ps.filter((p) => !p.attached);
    const table = (rows) => h('div', { class: 'table-wrap' }, h('table', { class: 'indexes-table' },
      h('thead', null, h('tr', null,
        clean.on && h('th', { class: 'pick' }, h('input', { type: 'checkbox', 'aria-label': 'Select every project in this table', onchange: (e) => {
          for (const p of rows) { if (e.target.checked) clean.sel.add(p.id); else clean.sel.delete(p.id); }
          for (const box of e.target.closest('table').querySelectorAll('tbody input[data-id]')) box.checked = e.target.checked;
          clean.plan = null; clean.result = null; renderPanel();
        } })),
        [['Name', 'c-name'], ...(ids ? [['ID', 'c-id']] : []), ['Status', 'c-status'], ['Last indexed', 'c-when'], ['Languages', 'c-lang']].map(([t, c]) => h('th', { class: c, text: t })),
        clean.on && h('th', { class: 'c-holds', text: 'Holds' }),
        h('th', { class: 'c-act' }, h('span', { class: 'vh', text: 'Actions' })))),
      h('tbody', null, rows.map(row))));
    box.replaceChildren(
      h('section', { class: 'section' }, h('h2', { text: `Attached (${attached.length})` }),
        attached.length ? table(attached) : h('p', { class: 'sub', text: 'None yet: add one below.' })),
      h('section', { class: 'section' }, h('h2', { text: `Available (${available.length})` }),
        available.length ? table(available) : h('p', { class: 'sub', text: 'Every registered index is attached.' })),
      h('div', { class: 'note' }, h('h3', { text: 'From a terminal' }),
        copyable('graphlume ui projects'), copyable('graphlume ui attach <id>'), copyable('graphlume ui detach <id>')));
  };
  if (hub.on) {
    Promise.all([hubLoad(), cleanLoad().catch(() => { clean.on = false; })])
      .then(() => { draw(); renderPanel(); }, (err) => box.replaceChildren(failure('The registry', err)));
  } else draw();
  return [
    h('h1', { class: 'page-title', text: 'Indexes' }),
    h('p', { class: 'lede', text: 'Every repository GraphLume has registered on this machine. Attached ones are served by this hub and listed at the top of the page; adding or removing one changes only that list, never an index.' }),
    hub.current && hub.on && hub.listed && !hub.projects.some((p) => p.id === hub.current && p.attached) && detachedCard({ project: hub.current, registered: hub.projects.some((p) => p.id === hub.current) }),
    panelBox,
    box,
    hub.on && hub.authorised && hub.canStop && hubControls(),
  ];
}

// ---------------------------------------------------------------- router

/* A name can hold a percent sign that starts no escape ("100%"), typed into
   the address or pasted from a file. It is then read as written. */
function decoded(text) {
  try { return decodeURIComponent(text); } catch { return text; }
}

/* What a reader chose on a page (a filter, a period) is kept in the address,
   so Back, a reload and a copied link show the same thing. It replaces the
   entry in the history: a filter is not a page of its own. */
function keepInAddress(route, values) {
  const kept = Object.fromEntries(Object.entries(values).filter(([, v]) => v));
  const query = new URLSearchParams(kept).toString();
  history.replaceState(history.state, '', `#/${route}${query ? `?${query}` : ''}`);
}

function parseHash() {
  let raw = location.hash.replace(/^#\/?/, '') || 'home';
  let pathPart = raw;
  let query = '';
  if (raw.includes('?')) {
    [pathPart, query] = raw.split('?');
  } else if (raw.includes('&') || raw.startsWith('v=') || raw.startsWith('at=')) {
    pathPart = 'map';
    query = raw;
  }
  const params = Object.fromEntries(new URLSearchParams(query));
  const [head, ...rest] = pathPart.split('/');
  return { head, tail: decoded(rest.join('/')), params };
}

/* An address that names no page says so and offers real ones, rather than
   quietly showing Home as if the link had worked. */
function unknownRouteView() {
  const at = decoded(location.hash);
  const link = (href, text) => h('li', null, h('a', { href, text }));
  return [nothing(`No page at ${at}`,
    'This address does not match any page in the portal. It may be mistyped, or from a newer or older version.',
    h('ul', { class: 'state-links' },
      link('#/home', 'Home'), link('#/map', 'Visual Graph'), link('#/endpoints', 'HTTP Endpoints'),
      link('#/tables', 'Database Tables'), link('#/doctor', 'Index Health')))];
}

function render() {
  const { head, tail, params } = parseHash();
  // @rev belongs to the link, not to the page's own question.
  const linkedRev = params['@rev'];
  delete params['@rev'];
  let nodes;
  let section = head;
  let title = head;
  // Leaving a page forgets what it asked, so a return to it reads the index afresh.
  if (render.last !== `${head}/${tail}`) asked.clear();
  // A toast belongs to the page that raised it.
  if (render.last !== `${head}/${tail}`) { clearTimeout(toast.timer); $('#toast').classList.remove('on'); }
  if (!(head === 's' && tail) && symbolRun) symbolRun.abort();
  if (hub.login) { nodes = [loginCard()]; section = ''; title = 'Sign in again'; }
  else if (head === 's' && tail) { nodes = symbolView({ name: tail, ...params }); section = ''; title = tail; }
  else if (head === 'f' && tail) { nodes = fileView({ ...params, path: tail }); section = ''; title = tail; }
  else if (head === 'r' && tail) { nodes = routeView({ ...params, signature: tail }); section = ''; title = tail; }
  else if (head === 't' && tail) { nodes = tableView({ ...params, name: tail }); section = ''; title = `${tail} (table)`; }
  else if (head === 'search' && params.q) { nodes = params.in === 'all' ? PAGES.allProjectsView(params) : PAGES.withSwitch(searchView(params), PAGES.scopeSwitch(params.q, false)); section = ''; title = `Results for ${params.q}`; }
  else if (head === 'map') { nodes = mapView(params, MAP_DEPS); section = 'map'; title = 'Visual Graph'; }
  else if (head === 'path') { nodes = PAGES.withSwitch(pathView(params), PAGES.pathSwitch('#/path')); section = 'path'; title = 'Path Explorer'; }
  else if (head === 'trace') { nodes = PAGES.traceView(); section = 'path'; title = 'Stack Trace'; }
  else if (head === 'explore') { nodes = exploreView(); section = 'explore'; title = 'Deep Explorer'; }
  else if (head === 'impact') { nodes = prImpactView(params); section = 'impact'; title = 'PR Blast Radius'; }
  else if (head === 'change') { nodes = changeView(params); section = 'change'; title = 'Refactor Planner'; }
  else if (head === 'endpoints') { nodes = endpointsView(params); section = 'endpoints'; title = 'HTTP Endpoints'; }
  else if (head === 'tables') { nodes = tablesInventoryView(params); section = 'tables'; title = 'Database Tables'; }
  else if (head === 'events') { nodes = eventsInventoryView(); section = 'events'; title = 'Event Bus & Topics'; }
  else if (head === 'config') { nodes = configInfraView(params); section = 'config'; title = 'Config & Infra'; }
  else if (head === 'blindspots') { nodes = blindspotsView(); section = 'blindspots'; title = 'Blindspots'; }
  else if (head === 'doctor') { nodes = PAGES.withSwitch(doctorView(), PAGES.healthSwitch('#/doctor')); section = 'doctor'; title = 'Index health'; }
  else if (head === 'languages') { nodes = PAGES.languagesView(); section = 'doctor'; title = 'Languages'; }
  else if (head === 'health') { nodes = healthView(); section = 'health'; title = 'Hotspots & Churn'; }
  else if (head === 'invariants') { nodes = invariantsView(); section = 'invariants'; title = 'Invariants'; }
  else if (head === 'savings') { nodes = savingsView(params); section = 'savings'; title = 'Savings'; }
  else if (head === 'feed') { nodes = mcpFeedView(); section = 'feed'; title = 'Tool Activity'; }
  else if (head === 'sql') { nodes = sqlQueryView(); section = 'sql'; title = 'SQL Query'; }
  else if (head === 'agents') { nodes = agentsView(); section = 'agents'; title = 'Agents & Setup'; }
  else if (head === 'indexes') { nodes = indexesView(); section = 'indexes'; title = 'Indexes'; }
  else if (head === 'policy') { nodes = policyView(params); section = 'policy'; title = 'Policy & CI'; }
  else if (head === 'contracts') { nodes = PAGES.contractsView(params); section = 'contracts'; title = 'Contracts'; }
  else if (head === 'notes') { nodes = PAGES.notesView(params); section = 'notes'; title = 'Notes'; }
  else if (head === 'commands') { nodes = PAGES.commandsView(params); section = 'commands'; title = 'Commands'; }
  else if (head === 'settings') { nodes = settingsView(); section = 'settings'; title = 'Settings'; }
  else if (head === 'estate') { nodes = estateView(params); section = 'estate'; title = 'Estate'; }
  else if (head === 'deps') { nodes = depsView(params); section = 'deps'; title = 'Dependencies'; }
  else if (head === 'home' || ['s', 'f', 'r', 't', 'search'].includes(head)) { nodes = homeView(); section = 'home'; title = 'Home'; }
  else { nodes = unknownRouteView(); section = ''; title = 'No page'; }

  document.body.classList.toggle('is-map', head === 'map');
  document.body.classList.toggle('is-prose', head === 'agents');
  const main = view();
  main.replaceChildren(...nodes.flat().filter(Boolean));
  if (head !== 'map') onThisPage(main);
  for (const a of document.querySelectorAll('.side a')) {
    if (a.dataset.section === section) a.setAttribute('aria-current', 'page'); else a.removeAttribute('aria-current');
    // The map's rail shows a short label; the full name is the tooltip there.
    if (head === 'map') a.title = a.querySelector('.n').textContent; else a.removeAttribute('title');
  }
  // On a phone the sections are one row that scrolls: keep the open one in it.
  const side = $('.side'); const cur = side.querySelector('a[aria-current]');
  if (cur && side.scrollWidth > side.clientWidth) side.scrollLeft = cur.offsetLeft - (side.clientWidth - cur.offsetWidth) / 2;
  const topCrumb = $('#top-crumb');
  if (topCrumb) topCrumb.textContent = section ? title.charAt(0).toUpperCase() + title.slice(1) : title;
  // A symbol's name is shown as written; only section names are capitalised.
  document.title = `GraphLume: ${section ? title.charAt(0).toUpperCase() + title.slice(1) : title}`;
  // A tab change keeps the reader where they are; a new page starts at the top.
  if (render.last !== `${head}/${tail}`) { window.scrollTo(0, 0); main.focus({ preventScroll: true }); }
  render.last = `${head}/${tail}`;
  if (linkedRev != null && !hub.login) revisionNote(main, linkedRev);
}

// ---------------------------------------------------------------- start

// ---------------------------------------------------------------- page aids

/* A long page gets a row of its sections under the title, so a reader can
   see what the page holds and jump to one without scrolling. The row uses
   buttons, not #anchors, because the address's hash is the page's route. */
function onThisPage(main) {
  const heads = [...main.querySelectorAll(':scope > .section > h2, :scope > div > .section > h2')];
  if (heads.length < 3) return;
  const nav = h('nav', { class: 'onpage', 'aria-label': 'On this page' }, h('span', { class: 'onpage-l', text: 'On this page' }),
    heads.map((hd) => h('button', { type: 'button', onclick: () => hd.scrollIntoView({ behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth', block: 'start' }) }, hd.textContent)));
  const first = heads[0].closest('.section');
  first.parentNode.insertBefore(nav, first);
}

/* The keys the portal answers, in one sheet: press ? anywhere. */
const KEYS = [
  ['Anywhere', [['⌘K or Ctrl K', 'Search, or run a command'], ['/', 'Search'], ['↑ ↓ then Enter', 'Choose a result'], ['Esc', 'Close or clear'], ['?', 'This sheet']]],
  ['On the Map', [['1 – 9, 0', 'Map, Pipeline, Radial, Cluster, Sequence, Impact, Matrix, Risk, Flow, Communities'], ['F', 'Fit to the screen'], ['E', 'Show or hide the explorer'], ['Backspace', 'Up one level'], ['Scroll · drag', 'Zoom · move'], ['Double-click', 'Open a box'], ['Right-click', 'Impact, flow, trace, rename']]],
];
function showKeys() {
  let dlg = $('#keys');
  if (!dlg) {
    dlg = h('dialog', { id: 'keys', class: 'keys', 'aria-label': 'Keyboard shortcuts' },
      h('div', { class: 'keys-head' }, h('h2', { text: 'Keyboard shortcuts' }), h('button', { type: 'button', class: 'quiet-btn', onclick: () => dlg.close() }, 'Close')),
      KEYS.map(([group, rows]) => h('section', null, h('h3', { text: group }),
        h('dl', null, rows.map(([k, what]) => [h('dt', null, h('kbd', { text: k })), h('dd', { text: what })])))));
    dlg.addEventListener('click', (e) => { if (e.target === dlg) dlg.close(); });
    document.body.append(dlg);
  }
  if (!dlg.open) dlg.showModal();
}

// ---------------------------------------------------------------- jump list
/* The search box is also the palette: typing lists definitions with that
   exact name (symbol), files whose text matches (search) and the portal's own
   commands. Enter on nothing selected runs the full search page. */
const COMMANDS = [
  ['Map: directories and files', '#/map'],
  ['Map: request pipeline, route to table', '#/map?v=pipeline'], ['Map: radial, what uses and is used by a symbol', '#/map?v=radial'],
  ['Map: clusters of the largest parts', '#/map?v=cluster'], ['Map: call sequence across services', '#/map?v=sequence'],
  ['Map: impact rings of a symbol', '#/map?v=impact'], ['Map: dependency matrix', '#/map?v=matrix'], ['Map: risk treemap', '#/map?v=risk'],
  ['Map: call flow lanes', '#/map?v=flow'], ['Map: communities', '#/map?v=communities'],
  ['Path between two symbols', '#/path'], ['Stack trace: find the code of a crash', '#/trace'], ['Explore routes and tables', '#/explore'], ['Estate: repositories read together', '#/estate'], ['Blast radius of a change (PR impact)', '#/impact'],
  ['Plan a change', '#/change'], ['Contracts: breaking changes since a revision', '#/contracts'], ['Deprecated code and who still calls it', '#/contracts?tab=deprecated'], ['HTTP endpoints', '#/endpoints'], ['Database tables', '#/tables'], ['Events and topics', '#/events'], ['Config keys and infrastructure', '#/config'], ['Dependencies, advisories and licences', '#/deps'],
  ['Blind spots', '#/blindspots'], ['Policy and CI checks', '#/policy'], ['Invariants: approved and pending rules', '#/invariants'], ['Settings: effective configuration', '#/settings'], ['Index health (doctor)', '#/doctor'], ['Languages: accuracy and compiler indexers', '#/languages'], ['Health: hotspots and churn', '#/health'],
  ['Token savings', '#/savings'], ['Tool activity feed', '#/feed'], ['SQL query', '#/sql'], ['Connect an agent', '#/agents'], ['Notes, lessons and decisions', '#/notes'], ['Indexes on this machine: add, remove, clean', '#/indexes'], ['Commands: what each one does', '#/commands'], ['Home', '#/home'],
];
const jump = { items: [], at: -1, seq: 0 };
let jumpIds = 0;
function jumpRow(kind, text, where, href) {
  return h('a', { class: 'jump-item', role: 'option', id: `jump-opt-${++jumpIds}`, href, 'aria-selected': 'false' },
    h('span', { class: 'k', text: kind }), h('span', { class: 't', text }), h('span', { class: 'w', text: where || '' }));
}
// A labelled group: the listbox holds only groups, each named by its heading.
function jumpGroup(label, ...rows) {
  const id = `jump-grp-${++jumpIds}`;
  return h('div', { role: 'group', 'aria-labelledby': id }, h('p', { class: 'jump-group', id, text: label }), ...rows);
}
function closeJump() { $('#jump').classList.remove('on'); $('#q').setAttribute('aria-expanded', 'false'); $('#q').removeAttribute('aria-activedescendant'); jump.at = -1; }
function markJump() {
  jump.items.forEach((el, i) => el.setAttribute('aria-selected', String(i === jump.at)));
  const cur = jump.items[jump.at];
  if (cur) { $('#q').setAttribute('aria-activedescendant', cur.id); cur.scrollIntoView({ block: 'nearest' }); } else $('#q').removeAttribute('aria-activedescendant');
}
async function fillJump() {
  const q = $('#q').value.trim(); const seq = ++jump.seq; const box = $('#jump');
  const lower = q.toLowerCase();
  const cmds = COMMANDS.filter(([t]) => !q || t.toLowerCase().includes(lower)).map(([t, href]) => jumpRow('go to', t, '', href));
  const groups = [];
  if (q) {
    const [defs, hits, like] = await Promise.allSettled([call('symbol', { name: q }).then(must), call('search', { query: q, limit: 8 }).then(must), namesLike(q, 'prefix', 0)]);
    if (seq !== jump.seq) return;
    const d = defs.status === 'fulfilled' ? (defs.value.items || []) : [];
    const t = hits.status === 'fulfilled' ? (hits.value.items || []) : [];
    if (d.length) groups.push(jumpGroup('Defined as', d.length > 8 && h('p', { class: 'jump-note', text: `“${q}” names ${d.length} definitions. A tool asked for it by name alone refuses to guess; open the one you mean.` }), ...d.slice(0, 12).map((i) => jumpRow(kindWord(i.kind) || 'symbol', i.name || q, i.path ? `${i.path}:${i.line || ''}` : '', hrefFor(i, i.path) || symbolHref(i.name || q, i.path, { line: i.line ? String(i.line) : '' })))));
    const failed = [defs, hits, like].find((r) => r.status === 'rejected');
    if (failed) groups.push(jumpGroup('Not answered', h('p', { class: 'jump-note', text: `The index could not be asked, so names may be missing here: ${failed.reason.message}` })));
    let begins = (like.status === 'fulfilled' ? like.value.items || [] : []).filter((i) => i.name !== q);
    if (!d.length && defs.status === 'fulfilled') {
      const vs = await variantDefinitions(q).catch(() => []); // the names that begin with it are listed below
      if (seq !== jump.seq) return;
      begins = begins.filter((i) => !vs.some((v) => v.name === i.name));
      vs.forEach((v) => groups.push(jumpGroup(`Defined as ${v.name} (capitalised differently)`,
        ...v.items.slice(0, 4).map((i) => jumpRow(kindWord(i.kind) || 'symbol', i.name || v.name, i.path ? `${i.path}:${i.line || ''}` : '', hrefFor(i, i.path) || symbolHref(i.name || v.name, i.path, { line: i.line ? String(i.line) : '' }))))));
    }
    if (begins.length) groups.push(jumpGroup('Names starting with it', ...begins.slice(0, 8).map((i) => jumpRow(kindWord(i.kind) || 'symbol', i.name, i.path ? `${i.path}:${i.line || ''}` : '', hrefFor(i, i.path) || symbolHref(i.name, i.path, { line: i.line ? String(i.line) : '' })))));
    if (t.length) groups.push(jumpGroup('Mentioned in', ...t.map((i) => jumpRow('file', i.path || i.name, i.why || '', fileHref(i.path || i.name)))));
    groups.push(jumpGroup('Search', jumpRow('search', `All results for “${q}”`, 'Enter', `#/search?q=${encodeURIComponent(q)}`),
      hub.projects.filter((p) => p.attached).length > 1 && jumpRow('search', `“${q}” in every attached project`, '', `#/search?q=${encodeURIComponent(q)}&in=all`)));
  }
  if (cmds.length) groups.push(jumpGroup('Go to', ...cmds));
  box.replaceChildren(...groups);
  jump.items = [...box.querySelectorAll('.jump-item')]; jump.at = -1; $('#q').removeAttribute('aria-activedescendant');
  box.classList.toggle('on', groups.length > 0); $('#q').setAttribute('aria-expanded', String(groups.length > 0));
}
let jumpTimer = 0;
$('#q').addEventListener('input', () => { clearTimeout(jumpTimer); jumpTimer = setTimeout(fillJump, 140); });
$('#q').addEventListener('focus', () => fillJump());
$('#q').addEventListener('blur', () => setTimeout(closeJump, 160));
$('#q').addEventListener('keydown', (e) => {
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    e.preventDefault(); if (!jump.items.length) return;
    jump.at = (jump.at + (e.key === 'ArrowDown' ? 1 : -1) + jump.items.length) % jump.items.length; markJump();
  }
});
$('#jump').addEventListener('mousedown', (e) => e.preventDefault());
$('#jump').addEventListener('click', () => { closeJump(); $('#q').blur(); });
$('#search').addEventListener('submit', (e) => {
  e.preventDefault();
  if (jump.items[jump.at]) { location.hash = jump.items[jump.at].getAttribute('href'); closeJump(); $('#q').blur(); return; }
  const q = $('#q').value.trim();
  if (q) { location.hash = `#/search?q=${encodeURIComponent(q)}`; closeJump(); $('#q').blur(); }
});

document.addEventListener('keydown', (e) => {
  const typing = ['INPUT', 'TEXTAREA', 'SELECT'].includes(document.activeElement.tagName);
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') { e.preventDefault(); $('#q').focus(); $('#q').select(); return; }
  if (e.key === '/' && !typing) { e.preventDefault(); $('#q').focus(); }
  if (e.key === '?' && !typing) { e.preventDefault(); showKeys(); }
  if (e.key === 'Escape' && typing) { closeJump(); document.activeElement.blur(); }
});
$('#permalink').addEventListener('click', async () => {
  const link = location.href.split('#')[0] + permalinkFor(location.hash || '#/home', indexState.rev);
  try { await navigator.clipboard.writeText(link); toast('Copied a link to this revision'); }
  catch { toast('Copy failed. Copy the address bar instead.'); }
});
if (!/Mac|iPhone|iPad/.test(navigator.platform)) $('#q-key').textContent = 'Ctrl K';

// ---------------------------------------------------------------- index state
/* The chip says which index revision answered, and whether HEAD has moved
   since it was built. It asks overview, like any other figure on the page. */
const indexState = { rev: null };
window.indexRevision = () => indexState.rev; // the permalink-stale spec reads it

/* A permalink names the index revision that answered it, as @rev after the
   page's own query. Opening one after the index moved says so (revisionNote),
   because the answers on the page are from the revision now, not the one the
   link was copied from. */
function permalinkFor(hash, rev) {
  const [base, query = ''] = String(hash).split('?');
  const p = new URLSearchParams(query);
  p.delete('@rev');
  if (rev != null && rev !== '') p.set('@rev', String(rev));
  const qs = p.toString();
  return qs ? `${base}?${qs}` : base;
}
window.permalinkFor = permalinkFor;
async function revisionNote(main, linked) {
  let current = indexState.rev;
  if (current == null) { try { current = (await refreshIndexState()).rev; } catch (_) { return; } }
  if (current == null || String(current) === String(linked)) return;
  if (location.hash.indexOf('@rev') < 0 && location.hash.indexOf('%40rev') < 0) return; // moved on
  main.prepend(h('p', { class: 'sub', id: 'rev-note', role: 'status', text: `Answer from revision ${linked}; current is ${current}.` }));
}
function refreshIndexState() {
  // Resolves with what the index said, so the console can report it; never
  // fills in a revision or status the index did not give. The first reading
  // shares the page's own overview question; later ones ask afresh, since
  // they are how a rebuilt index is noticed.
  const asking = indexState.rev == null ? keep('overview') : call('overview');
  return asking.then((a) => {
    const chip = $('#index-state');
    if (a.failed) throw new Error(a.text || 'overview could not answer');
    const p = a.provenance || {};
    const sha = String(p.built_at_sha || '').slice(0, 7);
    const { moved } = headState(p);
    const status = moved ? 'HEAD moved' : (a.index_status || 'status unknown');
    chip.replaceChildren(h('span', { class: 'chip-t', text: `rev ${a.index_revision ?? '?'}${sha ? ' · ' + sha : ''} · ${status}` }));
    chip.className = `index-chip${moved ? ' stale' : ''}`;
    chip.title = p.caveat || `Index revision ${a.index_revision ?? 'unknown'}; ${p.exact_share == null ? 'the share proven by a compiler is unknown' : `${Math.round(p.exact_share * 100)}% of bound references proven by a compiler`}.`;
    // A change of the index (a rebuild or an incremental update) has
    // already emptied kept: see noteRevision.
    kept.set(keptKey('overview', {}), Promise.resolve(a));
    indexState.rev = a.index_revision;
    return { rev: a.index_revision, status, sha };
  }).catch((e) => { const chip = $('#index-state'); chip.textContent = 'index unreachable'; chip.className = 'index-chip down'; throw e; });
}

/* The freshness poll asks the revision route, a few stats on the server that
   open no index and build no runtime, so a tab left open (or eight of them)
   costs the hub nothing. The overview question runs only when the revision
   moved, or when the route cannot answer, which is how a down hub shows. */
let polledRevision = null;
async function pollFreshness() {
  if (document.hidden) return;
  // Without a hub there is no revision route: the overview is the poll.
  if (!hub.on) { refreshIndexState().catch(() => {}); return; }
  try {
    const res = await fetch(`${API}/revision`, { headers: { Accept: 'application/json' }, cache: 'no-store' });
    if (!res.ok) throw new Error(`revision answered ${res.status}`);
    const body = await res.json();
    const moved = polledRevision != null && body.revision !== polledRevision;
    polledRevision = body.revision;
    if (moved) { kept.clear(); staleBanner(); }
    if (!moved && indexState.rev != null) return;
  } catch { /* fall through: overview reports what is wrong */ }
  refreshIndexState().catch(() => {});
}
window.pollFreshness = pollFreshness; // the many-tabs spec drives the poll directly

/* The events stream tells the page the moment the revision moves; the 60 s poll
   stays as the fallback. A dropped stream (a proxy, sleep and wake, a hub
   restart) is reopened with backoff, 1 s doubling to 30 s, and every
   reconnect asks the revision route once, so a change missed while it was
   down still shows. The backoff resets after an event arrives. The stream is
   a hub route: `graphlume view` and `serve --http` have none, so there the
   60 s poll is all there is. */
let eventSource = null;
let eventDelay = 1000;
let eventTimer = null;
function connectEvents() {
  if (typeof EventSource === 'undefined' || !hub.on) return;
  clearTimeout(eventTimer);
  if (eventSource) eventSource.close();
  const es = new EventSource(`${API}/events?${new URLSearchParams({ page_key: pageKey() })}`);
  eventSource = es;
  es.addEventListener('revision', () => { eventDelay = 1000; pollFreshness(); });
  es.onerror = () => {
    es.close();
    if (eventSource !== es) return;
    eventSource = null;
    eventTimer = setTimeout(() => { pollFreshness(); connectEvents(); }, eventDelay);
    eventDelay = Math.min(eventDelay * 2, 30000);
  };
}
window.connectEvents = connectEvents; // the live-reconnect spec reopens the stream directly
document.addEventListener('visibilitychange', () => { if (!document.hidden) { pollFreshness(); if (!eventSource) connectEvents(); } });

/* The compiler-proof pill: whether the compiler indexers that turn "very
   likely" into "proven" have run, are running or failed (upkeep). Hidden when
   upkeep cannot answer: the pill is a convenience, Index Health says it too. */
function refreshProof() {
  const pill = $('#proof-state');
  if (!pill) return;
  call('upkeep').then((u) => {
    if (u.failed) { pill.hidden = true; return; }
    drawProofPill(u.compiler_proof || {});
  }).catch(() => { pill.hidden = true; });
}

function drawProofPill(p) {
  const pill = $('#proof-state');
  if (!pill) return;
  const broken = p.interrupted || p.phase === 'failed';
  pill.textContent = !p.present ? 'proof: not run'
    : p.running ? `proof: ${p.done} of ${p.total}`
      : p.interrupted ? 'proof: interrupted'
        : p.phase === 'failed' ? 'proof: failed'
          : p.failed ? `proof: ${p.total - p.failed} of ${p.total}` : 'proof: done';
  pill.title = `Compiler proof: ${p.summary || 'no compiler enrichment has run for this index'}. Index Health says what keeps this index current.`;
  pill.className = `index-chip proof-chip${p.running ? ' running' : (!p.present || p.failed || broken) ? ' stale' : ''}`;
  pill.hidden = false;
}

$('#keys-btn').addEventListener('click', () => showKeys());

/* The parts pages.js draws with. */
const PAGES = extraPages({ h, API, HUB, hub, ask, call, pending, nothing, copyable, answerBlock, emptyState, limitsNote,
  clientPaged, metric, plural, tabbed, withQuery, whereCell, hrefFor, symbolHref, fileHref, projectHref, kindWord });

const MAP_DEPS = { h, call, ask, toast, tierMark, TIERS, commandFor, copyable, symbolHref, fileHref, kindWord, pathHref, endpointOf };

const THEME_KEY = 'graphlume.theme';
function applyTheme(theme) {
  const root = document.documentElement;
  if (theme) root.dataset.theme = theme; else delete root.dataset.theme;
  const dark = theme ? theme === 'dark' : matchMedia('(prefers-color-scheme: dark)').matches;
  $('#theme .b-t').textContent = dark ? 'Light theme' : 'Dark theme';
}
$('#theme').addEventListener('click', () => {
  const dark = document.documentElement.dataset.theme
    ? document.documentElement.dataset.theme === 'dark'
    : matchMedia('(prefers-color-scheme: dark)').matches;
  const next = dark ? 'light' : 'dark';
  try { localStorage.setItem(THEME_KEY, next); } catch { /* not remembered, still applied */ }
  applyTheme(next);
});
matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => {
  if (!document.documentElement.dataset.theme) applyTheme('');
});
let saved = '';
try { saved = localStorage.getItem(THEME_KEY) || ''; } catch { /* default to the system theme */ }
applyTheme(saved);

function toggleDock() {
  const drawer = $('#dock-drawer');
  if (drawer) drawer.classList.toggle('hidden');
}

/* The dock's height is a layout fact: the bar alone, or the bar and the open
   drawer. The page reads it as --dock-h (app.css), measured rather than
   assumed, so a drawer of another height still leaves the page clear. */
const dockEl = $('#cli-dock');
if (dockEl) {
  const dockHeight = () => document.documentElement.style.setProperty('--dock-h', `${Math.ceil(dockEl.getBoundingClientRect().height)}px`);
  new ResizeObserver(dockHeight).observe(dockEl);
  dockHeight();
}

/* The console's one running command: Esc, or a new command, stops it. */
let consoleRun = null;

/* A path with a folder and a line, "services/api/json.go:19", becomes a link
   to the file's page. Everything else stays text (h() never parses markup). */
const PATH_LINE = /((?:[\w@.-]+\/)+[\w@.-]+\.[A-Za-z0-9]{1,8}):(\d+)/g;
function linkified(text) {
  const s = String(text);
  const out = [];
  let at = 0;
  for (const m of s.matchAll(PATH_LINE)) {
    if (m.index > at) out.push(s.slice(at, m.index));
    out.push(h('a', { class: 'term-link', href: fileHref(m[1]), title: `Open ${m[1]}` }, m[0]));
    at = m.index + m[0].length;
  }
  if (at < s.length) out.push(s.slice(at));
  return out;
}

/* A tool's text answer in its sections ("=== SYSTEM METADATA ===" and the
   rest). The metadata's first line is the answer's summary and is shown; the
   remaining lines (revision, notes) fold under it. */
function consoleAnswer(text) {
  const sections = [];
  let cur = null;
  for (const line of String(text).split('\n')) {
    const m = /^=== (.+) ===$/.exec(line);
    if (m) { cur = { title: m[1], lines: [] }; sections.push(cur); continue; }
    if (!cur) { cur = { title: '', lines: [] }; sections.push(cur); }
    cur.lines.push(line);
  }
  return sections.flatMap((s) => {
    if (s.title === 'SYSTEM METADATA') {
      const [first, ...rest] = s.lines.filter((l) => l.trim());
      return [
        first && h('pre', { class: 'term-line term-pre' }, linkified(first)),
        rest.length && h('details', { class: 'term-meta' },
          h('summary', { text: `Index details (${rest.length} line${rest.length === 1 ? '' : 's'})` }),
          h('pre', { class: 'term-pre' }, linkified(rest.join('\n')))),
      ];
    }
    const body = s.lines.join('\n').trim();
    return [s.title && h('div', { class: 'term-line term-dim', text: s.title.toLowerCase() }),
      body && h('pre', { class: 'term-line term-pre' }, linkified(body))];
  }).filter(Boolean);
}

const LOOKUPS = new Set(['symbol', 'callers', 'callees', 'impact', 'explore']);

async function runTerminalCmd(rawCmd) {
  const status = $('#dock-status-text');
  const body = $('#terminal-body');
  if (!body) return;

  const trimmed = rawCmd.trim();
  if (!trimmed) return;

  const drawer = $('#dock-drawer');
  if (drawer && drawer.classList.contains('hidden')) drawer.classList.remove('hidden');

  body.append(h('div', { class: 'term-line term-cmd', text: `$ ${trimmed}` }));
  body.scrollTop = body.scrollHeight;

  if (trimmed === 'clear') {
    body.replaceChildren();
    if (status) status.textContent = 'Ready';
    return;
  }

  let clean = trimmed;
  if (clean.startsWith('graphlume ')) clean = clean.slice('graphlume '.length).trim();
  const parts = clean.split(/\s+/);
  const verb = parts[0].toLowerCase();
  const rest = clean.slice(parts[0].length).trim();

  if (status) status.textContent = `Running: $ ${trimmed}...`;

  const appendOutput = (text, isErr = false) => {
    if (isErr) body.append(h('pre', { class: 'term-line term-err', text }));
    else body.append(...consoleAnswer(text));
    body.scrollTop = body.scrollHeight;
  };

  const appendNeutral = (msg) => {
    body.append(h('div', { class: 'term-line term-none', text: `○ ${msg}` }));
    body.scrollTop = body.scrollHeight;
    if (status) status.textContent = msg;
  };

  const appendSuccess = (msg) => {
    body.append(h('div', { class: 'term-line term-good', text: `✓ ${msg}` }));
    body.scrollTop = body.scrollHeight;
    if (status) status.textContent = `✓ ${msg}`;
  };

  const appendError = (msg) => {
    body.append(h('div', { class: 'term-line term-err', text: `✗ ${msg}` }));
    body.scrollTop = body.scrollHeight;
    if (status) status.textContent = `✗ ${msg}`;
  };

  if (verb === 'help') {
    appendOutput(`GraphLume Interactive Terminal
Available commands:
  status, overview       Inspect index revision, file counts & graph health
  doctor                 The index state, and the shell command for the full check
  endpoints, api         List HTTP endpoints discovered across services
  tables, db             List database tables and schemas accessed
  communities            Group files by relationship density & coupling
  hotspots               Rank files by churn frequency vs size
  deadcode               List definitions nothing calls or references
  busfactor              Show files concentrated in fewest committers
  blindspots             Detect code intelligence blindspots and hidden risks
  symbol <name>          Find definitions and declaration lines for a symbol
  explore <name>         Explore callers, callees, and routes for a symbol
  callees <name>         Find what a symbol calls
  callers <name>         Find what calls a symbol
  impact <name>          Analyze refactoring blast radius for a symbol
  outline <path>         View stripped signature outline of a source file
  context <task>         Retrieve minimal context graph for a coding task
  query, sql <query>     Execute read-only SQL against the SQLite knowledge graph
  refresh                Reload the index state (to update the index, run 'graphlume index' in a shell)
  clear                  Clear terminal output

Tip: You can prefix commands with 'graphlume' (e.g. 'graphlume doctor') or run them directly.`);
    if (status) status.textContent = 'Ready';
    return;
  }

  const t0 = performance.now();
  if (consoleRun) consoleRun.abort();
  const run = new AbortController();
  consoleRun = run;
  const tick = setInterval(() => {
    if (status) status.textContent = `Running: $ ${trimmed} · ${((performance.now() - t0) / 1000).toFixed(1)}s · Esc to cancel`;
  }, 100);
  try {
    let toolName = '';
    let toolArgs = {};

    if (verb === 'status' || verb === 'overview') {
      toolName = 'overview';
    } else if (verb === 'doctor') {
      toolName = 'overview';
    } else if (verb === 'endpoints' || verb === 'api') {
      toolName = 'endpoints';
      if (rest) toolArgs = { method: rest.toUpperCase() };
    } else if (verb === 'tables' || verb === 'db') {
      toolName = 'tables';
      if (rest) toolArgs = { table: rest };
    } else if (verb === 'communities') {
      toolName = 'communities';
    } else if (verb === 'hotspots') {
      toolName = 'hotspots';
    } else if (verb === 'deadcode') {
      toolName = 'deadcode';
    } else if (verb === 'busfactor' || verb === 'bus-factor') {
      toolName = 'busfactor';
    } else if (verb === 'blindspots') {
      toolName = 'blindspots';
    } else if (verb === 'symbol') {
      if (!rest) { appendError('Usage: symbol <name>'); return; }
      toolName = 'symbol';
      toolArgs = { name: rest };
    } else if (verb === 'explore') {
      if (!rest) { appendError('Usage: explore <name>'); return; }
      toolName = 'explore';
      toolArgs = { name: rest };
    } else if (verb === 'callees') {
      if (!rest) { appendError('Usage: callees <name>'); return; }
      toolName = 'callees';
      toolArgs = { name: rest };
    } else if (verb === 'callers') {
      if (!rest) { appendError('Usage: callers <name>'); return; }
      toolName = 'callers';
      toolArgs = { name: rest };
    } else if (verb === 'impact') {
      if (!rest) { appendError('Usage: impact <name>'); return; }
      toolName = 'impact';
      toolArgs = { symbol: rest };
    } else if (verb === 'outline') {
      if (!rest) { appendError('Usage: outline <path>'); return; }
      toolName = 'outline';
      toolArgs = { path: rest };
    } else if (verb === 'context') {
      if (!rest) { appendError('Usage: context <task description>'); return; }
      toolName = 'context';
      toolArgs = { task: rest };
    } else if (verb === 'query' || verb === 'sql') {
      if (!rest) { appendError('Usage: query <SQL statement>'); return; }
      toolName = 'graph';
      toolArgs = { query: rest };
    } else if (verb === 'index' || verb === 'reindex') {
      appendError("The portal reads the index; it never builds it. Run 'graphlume index' (or 'graphlume resolve') in a shell, then 'refresh' here.");
      if (status) status.textContent = 'Ready';
      return;
    } else if (verb === 'refresh') {
      const st = await refreshIndexState();
      refreshProof();
      const elapsed = Math.round(performance.now() - t0);
      appendSuccess(`Index state read (${elapsed}ms): revision ${st.rev ?? 'unknown'}${st.sha ? ', built from ' + st.sha : ''}, ${st.status}.`);
      if (status) status.textContent = 'Ready';
      return;
    } else {
      // Only a tool this server registers is called, so a mistyped word is
      // answered here and never reaches the endpoint as a request for a tool.
      let known = null;
      try { known = await toolNames(); } catch { /* the call below reports it */ }
      if (known && !known.has(verb)) {
        appendError(`Unknown command '${verb}'. Type help to see the commands.`);
        if (status) status.textContent = 'Ready';
        return;
      }
      toolName = verb;
      if (rest) {
        try { toolArgs = JSON.parse(rest); } catch { toolArgs = { name: rest }; }
      }
    }

    const res = await call(toolName, toolArgs, { signal: run.signal });
    const elapsed = Math.round(performance.now() - t0);
    if (notFound(res) || (LOOKUPS.has(toolName) && !res.failed && !(res.items || []).length)) {
      if (res.text) appendOutput(res.text);
      appendNeutral(`Not found: ${rest} (${elapsed}ms)`);
    } else if (res.failed) {
      appendOutput(res.text || 'Error executing tool', true);
      appendError(`Command failed (${elapsed}ms)`);
    } else {
      appendOutput(res.text || JSON.stringify(res, null, 2));
      if (verb === 'doctor') {
        appendOutput('This is the state of the index. For the full check of the runtime, SQLite and the graph\'s invariants, run in a shell:\n  graphlume doctor --verify-index');
      }
      appendSuccess(`Command completed: ${clean} (${elapsed}ms)`);
    }
  } catch (err) {
    const elapsed = Math.round(performance.now() - t0);
    if (err.name === 'AbortError') appendNeutral(`Cancelled after ${elapsed}ms: ${trimmed}`);
    else if (err.code === 'unknown_tool') appendError(`Unknown command '${verb}'. Type help to see the commands.`);
    else {
      appendOutput(`Error: ${err.message}`, true);
      appendError(`Command failed (${elapsed}ms)`);
    }
  } finally {
    clearInterval(tick);
    if (consoleRun === run) consoleRun = null;
  }
}

document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape' && consoleRun) { e.preventDefault(); consoleRun.abort(); }
});

const reindexBtn = $('#reindex-btn');
if (reindexBtn) reindexBtn.addEventListener('click', () => {
  runTerminalCmd('refresh');
  toast('Reloading the index state...');
});

const doctorBtn = $('#doctor-btn');
if (doctorBtn) doctorBtn.addEventListener('click', () => {
  runTerminalCmd('graphlume doctor');
});

const dockBtn = $('#dock-btn');
if (dockBtn) dockBtn.addEventListener('click', () => toggleDock());

const dockToggle = $('#dock-toggle');
if (dockToggle) dockToggle.addEventListener('click', (e) => {
  if (!e.target.closest('.dock-action-btn')) toggleDock();
});

const dockExpandBtn = $('#dock-expand-btn');
if (dockExpandBtn) dockExpandBtn.addEventListener('click', () => toggleDock());

const dockCopyBtn = $('#dock-copy-btn');
if (dockCopyBtn) dockCopyBtn.addEventListener('click', async () => {
  try { await navigator.clipboard.writeText($('#terminal-body').innerText); toast('Copied the console'); }
  catch { toast('Copy failed. Select the text instead.'); }
});

const dockClearBtn = $('#dock-clear-btn');
if (dockClearBtn) dockClearBtn.addEventListener('click', () => {
  $('#terminal-body').replaceChildren();
  const s = $('#dock-status-text'); if (s) s.textContent = 'Ready';
});

const termForm = $('#terminal-form');
if (termForm) termForm.addEventListener('submit', (e) => {
  e.preventDefault();
  const inp = $('#terminal-input');
  const cmd = inp ? inp.value.trim() : '';
  if (!cmd) return;
  runTerminalCmd(cmd);
  if (inp) inp.value = '';
});

/* The address's hash is the page's route, so the skip link moves the focus
   itself rather than following its #view. */
$('.skip').addEventListener('click', (e) => { e.preventDefault(); view().focus(); });

/* The hub first: a page opened at the hub's root, or for an index that is no
   longer attached, has nothing to ask and opens on the Indexes view. */
hubInit().catch(() => {})
  .then(() => {
    if (hub.login) return;
    const attached = !hub.listed || hub.projects.some((p) => p.id === hub.current && p.attached);
    if (hub.on && !attached && !location.hash.startsWith('#/indexes')) history.replaceState(null, '', '#/indexes');
    if (hub.on && !attached) return;
    return fetch(API, { headers: { Accept: 'application/json' } }).then((r) => r.json())
      .then((info) => { if (info.project) $('#project').textContent = info.project; });
  })
  .catch(() => {})
  .finally(() => { addEventListener('hashchange', render); render(); refreshIndexState().catch(() => {}); refreshProof(); connectEvents(); setInterval(pollFreshness, 60000); });
