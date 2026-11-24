// Navigation overlays: the scope picker (sidebar scope button and Cmd/Ctrl+O) and the inbox popover (the bell).
//
// app.js builds the Rail and TopBar and today answers their scope and bell clicks with a toast. This module takes those
// clicks over without editing the shell: one capture-phase listener on the document recognises the controls (the Rail's
// scope button, the collapsed Rail's scope icon, the TopBar bell) and opens the real overlay instead. It also keeps the
// Rail's scope line ("Whole project" or the folder) in step with the URL.
//
// Import it once for every screen to get the overlays:    import './screens/navigation/overlays.js';
// (the Folders screen installs it too, so it is safe to import twice).
import { router } from '../../core/router.js';
import { getShell, updateShell, subscribeShell } from '../../core/shell.js';
import { capabilities, hasTool } from '../../core/api.js';
import { ScopePicker } from './scope-picker.js';
import { Inbox } from './inbox.js';
import { SCOPED_ROUTES, SCOPE_AWARE_ROUTES, scopeOfRoute, scopeFlags, carryScope, FOCUS, SUBFOLDERS, REPOS, SCOPE } from './scope.js';
import { focusHeading } from '../../core/a11y.js';
import { projectName } from './project.js';
import { loadCss } from '../../core/css.js';

const SCOPE_BTN = '.rail .scope, .rail .scope-b';
const BELL_BTN = '.top .bell';

let installed = false;
let picker = null;
let inbox = null;
let inertWas = false;
let opening = false;

const appRoot = () => document.getElementById('app');

/** Open the scope picker. Does nothing while it is open or while the search palette is. */
export async function openScopePicker() {
  if (picker || opening || document.querySelector('.pal-wrap')) return;
  opening = true;
  if (inbox) inbox.close(false);
  const [caps] = await Promise.all([capabilities(), loadCss(new URL('./navigation.css', import.meta.url)), loadCss(new URL('../folders/folders.css', import.meta.url))]);
  const cur = router.current();
  // A screen that answers for a scope keeps the person on it (with the same tab and view); from any other screen the chosen
  // folder opens in Folders and modules. A list's page and selection, and the Graph's function, belong to the old scope.
  const root0 = '/' + (cur.path.split('/').filter(Boolean)[0] || '');
  const stay = SCOPE_AWARE_ROUTES.has(root0);
  const route = stay ? cur.path : '/folders';
  const keep = {};
  const drop = [FOCUS, SUBFOLDERS, REPOS, SCOPE, 'sel', 'page'];
  if (root0 === '/graph') drop.push('to');
  if (stay) for (const k of Object.keys(cur.query)) if (!drop.includes(k) || (k === FOCUS && root0 !== '/graph' && !SCOPED_ROUTES.has(root0))) keep[k] = cur.query[k];
  const root = appRoot();
  inertWas = !!(root && root.inert);
  const project = await projectName();
  const p = ScopePicker({
    project, focus: scopeOfRoute(cur.path, cur.query), flags: scopeFlags(cur.query),
    hasStructure: hasTool(caps, 'structure'), route, keep,
    onClose: () => { picker = null; if (root) root.inert = inertWas; },
    onUse: () => focusAfterNavigation(),
  });
  picker = p;
  opening = false;
  if (root) root.inert = true;
  document.body.appendChild(p.el);
  p.focus();
}

/** Open or close the inbox popover under the bell. */
export async function toggleInbox(anchor) {
  if (inbox) { inbox.close(true); return; }
  if (picker) return;
  await loadCss(new URL('./navigation.css', import.meta.url));
  if (inbox || picker) return;
  inbox = Inbox({ anchor, onClose: () => { inbox = null; } });
}

function onClickCapture(e) {
  const t = e.target;
  if (!t || !t.closest) return;
  const scope = t.closest(SCOPE_BTN);
  if (scope) { e.preventDefault(); e.stopPropagation(); openScopePicker(); return; }
  const bell = t.closest(BELL_BTN);
  if (bell) { e.preventDefault(); e.stopPropagation(); toggleInbox(bell); }
}

function onKeydownCapture(e) {
  if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'o') {
    e.preventDefault();
    e.stopPropagation();
    openScopePicker();
  }
}

/**
 * After "Use this scope": the picker that held focus is gone. When the navigation has finished and focus is nowhere (the
 * body), put it on the screen's heading, as a route change does.
 */
export function focusAfterNavigation(deadline = Date.now() + 5000) {
  const lost = () => !document.activeElement || document.activeElement === document.body;
  const step = () => {
    const idle = document.body.dataset.nav !== 'busy';
    if (idle || Date.now() > deadline) {
      if (lost()) { const main = document.getElementById('main'); if (main) focusHeading(main); }
      return;
    }
    requestAnimationFrame(step);
  };
  // the hash changes on the click; give the router a frame to mark itself busy
  requestAnimationFrame(() => requestAnimationFrame(step));
}

/** Put the scope in the Rail: the project name, and the folder (or "Whole project") on the line below. */
export async function syncRailScope() {
  const cur = router.current();
  const focus = scopeOfRoute(cur.path, cur.query);
  const caps = await capabilities();
  const branch = caps && caps.raw && caps.raw.project && caps.raw.project.branch ? String(caps.raw.project.branch) : '';
  const sub = [focus || 'Whole project', branch].filter(Boolean).join(' · ');
  if (getShell().scope.sub !== sub) updateShell({ scope: { sub } }); // at once: the project name below may take a while
  const name = await projectName();
  if (getShell().scope.name !== name) updateShell({ scope: { name } });
  labelScopeButtons();
}

/**
 * The Rail draws its scope button with the project name only, so after a folder is chosen its accessible name would still
 * say the whole project. Name it after what is chosen now: "Change project or folder scope. Now: shop · services".
 * (Screen-local: the Rail component itself should build this name from scope.sub.)
 */
export function labelScopeButtons() {
  const s = getShell().scope || {};
  const now = [s.name, s.sub].filter(Boolean).join(' · ');
  for (const b of document.querySelectorAll('.rail .scope')) {
    const want = 'Change project or folder scope. Now: ' + now;
    if (b.getAttribute('aria-label') !== want) b.setAttribute('aria-label', want);
  }
  for (const b of document.querySelectorAll('.rail .scope-b')) {
    const want = 'Scope: ' + now;
    if (b.getAttribute('aria-label') !== want) b.setAttribute('aria-label', want);
  }
}

/**
 * Carry the scope on in-app links as they are used (pressed, clicked or focused), so every screen keeps it in the URL:
 * a link the screen built without a scope gets the current one (see carryScope). The link's own href is remembered, so a
 * later scope change rewrites from it rather than from an older rewrite.
 */
function carryOnLink(e) {
  const t = e.target;
  const a = t && t.closest ? t.closest('a[href^="#/"]') : null;
  if (!a || a.closest('.nv-wrap') || a.dataset.scopeOwn) return;
  const href = a.getAttribute('href');
  const base = a.dataset.scopeWritten === href ? a.dataset.scopeBase : href;
  const next = carryScope(base, router.current());
  if (next !== href) { a.dataset.scopeBase = base; a.dataset.scopeWritten = next; a.setAttribute('href', next); } else if (a.dataset.scopeWritten && next === base) { delete a.dataset.scopeWritten; delete a.dataset.scopeBase; }
}

/** Idempotent. */
export function installNavigation() {
  if (installed) return;
  installed = true;
  document.addEventListener('click', onClickCapture, true);
  for (const type of ['mousedown', 'focusin', 'click']) document.addEventListener(type, carryOnLink, true);
  // the Rail is redrawn on every shell change: name its scope button after the scope again
  let queued = false;
  new MutationObserver((list) => {
    if (queued || !list.some((m) => m.target.closest && m.target.closest('.rail, #app'))) return;
    queued = true;
    requestAnimationFrame(() => { queued = false; labelScopeButtons(); });
  }).observe(document.body, { childList: true, subtree: true });
  document.addEventListener('keydown', onKeydownCapture, true);
  // after the shell's own handler has started the new view (it cancels requests that were in flight)
  router.subscribe(() => { setTimeout(syncRailScope, 0); });
  // another screen may write the scope line (Overview says "Whole project"): put the folder back if this route has one
  subscribeShell(() => { setTimeout(syncRailScope, 0); });
}

installNavigation();
