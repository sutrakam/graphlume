// Squarified treemap layout (Bruls, Huizing, van Wijk). Pure: items in, rectangles out, so it is unit tested.
// The screen sets each rectangle through custom properties (--x --y --w --h as percentages); no markup is built here.

/**
 * @param {{key: string, value: number}[]} items values must be positive; others are left out of the result
 * @param {number} [width] aspect of the area to fill (only the ratio matters)
 * @param {number} [height]
 * @returns {{key: string, x: number, y: number, w: number, h: number}[]} fractions of the whole area (0..1), largest first
 */
export function squarify(items, width = 1, height = 1) {
  const list = items.filter((i) => i && i.value > 0).sort((a, b) => b.value - a.value || String(a.key).localeCompare(String(b.key)));
  const total = list.reduce((s, i) => s + i.value, 0);
  const out = [];
  if (!total || width <= 0 || height <= 0) return out;
  // work in real units so the aspect ratios are right, then divide back to fractions
  const scale = (width * height) / total;
  const nodes = list.map((i) => ({ key: i.key, area: i.value * scale }));
  let x = 0; let y = 0; let w = width; let h = height;

  const worst = (row, side) => {
    const sum = row.reduce((s, n) => s + n.area, 0);
    const max = Math.max(...row.map((n) => n.area));
    const min = Math.min(...row.map((n) => n.area));
    return Math.max((side * side * max) / (sum * sum), (sum * sum) / (side * side * min));
  };
  const place = (row) => {
    const sum = row.reduce((s, n) => s + n.area, 0);
    if (w >= h) { // lay the row as a column on the left
      const colW = sum / h;
      let cy = y;
      for (const n of row) { const nh = n.area / colW; out.push({ key: n.key, x: x / width, y: cy / height, w: colW / width, h: nh / height }); cy += nh; }
      x += colW; w -= colW;
    } else { // lay the row along the top
      const rowH = sum / w;
      let cx = x;
      for (const n of row) { const nw = n.area / rowH; out.push({ key: n.key, x: cx / width, y: y / height, w: nw / width, h: rowH / height }); cx += nw; }
      y += rowH; h -= rowH;
    }
  };

  let row = [];
  for (const n of nodes) {
    const side = Math.min(w, h);
    if (!row.length || worst([...row, n], side) <= worst(row, side)) row.push(n);
    else { place(row); row = [n]; }
  }
  if (row.length) place(row);
  return out;
}
