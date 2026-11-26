// Help and accessibility (#/help): every state a screen can be in, the keyboard list, the comfort settings (real, saved in
// localStorage, applied as classes on <html>) and the tablet layout. The four state cards are illustrations, not live data;
// the table twin is real: the most-called function of this index and its callers.
import { h, mount } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { announce } from '../../core/a11y.js';
import { isAbort } from '../../core/api.js';
import { plural, number } from '../../core/format.js';
import { Page, PageHead, Card, CardHeader } from '../../components/card.js';
import { Button } from '../../components/button.js';
import { Banner } from '../../components/banner.js';
import { Meter } from '../../components/meter.js';
import { Segmented } from '../../components/segmented.js';
import { Toggle } from '../../components/toggle.js';
import { Table } from '../../components/table.js';
import { EmptyState } from '../../components/empty-state.js';
import { ConfidenceBadge } from '../../components/confidence-badge.js';
import { Skeleton } from '../../components/skeleton.js';
import { icon } from '../../core/icons.js';
import { toolCaller, fill, box } from '../overview/kit.js';
import { toolItems, parseTable } from '../overview/parse.js';
import { COMFORT, readComfort, setComfort } from './comfort.js';

const KEYS = [
  ['Search or run a command', ['⌘ K']],
  ['Search', ['/']],
  ['Pick the folder in scope', ['⌘ O']],
  ['Switch graph view', ['1 – 6']],
  ['Fit graph to screen', ['F']],
  ['Up one level', ['Backspace']],
  ['Back · forward', ['[', ']']],
  ['All shortcuts', ['?']],
];

const MOST_CALLED = "SELECT s.name AS name, s.fqn AS fqn, f.path AS path, s.start_line AS line, COUNT(*) AS n FROM edges e JOIN symbols s ON s.id = e.dst_id JOIN files f ON f.id = s.file_id WHERE e.kind = 'CALLS' AND e.index_run_id = (SELECT max(id) FROM index_runs WHERE status IN ('ready','degraded')) GROUP BY s.id ORDER BY n DESC, s.name LIMIT 1";

const capitalise = (t) => (t ? t[0].toUpperCase() + t.slice(1) : t);

/** Open the search overlay with some text typed in, the way a person would. */
function openSearchWith(text) {
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', ctrlKey: true, bubbles: true }));
  const input = document.querySelector('.pal-input');
  if (input) { input.value = text; input.dispatchEvent(new Event('input', { bubbles: true })); }
}

/** The "something is off" example: drawn like the crit banner, but an example must not be announced as an alert. */
function exampleBanner() {
  const b = Banner({ tone: 'crit', title: 'The index is 3 hours old.' }, ' Answers may be missing recent changes.');
  b.setAttribute('role', 'note');
  b.setAttribute('aria-label', 'Example of a warning');
  return b;
}

/** @param {ScreenContext} ctx */
export default async function help(ctx) {
  await loadCss(new URL('./help.css', import.meta.url));
  const call = toolCaller(ctx);

  // ---- the four states ---------------------------------------------------------------------
  const nothing = Card({ pad: true, label: 'Nothing yet', class: 'hp-state' },
    EmptyState({ caption: 'Nothing yet', icon: 'graph', title: 'No index yet', text: 'Building one takes about a minute.', action: { label: 'Set up this project', href: ctx.href('/setup/languages') }, card: true, headingLevel: 3 }));

  const loading = Card({ pad: true, label: 'Loading', class: 'hp-state c g8' },
    h('span', { class: 'lbl' }, 'Loading'), Skeleton({ width: '70%' }), Skeleton({ width: '90%' }), Skeleton({ width: '55%' }),
    box('c g4 hp-push', Meter({ value: 62, size: 'lg', label: 'Reading files', progress: true }), h('span', { class: 'sub sm' }, 'Reading files · 62%')));

  const off = Card({ pad: true, label: 'Something is off', class: 'hp-state c g8' },
    h('span', { class: 'lbl' }, 'Something is off'),
    exampleBanner(),
    ctx.writes ? Button({ label: 'Re-index now', size: 'sm', class: 'hp-push hp-fit', onClick: () => ctx.toast('Re-index from Studio is not enabled yet; run "graphlume index" in a terminal.') }) : null);

  let shown = false;
  const hidden = h('span', { class: 'sub sm' }, '3 low-certainty results are hidden by your filter.');
  const showBtn = Button({ label: 'Show them', size: 'sm', class: 'hp-push hp-fit', onClick: () => {
    shown = !shown;
    mount(hidden, shown ? 'Showing the low-certainty results. Each carries a Low badge and a dashed ring.' : '3 low-certainty results are hidden by your filter.');
    showBtn.textContent = shown ? 'Hide them' : 'Show them';
    announce(shown ? 'Low-certainty results shown' : 'Low-certainty results hidden');
  } });
  const none = Card({ pad: true, label: 'No results', class: 'hp-state c g8' },
    h('span', { class: 'lbl' }, 'No results'), h('span', { class: 'b' }, 'Nothing matched “captur”'),
    h('span', { class: 'sub sm' }, 'Did you mean ', h('a', { class: 'lnk mono', href: ctx.href('/'), on: { click: (e) => { e.preventDefault(); openSearchWith('Capture'); } } }, 'Capture'), '?'),
    hidden, showBtn);

  // ---- the table twin: real data -------------------------------------------------------------
  const twinBody = box('c');
  let twin = null;
  let canvas = false;
  const paintTwin = () => {
    if (!twin) return;
    if (canvas) {
      mount(twinBody, box('pad c g8', h('p', { class: 'sub' }, 'The canvas draws these same rows as a graph.'),
        Button({ label: 'Open ' + twin.name + ' on the graph', href: ctx.href('/graph', { focus: twin.display }), size: 'sm' })));
      return;
    }
    const where = (r) => (r.path ? r.path.split('/').pop() + (r.line ? ':' + r.line : '') : '');
    const unreliable = twin.reliability && /^(low|none)$/.test(twin.reliability.level);
    const more = twin.total !== null && twin.total > twin.rows.length;
    mount(twinBody,
      // the tool's own verdict on these rows is shown, never dropped
      unreliable ? h('div', { class: 'pad-s' }, Banner({ tone: 'warn', title: 'Unreliable here.' }, ' ' + capitalise(twin.reliability.lead || 'the index could not bind enough of this language to trust the list.'))) : null,
      Table({ caption: 'Callers of ' + twin.display, dense: true, class: 'hp-twin', rows: twin.rows, rowKey: (r) => r.from + ':' + r.path + ':' + r.line, columns: [
        { key: 'from', label: 'From', mono: true, render: (r) => h('a', { class: 'lnk mono sm ell hp-cell', title: r.from, href: ctx.href('/symbol/' + encodeURIComponent(r.from), { path: r.path, line: r.line }) }, r.from) },
        // two callers can share a name: where each one is tells them apart
        { key: 'where', label: 'Where', mono: true, render: (r) => h('span', { class: 'mono sm ell hp-cell', title: r.path + (r.line ? ':' + r.line : '') }, where(r)) },
        { key: 'to', label: 'To', mono: true, render: () => h('span', { class: 'mono sm ell hp-cell', title: twin.name }, twin.name) },
        { key: 'grade', label: 'How sure', render: (r) => ConfidenceBadge({ grade: r.grade }) },
      ] }),
      h('div', { class: 'r ac jb g8 hp-note' },
        h('span', { class: 'sub sm' }, (more ? 'Showing ' + number(twin.rows.length) + ' of ' + number(twin.total) + ' callers. ' : '') + 'Arrow keys move between rows. Enter opens.'),
        more ? h('a', { class: 'lnk sm nw', href: ctx.href('/symbol/' + encodeURIComponent(twin.display), { path: twin.path, line: twin.line }) }, 'See all ' + number(twin.total)) : null));
  };
  const seg = Segmented({ label: 'View', items: [{ id: 'canvas', label: 'Canvas' }, { id: 'table', label: 'Table' }], selected: 'table', onSelect: (id) => { canvas = id === 'canvas'; paintTwin(); } });
  fill(twinBody, {
    job: async () => {
      const top = parseTable((await call('graph', { query: MOST_CALLED })).text)[0];
      if (!top) return null;
      const name = top.fqn && top.fqn.includes(':') ? top.fqn.slice(top.fqn.indexOf(':') + 1) : top.name;
      const callers = await call('callers', { name: top.name, path: top.path, line: Number(top.line) || undefined, limit: 3 });
      const r = callers.result || {};
      const total = r.page && typeof r.page.total === 'number' ? r.page.total : null;
      return {
        name: top.name, display: name, path: top.path, line: Number(top.line) || undefined, total, reliability: r.reliability || null,
        rows: toolItems(callers).map((c) => ({ from: c.name, path: c.path, line: c.line, grade: c.confidence })),
      };
    },
    render: (t) => {
      if (!t || !t.rows.length) return box('pad', EmptyState({ title: 'No calls recorded yet', text: 'When the index has calls between functions, a table of them shows here.' }));
      twin = t;
      sheetName.textContent = t.display;
      queueMicrotask(paintTwin);
      return null;
    },
    notAvailable: { enabledBy: 'Turns on when the server registers the graph and callers tools.' },
  });
  const twinCard = Card({ column: true, label: 'Every graph has a table twin' }, CardHeader({ title: 'Every graph has a table twin', actions: seg }), twinBody);

  // ---- keyboard and comfort -------------------------------------------------------------------
  const keys = Card({ pad: true, column: true, label: 'Keyboard', class: 'g8' },
    h('h2', { class: 'h2' }, 'Keyboard'),
    KEYS.map(([what, ks]) => box('r jb', h('span', { class: 'ink2' }, what), ks.length === 1 ? h('span', { class: 'kbd' }, ks[0]) : box('r g4', ks.map((k) => h('span', { class: 'kbd' }, k))))));

  const prefs = readComfort();
  const toggles = COMFORT.map((c) => Toggle({ label: c.label, checked: prefs[c.id], onChange: (on) => { setComfort(c.id, on); announce(c.label + (on ? ' on' : ' off')); } }));
  const focusBtn = Button({ label: 'Keyboard focus looks like this', size: 'sm', class: 'hp-fit', onClick: () => {
    toggles[0].focus({ focusVisible: true });
    announce('Focus is now on Reduce motion. The ring around it is what keyboard focus looks like.');
  } });
  const comfort = Card({ pad: true, column: true, label: 'Comfort', class: 'g12' },
    h('h2', { class: 'h2' }, 'Comfort'),
    COMFORT.map((c, i) => box('r ac jb', h('span', null, c.label), toggles[i])),
    h('span', { class: 'sub sm' }, 'Certainty always uses a shape and a word, never colour alone. Reduce motion and high contrast also follow your device setting.'),
    focusBtn);

  // ---- tablet ---------------------------------------------------------------------------------
  const sheetName = h('span', { class: 'sm b' }, 'Selected function');
  const frame = h('div', { class: 'hp-frame', role: 'img', aria: { label: 'Illustration of a tablet: a narrow icon sidebar, the graph with a Map and Impact switch, and a sheet at the bottom.' } });
  const impactSeg = Segmented({ label: 'Tablet graph view', items: [{ id: 'map', label: 'Map' }, { id: 'impact', label: 'Impact' }], selected: 'map', onSelect: (id) => frame.classList.toggle('hp-impact', id === 'impact') });
    mount(frame,
    box('hp-rail', h('span', { class: 'hp-logo' }), h('span', { class: 'hp-ico' }), h('span', { class: 'hp-ico' }), h('span', { class: 'hp-ico' })),
    box('hp-canvas dotbg', box('r ac g8 hp-bar', impactSeg),
      h('span', { class: 'hp-node a' }), h('span', { class: 'hp-node b' }), h('span', { class: 'hp-node c' }), h('span', { class: 'hp-node d' }),
      box('hp-sheet', sheetName, ' ', h('span', { class: 'sub sm' }, '· pull up for details'))));
  const tablet = Card({ pad: true, label: 'Tablet and small screens', class: 'r g20 ac f1 hp-tablet' },
    box('c g8 hp-tcopy', h('h2', { class: 'h2' }, 'Tablet and small screens'), h('span', { class: 'sub' }, 'The sidebar folds to icons, the inspector becomes a sheet you pull up, and the graph keeps the full width.')),
    box('r g8 f1 ac hp-tstage', frame, h('span', { class: 'sub sm hp-tnote' }, 'Shown at tablet width. Phones get a read-only version of the same pages.')));

  const el = Page({}, PageHead({ title: 'Every state, for everyone', sub: 'What users see when there is nothing yet, something is loading, or something went wrong. Plus keyboard, screen reader and tablet support. The four state cards are examples, not live data.' }),
    box('grid hp-states', nothing, loading, off, none),
    box('grid hp-row2', twinCard, keys, comfort),
    tablet);
  return { el, destroy() { /* nothing to release: the comfort settings stay applied */ } };
}
