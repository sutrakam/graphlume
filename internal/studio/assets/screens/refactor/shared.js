// Pieces the three Refactor views (Rename, Move, Apply a patch) share: tiles, the files list, "Look at these first",
// the tests box and the action buttons. Screen-local; the shared components are used wherever they fit.
import { h } from '../../core/h.js';
import { plural } from '../../core/format.js';
import { CardHeader, Row, Button, Chip, toast } from '../../components/index.js';

/** The mock's "copy" glyph; the shared icon set does not have one yet. */
export function copyIcon() {
  return h('svg', { class: 'ic s', viewBox: '0 0 24 24', aria: { hidden: true } }, h('rect', { x: 9, y: 9, width: 11, height: 11, rx: 2 }), h('path', { d: 'M5 15V6a2 2 0 0 1 2-2h8' }));
}

/** The mock's arrow between the old and the new name. */
export function arrowIcon() {
  return h('svg', { class: 'ic', viewBox: '0 0 24 24', aria: { hidden: true } }, h('path', { d: 'M5 12h14M13 6l6 6-6 6' }));
}

/**
 * File name first (never cut), then its folder, which shrinks with an ellipsis at its END. A folder clipped in front of the
 * name used to leave one stray character before it; now whatever is cut is the tail of the folder, after the name.
 */
export function pathLabel(path, { folder = true } = {}) {
  const i = path.lastIndexOf('/');
  return h('span', { class: 'rf-path mono', title: path },
    h('span', { class: 'rf-base' }, i >= 0 ? path.slice(i + 1) : path),
    folder && i > 0 ? h('span', { class: 'rf-dir' }, path.slice(0, i)) : null);
}

/** Four figure tiles. tiles: [{ value, label, tone?: 'ex'|'hi'|'me'|'mut'|'crit', title? }] */
export function Tiles(tiles) {
  return h('div', { class: 'grid cols-4 rf-tiles' }, tiles.map((t) => h('div', { class: 'card kpi', title: t.title },
    h('span', { class: 'med rf-fig' + (t.tone ? ' rf-' + t.tone : '') }, t.value),
    h('span', { class: 'sub sm' }, t.label))));
}

/**
 * The "Files that change" list.
 * @param {{title?: string, entries: {path: string, sub: string, badge?: Node, href: string}[], selected?: string, more?: string, caption?: string}} p
 */
export function FilesNav({ title = 'Files that change', entries, selected, more }) {
  return h('nav', { class: 'card c rf-files', 'aria-label': title },
    CardHeader({ title }),
    h('div', { class: 'rf-scroll' },
      entries.length ? entries.map((e) => Row({
        title: pathLabel(e.path, { folder: false }), sub: e.sub, href: e.href, selected: e.path === selected, trailing: e.badge || null, class: 'rf-file',
      })) : h('span', { class: 'sub sm rf-pad' }, 'No files.'),
      more ? h('span', { class: 'sub sm rf-pad' }, more) : null));
}

/** One row of "Look at these first": a title, an optional location and one explaining line. Variable height, so not a fixed 48 px row. */
export function lookRow({ tone = 'warn', title, where, text, full }) {
  return h('div', { class: 'rf-look', title: full || undefined },
    h('span', { class: 'ico-b ' + tone, aria: { hidden: true } }, warnIcon(tone)),
    h('div', { class: 'c f1 rf-look-text' },
      h('span', { class: 'b' }, title),
      where ? h('span', { class: 'sub sm mono rf-where' }, where) : null,
      text ? h('span', { class: 'sub sm' }, text) : null));
}

function warnIcon(tone) {
  return h('svg', { class: 'ic s', viewBox: '0 0 24 24', aria: { hidden: true } },
    h('path', { d: tone === 'warn' || tone === 'crit' ? 'M12 9v4M12 17h.01' : 'M12 8v4M12 16h.01' }), h('circle', { cx: 12, cy: 12, r: 9 }));
}

/** @param {{rows: Node[], empty?: string}} p */
export function LookFirst({ rows, empty = 'Nothing to flag. The tool listed no sites that need a second look.' }) {
  return h('section', { class: 'card c rf-first', 'aria-label': 'Look at these first' },
    CardHeader({ title: 'Look at these first', actions: Chip({ label: String(rows.length), tone: rows.length ? 'warn' : undefined }) }),
    h('div', { class: 'rf-scroll' }, rows.length ? rows : h('span', { class: 'sub sm rf-pad' }, empty)));
}

/**
 * The tests box. command is '' when none can be suggested.
 * @param {{ctx: any, tests: {name: string, path: string, confidence: string}[], command: string, note?: string}} p
 */
export function TestsBox({ ctx, tests, command, note }) {
  const n = tests.length;
  const body = [];
  if (!n) body.push(h('span', { class: 'sub sm' }, note || 'The tool found no tests that reach this symbol.'));
  else {
    if (command) {
      body.push(h('div', { class: 'r ac jb inp mono sm rf-cmd' },
        h('span', { class: 'rf-cmd-text', title: command }, command),
        Button({ label: 'Copy command', iconOnly: true, icon: copyIcon(), variant: 'ghost', size: 'sm', onClick: () => copyText(ctx, command, 'Command copied') })));
      body.push(h('span', { class: 'sub sm' }, 'Run it from the project root as it is: each package is tested from its own folder, so it works with one Go module or several.'));
    } else body.push(h('span', { class: 'sub sm' }, 'These are not Go tests, so no command is suggested. Run them with your test runner.'));
    const list = h('ul', { class: 'rf-tests', id: 'rf-tests-list', hidden: true }, tests.map((t) => h('li', null, h('span', { class: 'mono' }, t.name), h('span', { class: 'sub sm' }, ' ' + t.path))));
    const toggle = Button({ label: 'Show the ' + plural(n, 'test'), variant: 'ghost', size: 'sm', class: 'rf-tests-btn' });
    toggle.setAttribute('aria-expanded', 'false');
    toggle.setAttribute('aria-controls', 'rf-tests-list');
    toggle.addEventListener('click', () => {
      const open = list.hasAttribute('hidden');
      if (open) list.removeAttribute('hidden'); else list.setAttribute('hidden', '');
      toggle.setAttribute('aria-expanded', String(open));
      toggle.lastChild.textContent = (open ? 'Hide the ' : 'Show the ') + plural(n, 'test');
    });
    body.push(toggle, list);
  }
  return h('section', { class: 'card pad c g8', 'aria-label': 'Tests to run' },
    h('h2', { class: 'lbl' }, n ? 'Then run these ' + plural(n, 'test') : 'Tests'), ...body);
}

/**
 * The buttons under the aside. Apply is always disabled here: no write endpoint exists in this milestone.
 * @param {{ctx: any, applyLabel: string, copyLabel?: string, onCopy?: () => void}} p
 */
export function Actions({ ctx, applyLabel, copyLabel = 'Copy for agent', onCopy }) {
  const reason = ctx.writes ? 'Applying edits is not available on this server yet.' : 'Writes are off.';
  const id = 'rf-reason-' + Math.random().toString(36).slice(2, 8);
  const apply = Button({ label: applyLabel, variant: 'primary', wide: true, disabled: true, title: reason });
  apply.setAttribute('aria-describedby', id);
  return h('section', { class: 'c g8 rf-actions' },
    apply,
    onCopy ? h('div', { class: 'r g8' }, Button({ label: copyLabel, wide: true, class: 'f1', onClick: onCopy })) : null,
    h('span', { class: 'sub sm', id }, h('b', null, reason + ' '), 'Nothing is written until you apply. Undo any time with git.'));
}

/** Copy text to the clipboard with a toast; falls back to a hidden textarea. */
export async function copyText(ctx, text, message) {
  try {
    await navigator.clipboard.writeText(text);
  } catch {
    const ta = h('textarea', { class: 'sr-only', value: text, tabindex: -1, 'aria-hidden': 'true' });
    document.body.appendChild(ta);
    ta.select();
    let ok = false;
    try { ok = document.execCommand('copy'); } catch { ok = false; }
    ta.remove();
    if (!ok) { toast('Could not copy.', { tone: 'warn' }); return; }
  }
  ctx.announce(message);
  toast(message, { tone: 'ok' });
}

/** The two sentences a long tool note starts with: enough to say what it is, the whole note stays in the tooltip. */
export function firstSentences(text, n = 2) {
  const parts = String(text || '').split(/(?<=[.!?])\s+/);
  return parts.slice(0, n).join(' ');
}
