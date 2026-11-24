// Refactor dry run. Routes: #/refactor/rename, #/refactor/move, #/refactor/patch. Preview only: nothing is written.
import { h } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { Page, PageHead, Segmented, EmptyState, Card } from '../../components/index.js';
import { renameView } from './rename.js';
import { moveView } from './move.js';
import { patchView } from './patch.js';

export const title = 'Refactor';

const KINDS = [{ id: 'rename', label: 'Rename' }, { id: 'move', label: 'Move' }, { id: 'patch', label: 'Apply a patch' }];
const VIEWS = { rename: renameView, move: moveView, patch: patchView };

/** @param {ScreenContext} ctx */
export default async function refactor(ctx) {
  await loadCss(new URL('./refactor.css', import.meta.url));
  const kind = (ctx.params && ctx.params.kind) || 'rename';
  const seg = Segmented({
    label: 'Kind of change', selected: VIEWS[kind] ? kind : 'rename', items: KINDS,
    onSelect: (id) => ctx.navigate('/refactor/' + id),
  });
  const body = h('div', { class: 'c g16 fill rf-body' });
  const el = Page({ class: 'rf-page' },
    PageHead({ title: 'Refactor dry run', sub: 'Preview every edit and every risk before a single file is touched.', actions: seg }), body);
  if (!VIEWS[kind]) {
    body.append(Card({ pad: true }, EmptyState({ icon: 'refactor', title: 'There is no “' + kind + '” refactor', text: 'Choose Rename, Move or Apply a patch above.' })));
    return el;
  }
  const view = VIEWS[kind](ctx, body);
  return { el, update: view.update, destroy: view.destroy, title: KINDS.find((k) => k.id === kind).label + ' · Refactor dry run' };
}
