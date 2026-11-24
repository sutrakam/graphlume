// Layout of the Graph canvas, computed from real data. Pure geometry: no DOM, unit tested.
//   columns  Functions: callers left, the focus in the middle, callees right
//   layered  Folders: callers left to callees right, ordered to reduce crossings
//   rings    Impact: rings of equal distance around the focus
//   grid     Matrix: rows call columns
//   treemap  Risk: area is size
//   chains   Trace: one lane per route
// Nothing here draws more than MAX_NODES boxes: callers aggregate into "+N more" nodes with expansion (see capList).

export const MAX_NODES = 300;

/** Show the first `shown` of `items` and say how many are left. */
export function capList(items, shown) {
  const n = Math.max(0, Math.min(items.length, shown));
  return { visible: items.slice(0, n), hidden: items.length - n };
}

// ---- viewport maths -----------------------------------------------------------------------------

/** { x, y, w, h } around a set of rectangles; null for none. */
export function boundsOf(rects) {
  if (!rects.length) return null;
  let x0 = Infinity; let y0 = Infinity; let x1 = -Infinity; let y1 = -Infinity;
  for (const r of rects) {
    x0 = Math.min(x0, r.x); y0 = Math.min(y0, r.y);
    x1 = Math.max(x1, r.x + (r.w || 0)); y1 = Math.max(y1, r.y + (r.h || 0));
  }
  return { x: x0, y: y0, w: x1 - x0, h: y1 - y0 };
}

export const MIN_SCALE = 0.15;
export const MAX_SCALE = 3;
export const clampScale = (k) => Math.max(MIN_SCALE, Math.min(MAX_SCALE, k));

/** A transform { k, x, y } that fits `b` inside a viewport, leaving `pad` {top,right,bottom,left}; never zooms in past `maxK`. */
export function fitTransform(b, vw, vh, pad = {}, maxK = 1) {
  const p = { top: 24, right: 24, bottom: 24, left: 24, ...pad };
  if (!b || !(vw > 0) || !(vh > 0)) return { k: 1, x: 0, y: 0 };
  const aw = Math.max(40, vw - p.left - p.right);
  const ah = Math.max(40, vh - p.top - p.bottom);
  const k = clampScale(Math.min(aw / Math.max(b.w, 1), ah / Math.max(b.h, 1), maxK));
  return { k, x: p.left + (aw - b.w * k) / 2 - b.x * k, y: p.top + (ah - b.h * k) / 2 - b.y * k };
}

/** Zoom by `factor` keeping the screen point (px, py) fixed. */
export function zoomAt(t, factor, px, py) {
  const k = clampScale(t.k * factor);
  const f = k / t.k;
  return { k, x: px - (px - t.x) * f, y: py - (py - t.y) * f };
}

/** The world rectangle a viewport of vw x vh currently shows. */
export function viewRect(t, vw, vh) { return { x: -t.x / t.k, y: -t.y / t.k, w: vw / t.k, h: vh / t.k }; }

/** A transform that puts the world point (wx, wy) at the middle of the viewport. */
export function centerOn(t, wx, wy, vw, vh) { return { k: t.k, x: vw / 2 - wx * t.k, y: vh / 2 - wy * t.k }; }

// ---- edges --------------------------------------------------------------------------------------

/**
 * A curve from box a to box b ({x,y,w,h}). Left to right when b is to the right of a, right to left when to the left,
 * top to bottom otherwise. Returns the path and the point for a label at its middle.
 */
export function edgeBetween(a, b) {
  const ax = a.x + a.w / 2; const ay = a.y + a.h / 2; const bx = b.x + b.w / 2; const by = b.y + b.h / 2;
  if (b.x >= a.x + a.w - 1) {
    const x1 = a.x + a.w; const x2 = b.x; const dx = Math.max(30, (x2 - x1) / 2);
    return { d: `M${r(x1)} ${r(ay)} C${r(x1 + dx)} ${r(ay)} ${r(x2 - dx)} ${r(by)} ${r(x2)} ${r(by)}`, mx: (x1 + x2) / 2, my: (ay + by) / 2 };
  }
  const lower = b.y >= a.y + a.h + 8; const higher = b.y + b.h <= a.y - 8;
  if (b.x + b.w <= a.x + 1 && !lower && !higher) {
    const x1 = a.x; const x2 = b.x + b.w; const dx = Math.max(30, (x1 - x2) / 2);
    return { d: `M${r(x1)} ${r(ay)} C${r(x1 - dx)} ${r(ay)} ${r(x2 + dx)} ${r(by)} ${r(x2)} ${r(by)}`, mx: (x1 + x2) / 2, my: (ay + by) / 2 };
  }
  const down = by >= ay;
  const y1 = down ? a.y + a.h : a.y; const y2 = down ? b.y : b.y + b.h; const dy = Math.max(24, Math.abs(y2 - y1) / 2);
  const sy = down ? 1 : -1;
  return { d: `M${r(ax)} ${r(y1)} C${r(ax)} ${r(y1 + sy * dy)} ${r(bx)} ${r(y2 - sy * dy)} ${r(bx)} ${r(y2)}`, mx: (ax + bx) / 2, my: (y1 + y2) / 2 };
}
function r(n) { return Math.round(n * 10) / 10; }

/** Stroke width for a link of `calls` calls among links up to `maxCalls`: 1.5 to 8 px, on a log scale so one huge link does not flatten the rest. */
export function lineWidth(calls, maxCalls) {
  if (!(calls > 0)) return 1.5;
  const t = Math.log(1 + calls) / Math.log(1 + Math.max(maxCalls, calls, 1));
  return Math.round((1.5 + t * 6.5) * 10) / 10;
}

// ---- Functions: columns ------------------------------------------------------------------------

export const BOX = { w: 220, h: 44 };
export const FOCUS = { w: 232, h: 64 };

/**
 * Callers in a column on the left, callees in a column on the right, the focus between them.
 * `left` and `right` are arrays of anything; each comes back with x, y, w, h.
 */
export function columnsLayout(left, right, { pitch = 64, gap = 112, box = BOX, focus = FOCUS } = {}) {
  const rows = Math.max(left.length, right.length, 1);
  const height = rows * pitch;
  const place = (list, x) => {
    const top = (height - list.length * pitch) / 2;
    return list.map((it, i) => ({ ...it, x, y: top + i * pitch + (pitch - box.h) / 2, w: box.w, h: it.h || box.h }));
  };
  const fx = box.w + gap;
  const rx = fx + focus.w + gap;
  const f = { x: fx, y: (height - focus.h) / 2, w: focus.w, h: focus.h };
  return {
    left: place(left, 0), right: place(right, rx), focus: f,
    bounds: { x: 0, y: -24, w: rx + box.w, h: height + 24 },
    headers: { left: { x: 0, y: (left.length ? (height - left.length * pitch) / 2 + (pitch - box.h) / 2 : height / 2 - 24) - 18 }, right: { x: rx, y: (right.length ? (height - right.length * pitch) / 2 + (pitch - box.h) / 2 : height / 2 - 24) - 18 } },
  };
}

// ---- Folders: layered --------------------------------------------------------------------------

/**
 * Layered layout for a directed graph with weights.
 * nodes [{id, w, h}], edges [{from, to, weight}] -> { positions: Map(id -> {x,y,w,h,layer}), lone: id[], bounds }
 * Sources are on the left. Cycles are broken by ignoring the edges that close them (they are still drawn by the caller).
 * Nodes with no link in `edges` are placed in a grid below, so they never sit among the linked ones.
 */
export function layeredLayout(nodes, edges, { gapX = 120, gapY = 28, loneColumns = 4, bandGap = 72, target = { w: 772, h: 600 } } = {}) {
  const ids = nodes.map((n) => n.id);
  const byId = new Map(nodes.map((n) => [n.id, n]));
  const out = new Map(ids.map((i) => [i, new Set()]));
  const inn = new Map(ids.map((i) => [i, new Set()]));
  const linked = new Set();
  const weight = new Map();
  for (const e of edges) {
    if (e.from === e.to || !byId.has(e.from) || !byId.has(e.to)) continue;
    linked.add(e.from); linked.add(e.to);
    weight.set(e.from + '\u0000' + e.to, (weight.get(e.from + '\u0000' + e.to) || 0) + (e.weight || 1));
  }
  // order sources so the heaviest callers come first, then break cycles with a depth-first search
  const outW = new Map(ids.map((i) => [i, 0]));
  const inW = new Map(ids.map((i) => [i, 0]));
  for (const [k, w] of weight) { const [a, b] = k.split('\u0000'); outW.set(a, outW.get(a) + w); inW.set(b, inW.get(b) + w); }
  const linkedIds = ids.filter((i) => linked.has(i)).sort((a, b) => (outW.get(b) - inW.get(b)) - (outW.get(a) - inW.get(a)) || String(a).localeCompare(String(b)));
  const adj = new Map(linkedIds.map((i) => [i, []]));
  for (const k of weight.keys()) { const [a, b] = k.split('\u0000'); adj.get(a).push(b); }
  for (const list of adj.values()) list.sort((a, b) => linkedIds.indexOf(a) - linkedIds.indexOf(b));
  const state = new Map();
  for (const root of linkedIds) {
    if (state.has(root)) continue;
    const stack = [[root, 0]];
    state.set(root, 1);
    while (stack.length) {
      const top = stack[stack.length - 1];
      const [v, i] = top;
      const nbrs = adj.get(v);
      if (i >= nbrs.length) { state.set(v, 2); stack.pop(); continue; }
      top[1] += 1;
      const w = nbrs[i];
      const s = state.get(w);
      if (s === 1) continue; // back edge: closes a cycle
      out.get(v).add(w); inn.get(w).add(v);
      if (!s) { state.set(w, 1); stack.push([w, 0]); }
    }
  }
  // longest-path layers over the acyclic edges
  const layer = new Map();
  const indeg = new Map(linkedIds.map((i) => [i, inn.get(i).size]));
  const queue = linkedIds.filter((i) => indeg.get(i) === 0);
  queue.forEach((i) => layer.set(i, 0));
  for (let q = 0; q < queue.length; q++) {
    const v = queue[q];
    for (const w of out.get(v)) {
      layer.set(w, Math.max(layer.get(w) || 0, layer.get(v) + 1));
      indeg.set(w, indeg.get(w) - 1);
      if (indeg.get(w) === 0) queue.push(w);
    }
  }
  const nLayers = linkedIds.length ? Math.max(...linkedIds.map((i) => layer.get(i) || 0)) + 1 : 0;
  const cols = Array.from({ length: nLayers }, () => []);
  linkedIds.forEach((i) => cols[layer.get(i) || 0].push(i));
  // barycentre sweeps to reduce crossings
  const index = new Map();
  const reindex = () => cols.forEach((c) => c.forEach((id, k) => index.set(id, k)));
  reindex();
  const sweep = (from, to, step, nbr) => {
    // `to` is exclusive in either direction; with no linked boxes there are no layers and nothing to sweep
    for (let l = from; step > 0 ? l < to : l > to; l += step) {
      const col = cols[l];
      if (!col) continue;
      const score = new Map();
      for (const id of col) {
        const ns = [...nbr(id)].filter((n) => layer.get(n) === l - step);
        score.set(id, ns.length ? ns.reduce((s, n) => s + index.get(n), 0) / ns.length : index.get(id));
      }
      col.sort((a, b) => score.get(a) - score.get(b) || index.get(a) - index.get(b));
      col.forEach((id, k) => index.set(id, k));
    }
  };
  for (let it = 0; it < 4; it++) { sweep(1, nLayers, 1, (id) => inn.get(id)); sweep(nLayers - 2, -1, -1, (id) => out.get(id)); }
  const positions = new Map();
  const colHeights = cols.map((c) => c.reduce((sum, id) => sum + byId.get(id).h + gapY, -gapY));
  // A long chain of layers would run off to the right and shrink to nothing: wrap it into rows when that makes the picture
  // bigger on a canvas of about `target` size. Each candidate is scored by the zoom that would fit it.
  const widthOf = (from, to) => cols.slice(from, to).reduce((t, col) => t + Math.max(...col.map((id) => byId.get(id).w)) + gapX, -gapX);
  const fitScale = (nb) => {
    const per = Math.ceil(nLayers / nb);
    let w = 0; let hgt = -bandGap;
    for (let b = 0; b < nb; b++) {
      const from = b * per; const to = Math.min(nLayers, from + per);
      if (from >= to) continue;
      w = Math.max(w, widthOf(from, to));
      hgt += Math.max(0, ...colHeights.slice(from, to)) + bandGap;
    }
    return Math.min(target.w / Math.max(w, 1), target.h / Math.max(hgt, 1), 1);
  };
  // Wrapping costs readability (lines between rows cross), so it only happens when a single row would be too small to read:
  // then the fewest rows that bring the zoom up to a readable 0.6 (or the best there is).
  let bands = 1;
  if (nLayers > 4 && fitScale(1) < 0.6) {
    let best = fitScale(1);
    for (let nb = 2; nb <= Math.ceil(nLayers / 2); nb++) {
      const sc = fitScale(nb);
      if (sc > best * 1.1) { best = sc; bands = nb; }
      if (sc >= 0.6) break;
    }
  }
  const perBand = Math.max(1, Math.ceil(nLayers / bands));
  let bandTop = 0;
  for (let band = 0; band < bands; band++) {
    const from = band * perBand; const to = Math.min(nLayers, from + perBand);
    const tallest = Math.max(0, ...colHeights.slice(from, to));
    let x = 0;
    for (let l = from; l < to; l++) {
      const col = cols[l];
      const w = Math.max(...col.map((id) => byId.get(id).w));
      let y = bandTop + (tallest - colHeights[l]) / 2;
      for (const id of col) { const n = byId.get(id); positions.set(id, { x, y, w: n.w, h: n.h, layer: l, band }); y += n.h + gapY; }
      x += w + gapX;
    }
    bandTop += tallest + bandGap;
  }
  const lone = ids.filter((i) => !linked.has(i)).sort((a, b) => String(a).localeCompare(String(b)));
  const linkedBounds = boundsOf([...positions.values()]);
  const loneTop = linkedBounds ? linkedBounds.y + linkedBounds.h + 72 : 0;
  if (lone.length) {
    const cw = Math.max(...lone.map((id) => byId.get(id).w)) + gapX / 2;
    const rowsN = Math.ceil(lone.length / Math.max(1, loneColumns));
    const rowH = Math.max(...lone.map((id) => byId.get(id).h)) + gapY;
    lone.forEach((id, k) => {
      const n = byId.get(id);
      const row = k % rowsN; const col = Math.floor(k / rowsN);
      positions.set(id, { x: col * cw, y: loneTop + row * rowH, w: n.w, h: n.h, layer: -1 });
    });
  }
  return { positions, lone, loneTop: lone.length ? loneTop : null, bounds: boundsOf([...positions.values()]) };
}

// ---- Impact: rings ------------------------------------------------------------------------------

/**
 * Rings around (0, 0). `rings` is an array of arrays of items (inner first); returns the items with x, y (centres) and the ring radii.
 * A ring grows when its items would otherwise sit closer than `minGap` along the circle.
 */
export function ringsLayout(rings, { r0 = 96, dr = 76, minGap = 30, inner = 56 } = {}) {
  const radii = [];
  let prev = inner;
  const placed = rings.map((items, ring) => {
    const want = ring === 0 ? r0 : r0 + ring * dr;
    const need = (items.length * minGap) / (2 * Math.PI);
    const radius = Math.max(want, need, prev + 48);
    radii.push(radius);
    prev = radius;
    const n = items.length;
    const offset = ring * 0.55;
    return items.map((it, i) => {
      const a = (i * 2 * Math.PI) / Math.max(n, 1) + offset - Math.PI / 2;
      return { ...it, x: Math.cos(a) * radius, y: Math.sin(a) * radius, angle: a, ring };
    });
  });
  const R = radii.length ? radii[radii.length - 1] + 40 : 120;
  return { rings: placed, radii, bounds: { x: -R, y: -R, w: 2 * R, h: 2 * R } };
}

// ---- Matrix: grid -------------------------------------------------------------------------------

/**
 * Square matrix of `n` rows and columns. Returns the origin and size of every cell.
 * Row labels sit left of x0, column labels above y0.
 */
export function gridLayout(n, { cell = 56, gap = 4, labelW = 200, labelH = 112 } = {}) {
  const pitch = cell + gap;
  const cells = [];
  for (let r = 0; r < n; r++) for (let c = 0; c < n; c++) cells.push({ r, c, x: labelW + c * pitch, y: labelH + r * pitch, w: cell, h: cell });
  return { cells, pitch, x0: labelW, y0: labelH, bounds: { x: 0, y: 0, w: labelW + n * pitch, h: labelH + n * pitch } };
}

// ---- Risk: squarified treemap --------------------------------------------------------------------

/**
 * Squarified treemap (Bruls et al.). items [{id, value}] -> Map(id -> {x,y,w,h}) filling `rect`.
 * Items with no size still get a sliver (1% of the total) so that nothing disappears.
 */
export function treemap(items, rect, { gap = 4 } = {}) {
  const out = new Map();
  if (!items.length) return out;
  const total0 = items.reduce((s, i) => s + Math.max(0, i.value), 0) || items.length;
  const floor = total0 * 0.01;
  const list = items.map((i) => ({ id: i.id, v: Math.max(floor, i.value || 0) })).sort((a, b) => b.v - a.v);
  const total = list.reduce((s, i) => s + i.v, 0);
  const scale = (rect.w * rect.h) / total;
  const areas = list.map((i) => ({ id: i.id, a: i.v * scale }));
  let { x, y, w, h } = rect;
  let row = [];
  const worst = (rowAreas, side) => {
    const s = rowAreas.reduce((p, a) => p + a, 0);
    const mx = Math.max(...rowAreas); const mn = Math.min(...rowAreas);
    return Math.max((side * side * mx) / (s * s), (s * s) / (side * side * mn));
  };
  const flush = () => {
    if (!row.length) return;
    const s = row.reduce((p, a) => p + a.a, 0);
    if (w >= h) {
      const rw = s / h; let yy = y;
      for (const it of row) { const ih = it.a / rw; out.set(it.id, { x, y: yy, w: rw, h: ih }); yy += ih; }
      x += rw; w -= rw;
    } else {
      const rh = s / w; let xx = x;
      for (const it of row) { const iw = it.a / rh; out.set(it.id, { x: xx, y, w: iw, h: rh }); xx += iw; }
      y += rh; h -= rh;
    }
    row = [];
  };
  for (const it of areas) {
    const side = Math.min(w, h);
    if (row.length && worst([...row.map((r2) => r2.a), it.a], side) > worst(row.map((r2) => r2.a), side)) flush();
    row.push(it);
  }
  flush();
  // leave a gap between tiles by pulling every edge in by half of it
  for (const [id, t] of out) {
    const g = Math.min(gap / 2, t.w / 4, t.h / 4);
    out.set(id, { x: t.x + g, y: t.y + g, w: Math.max(1, t.w - 2 * g), h: Math.max(1, t.h - 2 * g) });
  }
  return out;
}

// ---- Trace: chains ------------------------------------------------------------------------------

/** One lane per route; hop i of a lane sits at column i. routes: arrays of node ids -> [{id, lane, step, x, y, w, h}] */
export function chainsLayout(routes, { w = 168, h = 68, gapX = 56, gapY = 72, top = 0 } = {}) {
  const nodes = [];
  routes.forEach((ids, lane) => {
    ids.forEach((id, step) => nodes.push({ id, lane, step, x: step * (w + gapX), y: top + lane * (h + gapY), w, h }));
  });
  return { nodes, bounds: boundsOf(nodes) };
}

// ---- keyboard: which box is next in a direction ---------------------------------------------------

/**
 * The nearest box in `dir` ('left'|'right'|'up'|'down') from `from`, or null. Boxes that are mostly in line with `from` win.
 * @param {{id: string, x: number, y: number, w: number, h: number}[]} boxes
 */
export function neighbour(boxes, fromId, dir) {
  const from = boxes.find((b) => b.id === fromId);
  if (!from) return boxes[0] || null;
  const cx = from.x + from.w / 2; const cy = from.y + from.h / 2;
  let best = null; let bestScore = Infinity;
  for (const b of boxes) {
    if (b.id === fromId) continue;
    const dx = b.x + b.w / 2 - cx; const dy = b.y + b.h / 2 - cy;
    const along = dir === 'right' ? dx : dir === 'left' ? -dx : dir === 'down' ? dy : -dy;
    if (along <= 0.5) continue;
    const across = dir === 'left' || dir === 'right' ? Math.abs(dy) : Math.abs(dx);
    const score = along + across * 2.5;
    if (score < bestScore) { bestScore = score; best = b; }
  }
  return best;
}

/** Reading order (top to bottom, then left to right) for Home/End and for a first tab stop. */
export function readingOrder(boxes) {
  return [...boxes].sort((a, b) => a.y - b.y || a.x - b.x);
}
