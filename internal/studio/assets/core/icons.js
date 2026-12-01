// Every inline SVG icon used by the mock, as a function returning an SVG node.
//   icons.search()                       16 px
//   icons.search({ size: 's' })          14 px      ({ size: 'l' } is 20 px)
//   icons.bell({ label: 'Inbox' })       adds role="img" and an accessible name
//   icon('search', opts)                 same, by name
// Icons are decorative (aria-hidden) unless `label` is given. Colour is currentColor.
import { h } from './h.js';

const P = (d) => ['path', { d }];
const C = (cx, cy, r) => ['circle', { cx, cy, r }];
const R = (x, y, width, height, rx) => ['rect', rx ? { x, y, width, height, rx } : { x, y, width, height }];

const SHAPES = {
  // the Sutrakam kit's mark (internal/portal/assets/favicon.svg) at 24/32 scale: four nodes in an X through a teal hub with a halo
  logo: [P('M12 12 4.25 4.25M12 12l8.6-5.8M12 12 8.15 20.7M12 12l8.7 6.7'), ['circle', { cx: 12, cy: 12, r: 7.05, class: 'ic-halo' }],
    ['circle', { cx: 4.25, cy: 4.25, r: 2.95, class: 'ic-fill' }], ['circle', { cx: 20.6, cy: 6.2, r: 2.52, class: 'ic-fill' }],
    ['circle', { cx: 8.15, cy: 20.7, r: 2.52, class: 'ic-fill' }], ['circle', { cx: 20.7, cy: 18.7, r: 2.95, class: 'ic-fill' }],
    ['circle', { cx: 12, cy: 12, r: 3.95, class: 'ic-hub' }]],
  collapse: [R(3, 4, 18, 16, 2), P('M9 4v16M15 10l-2 2 2 2')],
  folder: [P('M3 6a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z')],
  chevronsUpDown: [P('m8 9 4-4 4 4M8 15l4 4 4-4')],
  search: [C(11, 11, 7), P('m20 20-3.5-3.5')],
  overview: [R(3, 3, 7, 9, 1.5), R(14, 3, 7, 5, 1.5), R(14, 12, 7, 9, 1.5), R(3, 16, 7, 5, 1.5)],
  graph: [C(6, 7, 2.2), C(18, 7, 2.2), C(12, 18, 2.2), P('M8 7.5h8M7 9l4 7M17 9l-4 7')],
  routes: [P('M8 6h13M8 12h13M8 18h13M3 6h.01M3 12h.01M3 18h.01')],
  tour: [C(12, 12, 9), P('m15.5 8.5-2 5-5 2 2-5z')],
  pullRequest: [C(6, 6, 2.2), C(6, 18, 2.2), C(18, 18, 2.2), P('M6 8.2v7.6M18 15.8V10a3 3 0 0 0-3-3h-3')],
  refactor: [P('M4 20l4-1 11-11-3-3L5 16z'), P('M14 6l3 3')],
  pack: [P('M12 3l8 4.5v9L12 21l-8-4.5v-9z'), P('M4 7.5L12 12l8-4.5M12 12v9')],
  rules: [P('M12 3l8 3v6c0 4.5-3.3 8-8 9-4.7-1-8-4.5-8-9V6z'), P('m9 12 2 2 4-4')],
  services: [R(3, 4, 7, 6, 1.5), R(14, 4, 7, 6, 1.5), R(8.5, 15, 7, 6, 1.5), P('M6.5 10v2.5h11V10M12 12.5V15')],
  dependencies: [P('M3 7l9-4 9 4-9 4z'), P('M3 7v10l9 4 9-4V7M12 11v10')],
  people: [C(9, 8, 3.2), P('M3 20c0-3.3 2.7-6 6-6s6 2.7 6 6'), C(17, 9, 2.4), P('M17 14c2.5 0 4 2 4 4.5')],
  health: [P('M3 12h4l2-6 4 12 2-6h6')],
  agents: [R(4, 7, 16, 12, 3), P('M9 12v2M15 12v2M12 3v4')],
  settings: [C(12, 12, 3), P('M12 2v3M12 19v3M2 12h3M19 12h3M5 5l2 2M17 17l2 2M19 5l-2 2M7 17l-2 2')],
  help: [C(12, 12, 9), P('M9.5 9.5a2.5 2.5 0 1 1 3.5 2.3c-.7.4-1 .9-1 1.7M12 17h.01')],
  chevronDown: [P('m6 9 6 6 6-6')],
  chevronLeft: [P('m15 6-6 6 6 6')],
  chevronRight: [P('m9 6 6 6-6 6')],
  refresh: [P('M20 12a8 8 0 1 1-2.3-5.7M20 4v5h-5')],
  bell: [P('M6 9a6 6 0 0 1 12 0c0 6 2 7 2 7H4s2-1 2-7M10 20a2 2 0 0 0 4 0')],
  check: [P('m5 12 5 5 9-10')],
  sparkle: [P('M12 3l1.8 4.7L18.5 9.5l-4.7 1.8L12 16l-1.8-4.7L5.5 9.5l4.7-1.8z')],
  alert: [C(12, 12, 9), P('M12 8v4M12 16h.01')],
  pencil: [P('M4 20l4-1 11-11-3-3L5 16z')],
  box: [P('M12 3l8 4.5v9L12 21l-8-4.5v-9z')],
  close: [P('M6 6l12 12M18 6 6 18')],
  copy: [R(9, 9, 11, 11, 2), P('M5 15V6a2 2 0 0 1 2-2h8')],
  arrowRight: [P('M5 12h14M13 6l6 6-6 6')],
  plus: [P('M12 5v14M5 12h14')],
  minus: [P('M5 12h14')],
  fit: [P('M4 9V5h4M20 9V5h-4M4 15v4h4M20 15v4h-4')],
  pin: [P('M9 4h6l-1 6 3 3H7l3-3zM12 13v7')],
  download: [P('M12 4v11M7 11l5 5 5-5M5 20h14')],
};

/** Icon names, for the gallery and for tests. A kebab-case name works too: icon('arrow-right') is arrowRight. */
export const ICON_NAMES = Object.keys(SHAPES);

/**
 * @param {string} name one of ICON_NAMES
 * @param {{size?: 's'|'l', class?: string, label?: string}} [opts]
 * @returns {SVGElement}
 */
export function icon(name, opts = {}) {
  const shapes = SHAPES[name] || SHAPES[String(name).replace(/-([a-z])/g, (_, c) => c.toUpperCase())];
  if (!shapes) throw new Error('icons: unknown icon "' + name + '"');
  const cls = ['ic'];
  if (opts.size) cls.push(opts.size);
  if (opts.class) cls.push(opts.class);
  const props = { class: cls.join(' '), viewBox: '0 0 24 24' };
  if (opts.label) { props.role = 'img'; props['aria-label'] = opts.label; } else props['aria-hidden'] = 'true';
  return h('svg', props, ...shapes.map(([tag, attrs]) => h(tag, attrs)));
}

/** icons.search(opts) etc. */
export const icons = Object.fromEntries(ICON_NAMES.map((n) => [n, (opts) => icon(n, opts)]));
