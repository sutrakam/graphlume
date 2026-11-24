// Shell state: what the Rail and TopBar show that is not part of a screen.
// Screens (and app.js) call updateShell(partial); the shell re-renders its chrome. Nothing here is invented:
// until a tool answers, scope, index and counts stay "unknown" and the chrome says so.

/** @typedef {{name: string, sub: string}} Scope */
/** @typedef {{state: 'live'|'stale'|'indexing'|'unknown', symbols?: number, when?: string|number|Date, rev?: string}} IndexInfo */

const state = {
  /** @type {Scope} */ scope: { name: 'This project', sub: 'Whole project' },
  /** @type {IndexInfo} */ index: { state: 'unknown' },
  /** @type {{name: string, role?: string, initials?: string}|null} */ user: null,
  /** @type {Record<string, number|{n: number, tone?: string}>} */ counts: {},
  /** @type {{label: string, href?: string}[]|null} */ trail: null,
  /** @type {boolean} */ writes: false,
  /** @type {number} */ unread: 0,
};
const subs = new Set();

/** A copy of the current shell state. */
export function getShell() {
  return { ...state, scope: { ...state.scope }, index: { ...state.index }, counts: { ...state.counts } };
}

/**
 * Merge changes. scope, index and counts merge one level deep; everything else replaces.
 * @param {Partial<typeof state>} partial
 */
export function updateShell(partial) {
  for (const k of Object.keys(partial)) {
    if (['scope', 'index', 'counts'].includes(k) && partial[k]) state[k] = { ...state[k], ...partial[k] };
    else state[k] = partial[k];
  }
  for (const fn of [...subs]) fn(getShell());
}

/** Replace the breadcrumb for the current screen: [{label, href?}], the last item is the current page. null restores the default. */
export function setTrail(trail) { updateShell({ trail }); }

/** @param {(s: ReturnType<typeof getShell>) => void} fn @returns {() => void} unsubscribe */
export function subscribeShell(fn) { subs.add(fn); return () => subs.delete(fn); }
