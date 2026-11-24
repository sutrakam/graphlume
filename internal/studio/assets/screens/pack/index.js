// Context pack builder. Route: #/pack?task=…&budget=8k|16k|32k&format=markdown|xml|json
// Data: the `context` tool, asked for the chosen budget (max_tokens) one page at a time. The pack text, the per-item cost
// and the meter are computed here from the returned text. Environment, key and credential files are never listed.
import { h, mount } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { isAbort, ApiError, ToolNotRegisteredError } from '../../core/api.js';
import { number, plural } from '../../core/format.js';
import {
  Page, PageHead, Card, CardHeader, Button, Chip, Segmented, Toggle, Checkbox, Meter, CodeBlock, EmptyState, NotAvailable,
  ErrorState, SkeletonLines, toast,
} from '../../components/index.js';
import {
  parseContext, toolMessage, buildPack, autoSelect, estimateTokens, meterState, previewLines, TOKEN_METHOD, BUDGETS, DEFAULT_BUDGET, FORMATS, DEFAULT_FORMAT,
  PAGE_SIZE, relativeRelevance,
} from './parse.js';

export const title = 'Context packs';

const MAX_PREVIEW_LINES = 400;
const TOOL = 'context';
const GRADE_WORD = { exact: 'Exact', high: 'High', medium: 'Medium', low: 'Low' };

/** The mock's "copy" glyph; the shared icon set does not have one yet. */
function copyIcon() {
  return h('svg', { class: 'ic s', viewBox: '0 0 24 24', aria: { hidden: true } }, h('rect', { x: 9, y: 9, width: 11, height: 11, rx: 2 }), h('path', { d: 'M5 15V6a2 2 0 0 1 2-2h8' }));
}

/** @param {ScreenContext} ctx */
export default async function pack(ctx0) {
  await loadCss(new URL('./pack.css', import.meta.url));
  let ctx = ctx0;
  const q0 = () => { const b = (ctx0.query || {}).budget; return { budgetKey: BUDGETS[b] ? b : DEFAULT_BUDGET }; };
  const st = {
    asked: null,        // the task|budget the current data answers
    data: null,         // parsed `context` answer, every page read so far
    cache: new Map(),   // task|budget -> data, so switching back to a budget is instant
    moreToken: 0,
    over: new Map(),    // id -> boolean: the person's own ticks, on top of the automatic pick
    auto: new Set(),    // ids ticked automatically for the budget
    loadToken: 0,
    lastBudget: q0().budgetKey,
  };
  let rowsById = new Map();

  const q = () => {
    const query = ctx.query || {};
    const budgetKey = BUDGETS[query.budget] ? query.budget : DEFAULT_BUDGET;
    const format = FORMATS[query.format] ? query.format : DEFAULT_FORMAT;
    return { task: String(query.task || '').trim(), budgetKey, budget: BUDGETS[budgetKey], format };
  };

  // ---- the form --------------------------------------------------------------------------
  const taskInput = h('textarea', {
    id: 'pk-task', rows: 1, spellcheck: false, placeholder: 'For example: fix the retry that captures a payment twice',
    on: {
      keydown: (e) => { if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); submitTask(); } },
      blur: () => { if (taskInput.value.trim() !== q().task) submitTask(); },
    },
  });
  taskInput.value = q().task;
  const budgetSeg = Segmented({
    label: 'Token budget', selected: q().budgetKey,
    items: Object.keys(BUDGETS).map((k) => ({ id: k, label: k })),
    onSelect: (k) => { st.over = new Map(); ctx.setQuery({ budget: k === DEFAULT_BUDGET ? null : k }); },
  });
  const formatSeg = Segmented({
    label: 'Format', selected: q().format,
    items: Object.entries(FORMATS).map(([id, label]) => ({ id, label })),
    onSelect: (id) => ctx.setQuery({ format: id === DEFAULT_FORMAT ? null : id }),
  });
  const hiddenChip = h('span', { class: 'chip ok pk-hidden' });
  const secrets = Toggle({ label: 'Hide secrets', checked: true, disabled: true });
  secrets.setAttribute('title', 'The server always hides secrets before it answers, so this cannot be turned off.');

  const form = Card({ pad: true, column: true, class: 'g12', label: 'Task and options' },
    h('label', { class: 'lbl', for: 'pk-task' }, 'What do you want to do?'),
    h('div', { class: 'inp pk-task' }, taskInput),
    h('div', { class: 'r ac jb g16 pk-form-opts' },
      h('div', { class: 'r ac g16' },
        h('div', { class: 'r ac g8' }, h('span', { class: 'ink2' }, 'Token budget'), budgetSeg),
        h('div', { class: 'r ac g8' }, h('span', { class: 'ink2' }, 'Format'), formatSeg),
        h('div', { class: 'r ac g8' }, secrets, h('span', { class: 'ink2' }, 'Hide secrets'), hiddenChip)),
      h('span', { class: 'sub sm pk-how' }, 'Chosen by following calls from the code you are changing, then ranking by how closely each item relates to your task.')));

  const results = h('div', { class: 'r g16 st fill pk-results' });
  const el = Page({ class: 'pk-page' },
    PageHead({ title: 'Context pack builder', sub: 'Give an agent just enough code for one task, instead of the whole repository.' }),
    form, results);

  const keyOf = () => q().task + '\u0001' + q().budgetKey;

  // ---- state helpers ----------------------------------------------------------------------
  const isOn = (id) => (st.over.has(id) ? st.over.get(id) : st.auto.has(id));
  const ticked = () => st.data.items.filter((it) => isOn(it.id));

  function submitTask() {
    const task = taskInput.value.trim();
    if (task === q().task) return;
    st.over = new Map();
    ctx.setQuery({ task: task || null });
  }

  // ---- loading -----------------------------------------------------------------------------
  function showLoading() {
    mount(results, h('div', { class: 'f1' }, Card({ pad: true }, SkeletonLines({ widths: ['40%', '90%', '75%', '85%'], label: 'Building the pack' }))));
  }

  async function load() {
    const { task } = q();
    const token = ++st.loadToken;
    st.data = null;
    st.asked = null;
    if (!task) { renderEmpty(); return; }
    const key = keyOf();
    const hit = st.cache.get(key);
    if (hit) { st.data = hit; st.asked = key; st.over = new Map(); paintAll(); return; }
    if (!ctx.hasTool(TOOL)) {
      mount(results, h('div', { class: 'f1' }, Card({ pad: true }, NotAvailable({ feature: 'Context packs', enabledBy: 'Turns on when the server registers the context tool.' }))));
      return;
    }
    const slow = setTimeout(() => { if (token === st.loadToken) showLoading(); }, 150);
    try {
      const args = { task, max_tokens: q().budget, limit: PAGE_SIZE };
      const answer = await ctx.ask(TOOL, args);
      clearTimeout(slow);
      if (token !== st.loadToken) return;
      if (answer.is_error) throw new ApiError(toolMessage(answer.text), { tool: TOOL, args });
      st.data = parseContext(answer);
      st.asked = key;
      st.cache.set(key, st.data);
      st.over = new Map();
      paintAll();
    } catch (err) {
      clearTimeout(slow);
      if (isAbort(err) || token !== st.loadToken) return;
      mount(results, h('div', { class: 'f1' }, err instanceof ToolNotRegisteredError
        ? NotAvailable({ feature: 'Context packs', enabledBy: 'Turns on when the server registers the context tool.' })
        : ErrorState({ error: err, onRetry: load })));
    }
  }

  function renderEmpty() {
    mount(results, h('div', { class: 'f1' }, Card({ pad: true, label: 'Nothing to build yet' },
      EmptyState({ icon: 'pack', title: 'Describe the task to build a pack', text: 'Type what you want to change above and press Enter. GraphLume follows calls from the code you name and picks only what an agent needs.' }))));
  }

  // ---- painting ----------------------------------------------------------------------------
  let listBody; let sizeCard; let previewCard; let footHost; let topRelevance;

  function paintAll() {
    const { data } = st;
    const { task, budget, format } = q();
    ctx.setTrail([{ label: 'Overview' }, { label: 'Context packs' }, { label: task.length > 40 ? task.slice(0, 40) + '…' : task }]);
    if (!data.items.length) {
      mount(results, h('div', { class: 'f1' }, Card({ pad: true, label: 'No items' },
        EmptyState({ icon: 'pack', title: 'Nothing matched this task', text: 'Try naming a function, route or table the change touches.' }))));
      return;
    }
    st.auto = autoSelect({ task, items: data.items, format, budget });
    rowsById = new Map();
    topRelevance = data.items.length ? data.items[0].relevance : undefined;
    const rows = data.items.map((it) => buildRow(it));
    listBody = h('div', { class: 'pk-list', role: 'list', 'aria-label': 'Items' }, rows.map((r) => r.el));
    sizeCard = h('section', { class: 'card pad c g12 pk-size', 'aria-label': 'Size of the pack' });
    previewCard = h('section', { class: 'card c f1 pk-preview', 'aria-label': 'Preview of the pack' });
    footHost = h('div', { class: 'pk-foot' });
    mount(results,
      h('section', { class: 'card f1 c pk-included', 'aria-label': 'What’s included' },
        CardHeader({ title: 'What’s included', sub: 'Untick anything you don’t need' }), listBody, footHost),
      h('div', { class: 'c g16 pk-side' }, sizeCard, previewCard));
    paintFoot();
    paintLive();
  }

  /** "Showing n of N items" with the next page, as on the Symbol page; a note when secret-bearing files were left out. */
  function paintFoot(busy = false) {
    const { data } = st;
    const kids = [];
    if (data.truncated) {
      const left = Math.max(0, data.found - data.items.length);
      const next = Math.min(PAGE_SIZE, left);
      kids.push(h('div', { class: 'r ac jb g8 pk-note' },
        h('span', { class: 'sub sm', role: 'status' }, 'Showing ' + number(data.items.length) + ' of ' + number(data.found) + ' items, most relevant first.'),
        data.nextOffset ? Button({ label: busy ? 'Loading…' : 'Show the next ' + number(next), size: 'sm', disabled: busy, onClick: loadMore }) : null));
    }
    if (data.secretDropped) kids.push(h('div', { class: 'pk-note sub sm' }, plural(data.secretDropped, 'item') + ' from environment, key or credential files left out. They are never part of a pack.'));
    mount(footHost, ...kids);
  }

  async function loadMore() {
    const { data } = st;
    if (!data || !data.nextOffset) return;
    const token = ++st.moreToken;
    const loadToken = st.loadToken;
    paintFoot(true);
    const { task, budget } = q();
    const args = { task, max_tokens: budget, limit: PAGE_SIZE, offset: data.nextOffset };
    try {
      const answer = await ctx.ask(TOOL, args);
      if (token !== st.moreToken || loadToken !== st.loadToken || st.data !== data) return;
      if (answer.is_error) throw new ApiError(toolMessage(answer.text), { tool: TOOL, args });
      const more = parseContext(answer, data.items.length);
      const firstNew = data.items.length;
      data.items = data.items.concat(more.items);
      data.nextOffset = more.nextOffset;
      data.truncated = more.truncated;
      data.found = Math.max(data.items.length, more.found);
      data.secretDropped += more.secretDropped;
      for (const it of more.items) listBody.append(buildRow(it).el);
      // new items join unticked: the person chose what is in the pack, and a page they asked to see is not a choice
      for (const it of more.items) st.over.set(it.id, false);
      paintFoot();
      paintLive();
      const first = rowsById.get((data.items[firstNew] || {}).id);
      if (first) first.box.box.focus();
      toast('Showing ' + number(data.items.length) + ' of ' + number(data.found) + ' items.');
    } catch (err) {
      if (isAbort(err) || token !== st.moreToken) return;
      paintFoot();
      toast('Could not read more items: ' + (err && err.message ? err.message : 'unknown error'), { tone: 'warn' });
    }
  }

  function buildRow(it) {
    const tokens = h('span', { class: 'mono tnum tr pk-tk' });
    const box = Checkbox({
      label: 'Include ' + it.name, hideLabel: true, checked: false,
      onChange: (next) => { st.over.set(it.id, next); paintLive(); },
    });
    // Relevance is the tool's own score, shown against the top item's; certainty (how sure the link is) is a separate word.
    const share = relativeRelevance(it, topRelevance);
    const sure = GRADE_WORD[it.confidence] || it.confidence;
    const relcol = share === undefined
      ? h('div', { class: 'c pk-relcol' }, h('span', { class: 'sub sm' }, 'Rank ' + number(it.rank)), h('span', { class: 'sub sm' }, 'Certainty: ' + sure))
      : h('div', { class: 'c pk-relcol', title: 'Relevance score ' + it.relevance + '; the top item scores ' + topRelevance + '. Certainty of the link: ' + sure + '.' },
        h('span', { class: 'sub sm' }, 'Relevance ' + Math.round(share * 100) + '% · ' + sure),
        Meter({ value: Math.round(share * 100), max: 100, tone: 'acc', label: 'Relevance of ' + it.name + ': ' + Math.round(share * 100) + '% of the top item' }));
    const rowEl = h('div', { class: 'row-i pk-row', role: 'listitem', title: it.why || undefined },
      box,
      h('div', { class: 'c f1 pk-name' },
        h('span', { class: 'mono b ell' }, it.name),
        h('span', { class: 'sub sm ell' }, [it.path + (it.line ? ':' + it.line : ''), it.why ? ' · ' + it.why : ''].join(''))),
      relcol,
      tokens);
    rowsById.set(it.id, { box, tokens, el: rowEl });
    return { el: rowEl };
  }

  /** Everything that depends on which boxes are ticked, the budget or the format. */
  function paintLive() {
    const { data } = st;
    const { task, budget, format, budgetKey } = q();
    const on = ticked();
    const { text, chunks } = buildPack({ task, items: on, format });
    const total = estimateTokens(text);
    const state = meterState(total, budget);
    // the cost of each item is the cost of its own chunk in this format, ticked or not
    const all = buildPack({ task, items: data.items, format }).chunks;
    for (const it of data.items) {
      const r = rowsById.get(it.id);
      r.box.setChecked(isOn(it.id));
      const tk = estimateTokens(chunks.get(it.id) || all.get(it.id));
      r.tokens.textContent = number(tk);
      r.tokens.setAttribute('title', 'About ' + number(tk) + ' tokens');
    }
    const left = data.items.length - on.length;
    const hidden = on.reduce((n, it) => n + (it.excerpt.match(/\[REDACTED:/g) || []).length, 0);
    hiddenChip.textContent = hidden ? number(hidden) + ' hidden' : 'None found';

    mount(sizeCard,
      h('div', { class: 'r ac jb' }, h('h2', { class: 'lbl' }, 'Size of the pack'), Chip({ label: state.word, tone: state.tone })),
      h('div', { class: 'r ae g8' }, h('span', { class: 'big pk-total', data: { tokens: total } }, number(total)), h('span', { class: 'sub pk-of' }, 'of ' + number(budget) + ' tokens')),
      Meter({ value: Math.min(total, budget), max: budget, tone: state.tone === 'ok' ? 'acc' : state.tone, size: 'lg', label: 'Pack size against the ' + budgetKey + ' budget' }),
      h('span', { class: 'sub sm pk-left' }, (left ? plural(left, 'item') + ' left out, unticked or beyond the budget.' : 'Every item shown is in the pack.')
        + (data.truncated ? ' ' + plural(Math.max(0, data.found - data.items.length), 'more item') + ' not read yet; see the end of the list.' : '')),
      h('span', { class: 'sub sm pk-method' }, TOKEN_METHOD),
      h('div', { class: 'r g8 pk-actions' },
        Button({ label: 'Copy pack', icon: copyIcon(), variant: 'primary', disabled: !on.length, onClick: () => copy(text) }),
        Button({ label: 'Download', disabled: !on.length, onClick: () => download(text, format) })));

    const lines = previewLines(text, format);
    const shown = lines.slice(0, MAX_PREVIEW_LINES);
    mount(previewCard,
      CardHeader({ title: 'Preview', actions: Chip({ label: FORMATS[format] }) }),
      on.length
        ? CodeBlock({ label: 'Pack text, ' + FORMATS[format], lines: shown, class: 'pk-code' })
        : h('div', { class: 'pk-code-empty sub' }, 'Tick at least one item to see the pack.'),
      lines.length > shown.length ? h('div', { class: 'sub sm pk-note' }, 'The preview shows the first ' + MAX_PREVIEW_LINES + ' of ' + number(lines.length) + ' lines. Copy and Download carry all of it.') : null);
    previewCard.dataset.text = text;
  }

  async function copy(text) {
    try {
      await navigator.clipboard.writeText(text);
    } catch {
      const ta = h('textarea', { class: 'sr-only', value: text, 'aria-hidden': 'true', tabindex: -1 });
      document.body.appendChild(ta);
      ta.select();
      let ok = false;
      try { ok = document.execCommand('copy'); } catch { ok = false; }
      ta.remove();
      if (!ok) { toast('Could not copy. Use Download instead.', { tone: 'warn' }); return; }
    }
    // one announcement: the toast is a status message, so no separate live-region message as well
    toast('Pack copied (' + number(estimateTokens(text)) + ' tokens)', { tone: 'ok' });
  }

  function download(text, format) {
    const ext = format === 'markdown' ? 'md' : format;
    const mime = format === 'json' ? 'application/json' : format === 'xml' ? 'application/xml' : 'text/markdown';
    const url = URL.createObjectURL(new Blob([text], { type: mime + ';charset=utf-8' }));
    const a = h('a', { href: url, download: 'context-pack.' + ext });
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    toast('Downloaded context-pack.' + ext, { tone: 'ok' });
  }

  // ---- go ------------------------------------------------------------------------------------
  hiddenChip.textContent = '';
  load();

  function update(ctx2) {
    ctx = ctx2;
    const { task, budgetKey, format } = q();
    budgetSeg.setSelected(budgetKey);
    formatSeg.setSelected(format);
    if (st.data) ctx.setTrail([{ label: 'Overview' }, { label: 'Context packs' }, { label: task.length > 40 ? task.slice(0, 40) + '…' : task }]);
    if (budgetKey !== st.lastBudget) { st.over = new Map(); st.lastBudget = budgetKey; }
    if (document.activeElement !== taskInput) taskInput.value = task;
    // the budget is part of the question: the server assembles a different pack for 8k than for 32k
    if (keyOf() !== st.asked || !st.data) { if (task || st.asked) load(); else renderEmpty(); return; }
    if (st.data.items.length) { st.auto = autoSelect({ task, items: st.data.items, format, budget: q().budget }); paintLive(); }
  }

  return { el, update, destroy() { st.loadToken++; } };
}
