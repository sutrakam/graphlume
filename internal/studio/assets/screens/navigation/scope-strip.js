// The scope strip: the shared ScopeBar app.js puts above a screen while a folder scope is chosen (`?scope=`), on the screens
// that do not draw their own (Folders and Graph do). It names the folder, links up to each ancestor and to the whole project,
// opens the picker, clears the scope, and says in one line what the screen does with it: which lists answer for the folder,
// and which cover the whole project because their tool cannot filter by folder. Nothing is drawn for the whole project.

import { router } from '../../core/router.js';
import { getShell } from '../../core/shell.js';
import { ScopeBar } from '../../components/scopebar.js';
import { Button } from '../../components/button.js';
import { openScopePicker } from './overlays.js';
import { scopeOfRoute, scopeFlags, pathChain, baseName, scopeHashFor, SCOPE, SUBFOLDERS, REPOS } from './scope.js';

/** Query entries a crumb keeps: everything but the scope, the page and the selection (they belong to the old folder). */
function keepOf(query) {
  const q = { ...query };
  for (const k of [SCOPE, SUBFOLDERS, REPOS, 'page', 'sel']) delete q[k];
  return q;
}

/**
 * @param {{path: string, query: object}} view the current view (router.current())
 * @param {string} note what this screen does with the scope, one line
 * @returns {Node|null} the bar, or null when no scope is chosen
 */
export function ScopeStrip(view, note) {
  const folder = scopeOfRoute(view.path, view.query);
  if (!folder) return null;
  const flags = scopeFlags(view.query);
  const keep = keepOf(view.query);
  const project = (getShell().scope || {}).name || 'This project';
  const chain = pathChain(folder);
  const path = [{ label: project, href: scopeHashFor(view.path, '', keep) }];
  chain.forEach((p, i) => path.push(i === chain.length - 1 ? { label: baseName(p) } : { label: baseName(p), href: scopeHashFor(view.path, p, keep, flags) }));
  return ScopeBar({
    path,
    sibling: Button({ label: 'Change scope', icon: 'chevronDown', iconOnly: true, variant: 'ghost', size: 'sm', onClick: () => openScopePicker() }),
    note,
    action: { label: 'Clear scope', onClick: () => router.setQuery({ [SCOPE]: null, [SUBFOLDERS]: null, [REPOS]: null, page: null, sel: null }) },
  });
}
