// Small DOM pieces shared by the Symbol and Routes-and-data screens. The menu, the "Showing n of N" footer and the deferred
// skeleton are shared components now (components/menu.js, CardFoot in card.js, DeferredSkeleton in skeleton.js).
import { h, cx } from '../../core/h.js';
import { icon } from '../../core/icons.js';
import { kindBadge } from './parse.js';
import { loadCss } from '../../core/css.js';

/** Load the styles of these pieces (once). Screens await it before rendering. */
export function loadUiCss() { return loadCss(new URL('./ui.css', import.meta.url)); }

/** The badge that says what a name is (fn, T, rt, db, ev). */
export function KindBadge(kind, name, path) {
  const k = kindBadge(kind, name, path);
  return h('span', { class: cx('kind', k.cls), title: k.title }, k.badge);
}

/** A name that is a link: badge, then the name in mono. `extra` follows the link (a chip). */
export function NameLink({ kind, name, path, href, label, extra }) {
  return h('span', { class: 'r ac g8 name-link' }, KindBadge(kind, name, path), h('a', { class: 'lnk mono', href, title: name || label }, label || name), extra || null);
}

/** Intro line of a tab panel: a sentence on the left, controls on the right. */
export function PanelIntro(text, ...controls) {
  return h('div', { class: 'panel-intro' }, h('span', { class: 'ink2' }, text), controls.length ? h('div', { class: 'r ac g8' }, controls) : null);
}

/**
 * Tabs whose items are links follow the arrow keys: the shared Tabs component moves focus (manual activation), and a tab list
 * that changes only the panel below is easier to use when the panel follows focus, as the Graph lenses and page tabs do.
 */
export function followFocus(tablist) {
  tablist.addEventListener('keydown', (e) => {
    if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(e.key)) return;
    setTimeout(() => {
      const t = document.activeElement;
      if (t && tablist.contains(t) && t.getAttribute('role') === 'tab' && t.getAttribute('aria-selected') !== 'true') t.click();
    }, 0);
  });
  return tablist;
}

/** Text with a soft break after each dot, so "Handler.Entries" wraps at the dot and not in the middle of a word. */
export function dotted(text) {
  const parts = String(text).split('.');
  const out = [];
  parts.forEach((p, i) => { out.push(i < parts.length - 1 ? p + '.' : p); if (i < parts.length - 1) out.push(document.createElement('wbr')); });
  return out;
}
