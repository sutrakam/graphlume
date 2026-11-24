# Studio build contract

Studio is the new GraphLume web application. It replaces the old portal (`internal/portal/`) in one cutover. Until then it is developed here and reached through a hidden command, `graphlume studio`. **Nothing in this package imports, copies or links to `internal/portal/`.** Read these first:

- Specification: `docs/design/studio-mock/` (markup and copy are the spec; `studio.css` has the tokens).
- Plan: `docs/internal/studio-ui-implementation-plan.md`. Backend needs: `docs/internal/studio-backend-plan.md`.
- Every click to build: `docs/internal/studio-click-inventory.csv`.

## Hard rules

1. **No build step.** Plain ES modules, JSDoc types, no dependencies, no bundler, no framework, no `eval`.
2. **CSP.** The page is served with `default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self' data:; connect-src 'self'`. So: no inline `<script>`, no `style="…"` in markup, no `<style>` blocks, no external fonts or images. Styles live in `.css` files. A value that must be computed (a bar width, a graph position) is set from script through the DOM (`el.style.setProperty(...)` or the SVG attribute), which the policy allows.
3. **No `innerHTML` with data.** Build DOM with `h()` and `textContent`. Text from the index is untrusted.
4. **Tokens only.** Every colour, radius, font size and shadow comes from a CSS custom property in `tokens.css`. Spacing is 0, 4, 8, 12, 16, 24 or 32 px and nothing else (a 1 px border excepted). Page padding 24, gap between blocks 16, card padding 16, card header 48, list row 48 (dense 40), table cell 8/16, button 32 (small 28), tab 40.
5. **The mock is the spec.** Same layout, same copy, same states. Where the mock is silent, use section 8 of the plan.
6. **Every number comes from a tool call.** Use `ask(tool, args)` from `core/api.js`. No data routes of our own. Never invent data. A figure the server cannot supply shows the "Not available on this server" state.
7. **Writes are off.** Anything that writes (re-index, apply edits, connect agent, save view, config) is hidden unless capabilities report writes enabled, and in this milestone those controls render but are inert behind that flag.
8. **Accessible by construction.** Real `<button>`, `<a href>`, `<input>` with labels, `<table>` for tables, landmarks, visible focus, accessible names on icon-only controls, `aria-selected`, `aria-pressed`, `aria-current`. Every control must be findable by role and name, because the tests find them that way.
9. **Routes** are hash routes; lens, tab, focus and selection live in the URL query so Back and Forward reproduce a view exactly.
10. **Git.** Do not commit. Touch only the paths your task names. Do not edit `internal/portal/`, `docs/internal/*` or `docs/design/*`.

## Layout

```
internal/studio/
  studio.go  guard.go          Go: handler, headers, capabilities
  assets/
    index.html                 one shell; links tokens.css, base.css, app.js
    app.js                     boot, routes table, capability probe
    tokens.css  base.css       tokens; reset, typography, layout primitives
    fonts/                     Inter, JetBrains Mono (woff2, SIL OFL)
    core/                      h.js  router.js  api.js  format.js  a11y.js  icons.js
    components/                one .js and one .css per component, plus API.md
    screens/<name>/            one folder per screen: index.js, <name>.css, parse.js
  testdata/                    synthetic fixture workspace (public)
tests/studio/                  Playwright specs, spacing audit, baselines
```

## Routes (from the plan, section 7)

`#/` overview · `#/graph` · `#/folders` · `#/symbol/<name>` · `#/data` · `#/tour/<id>/<n>` · `#/health` · `#/pack` · `#/refactor/<kind>` · `#/prs/<id>` · `#/rules/<id>` · `#/services` · `#/deps/<tab>` · `#/people` · `#/agents` · `#/admin/<tab>` · `#/setup/<step>` · `#/settings/<tab>` · `#/help`. Search and commands is an overlay on ⌘K or `/`.

## Data

`POST /api/v1/tools/<name>` with a JSON object returns `{ tool, text, result?, is_error }`. Use `result` when present; otherwise parse `text`. Keep parsers in the screen's `parse.js` with unit tests. If a tool is not registered the API answers 404; the screen shows the "Not available" state.
