// Refactor, Apply a patch: #/refactor/patch. Paste a unified diff; `patch` dry-runs it in memory (nothing is written).
// The diff shown is the one the person pasted, parsed here. The verdict, compile errors and broken callers are the tool's.
import { h, mount } from '../../core/h.js';
import { isAbort, ApiError, ToolNotRegisteredError } from '../../core/api.js';
import { number, plural } from '../../core/format.js';
import { Card, CardHeader, Button, Chip, DiffBlock, EmptyState, NotAvailable, ErrorState, SkeletonLines, Banner } from '../../components/index.js';
import { parsePatch, parseUnifiedDiff } from './parse.js';
import { pathLabel, Tiles, FilesNav, LookFirst, lookRow, Actions, copyText } from './shared.js';

let lastPatch = '';   // kept for the browser session so switching tabs does not lose what was pasted
const VERDICT = { breaks_build: 'Breaks the build', ok: 'Builds', clean: 'Builds', safe: 'Builds', unchanged: 'No change' };

/** @param {ScreenContext} ctx0 @param {HTMLElement} body */
export function patchView(ctx0, body) {
  let ctx = ctx0;
  const st = { token: 0, res: null, files: [], ran: '' };

  const area = h('textarea', { id: 'rf-patch', class: 'rf-patch mono', rows: 6, spellcheck: false, placeholder: 'diff --git a/file.go b/file.go\n--- a/file.go\n+++ b/file.go\n@@ -1,3 +1,3 @@' });
  area.value = lastPatch;
  const msg = h('span', { class: 'crit-ink sm', role: 'alert' });
  const form = Card({ pad: true, label: 'Patch to check', class: 'c g12 rf-form-patch' },
    h('label', { class: 'lbl', for: 'rf-patch' }, 'Paste a unified diff'),
    h('div', { class: 'inp rf-patch-wrap' }, area),
    h('div', { class: 'r ac g12' }, Button({ label: 'Check patch', variant: 'primary', onClick: run }), msg, h('span', { class: 'sub sm' }, 'Applied in memory to the working tree. Nothing is written.')));
  const results = h('div', { class: 'c g16 fill rf-results' });
  mount(body, form, results);
  if (!lastPatch) mount(results, Card({ pad: true }, EmptyState({ icon: 'refactor', title: 'Paste a diff to check it', text: 'GraphLume applies it in memory and tells you what would stop compiling and which callers it would break.' })));

  async function run() {
    const diff = area.value;
    lastPatch = diff;
    msg.textContent = '';
    if (!diff.trim()) { msg.textContent = 'Paste a unified diff first.'; area.focus(); return; }
    if (!ctx.hasTool('patch')) { mount(results, Card({ pad: true }, NotAvailable({ feature: 'Patch dry run', enabledBy: 'Turns on when the server registers the patch tool.' }))); return; }
    const token = ++st.token;
    const slow = setTimeout(() => { if (token === st.token) mount(results, Card({ pad: true }, SkeletonLines({ widths: ['30%', '80%', '60%'], label: 'Checking the patch' }))); }, 150);
    try {
      const answer = await ctx.ask('patch', { diff });
      clearTimeout(slow);
      if (token !== st.token) return;
      const res = parsePatch(answer);
      st.files = parseUnifiedDiff(diff);
      st.res = res; st.ran = diff;
      paint();
    } catch (err) {
      clearTimeout(slow);
      if (isAbort(err) || token !== st.token) return;
      mount(results, err instanceof ToolNotRegisteredError ? Card({ pad: true }, NotAvailable({ feature: 'Patch dry run', enabledBy: 'Turns on when the server registers the patch tool.' })) : ErrorState({ error: err, onRetry: run }));
    }
  }

  const sel = () => String((ctx.query || {}).file || '');

  function entries() {
    const res = st.res;
    const byPath = new Map(st.files.map((f) => [f.path, { path: f.path, adds: f.adds, dels: f.dels, inPatch: true, errors: 0 }]));
    for (const e of res.compileErrors) {
      if (!byPath.has(e.path)) byPath.set(e.path, { path: e.path, adds: 0, dels: 0, inPatch: false, errors: 0 });
      byPath.get(e.path).errors++;
    }
    return [...byPath.values()];
  }

  function paint() {
    const res = st.res;
    if (res.status === 'error') {
      mount(results, h('div', { class: 'c g12' }, Banner({ tone: 'crit', live: true, title: 'The patch could not be checked. ' }, res.message), res.hint ? h('p', { class: 'sub' }, res.hint) : null));
      return;
    }
    const list = entries();
    const verdictWord = VERDICT[res.verdict] || (res.verdict ? res.verdict.replace(/_/g, ' ').replace(/^./, (c) => c.toUpperCase()) : '–');
    const tiles = Tiles([
      { value: number(res.compileErrors.length), label: 'New compile errors' + (res.newErrors !== undefined && res.newErrors !== res.compileErrors.length ? ' (the tool counts ' + res.newErrors + ')' : ''), tone: res.compileErrors.length ? 'crit' : 'ex' },
      { value: number(res.broken.length), label: 'Callers the tool lists as affected', tone: res.broken.length ? 'me' : 'ex' },
      { value: number(st.files.length), label: plural(st.files.length, 'file', 'files').replace(/^[\d,]+ /, '') + ' in the patch', tone: 'hi' },
      { value: verdictWord, label: 'What the checker found', tone: res.verdict === 'breaks_build' ? 'crit' : 'ex' },
    ]);
    const selected = list.some((e) => e.path === sel()) ? sel() : (list[0] && list[0].path);
    const filesHost = h('div', { class: 'f1 c rf-files-host' });
    const diffHost = h('section', { class: 'card f1 c rf-diff', 'aria-label': 'Selected file' });
    const rows = [
      ...res.compileErrors.map((e) => lookRow({ tone: 'crit', title: 'Stops compiling', where: e.path + (e.line ? ':' + e.line : ''), text: e.why.replace(/^stops compiling with the patch: /, '') })),
      ...res.broken.map((b) => lookRow({ tone: 'warn', title: b.name ? 'Affected: ' + b.name : 'Affected caller', where: b.path + (b.line ? ':' + b.line : ''), text: b.why.replace(/^broken caller: /, '') })),
      ...res.notes.map((n) => lookRow({ tone: 'info', title: 'What the checker did', text: n })),
    ];
    const aside = h('aside', { class: 'c g16 rf-aside', 'aria-label': 'Before you apply' },
      LookFirst({ rows, empty: 'Nothing to flag. The tool found no new compile errors and no affected callers.' }),
      Actions({ ctx, applyLabel: 'Apply the patch', onCopy: () => copyText(ctx, brief(res), 'Brief copied for an agent') }));
    mount(results, tiles, h('div', { class: 'r g16 st fill rf-cols' }, filesHost, diffHost, aside));
    paintFiles(filesHost, list, selected);
    paintDiff(diffHost, list.find((e) => e.path === selected));
    st.hosts = { filesHost, diffHost, list };
  }

  function paintFiles(host, list, selected) {
    mount(host, FilesNav({
      title: 'Files in this check',
      entries: list.map((e) => ({
        path: e.path, sub: e.inPatch ? '+' + e.adds + ' −' + e.dels + ' lines' : 'Not in the patch',
        badge: e.errors ? Chip({ label: plural(e.errors, 'error'), tone: 'crit' }) : Chip({ label: 'No errors' }),
        href: ctx.href('/refactor/patch', { file: e.path }),
      })),
      selected,
    }));
  }

  function paintDiff(host, entry) {
    if (!entry) { mount(host, h('span', { class: 'sub rf-pad' }, 'No files.')); return; }
    const f = st.files.find((x) => x.path === entry.path);
    const errs = st.res.compileErrors.filter((e) => e.path === entry.path);
    mount(host,
      CardHeader({ title: pathLabel(entry.path), sub: f ? '+' + f.adds + ' −' + f.dels + ' lines' : 'Not in the patch' }),
      f ? DiffBlock({ label: 'Patch for ' + entry.path, class: 'rf-code', lines: f.lines.map((l) => (l.kind === 'gap' ? { kind: 'ctx', spans: [['cm', '…']] } : { kind: l.kind, n: l.n, spans: l.text })) })
        : h('div', { class: 'rf-scroll' }, errs.map((e) => lookRow({ tone: 'crit', title: 'Stops compiling', where: e.path + (e.line ? ':' + e.line : ''), text: e.why.replace(/^stops compiling with the patch: /, '') }))),
      h('div', { class: 'r ac g8 rf-foot' }, errs.length ? Chip({ label: plural(errs.length, 'error'), tone: 'crit' }) : Chip({ label: 'No errors', tone: 'ok' }),
        h('span', { class: 'sub sm' }, errs.length ? 'These lines stop compiling with the patch applied.' : 'The compiler check found no new errors in this file.')));
  }

  function brief(res) {
    const out = ['# Patch check', '', res.summary, ''];
    if (res.compileErrors.length) out.push('## Stops compiling', ...res.compileErrors.map((e) => '- ' + e.path + (e.line ? ':' + e.line : '') + ': ' + e.why), '');
    if (res.broken.length) out.push('## Affected callers', ...res.broken.map((b) => '- ' + b.path + (b.line ? ':' + b.line : '') + ' ' + b.name + ': ' + b.why), '');
    return out.join('\n');
  }

  return {
    update(ctx2) {
      const prev = sel();
      ctx = ctx2;
      if (sel() !== prev && st.res && st.res.status === 'ok' && st.hosts) {
        const { filesHost, diffHost, list } = st.hosts;
        const s = list.some((e) => e.path === sel()) ? sel() : list[0].path;
        const had = filesHost.contains(document.activeElement);
        paintFiles(filesHost, list, s);
        paintDiff(diffHost, list.find((e) => e.path === s));
        if (had) { const cur = filesHost.querySelector('[aria-current]'); if (cur) cur.focus(); }
      }
    },
    destroy() { st.token++; },
  };
}
