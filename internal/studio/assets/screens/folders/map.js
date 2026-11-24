// Size map: a treemap of the folders inside the scope. Area is symbols, colour is risk (the word is always there too).
import { h, cx } from '../../core/h.js';
import { number, compact } from '../../core/format.js';
import { squarify } from './treemap.js';
import { RISK_WORDS } from './parse.js';

/**
 * @param {{folders: import('./parse.js').Folder[], selected: string, onSelect: (path: string) => void, onOpen: (path: string) => void}} props
 *   folders: the folders inside the scope. A folder with no symbols has no area and is counted in the note, not drawn.
 * @returns {HTMLElement}
 */
export function SizeMap({ folders, selected, onSelect, onOpen }) {
  const drawn = folders.filter((f) => f.symbols !== null && f.symbols > 0);
  const hidden = folders.length - drawn.length;
  const rects = squarify(drawn.map((f) => ({ key: f.path, value: f.symbols })), 3, 2);
  const byPath = new Map(drawn.map((f) => [f.path, f]));
  const tiles = rects.map((r) => {
    const f = byPath.get(r.key);
    const big = r.w * r.h > 0.045;
    const risk = RISK_WORDS[f.risk];
    const label = f.name + ', ' + number(f.symbols) + ' symbols, ' + risk + ' risk';
    const tile = h('button', {
      class: cx('fo-tile', 'risk-' + f.risk, { on: f.path === selected }), type: 'button', data: { path: f.path }, title: f.path + '. Double-click or press Enter to go inside.',
      aria: { pressed: f.path === selected, label },
      style: { '--x': (r.x * 100).toFixed(3) + '%', '--y': (r.y * 100).toFixed(3) + '%', '--w': (r.w * 100).toFixed(3) + '%', '--h': (r.h * 100).toFixed(3) + '%' },
      on: {
        click: () => onSelect(f.path),
        dblclick: () => onOpen(f.path),
        keydown: (e) => { if (e.key === 'Enter') { e.preventDefault(); onOpen(f.path); } },
      },
    }, h('span', { class: 'fo-tile-in', aria: { hidden: true } },
      h('span', { class: 'mono b ell' }, f.name),
      big ? h('span', { class: 'sm ell' }, compact(f.symbols) + ' symbols' + (risk && f.risk !== 'unknown' ? ' · ' + risk : '')) : null));
    return tile;
  });
  return h('div', { class: 'c g8 fo-mapwrap' },
    h('div', { class: 'fo-map', role: 'group', aria: { label: 'Size map: area is symbols, colour is risk' } }, tiles),
    h('p', { class: 'sub sm' }, 'Area is the number of symbols. Colour is risk: green is low, amber is medium, red is high.' + (hidden > 0 ? ' ' + number(hidden) + (hidden === 1 ? ' folder has' : ' folders have') + ' no symbols and is not drawn.' : '')));
}
