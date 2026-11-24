// The folder tree: role="tree" with role="treeitem" rows, a roving tab stop and the arrow-key pattern.
//   Up / Down      previous / next row          Home / End     first / last row
//   Right          open a closed folder, or go to its first child
//   Left           close an open folder, or go to its parent
//   Enter          go inside the folder (it becomes the scope)       Space   select it (shows it in the panel)
// Mouse: a click selects, the caret opens and closes, a double click goes inside.
// The row text is the accessible name, with hidden units after each figure ("214 files"), so a screen reader
// hears the same numbers as everyone else.
import { h, cx, mount } from '../../core/h.js';
import { icon } from '../../core/icons.js';
import { number, compact } from '../../core/format.js';
import { Chip, Kind, Meter, AvatarStack } from '../../components/index.js';
import { languageBadge, RISK_WORDS, RISK_TONE, testedTone, ownerInitials } from './parse.js';

/** One figure: the short form is what you see (and the title), the exact figure with its unit is what is read out. */
function figure(cls, value, unit, { dense = false } = {}) {
  if (value === null || value === undefined) return h('span', { class: cx('tnum tr fo-fig', cls), title: 'Not in the answer' }, '–', h('span', { class: 'sr-only' }, 'no ' + unit));
  const exact = number(value);
  const word = unit === 'files' && value === 1 ? 'file' : unit === 'symbols' && value === 1 ? 'symbol' : unit;
  return h('span', { class: cx('tnum tr fo-fig', cls), title: dense ? exact : undefined },
    h('span', { aria: { hidden: true } }, dense ? compact(value) : exact), h('span', { class: 'sr-only' }, exact + ' ' + word));
}

function testedCell(pct) {
  if (pct === null) return h('span', { class: 'fo-c-test' }, h('span', { class: 'sub sm', title: 'The server did not report tests for this folder' }, 'n/a'));
  const r = Math.round(pct);
  const bar = Meter({ value: pct, max: 100, tone: testedTone(pct), label: r + '% tested' });
  bar.setAttribute('aria-hidden', 'true'); // the words below say it: a row's name is read once, not twice
  return h('span', { class: 'fo-c-test' }, bar, h('span', { class: 'sr-only' }, r + '% tested'));
}

function ownersCell(owners) {
  if (!owners.length) return h('span', { class: 'fo-c-own' }, h('span', { class: 'sub sm', title: 'No owners in the answer' }, '–'));
  const people = owners.map((o) => ({ name: o.name + (o.share !== null ? ' (' + Math.round(o.share <= 1 ? o.share * 100 : o.share) + '%)' : ''), initials: ownerInitials(o.name) }));
  return h('span', { class: 'fo-c-own' }, AvatarStack({ people, max: owners.length > 2 ? 1 : 2, label: 'Owners: ' + owners.map((o) => o.name).join(', ') }));
}

/**
 * @param {{rows: any[], selected: string, scope: string, label: string, sizes: {setsize: (parent: string) => number, pos: (path: string) => number},
 *   onSelect: (path: string) => void, onToggle: (path: string, open?: boolean) => void, onOpen: (path: string) => void,
 *   onRetry: (parent: string) => void, onMore: (parent: string) => void}} props
 *   selected: the row shown in the panel. scope: the folder that is the scope (marked aria-current).
 * @returns {HTMLElement & {focusPath(path: string): boolean, rows(): HTMLElement[]}}
 */
export function Tree({ rows, selected, scope, label, sizes, onSelect, onToggle, onOpen, onRetry, onMore }) {
  let tabPath = null;
  const items = rows.map((r) => {
    if (r.placeholder) return placeholder(r);
    return folderRow(r);
  });
  const el = h('div', { class: 'fo-tree', role: 'tree', aria: { label, multiselectable: false } }, items);

  function folderRow(r) {
    const f = r.folder;
    const isSel = f.path === selected;
    const isScope = f.path === scope;
    const badge = languageBadge(f.language);
    const lead = f.kind === 'module'
      ? Kind({ kind: badge || 'M', label: badge || 'M' })
      : icon('folder', { class: 'fo-folder' });
    const kindWord = f.kind === 'module' ? 'module' : 'folder';
    const row = h('div', {
      class: cx('trow fo-row', { on: isSel, 'fo-scope': isScope }), role: 'treeitem', tabindex: -1,
      aria: { level: r.level + 1, expanded: r.leaf ? undefined : r.expanded, selected: isSel, current: isScope ? 'true' : undefined, setsize: sizes.setsize(f.path), posinset: sizes.pos(f.path) },
      data: { path: f.path }, title: f.path,
    },
      h('span', { class: 'fo-ind', style: { '--lvl': r.level } }),
      h('span', { class: cx('fo-caret', { leaf: r.leaf }), data: { caret: 'true' } }, icon(r.expanded ? 'chevronDown' : 'chevronRight', { size: 's' })),
      lead,
      h('span', { class: cx('fo-name f1 ell', r.level === 0 ? 'b' : 'mono', { b: isSel && r.level > 0 }) }, f.name, h('span', { class: 'sr-only' }, ' ' + kindWord)),
      figure('fo-files', f.files, 'files'),
      figure('fo-sym', f.symbols, 'symbols', { dense: true }),
      figure('fo-out', f.callsOut, 'calls out', { dense: true }),
      figure('fo-in', f.callsIn, 'used by', { dense: true }),
      h('span', { class: 'fo-c-risk' }, f.risk === 'unknown'
        ? h('span', { class: 'sub sm', title: 'The server did not grade this folder' }, '–', h('span', { class: 'sr-only' }, 'risk not graded'))
        : Chip({ label: RISK_WORDS[f.risk], tone: RISK_TONE[f.risk] }, h('span', { class: 'sr-only' }, ' risk'))),
      testedCell(f.testedPct),
      ownersCell(f.owners));
    return row;
  }

  function placeholder(r) {
    const base = { class: 'trow fo-row fo-ph', role: 'treeitem', tabindex: -1, aria: { level: r.level + 1, disabled: r.placeholder === 'loading' ? true : undefined }, data: { placeholder: r.placeholder, parent: r.parent } };
    const ind = h('span', { class: 'fo-ind', style: { '--lvl': r.level } });
    if (r.placeholder === 'loading') return h('div', { ...base, aria: { ...base.aria, busy: true } }, ind, h('span', { class: 'fo-caret leaf' }, icon('chevronRight', { size: 's' })), h('span', { class: 'sk fo-sk', aria: { hidden: true } }), h('span', { class: 'sr-only' }, 'Loading folders'));
    if (r.placeholder === 'error') return h('div', base, ind, h('span', { class: 'fo-caret leaf' }, icon('alert', { size: 's' })), h('span', { class: 'f1 ell crit-ink' }, 'Could not load the folders inside ' + (r.parent || 'the project') + '. Press Enter to try again.'));
    return h('div', { ...base, aria: { ...base.aria, busy: r.busy ? true : undefined } }, ind, h('span', { class: 'fo-caret leaf' }, icon('chevronDown', { size: 's' })), h('span', { class: 'f1 ell lnk' }, r.text || 'Show more folders'));
  }

  const rowEls = () => [...el.querySelectorAll('[role="treeitem"]')];
  function setTab(target) {
    for (const r of rowEls()) r.tabIndex = r === target ? 0 : -1;
    tabPath = target && target.dataset.path !== undefined ? target.dataset.path : null;
  }
  const initial = el.querySelector('[role="treeitem"][aria-selected="true"]') || el.querySelector('[role="treeitem"][aria-current="true"]') || el.querySelector('[role="treeitem"]');
  if (initial) initial.tabIndex = 0;

  el.addEventListener('focusin', (e) => { const r = e.target.closest && e.target.closest('[role="treeitem"]'); if (r) setTab(r); });

  el.addEventListener('click', (e) => {
    const row = e.target.closest('[role="treeitem"]');
    if (!row) return;
    const ph = row.dataset.placeholder;
    if (ph === 'error') { onRetry(row.dataset.parent); return; }
    if (ph === 'more') { onMore(row.dataset.parent); return; }
    if (ph) return;
    row.focus({ preventScroll: true });
    if (e.target.closest('[data-caret]')) { onToggle(row.dataset.path); return; }
    onSelect(row.dataset.path);
  });
  el.addEventListener('dblclick', (e) => {
    const row = e.target.closest('[role="treeitem"]');
    if (row && row.dataset.path !== undefined && !row.dataset.placeholder) onOpen(row.dataset.path);
  });

  el.addEventListener('keydown', (e) => {
    const row = e.target.closest && e.target.closest('[role="treeitem"]');
    if (!row || e.altKey || e.ctrlKey || e.metaKey) return;
    const list = rowEls();
    const i = list.indexOf(row);
    const go = (target) => { if (target) { e.preventDefault(); target.focus(); } };
    const level = Number(row.getAttribute('aria-level'));
    const ph = row.dataset.placeholder;
    switch (e.key) {
      case 'ArrowDown': go(list[i + 1]); break;
      case 'ArrowUp': go(list[i - 1]); break;
      case 'Home': go(list[0]); break;
      case 'End': go(list[list.length - 1]); break;
      case 'ArrowRight': {
        if (ph) break;
        const ex = row.getAttribute('aria-expanded');
        if (ex === 'false') { e.preventDefault(); onToggle(row.dataset.path, true); } else if (ex === 'true') { const next = list[i + 1]; if (next && Number(next.getAttribute('aria-level')) === level + 1) go(next); }
        break;
      }
      case 'ArrowLeft': {
        if (ph) break;
        if (row.getAttribute('aria-expanded') === 'true') { e.preventDefault(); onToggle(row.dataset.path, false); break; }
        for (let j = i - 1; j >= 0; j--) if (Number(list[j].getAttribute('aria-level')) === level - 1) { go(list[j]); break; }
        break;
      }
      case 'Enter':
        e.preventDefault();
        if (ph === 'error') onRetry(row.dataset.parent); else if (ph === 'more') onMore(row.dataset.parent); else if (!ph) onOpen(row.dataset.path);
        break;
      case ' ':
        e.preventDefault();
        if (!ph) onSelect(row.dataset.path);
        break;
      default:
    }
  });

  el.focusPath = (path) => {
    const t = rowEls().find((r) => r.dataset.path === path);
    if (!t) return false;
    t.focus({ preventScroll: false });
    return true;
  };
  el.rows = rowEls;
  el.tabPath = () => tabPath;
  return el;
}

/** Rebuild the tree inside `host`, keeping keyboard focus on the same row if it was in the tree. */
export function mountTree(host, tree) {
  const active = document.activeElement;
  const had = host.contains(active) && active.closest && active.closest('[role="treeitem"]');
  const path = had ? had.dataset.path : null;
  const ph = had ? had.dataset.placeholder : null;
  mount(host, tree);
  if (had) {
    if (path !== undefined && path !== null && !ph) tree.focusPath(path);
    else if (ph) { const t = tree.rows().find((r) => r.dataset.placeholder === ph && r.dataset.parent === had.dataset.parent); if (t) t.focus(); }
  }
}
