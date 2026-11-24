// Export the graph as SVG or PNG, entirely in the browser. Nothing is sent anywhere.
// The exported SVG carries its own styles: the rules of graph.css with every var(--token) replaced by the value it has now.
import { markerDefs } from './render.js';

const XMLNS = 'http://www.w3.org/2000/svg';
const PAD = 32;

const DRAW = /\.gx-(card|halo|name|sub|kd|more|dot|hit|centre|cell|tile|riskbar|edge|pill|hdr|axis|hint|ring|mk|export|labels|node|nodes|edges|decor|world)|\.t-(exact|high|medium|low)|\.r-(low|medium|high|unknown)/;

/** The .gx-* rules of the loaded stylesheets, with tokens resolved, as one string. */
export function exportCss(doc = document) {
  const root = getComputedStyle(doc.documentElement);
  const resolve = (text) => text.replace(/var\((--[\w-]+)(?:\s*,\s*([^)]+))?\)/g, (m, name, fallback) => {
    const v = root.getPropertyValue(name).trim();
    return v || (fallback ? fallback.trim() : m);
  });
  const out = [];
  const walk = (rules) => {
    for (const rule of Array.from(rules)) {
      if (rule.cssRules && !rule.selectorText) { walk(rule.cssRules); continue; }
      if (!rule.selectorText) continue;
      if (!DRAW.test(rule.selectorText)) continue; // only the picture's rules: the toolbar, panels and inspector are not part of it
      out.push(resolve(rule.cssText));
    }
  };
  for (const sheet of Array.from(doc.styleSheets)) {
    let rules;
    try { rules = sheet.cssRules; } catch { continue; }
    walk(rules);
  }
  const font = `${resolve('var(--font)')}`;
  const mono = `${resolve('var(--mono)')}`;
  return `svg { font-family: ${font}; } .gx-name, .gx-name-focus, .gx-name-folder, .gx-name-hop, .gx-dot-l, .gx-sub2 { font-family: ${mono}; }\n` + out.join('\n');
}

/**
 * A standalone SVG document of the whole scene (not only the part on screen).
 * @param {{bounds: {x:number,y:number,w:number,h:number}}} scene
 * @param {SVGGElement} world the rendered world group
 * @returns {{markup: string, width: number, height: number}}
 */
export function serializeScene(scene, world, { title = 'GraphLume graph' } = {}) {
  const b = scene.bounds || { x: 0, y: 0, w: 400, h: 300 };
  const width = Math.ceil(b.w + PAD * 2); const height = Math.ceil(b.h + PAD * 2);
  const svg = document.createElementNS(XMLNS, 'svg');
  svg.setAttribute('xmlns', XMLNS);
  svg.setAttribute('width', String(width)); svg.setAttribute('height', String(height));
  svg.setAttribute('viewBox', `0 0 ${width} ${height}`);
  svg.setAttribute('class', 'gx-svg gx-labels gx-export');
  const t = document.createElementNS(XMLNS, 'title'); t.textContent = title; svg.appendChild(t);
  const style = document.createElementNS(XMLNS, 'style'); style.textContent = exportCss(); svg.appendChild(style);
  const bg = document.createElementNS(XMLNS, 'rect');
  bg.setAttribute('width', String(width)); bg.setAttribute('height', String(height)); bg.setAttribute('class', 'gx-export-bg');
  svg.appendChild(bg);
  svg.appendChild(markerDefs());
  const g = world.cloneNode(true);
  g.setAttribute('transform', `translate(${PAD - b.x} ${PAD - b.y})`);
  for (const el of Array.from(g.querySelectorAll('.gx-hit, .gx-edge-hit'))) el.remove();
  for (const el of Array.from(g.querySelectorAll('[tabindex]'))) el.removeAttribute('tabindex');
  svg.appendChild(g);
  return { markup: new XMLSerializer().serializeToString(svg), width, height };
}

/** The picture as PNG, at 2x. Resolves a Blob. */
export function svgToPng(markup, width, height, scale = 2) {
  return new Promise((resolve, reject) => {
    const img = new Image();
    img.onload = () => {
      const c = document.createElement('canvas');
      c.width = Math.round(width * scale); c.height = Math.round(height * scale);
      const ctx = c.getContext('2d');
      ctx.scale(scale, scale);
      ctx.drawImage(img, 0, 0, width, height);
      c.toBlob((blob) => (blob ? resolve(blob) : reject(new Error('The picture could not be made.'))), 'image/png');
    };
    img.onerror = () => reject(new Error('The picture could not be made.'));
    img.src = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(markup);
  });
}

/** Save a blob or text as a file through a temporary link. */
export function download(name, data, type) {
  const blob = data instanceof Blob ? data : new Blob([data], { type });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url; a.download = name; a.hidden = true;
  document.body.appendChild(a); a.click(); a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 2000);
}

/** Copy text to the clipboard; false when the browser refuses. */
export async function copyText(text) {
  try { await navigator.clipboard.writeText(text); return true; } catch { return false; }
}
/** Copy a PNG blob to the clipboard; false when the browser has no image clipboard. */
export async function copyImage(blob) {
  try {
    if (typeof ClipboardItem === 'undefined') return false;
    await navigator.clipboard.write([new ClipboardItem({ 'image/png': blob })]);
    return true;
  } catch { return false; }
}

/** A file name for the current view: graph-functions-PaymentService.Capture.svg */
export function fileName(parts, ext) {
  const safe = parts.filter(Boolean).join('-').replace(/[^\w.-]+/g, '_').slice(0, 80) || 'graph';
  return `graph-${safe}.${ext}`;
}
