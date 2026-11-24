// loadCss(url): add a stylesheet <link> once. Screens call it with their own css file:
//   await loadCss(new URL('./graph.css', import.meta.url));
const loaded = new Map();

/** @param {string|URL} href @returns {Promise<void>} resolves when the sheet has loaded (or failed: never rejects) */
export function loadCss(href) {
  const url = String(href);
  if (loaded.has(url)) return loaded.get(url);
  const p = new Promise((resolve) => {
    const link = document.createElement('link');
    link.rel = 'stylesheet';
    link.href = url;
    link.addEventListener('load', () => resolve());
    link.addEventListener('error', () => resolve());
    document.head.appendChild(link);
  });
  loaded.set(url, p);
  return p;
}
