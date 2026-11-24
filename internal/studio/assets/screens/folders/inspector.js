// The panel on the right: the selected folder, what it calls and what depends on it.
import { h } from '../../core/h.js';
import { number, plural } from '../../core/format.js';
import { Chip, Kind, Banner } from '../../components/index.js';
import { relationsOf, languageBadge, RISK_WORDS, RISK_TONE } from './parse.js';
import { scopeHash } from '../navigation/scope.js';

const SHOWN = 5;

function relationList({ title, sub, items, total, emptyText, graphHref }) {
  return [
    h('div', { class: 'card-h fo-rel-h' }, h('h3', { class: 'lbl' }, title), h('span', { class: 'sub sm' }, sub)),
    items.length
      ? h('ul', { class: 'fo-rel', aria: { label: title } }, items.map((r) => h('li', null,
        h('a', { class: 'row-i tight fo-rel-row', href: graphHref(r.path), title: r.path }, h('span', { class: 'mono f1 ell' }, r.path), h('span', { class: 'tnum' }, number(r.calls), h('span', { class: 'sr-only' }, r.calls === 1 ? ' call' : ' calls'))))))
      : h('p', { class: 'sub sm fo-rel-none' }, emptyText),
    total > items.length ? h('p', { class: 'sub sm fo-rel-more' }, 'Showing ' + items.length + ' of ' + number(total)) : null,
  ];
}

/**
 * @param {{folder: import('./parse.js').Folder|null, edges: import('./parse.js').Edge[], edgesKnown: boolean, flags: {subfolders: boolean, repos: boolean}}} props
 *   edgesKnown: false when no answer carried `edges` at all (older server): the lists then say so instead of "none".
 */
export function Inspector({ folder, edges, edgesKnown, flags }) {
  if (!folder) {
    return h('section', { class: 'card c fo-insp' },
      h('div', { class: 'pad c g8' }, h('span', { class: 'lbl' }, 'Selected'), h('p', { class: 'sub' }, 'Pick a folder in the list to see what it calls and what depends on it.')));
  }
  const rel = relationsOf(edges, folder.path);
  const graphHref = (path) => scopeHash('/graph', path, { lens: 'folders' }, flags);
  const badge = languageBadge(folder.language);
  const summary = [
    folder.symbols !== null || folder.files !== null
      ? [folder.symbols !== null ? h('b', null, plural(folder.symbols, 'symbol')) : null, folder.symbols !== null && folder.files !== null ? ' in ' : null, folder.files !== null ? plural(folder.files, 'file') : null, '. '] : null,
    edgesKnown ? ['It calls ', h('b', null, plural(rel.calls.length, 'other folder')), ' and ', h('b', null, plural(rel.usedBy.length, 'folder') + (rel.usedBy.length === 1 ? ' depends' : ' depend') + ' on it'), '.'] : null,
  ];
  const none = (listed, count) => (!edgesKnown ? 'This server does not list calls between folders.' : count > 0 && !listed ? 'The server counted these calls but did not list the folders.' : 'None.');
  return h('section', { class: 'card c fo-insp', aria: { labelledby: 'fo-insp-path' } },
    h('div', { class: 'pad c g8 fo-insp-head' },
      h('div', { class: 'r ac g8' }, badge ? Kind({ kind: badge, label: badge }) : null, Chip({ label: folder.kind === 'module' ? 'Module' : 'Folder' }), h('span', { class: 'lbl' }, 'Selected')),
      h('span', { class: 'mono b fo-insp-path', id: 'fo-insp-path' }, folder.path),
      h('p', { class: 'fo-insp-sum' }, summary),
      folder.risk !== 'unknown' ? h('div', { class: 'r ac g8' }, Chip({ label: RISK_WORDS[folder.risk] + ' risk', tone: RISK_TONE[folder.risk] })) : null),
    relationList({ title: 'It calls', sub: rel.calls.length > SHOWN ? 'top ' + SHOWN + ' of ' + rel.calls.length : 'calls between folders', items: rel.calls.slice(0, SHOWN), total: 0, emptyText: none(rel.calls.length > 0, folder.callsOut || 0), graphHref }),
    relationList({ title: 'Used by', sub: rel.usedBy.length > SHOWN ? 'top ' + SHOWN + ' of ' + rel.usedBy.length : 'calls from other folders', items: rel.usedBy.slice(0, SHOWN), total: 0, emptyText: none(rel.usedBy.length > 0, folder.callsIn || 0), graphHref }));
}

/** Shown under the inspector when the scope asks for other repositories, which this server does not serve. */
export function ReposNote() {
  return Banner({ tone: 'info', icon: 'alert' }, 'Other repositories are not included. This server answers for this project only.');
}
