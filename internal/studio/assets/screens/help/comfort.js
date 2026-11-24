// Comfort settings: reduce motion, high contrast, larger text. Stored in localStorage and applied as classes on <html>
// (reduce-motion, high-contrast, large-text; their rules are in comfort.css). Importing this file applies the saved choices,
// so they hold on every screen and after a reload. Storage can be blocked: every access is guarded and the page still works.
import { loadCss } from '../../core/css.js';

const KEY = 'studio.comfort';

/** The three settings: id, the visible label (also the toggle's name), the class on <html>. */
export const COMFORT = [
  { id: 'motion', label: 'Reduce motion', cls: 'reduce-motion' },
  { id: 'contrast', label: 'High contrast', cls: 'high-contrast' },
  { id: 'text', label: 'Larger text', cls: 'large-text' },
];

/** @returns {{motion: boolean, contrast: boolean, text: boolean}} */
export function readComfort() {
  const out = { motion: false, contrast: false, text: false };
  try {
    const raw = JSON.parse(localStorage.getItem(KEY) || '{}');
    for (const k of Object.keys(out)) out[k] = raw[k] === true;
  } catch { /* storage unavailable or not JSON: defaults */ }
  return out;
}

/** Put the classes on <html> to match `prefs` (defaults to the saved ones). */
export function applyComfort(prefs = readComfort()) {
  const root = document.documentElement;
  for (const c of COMFORT) root.classList.toggle(c.cls, !!prefs[c.id]);
}

/** Save one setting and apply it. Returns the new settings. */
export function setComfort(id, on) {
  const prefs = { ...readComfort(), [id]: !!on };
  try { localStorage.setItem(KEY, JSON.stringify(prefs)); } catch { /* storage unavailable: it still applies for this visit */ }
  applyComfort(prefs);
  return prefs;
}

loadCss(new URL('./comfort.css', import.meta.url));
applyComfort();
