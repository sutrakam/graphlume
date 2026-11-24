# Studio front-end API

Everything here is plain ES modules, no build. Screens import from `../../components/index.js` and `../../core/*.js`.
Rules that bind every screen: no HTML-string injection, no inline style attributes, no style blocks, tokens only, spacing 0/4/8/12/16/24/32. A value that must be computed (a bar width, a graph position) goes through `el.style.setProperty('--w', '62%')` or an SVG attribute, never markup. See `internal/studio/README.md`.

Open `#/_gallery` to see every component below in every state.

## 1. The screen contract

A screen is `assets/screens/<name>/index.js` (+ `<name>.css`, `parse.js`). `app.js` already routes to it, lazily, so creating the file is all that is needed. Until the file exists the route shows "This screen is not built yet".

```js
import { h } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { Page, PageHead, Card, CardHeader, EmptyState, NotAvailable, ErrorState, SkeletonLines } from '../../components/index.js';

export const title = 'Graph';                       // optional: string or (ctx) => string. Default: the route's title.

/** @param {ScreenContext} ctx */
export default async function graph(ctx) {
  await loadCss(new URL('./graph.css', import.meta.url));
  const body = h('div', { class: 'c g16' }, SkeletonLines());
  const el = Page({}, PageHead({ title: 'Graph', sub: 'Dive in level by level.' }), body);   // render the h1 immediately
  load();                                                // then fill in; never await data before returning
  return { el, update, destroy };                        // or just return el
  async function load() { /* ctx.ask(...) then mount(body, ...) */ }
  function update(ctx2) { /* optional: only the query changed (tab, lens, selection): re-render without remounting */ }
  function destroy() { /* optional: remove listeners/timers */ }
}
```

Return value: a `Node`, or `{ el, update?, destroy?, title? }`.
`update(ctx)` is called instead of remounting when only the query changed; without it the screen is remounted on every query change.
Focus moves to the screen's `<h1>` after navigation to a different route (not on query-only changes), so render the `h1` synchronously (use `PageHead`).

### ScreenContext (`ctx`)

| field | meaning |
|---|---|
| `params` | path params, e.g. `{ name: 'PaymentService.Capture' }` for `#/symbol/PaymentService.Capture` (already decoded). Optional params may be absent |
| `query` | parsed query, strings, repeated keys become arrays: `{ lens: 'folders' }` |
| `path`, `route` | raw path, the route-table entry |
| `signal` | AbortSignal: fires when the person leaves this view (route or query change). `ctx.ask` uses it |
| `ask(tool, args, opts)` | `core/api.js` `ask` bound to `signal` |
| `caps`, `hasTool(name)`, `writes` | capabilities (see section 3). `writes` is true only if the server has writes on |
| `setQuery(partial, {replace})` | merge into the query on this path. `null`/`''` removes a key. Pushes history unless `replace: true` (use replace for typing) |
| `navigate(path, query, {replace})`, `href(path, query)` | go to / build a hash: `ctx.href('/symbol/' + encodeURIComponent(n))` or `ctx.href(['symbol', n])` |
| `setTitle(text)`, `setTrail([{label, href?}])` | refine the document title and breadcrumb once data is known |
| `announce(text)`, `toast(text, opts)` | screen-reader announcement; toast |

State that a person would share or return to (lens, tab, focus, selection) lives in the URL query via `ctx.setQuery`. Component-local state (open menu, hover) does not.

## 2. Core

- `core/h.js`: `h(tag, props?, ...kids)`. `props`: `class` (string | array | `{name: bool}`), `style` (**object only**, uses `setProperty`, custom properties allowed), `on: { click: fn }` or `onClick: fn`, `aria: { label: 'x', pressed: true }` (booleans become "true"/"false"), `data: { tab: 'a' }`, `attrs: {…}`, `ref: el => …`, `text`, `value`, any other attribute; `false`/`null`/`undefined` omit it; boolean attributes (`disabled`, `hidden`, `checked` …) are present when true. SVG tags (`svg`, `path`, `circle`, `rect`, `g` …) are created in the SVG namespace; `'svg:title'` forces it. Kids: nodes, strings, numbers, arrays; `null`/`false` skipped; strings are always text. `javascript:` and `data:` hrefs and HTML-string props throw. Also `cx(...)`, `frag(...)`, `mount(el, ...kids)` (replace children), `clear(el)`.
- `core/css.js`: `loadCss(url)` adds a stylesheet once; `await loadCss(new URL('./x.css', import.meta.url))`.
- `core/router.js`: `router.navigate(path, query, {replace})`, `router.setQuery(partial, {replace})`, `router.href(path, query)`, `router.back()/forward()`, `router.current()`. Pure helpers: `parseHash`, `formatHash`, `parseQuery`, `formatQuery`, `matchRoute`. Links are plain `<a href="#/graph?lens=impact">`.
- `core/api.js`:
  - `ask(tool, args, {signal, strict, retries, detached, fresh})` -> `{ tool, text, result, is_error }`. `POST /api/v1/tools/<tool>`. Cancelled automatically on route change; one retry on network failure. `detached: true` is for a call that must outlive the route (the boot facts of the shell, the project name): only an explicit `signal` can cancel it. A screen never needs it.
  - Speed is the core's job, not the screen's: identical calls in flight share one request, and an answer the server keeps (per index revision, see `internal/studio/cache.go`) is remembered and reused until the revision moves, so a screen just asks again on every visit and never keeps its own cache. `fresh: true` asks the tool again (a "Run again" control). When a person leaves, a call the server keeps runs on and fills the cache (no failed request); any other is aborted. Render each panel as its own answer arrives: never wait for all of them.
  - Errors: `ToolNotRegisteredError` (404) -> render `NotAvailable`; `NetworkError`, `ApiError` -> render `ErrorState({ error, onRetry })`; aborts -> ignore with `if (isAbort(err)) return;`. Each carries `.tool`, `.args`, `.status`.
  - `dataOf(answer)`: `result` if present, else the text parsed as JSON, else the text. Put field parsing in your screen's `parse.js` and unit-test it.
  - `capabilities()`, `hasTool(caps, name)`, `hasPhase(caps, 'structure'|'store'|'events'|'compare'|'identity')`, `writesEnabled(caps)`. `capabilities()` never rejects; a failed probe gives `{ ok: false, tools: [], writes: false, phases: {} }`.
- `core/format.js`: `number(12481)` -> `12,481`; `compact(12481)` -> `12.5k` (dense columns only, exact figure in `title`); `plural(n, 'caller')`; `percent(0.62)`; `relativeTime(date)` ("2 min ago", date after 24 h), `exactTime(date)` (for `title`); `breakPath(p)` / `pathNodes(p)` (path with `<wbr>` after separators); `fileLine(file, line)`.
- `core/a11y.js`: `announce(msg, {assertive})`, `focusHeading(root)`, `trapFocus(root)`, `rememberFocus()`, `uid(prefix)`, `rovingKeys(container, getItems, {orientation})`.
- `core/icons.js`: `icons.<name>(opts)` or `icon(name, opts)`; opts `{ size: 's'|'l', class, label }` (`label` makes it `role="img"`; otherwise decorative; a kebab-case name works too: `icon('arrow-right')`). Names: logo, collapse, folder, chevronsUpDown, search, overview, graph, routes, tour, pullRequest, refactor, pack, rules, services, dependencies, people, health, agents, settings, help, chevronDown, chevronLeft, chevronRight, refresh, bell, check, sparkle, alert, pencil, box, close, copy, arrowRight, plus, minus, fit, pin, download.
- `core/shell.js`: `getShell()`, `updateShell({ scope, index, user, counts, writes, unread })`, `setTrail(...)`, `subscribeShell(fn)`. The Overview screen should call `updateShell({ index: { state: 'live', symbols, when, rev } })` once it has real figures. Never invent values: until a tool answers, the shell says "Index status unknown".
- `core/search.js`: `parseSearch(data)`, `groupResults(items)` for the palette.

## 3. Capabilities and "Not available"

```js
if (!ctx.hasTool('busfactor')) return NotAvailable({ feature: 'Bus factor', enabledBy: 'Turns on when the server registers the busfactor tool.' });
try { const a = await ctx.ask('busfactor', { path }); … }
catch (err) { if (isAbort(err)) return; mount(body, err instanceof ToolNotRegisteredError ? NotAvailable({ enabledBy: '…' }) : ErrorState({ error: err, onRetry: load })); }
```
Writes: render a writing control only when `ctx.writes` is true (otherwise do not render it at all). In this milestone it is inert (no handler).

## 4. Components

All are functions `Component(props, ...kids)` returning a DOM node. All props are optional unless marked **required**.

### Button
`Button({ label, icon, iconOnly, variant, size, href, onClick, disabled, wide, type, pressed, ariaLabel, title, class, id }, ...kids)`
`variant`: `'default'|'primary'|'ghost'|'danger'`; `size`: `'md'` (32 px) or `'sm'` (28 px); `icon`: an icon name or node. `href` makes it an `<a class="btn">`. `iconOnly` needs `label` (becomes `aria-label`). `pressed` sets `aria-pressed`. `wide`: full width, 36 px.
`Button({ label: 'Re-index', icon: 'refresh', size: 'sm', onClick })`

### Chip
`Chip({ label, tone, icon, title, fit, class }, ...kids)`; `tone`: `default|acc|ok|warn|crit|line`. `Chip({ label: 'Healthy', tone: 'ok' })`

### ConfidenceBadge
`ConfidenceBadge({ grade })` where grade is `exact|high|medium|low` (case-insensitive; unknown reads as low). Each has its own colour, shape (filled dot, half, quarter, dashed ring) and word. Also exports `CONFIDENCE` (word and meaning per grade) and `gradeKey`. Always use it for a certainty: never colour alone.

### Kind
`Kind({ kind, label })`: `fn Go TS rt T db ev PR pk lib` get their colours; other text renders neutral. `Kind({ kind: 'fn' })`

### Avatar, AvatarStack
`Avatar({ name, initials, tone, size })` `tone` `a..e` (default derived from name), `size` `'md'|'lg'`; `name` is the accessible name. `AvatarStack({ people: [{ name, initials?, tone? }], max, label })`.

### Banner
`Banner({ tone, title, icon, actions, live, role, class }, ...body)`; `tone`: `warn` (default) `info|crit|ok`. Every banner is `role="status"`; a `crit` one is `role="alert"` only with `live: true`, for a banner that appears after the page has rendered (a failed save). A crit banner that is part of the loaded page must not interrupt a screen reader. `role: 'none'` makes it a plain region. `Banner({ tone: 'crit', title: 'The index is 3 hours old.' }, ' Answers may be missing recent changes.')`

### Meter
`Meter({ value, max, tone, size, label, progress, segments })` **label required** (accessible name). `size` `'md'` (6 px) or `'lg'` (10 px); `tone` `acc|ok|warn|crit`. `progress: true` for something loading (`role="progressbar"`), otherwise `role="meter"`. `segments: [{ value, tone, label }]` draws a stacked bar (shares of `max`).

### Skeleton, SkeletonLines, DeferredSkeleton
`Skeleton({ width, height })` one grey bar. `SkeletonLines({ widths, label })` a few bars announced once as "Loading". Show nothing for the first 150 ms of a load, then a skeleton of the final layout (never a spinner over empty space).

`DeferredSkeleton({ rows, label, slowNote })`: a list-sized loading state that shows nothing for 150 ms, then `rows` grey rows; `slowNote` adds a sentence after 4 s; `el.stop()` cancels its timers. Use it in a panel that loads its own data.

### CodeBlock, DiffBlock
`CodeBlock({ label, lines: [{ n, hl, spans }] })`. `DiffBlock({ label, lines: [{ kind: 'add'|'del'|'ctx', n, spans }] })`. **label required.** `spans` is a string or an array mixing strings and `[token, text]` pairs, token one of `kw fx str cm ty`. The text of a line sits in one `.ct` element (`.cl` is a flex row, which would drop a space between two spans); `codeText(spans)` builds it if you draw your own `.cl` line. DiffBlock draws the +/− sign as real text and a hidden word per changed line.

### Toggle, Checkbox
`Toggle({ label, checked, onChange(next), disabled, id })` -> `<button role="switch" aria-checked>`; `el.setChecked(v)`.
`Checkbox({ label, checked, onChange(next), disabled, hideLabel })` -> a `<span>` with a `role="checkbox"` button and its label; `el.setChecked(v)`, `el.box` is the button. Find them in tests by role and name.

### Input
`Input({ label, value, placeholder, icon, type, name, id, onInput(value), onEnter(value), kbd, focused, showLabel, disabled, multiline, rows })` **label required**. Returns the `.inp` wrapper; `el.input` is the `<input>`. `multiline: true` makes a `<textarea>` (`rows` lines of 20 px, default 3; Enter adds a line and `onEnter` fires on Cmd/Ctrl+Enter); `el.input` is then the `<textarea>`. `showLabel` draws the label above. `focused` only paints the focus ring (gallery).

### Card, CardHeader, Page, PageHead, Stat
`Card({ pad, column, clip, as, label, href, class, id }, ...kids)`: `pad: true` 16 px (`'s'` 12 px); `column` flex column (with header and rows); `label` makes it a labelled region; `href` makes the whole card a link.
`CardHeader({ title, level, sub, actions, lead })` 48 px; the title is an `<h2>` (or `level: 3`).
`Page({ class }, ...kids)`: `.page` (padding 24, gap 16). `PageHead({ title, sub, actions })`: the screen `<h1>` (focus target) with sub line and right-hand actions.
`Stat({ value, label, tone: 'crit', size: 'med'|'big' })`.
`CardFoot({ text }, ...actions)`: the pinned footer of a column card (min 48 px): "Showing 25 of 140." on the left, buttons on the right.

### Row
`Row({ title, sub, icon, iconTone, kind, mono, trailing, href, onClick, dense, selected, top, lead, class })`
48 px (`dense` 40 px), with or without a `sub` line (title and sub are 16 px lines inside 8 px padding). `href` -> `<a class="row-i">`, `onClick` -> `<button>`, neither -> a static `<div>`. A row must open the thing it names, so give it one of the two. `selected` -> `aria-current`. `icon` is drawn in a 32 px tinted box (`iconTone` `acc|crit|warn|ok`), `kind` as a Kind badge, `lead` any node first, `trailing` nodes last.

### Table
`Table({ caption, columns, rows, dense, rowKey, selectedKey, onRowActivate, class })`
**caption required** (the accessible name). `columns: [{ key, label, align: 'right', mono, nowrap, render(row, i) }]`. Real `<table>`; header 36 px, cells 8/16, rows 48 px (dense 40). Put the primary link in the first column (`render: r => h('a', { class: 'lnk', href }, r.name)`). `selectedKey` marks one row (`aria-current`). `onRowActivate` makes a click on the row (outside links and buttons) call it; ArrowUp/ArrowDown move focus between rows' first link/button.

### Tabs
`Tabs({ items: [{ id, label, count, href }], selected, onSelect(id), label, idBase })` **label required**. `role="tablist"`; each item `role="tab"` with `aria-selected`; an item with `href` is an `<a>` (use with `ctx.setQuery` or route links). Tab ids are `${idBase}-tab-${id}`, controls `${idBase}-panel-${id}`: give your panel `role="tabpanel" id=… aria-labelledby=…`. `el.setSelected(id)`. Arrow keys, Home and End move focus.

### Segmented
`Segmented({ items: [{ id, label, icon, href, badge }], selected, onSelect(id), label, fit, tabs, idBase })` **label required**. Group of buttons with `aria-pressed` (links with `aria-current` when `href`). `el.setSelected(id)`. Use for lens, canvas/table, filters. With `tabs: true` it is a tab list drawn as segments (page tabs): `role="tablist"`, items `role="tab"` with `aria-selected`, only the selected tab is a tab stop, arrow keys/Home/End move focus, ids `${idBase}-tab-${id}` and `aria-controls` `${idBase}-panel-${id}` (give the panel `role="tabpanel"` and those ids). An item `badge: { text, tone: 'part'|'new' }` draws a dashed pill after the label. Use `Tabs` for the underline strip inside a card.

### Menu
`Menu({ label, value, items: [{ id, label, hint }], onPick(id), buttonText(item) })` a small button that opens a menu of exclusive choices (`menuitemradio`). Arrow keys, Home/End, Esc (focus returns to the button) and an outside click work. `el.setValue(id)`, `el.destroy()` (removes its document listeners).

### EmptyState, NotAvailable, NotBuilt
`EmptyState({ caption, icon, title, text, action: { label, href | onClick }, center, card })` one sentence on why, one action to fix it. `title` is an `<h2>`.
`NotAvailable({ feature, enabledBy, center, card })`: "Not available on this server" plus **one line** (`enabledBy`) saying what turns it on. Plain and calm, never an error.
`NotBuilt({ name })` is the placeholder for a route without a screen.

### ErrorState
`ErrorState({ error, title, text, tool, args, onRetry })`: what failed in plain words, `<details>` with tool, arguments, status and message (collapsed), and a Retry button when `onRetry` is given. Pass the `error` from `ask()` and everything is derived.

### Toast
`toast(message, { tone: 'default'|'ok'|'warn'|'crit', timeout })` shows one (default 5 s; `0` keeps it) and returns a dismiss function. `Toast({ message, tone, onClose })` builds one element (gallery).

### Rail, RailSlim, TopBar, ScopeBar
The shell owns Rail and TopBar (`app.js` renders them from `core/shell.js`); screens only render `ScopeBar` when they take a folder focus.
`ScopeBar({ path: [{ label, href }…, { label }], onPickSibling, sibling, includeSubfolders, includeRepos, onChange(key, value), badge, action, note })`. `note` is one line on what the screen does with the scope (cut with an ellipsis, whole on hover). Path links carry `data-scope-own`, so the navigation overlay does not re-add the current scope to them. While a scope is chosen (`?scope=`), app.js draws this bar above every screen whose route has a `scope` note (`screens/navigation/scope-strip.js`); Folders, Graph and Routes and data show the scope themselves. The two checkboxes (Folders) appear only when `onChange` is given; `sibling` swaps the caret button for your own menu node; `badge` and `action: { label, href|onClick }` are the Graph form ("Open folder list"). A labelled "Folder scope" region; the last path item is the current folder.
`Rail({ active, scope, index, user, counts, onCollapse, onScope, onSearch })`, `RailSlim({ …, onExpand })`; `NAV` lists ids, labels and hrefs; `active` is a NAV id (`home graph structure inventory tour review refactor pack policy estate supply ownership health agents settings`). The collapsed/expanded choice is stored by `getRailCollapsed()` / `setRailCollapsed()`.
`TopBar({ trail, index, canGoBack, canGoForward, onBack, onForward, onSearch, writes, onReindex, unread, onInbox })`.

### Palette
`Palette({ getResults, onSelect, onClose, filters, initialQuery, initialFilter, placeholder, renderPreview, footerLeft, debounce })` returns `{ el, close, focus }`; mount `el` on `document.body`. The shell (`app.js`) opens it on ⌘K / Ctrl+K and `/`.
`getResults({ query, filter, signal })` returns groups `[{ id, label, items: [{ id, title, sub, kind | icon, href, preview, … }] }]`, or `{ groups, note: { title, text } }` to explain an empty result. The default preview pane starts with the mock's "Preview" label (a custom `renderPreview` draws its own). `preview` is `{ title, text, stats: [{ value, label, tone }], evidenceLabel, evidence: [{ name, grade }], actions: [{ label, keys }] }`. `onSelect(item, mode)` with `mode` `'open'` (Enter), `'graph'` (⌘/Ctrl+Enter), `'impact'` (Alt+Enter). Keys: Up/Down, Enter, Esc, Tab/Shift+Tab cycle the filter, `/` on an empty input jumps to Commands. ARIA: dialog, combobox, listbox, options.

## 5. CSS you can use

Layout helpers from the mock: `.r` row, `.c` column, `.ac .as .ae .st` align, `.jb .jc .je` justify, `.w` wrap, `.f1` grow, `.fn` no-shrink, `.g4 .g8 .g12 .g16 .g24` gaps (also `.g6 .g10 .g20`, snapped to the scale), `.grid` with `.cols-2 .cols-3 .cols-4 .cols-5`, `.sp` spacer.
Type tokens: `--fs-10 … --fs-28` (`--fs-24` included), `--lh-16 … --lh-32` (16, 18, 20, 24, 28, 32). Type: `.h1 .h2 .h3 .lbl .sub .sm .big .med .mono .mut .ink2 .b .tnum .tr .nw .ell .lnk .crit-ink .sr-only`.
Surfaces: `.card .pad .pad-s .card-h .kpi .row-i .divider .vr .dot(.ok .warn .crit .acc) .kbd .dotbg .float`.
Add your screen's own classes in `screens/<name>/<name>.css`, using tokens only (`var(--s4)`, `var(--ink-2)`, `var(--rad-md)`, `var(--fs-12)`): no hex colours, no off-scale spacing, no inline styles.

## 6. Tests find things by role and name

Give every icon-only control a `label`; give every table a `caption`; use `Tabs` / `Segmented` / `Toggle` / `Checkbox` so roles and `aria-selected` / `aria-pressed` / `aria-checked` are right by construction.
