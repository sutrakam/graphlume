// Draws a scene (see scenes.js) as SVG. Colours, fonts and dashes come from graph.css through classes, so nothing here sets a colour.
import { h } from '../../core/h.js';

const SIZES = [10, 13, 16];
const markerSize = (w) => (w < 3.5 ? 0 : w < 6 ? 1 : 2);
const TIERS = ['exact', 'high', 'medium', 'low'];

/** The arrow heads, one per certainty and size, so a thick line gets a bigger head. */
export function markerDefs(prefix = 'gx-m') {
  const ms = [];
  for (const t of TIERS) {
    SIZES.forEach((s, i) => {
      ms.push(h('marker', { id: `${prefix}-${t}-${i}`, viewBox: '0 0 10 10', refX: 9, refY: 5, markerWidth: s, markerHeight: s, orient: 'auto', markerUnits: 'userSpaceOnUse' },
        h('path', { d: 'M1 1l8 4-8 4z', class: `gx-mk t-${t}` })));
    });
  }
  return h('defs', null, ms);
}

const clip = (s, n) => { const t = String(s ?? ''); return t.length > n ? t.slice(0, Math.max(1, n - 1)) + '…' : t; };
/** How many mono characters fit in `px` at 12 px (about 7.2 px each). */
const chars = (px, size = 12) => Math.max(3, Math.floor(px / (size * 0.6)));

function titled(text) { return text ? h('svg:title', null, text) : null; }

function kindChip(badge, x, y) {
  const k = badge === 'T' ? 'k-t' : 'k-fn';
  return [
    h('rect', { class: `gx-kd ${k}`, x, y, width: 18, height: 16, rx: 4 }),
    h('text', { class: `gx-kd-t ${k}`, x: x + 9, y: y + 11.5, 'text-anchor': 'middle' }, badge),
  ];
}

function nodeBody(n) {
  const w = n.w; const hh = n.h;
  switch (n.shape) {
    case 'box':
      return [
        h('rect', { class: 'gx-card', width: w, height: hh, rx: 9 }),
        ...kindChip(n.badge || 'fn', 10, 14),
        h('text', { class: 'gx-name', x: 36, y: 19 }, clip(n.label, chars(w - 44))),
        n.sub ? h('text', { class: 'gx-sub', x: 36, y: 34 }, clip(n.sub, chars(w - 44, 10))) : null,
      ];
    case 'focus':
      return [
        h('rect', { class: 'gx-halo', x: -8, y: -8, width: w + 16, height: hh + 16, rx: 14 }),
        h('rect', { class: 'gx-card gx-card-focus', width: w, height: hh, rx: 12 }),
        h('text', { class: 'gx-name gx-name-focus', x: w / 2, y: hh / 2 - 2, 'text-anchor': 'middle' }, clip(n.label, chars(w - 24, 13))),
        n.sub ? h('text', { class: 'gx-sub gx-sub-focus', x: w / 2, y: hh / 2 + 16, 'text-anchor': 'middle' }, clip(n.sub, chars(w - 24, 11))) : null,
      ];
    case 'more':
      return [
        h('rect', { class: 'gx-more', width: w, height: hh, rx: 9 }),
        h('text', { class: 'gx-more-t', x: w / 2, y: n.sub ? hh / 2 - 2 : hh / 2 + 4, 'text-anchor': 'middle' }, n.label),
        n.sub ? h('text', { class: 'gx-sub', x: w / 2, y: hh / 2 + 12, 'text-anchor': 'middle' }, n.sub) : null,
      ];
    case 'more-dot':
      return [h('rect', { class: 'gx-more', width: w, height: hh, rx: 14 }), h('text', { class: 'gx-more-t', x: w / 2, y: hh / 2 + 4, 'text-anchor': 'middle' }, n.label)];
    case 'dot': {
      const out = Math.cos(n.angle || 0) >= 0;
      const lx = out ? 14 : -14;
      return [
        h('circle', { class: 'gx-hit', cx: 8, cy: 8, r: 14 }),
        h('circle', { class: `gx-dot t-${n.tier}${n.dashed ? ' dispatch' : ''}`, cx: 8, cy: 8, r: 7 }),
        h('text', { class: 'gx-dot-l', x: 8 + lx, y: 12, 'text-anchor': out ? 'start' : 'end' }, clip(n.label, 22)),
      ];
    }
    case 'centre':
      return [h('circle', { class: 'gx-centre', cx: w / 2, cy: hh / 2, r: w / 2 }), h('text', { class: 'gx-centre-t', x: w / 2, y: hh / 2 + 4, 'text-anchor': 'middle' }, n.label)];
    case 'cell':
      return [
        h('rect', { class: `gx-cell t-${n.tier}${n.self ? ' self' : ''}`, width: w, height: hh, rx: 6, 'fill-opacity': (0.14 + 0.86 * n.intensity).toFixed(2) }),
        h('text', { class: `gx-cell-t${n.dark ? ' on-dark' : ''}`, x: w / 2, y: hh / 2 + 5, 'text-anchor': 'middle' }, n.label),
      ];
    case 'cell-empty':
      return [h('rect', { class: 'gx-cell-empty', width: w, height: hh, rx: 6 })];
    case 'tile': {
      const roomy = w >= 96 && hh >= 56;
      const small = w >= 56 && hh >= 28;
      return [
        h('rect', { class: `gx-tile r-${n.risk}`, width: w, height: hh, rx: 10 }),
        small ? h('text', { class: `gx-tile-n r-${n.risk}`, x: 12, y: 22 }, clip(n.label, chars(w - 24, 14))) : null,
        roomy ? h('text', { class: `gx-tile-s r-${n.risk}`, x: 12, y: 42 }, clip(n.sub, chars(w - 24))) : null,
      ];
    }
    case 'folder':
      return [
        h('rect', { class: `gx-card gx-card-folder${n.outside ? ' outside' : ''}`, width: w, height: hh, rx: 12 }),
        h('text', { class: 'gx-name gx-name-folder', x: 16, y: 26 }, clip(n.label, chars(w - 32, 13))),
        h('text', { class: 'gx-sub', x: 16, y: 46 }, clip(n.sub, chars(w - 32))),
        n.sub2 ? h('text', { class: 'gx-sub2', x: 16, y: 65 }, clip(n.sub2, chars(w - 32, 11))) : null,
      ];
    case 'hop':
      return [
        h('rect', { class: `gx-card gx-card-hop${n.primary ? '' : ' soft'}${n.focusEnd ? ' end' : ''}`, width: w, height: hh, rx: 10 }),
        h('text', { class: 'gx-name gx-name-hop', x: 12, y: 28 }, clip(n.label, chars(w - 24, 11.5))),
        n.sub ? h('text', { class: 'gx-sub gx-sub-hop', x: 12, y: 50 }, clip(n.sub, chars(w - 24, 10.5))) : null,
      ];
    default:
      return [h('rect', { class: 'gx-card', width: w, height: hh, rx: 6 })];
  }
}

function pill(text, x, y, cls) {
  const w = Math.max(28, text.length * 7 + 16);
  return h('g', { class: `gx-pill ${cls}`, transform: `translate(${Math.round(x - w / 2)} ${Math.round(y - 11)})`, 'aria-hidden': 'true' },
    h('rect', { width: w, height: 22, rx: 11 }), h('text', { x: w / 2, y: 15, 'text-anchor': 'middle' }, text));
}

function decorEl(d) {
  if (d.t === 'text') {
    const props = { class: d.cls, x: d.x, y: d.y };
    if (d.anchor) props['text-anchor'] = d.anchor;
    if (d.rotate) props.transform = `rotate(${d.rotate} ${d.x} ${d.y})`;
    return h('text', props, d.title ? h('svg:title', null, d.title) : null, d.text);
  }
  if (d.t === 'circle') return h('circle', { class: d.cls, cx: d.cx, cy: d.cy, r: d.r });
  if (d.t === 'rect') return h('rect', { class: d.cls, x: d.x, y: d.y, width: d.w, height: d.h, rx: d.rx || 0 });
  return null;
}

/**
 * Build the world group of a scene.
 * @returns {{world: SVGGElement, nodeEls: Map<string, SVGGElement>, edgeEls: Map<string, SVGGElement>, prefix: string}}
 */
export function renderScene(scene, { prefix = 'gx-m' } = {}) {
  const decor = h('g', { class: 'gx-decor', 'aria-hidden': 'true' }, scene.decor.map(decorEl));
  const edgeEls = new Map();
  const edgeG = h('g', { class: 'gx-edges' });
  for (const e of scene.edges) {
    const size = markerSize(e.width);
    const kids = [
      h('path', { class: 'gx-edge-hit', d: e.d }),
      h('path', { class: `gx-edge t-${e.tier}${e.soft ? ' soft' : ''}`, d: e.d, 'stroke-width': e.width, 'marker-end': `url(#${prefix}-${e.tier}-${size})` }),
    ];
    if (e.pill) kids.push(pill(e.pill, e.mx, e.my, e.minor ? 'always minor' : 'always'));
    if (e.label) kids.push(h('text', { class: 'gx-edge-l', x: e.mx, y: e.my, 'text-anchor': 'middle' }, e.label));
    if (e.selPill) kids.push(pill(e.selPill, e.mx, e.my, 'on-select'));
    const g = h('g', { class: 'gx-edge-g', data: { edge: e.id }, role: 'presentation' }, ...kids);
    g.__edge = e;
    edgeEls.set(e.id, g);
    edgeG.appendChild(g);
  }
  const nodeEls = new Map();
  const nodeG = h('g', { class: 'gx-nodes' });
  for (const n of scene.nodes) {
    const dot = n.shape === 'dot';
    const decorative = !!n.decorative;
    const x = dot ? n.cx - 8 : n.x; const y = dot ? n.cy - 8 : n.y;
    const g = h('g', {
      class: `gx-node s-${n.shape}`, transform: `translate(${Math.round(x * 10) / 10} ${Math.round(y * 10) / 10})`, data: { key: n.key, id: decorative ? undefined : n.id },
      role: decorative ? 'presentation' : 'button', tabindex: decorative ? undefined : -1, aria: { label: decorative ? undefined : n.aria || n.label, hidden: decorative ? 'true' : undefined },
    }, titled(n.title), ...nodeBody(n));
    g.__node = n;
    nodeEls.set(n.key, g);
    nodeG.appendChild(g);
  }
  const world = h('g', { class: 'gx-world' }, decor, edgeG, nodeG);
  return { world, nodeEls, edgeEls, prefix };
}
