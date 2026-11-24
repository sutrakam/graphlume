// The canvas: an SVG with pan and zoom, a minimap, and keyboard movement between boxes.
//   drag pans, the wheel zooms about the pointer, F fits (index.js), arrow keys move between boxes, Enter selects,
//   Shift+Enter opens. Every box is a button in the tab order through one roving tab stop.
import { h } from '../../core/h.js';
import {
  MAX_SCALE, MIN_SCALE, boundsOf, centerOn, clampScale, fitTransform, neighbour, readingOrder, viewRect, zoomAt,
} from './layout.js';
import { markerDefs, renderScene } from './render.js';

const SVG_NS = 'http://www.w3.org/2000/svg';
// room for the insight card (top), the legend and minimap (bottom) and the zoom buttons (right)
const PAD = { top: 128, right: 72, bottom: 132, left: 24 };
const MM = { w: 150, h: 90 };

/**
 * @param {{onSelect: (node: any) => void, onEdge: (edge: any) => void, onOpen: (node: any) => void, onClear: () => void,
 *   label: string, onZoom?: (k: number) => void}} cb
 */
export function createCanvas(cb) {
  const svg = h('svg', { class: 'gx-svg', role: 'group', aria: { roledescription: 'graph', label: cb.label }, tabindex: -1, focusable: 'false' });
  svg.appendChild(markerDefs());
  const mmSvg = h('svg', { class: 'gx-mm-svg', viewBox: `0 0 ${MM.w} ${MM.h}`, width: MM.w, height: MM.h, 'aria-hidden': 'true' });

  let rendered = null;      // { world, nodeEls, edgeEls }
  let scene = null;
  let t = { k: 1, x: 0, y: 0 };
  let raf = 0;
  let pendingFit = true;
  let touched = false;      // the person has moved the view: a resize must not refit
  let suppressClick = false;
  let rovingKey = null;
  let size = { w: 0, h: 0 };
  let mmMap = null;         // world -> minimap scale
  let mmView = null;
  let selId = ''; let selEdge = '';

  const measure = () => { const r = svg.getBoundingClientRect(); size = { w: r.width, h: r.height }; return size; };

  function schedule() { if (!raf) raf = requestAnimationFrame(apply); }
  function apply() {
    raf = 0;
    if (!rendered) return;
    rendered.world.setAttribute('transform', `translate(${t.x.toFixed(2)} ${t.y.toFixed(2)}) scale(${t.k.toFixed(4)})`);
    svg.classList.toggle('gx-labels', t.k >= 1.35);
    drawViewRect();
    if (cb.onZoom) cb.onZoom(t.k);
  }
  function setT(next, user = true) {
    t = { k: clampScale(next.k), x: next.x, y: next.y };
    if (user) touched = true;
    schedule();
  }

  // ---- minimap ----
  function drawMinimap() {
    while (mmSvg.firstChild) mmSvg.removeChild(mmSvg.firstChild);
    mmSvg.appendChild(h('rect', { class: 'gx-mm-bg', width: MM.w, height: MM.h, rx: 4 }));
    if (!scene || !scene.bounds) return;
    const b = scene.bounds;
    const s = Math.min((MM.w - 8) / Math.max(b.w, 1), (MM.h - 8) / Math.max(b.h, 1));
    mmMap = { s, ox: (MM.w - b.w * s) / 2 - b.x * s, oy: (MM.h - b.h * s) / 2 - b.y * s };
    const g = h('g');
    for (const n of scene.nodes) {
      if (n.decorative || n.shape === 'cell-empty') continue;
      const focus = n.shape === 'focus' || n.shape === 'centre';
      g.appendChild(h('rect', { class: focus ? 'gx-mm-f' : 'gx-mm-n', x: (n.x * mmMap.s + mmMap.ox).toFixed(1), y: (n.y * mmMap.s + mmMap.oy).toFixed(1), width: Math.max(1.5, n.w * mmMap.s).toFixed(1), height: Math.max(1.5, n.h * mmMap.s).toFixed(1), rx: 1.5 }));
    }
    mmSvg.appendChild(g);
    mmView = h('rect', { class: 'gx-mm-v', rx: 4 });
    mmSvg.appendChild(mmView);
    drawViewRect();
  }
  function drawViewRect() {
    if (!mmView || !mmMap || !size.w) return;
    const v = viewRect(t, size.w, size.h);
    const x = Math.max(1, v.x * mmMap.s + mmMap.ox); const y = Math.max(1, v.y * mmMap.s + mmMap.oy);
    const x2 = Math.min(MM.w - 1, (v.x + v.w) * mmMap.s + mmMap.ox); const y2 = Math.min(MM.h - 1, (v.y + v.h) * mmMap.s + mmMap.oy);
    mmView.setAttribute('x', x.toFixed(1)); mmView.setAttribute('y', y.toFixed(1));
    mmView.setAttribute('width', Math.max(4, x2 - x).toFixed(1)); mmView.setAttribute('height', Math.max(4, y2 - y).toFixed(1));
  }
  function mmPoint(e) {
    const r = mmSvg.getBoundingClientRect();
    const px = ((e.clientX - r.left) / r.width) * MM.w; const py = ((e.clientY - r.top) / r.height) * MM.h;
    return mmMap ? { x: (px - mmMap.ox) / mmMap.s, y: (py - mmMap.oy) / mmMap.s } : null;
  }
  let mmDrag = false;
  mmSvg.addEventListener('pointerdown', (e) => {
    mmDrag = true; mmSvg.setPointerCapture(e.pointerId);
    const p = mmPoint(e); if (p) { measure(); setT(centerOn(t, p.x, p.y, size.w, size.h)); }
  });
  mmSvg.addEventListener('pointermove', (e) => { if (!mmDrag) return; const p = mmPoint(e); if (p) setT(centerOn(t, p.x, p.y, size.w, size.h)); });
  mmSvg.addEventListener('pointerup', (e) => { mmDrag = false; try { mmSvg.releasePointerCapture(e.pointerId); } catch { /* not captured */ } });

  // ---- scene ----
  function setScene(next, { keepView = false } = {}) {
    scene = next;
    if (rendered) rendered.world.remove();
    rendered = renderScene(next);
    svg.appendChild(rendered.world);
    rovingKey = null;
    pickRoving();
    measure();
    if (!keepView) { pendingFit = true; touched = false; }
    if (pendingFit && size.w > 0) { fit(false); pendingFit = false; } else apply();
    drawMinimap();
    paintSelection();
  }

  function fit(user = true) {
    measure();
    if (!scene || !scene.bounds) return;
    const narrow = size.w < 600;
    setT(fitTransform(scene.bounds, size.w, size.h, narrow ? { ...PAD, top: 24, bottom: 24 } : PAD, 1), user);
  }
  function zoomBy(f) { measure(); setT(zoomAt(t, f, size.w / 2, size.h / 2)); }

  // ---- selection and roving focus ----
  function paintSelection() {
    if (!rendered) return;
    for (const [, el] of rendered.nodeEls) {
      const n = el.__node;
      const on = !!selId && !n.noSelect && !n.decorative && n.id === selId;
      el.classList.toggle('is-sel', on);
      if (on) el.setAttribute('aria-current', 'true'); else el.removeAttribute('aria-current');
    }
    for (const [id, el] of rendered.edgeEls) el.classList.toggle('is-sel', !!selEdge && id === selEdge);
  }
  function select(id, edgeId = '') { selId = id || ''; selEdge = edgeId || ''; paintSelection(); pickRoving(); }

  function focusables() { return rendered ? [...rendered.nodeEls.values()].filter((e) => !e.__node.decorative).map((e) => e.__node) : []; }
  function pickRoving(preferKey) {
    if (!rendered) return;
    const list = focusables();
    if (!list.length) return;
    const want = preferKey || rovingKey;
    let node = list.find((n) => n.key === want);
    if (!node && selId) node = list.find((n) => n.id === selId && !n.noSelect);
    if (!node) node = readingOrder(list)[0];
    for (const [k, el] of rendered.nodeEls) if (!el.__node.decorative) el.setAttribute('tabindex', k === node.key ? '0' : '-1');
    rovingKey = node.key;
  }
  function focusKey(key) {
    if (!rendered) return;
    const el = rendered.nodeEls.get(key);
    if (!el) return;
    pickRoving(key);
    el.focus({ preventScroll: true });
    ensureVisible(el.__node);
  }
  function ensureVisible(n) {
    measure();
    const v = viewRect(t, size.w, size.h);
    const m = 40 / t.k;
    if (n.x >= v.x + m && n.y >= v.y + m && n.x + n.w <= v.x + v.w - m && n.y + n.h <= v.y + v.h - m) return;
    setT(centerOn(t, n.x + n.w / 2, n.y + n.h / 2, size.w, size.h));
  }

  // ---- pointer ----
  let drag = null;
  svg.addEventListener('pointerdown', (e) => {
    if (e.button !== 0 || e.pointerType === 'touch' && !e.isPrimary) return;
    drag = { id: e.pointerId, x: e.clientX, y: e.clientY, tx: t.x, ty: t.y, moved: false };
  });
  svg.addEventListener('pointermove', (e) => {
    if (!drag || e.pointerId !== drag.id) return;
    const dx = e.clientX - drag.x; const dy = e.clientY - drag.y;
    if (!drag.moved) {
      if (Math.hypot(dx, dy) < 4) return;
      drag.moved = true; svg.classList.add('is-panning');
      try { svg.setPointerCapture(e.pointerId); } catch { /* the pointer is gone */ }
    }
    setT({ k: t.k, x: drag.tx + dx, y: drag.ty + dy });
  });
  const endDrag = (e) => {
    if (!drag || e.pointerId !== drag.id) return;
    if (drag.moved) { suppressClick = true; setTimeout(() => { suppressClick = false; }, 0); }
    svg.classList.remove('is-panning');
    try { svg.releasePointerCapture(e.pointerId); } catch { /* not captured */ }
    drag = null;
  };
  svg.addEventListener('pointerup', endDrag);
  svg.addEventListener('pointercancel', endDrag);

  svg.addEventListener('wheel', (e) => {
    e.preventDefault();
    measure();
    const r = svg.getBoundingClientRect();
    const unit = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? 400 : 1;
    const f = Math.exp(-e.deltaY * unit * (e.ctrlKey ? 0.01 : 0.0016));
    setT(zoomAt(t, f, e.clientX - r.left, e.clientY - r.top));
  }, { passive: false });

  const nodeOf = (el) => { const g = el.closest && el.closest('.gx-node'); return g && g.__node ? g : null; };
  svg.addEventListener('click', (e) => {
    if (suppressClick) return;
    const g = nodeOf(e.target);
    if (g) {
      const n = g.__node;
      if (n.decorative) return;
      if (n.noSelect) { cb.onOpen(n); return; }
      cb.onSelect(n);
      return;
    }
    const eg = e.target.closest && e.target.closest('.gx-edge-g');
    if (eg && eg.__edge) { cb.onEdge(eg.__edge); return; }
    cb.onClear();
  });
  svg.addEventListener('dblclick', (e) => {
    const g = nodeOf(e.target);
    if (!g) return;
    const n = g.__node;
    if (n.noSelect || n.decorative || !n.open) return;
    e.preventDefault();
    cb.onOpen(n);
  });

  // ---- keyboard on a box ----
  svg.addEventListener('focusin', (e) => {
    const g = nodeOf(e.target);
    if (g) { pickRoving(g.__node.key); }
  });
  svg.addEventListener('keydown', (e) => {
    const g = nodeOf(e.target);
    if (!g || e.altKey || e.ctrlKey || e.metaKey) return;
    const n = g.__node;
    const dirs = { ArrowLeft: 'left', ArrowRight: 'right', ArrowUp: 'up', ArrowDown: 'down' };
    if (dirs[e.key]) {
      // neighbour() matches on `id`; here the unique handle of a box is its key (two boxes can show the same function)
      const next = neighbour(focusables().map((x) => ({ x: x.x, y: x.y, w: x.w, h: x.h, id: x.key })), n.key, dirs[e.key]);
      if (next) { e.preventDefault(); focusKey(next.id); }
      return;
    }
    if (e.key === 'Home' || e.key === 'End') {
      const order = readingOrder(focusables());
      const to = e.key === 'Home' ? order[0] : order[order.length - 1];
      if (to) { e.preventDefault(); focusKey(to.key); }
      return;
    }
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      if (e.shiftKey && n.open && !n.noSelect) cb.onOpen(n);
      else if (n.noSelect) cb.onOpen(n);
      else cb.onSelect(n);
    }
  });

  const ro = typeof ResizeObserver === 'function' ? new ResizeObserver(() => {
    measure();
    if (pendingFit && size.w > 0 && scene) { fit(false); pendingFit = false; return; }
    if (!touched && scene && size.w > 0) fit(false);
    else drawViewRect();
  }) : null;
  if (ro) ro.observe(svg);

  return {
    svg, minimap: mmSvg,
    setScene, select, fit: () => fit(true), zoomIn: () => zoomBy(1.25), zoomOut: () => zoomBy(1 / 1.25),
    zoom: () => t.k, transform: () => ({ ...t }), setTransform: (n) => setT(n),
    focusKey, focusSelected() { const n = focusables().find((x) => x.id === selId && !x.noSelect) || focusables()[0]; if (n) focusKey(n.key); },
    nodes: () => focusables(),
    scene: () => scene, rendered: () => rendered,
    canZoomIn: () => t.k < MAX_SCALE - 0.001, canZoomOut: () => t.k > MIN_SCALE + 0.001,
    destroy() { if (ro) ro.disconnect(); if (raf) cancelAnimationFrame(raf); },
    boundsOfScene: () => (scene ? boundsOf(scene.nodes) : null),
    ns: SVG_NS,
  };
}
