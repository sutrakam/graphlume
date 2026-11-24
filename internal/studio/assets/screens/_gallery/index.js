// Component gallery: every component in every state, at the mock's measurements. Route: #/_gallery
import { h } from '../../core/h.js';
import { loadCss } from '../../core/css.js';
import { icons, ICON_NAMES, icon } from '../../core/icons.js';
import { NetworkError, ToolNotRegisteredError, ApiError } from '../../core/api.js';
import {
  Button, Chip, ConfidenceBadge, Kind, Avatar, AvatarStack, Banner, Meter, Skeleton, SkeletonLines, CodeBlock, DiffBlock,
  Toggle, Checkbox, Input, Card, CardHeader, PageHead, Stat, Row, Table, Tabs, Segmented, Menu, CardFoot, DeferredSkeleton, EmptyState, NotAvailable, NotBuilt,
  ErrorState, Toast, toast, Rail, RailSlim, TopBar, ScopeBar, Palette,
} from '../../components/index.js';

export const title = 'Component gallery';

const demo = (label, ...kids) => h('div', { class: 'gal-demo' }, h('span', { class: 'lbl' }, label), ...kids);
const row = (...kids) => h('div', { class: 'r w g16 as' }, ...kids);
const section = (name, sub, ...kids) => Card({ column: true, label: name },
  CardHeader({ title: name, sub }),
  h('div', { class: 'pad c g16' }, ...kids));

const swatch = (name, token) => h('div', { class: 'c g4 f1' }, h('div', { class: 'gal-sw', style: { '--c': 'var(' + token + ')' } }), h('span', { class: 'sub sm' }, name));

function paletteSample({ query, filter }) {
  const q = query.trim().toLowerCase();
  const sym = [
    { id: 's1', kind: 'fn', title: 'PaymentService.Capture', sub: 'internal/payments/service.go:142', preview: {
      title: 'PaymentService.Capture', text: 'Captures an authorised payment and posts it to the ledger.',
      stats: [{ value: 12, label: 'Callers' }, { value: 9, label: 'Tests' }, { value: 'High', label: 'Risk', tone: 'crit' }],
      evidence: [{ name: 'CaptureHandler.Serve', grade: 'exact' }, { name: 'RetryWorker.Run', grade: 'high' }],
      actions: [{ label: 'Open full page', keys: '↵' }, { label: 'Show on graph', keys: '⌘ ↵' }, { label: 'See what a change affects', keys: '⌥ ↵' }] } },
    { id: 's2', kind: 'fn', title: 'CaptureHandler.Serve', sub: 'api/capture.go:61' },
    { id: 's3', kind: 'fn', title: 'BillingClient.Capture', sub: 'billing-web · clients/payments.ts:30' },
  ];
  const groups = [
    { id: 'symbols', label: 'Symbols', items: sym },
    { id: 'routes', label: 'Routes', items: [{ id: 'r1', kind: 'rt', title: 'POST /v1/payments/{id}/capture', sub: 'Answered by CaptureHandler.Serve' }] },
    { id: 'commands', label: 'Commands', items: [
      { id: 'c1', icon: 'pencil', title: 'Plan a change to Capture' }, { id: 'c2', icon: 'box', title: 'Build a context pack for “capture”' }, { id: 'c3', icon: 'refresh', title: 'Re-index changed files' }] },
  ];
  const out = groups.filter((g) => filter === 'all' || filter === g.id).map((g) => ({ ...g, items: g.items.filter((i) => !q || i.title.toLowerCase().includes(q)) })).filter((g) => g.items.length);
  return Promise.resolve(out);
}

export default async function gallery(ctx) {
  await loadCss(new URL('./gallery.css', import.meta.url));
  const noop = () => {};

  // --- tokens
  const tokens = section('Tokens', 'Colour, type and the spacing scale',
    row(swatch('Ink', '--ink'), swatch('Paper', '--bg'), swatch('Action', '--acc'), swatch('Exact', '--ex'), swatch('Caution', '--me'), swatch('Risk', '--crit'), swatch('Rail', '--rail'), swatch('Sunk', '--sunk')),
    h('div', { class: 'c g4' }, h('span', { class: 'h1' }, 'Inter, 22 semibold'), h('span', { class: 'mono ink2' }, 'JetBrains Mono for code and paths'),
      h('span', { class: 'big' }, '12,481'), h('span', { class: 'med' }, '12,481'), h('span', { class: 'lbl' }, 'Label')),
    row(...[4, 8, 12, 16, 24, 32].map((n) => demo(n + ' px', h('div', { class: 'gal-space', style: { '--w': n + 'px' } })))));

  // --- controls
  const buttons = section('Button', '32 px, small 28 px',
    row(
      demo('Primary', Button({ label: 'Start the walkthrough', variant: 'primary' })),
      demo('Default', Button({ label: 'Secondary' })),
      demo('Ghost', Button({ label: 'Ghost', variant: 'ghost' })),
      demo('Danger', Button({ label: 'Remove', variant: 'danger' })),
      demo('With icon', Button({ label: 'Re-index', icon: 'refresh' })),
      demo('Disabled', Button({ label: 'Disabled', disabled: true })),
      demo('As link', Button({ label: 'Open Overview', href: '#/' }))),
    row(
      demo('Small primary', Button({ label: 'Primary', variant: 'primary', size: 'sm' })),
      demo('Small default', Button({ label: 'Secondary', size: 'sm' })),
      demo('Small icon', Button({ label: 'Re-index', icon: 'refresh', size: 'sm' })),
      demo('Icon only', Button({ label: 'Back', icon: 'chevronLeft', iconOnly: true, variant: 'ghost' })),
      demo('Small icon only', Button({ label: 'Pick a sibling folder', icon: 'chevronDown', iconOnly: true, variant: 'ghost', size: 'sm' })),
      demo('Pressed', Button({ label: 'Pinned', pressed: true }))),
    demo('Wide (36 px)', h('div', { class: 'gal-w280' }, Button({ label: 'Use this scope', variant: 'primary', wide: true }))));

  const seg = section('Segmented, Tabs', 'Segment 28 px in a 32 px track, tab 40 px',
    row(
      demo('Segmented', Segmented({ items: [{ id: 'map', label: 'Map' }, { id: 'impact', label: 'Impact' }], selected: 'map', label: 'Graph view' })),
      demo('Four segments', Segmented({ items: [{ id: 'all', label: 'All' }, { id: 'alerts', label: 'Alerts' }, { id: 'mentions', label: 'Mentions' }, { id: 'digest', label: 'Digest' }], selected: 'all', label: 'Inbox filter' })),
      demo('Canvas / Table', Segmented({ items: [{ id: 'canvas', label: 'Canvas' }, { id: 'table', label: 'Table' }], selected: 'table', label: 'Graph display' }))),
    row(
      demo('Segmented as a tab list (role=tablist)', Segmented({ tabs: true, idBase: 'galseg', items: [{ id: 'live', label: 'Live activity', href: '#/_gallery', badge: { text: 'Partial', tone: 'part' } }, { id: 'savings', label: 'Savings', href: '#/_gallery', badge: { text: 'New backend', tone: 'new' } }, { id: 'setup', label: 'Connect agents', href: '#/_gallery' }], selected: 'live', label: 'Gallery page tabs' })),
      demo('Menu', h('div', { class: 'gal-menu-slot' }, Menu({ label: 'Show certainty', value: 'all', buttonText: (it) => it.label, items: [{ id: 'all', label: 'All certainties', hint: 'Exact down to low' }, { id: 'high', label: 'High and above' }], onPick: noop })))),
    demo('Tabs', h('div', { class: 'gal-w360' }, Tabs({ label: 'Gallery tabs', idBase: 'galtabs', selected: 'a', items: [{ id: 'a', label: 'Callers', count: 12 }, { id: 'b', label: 'Tests', count: 9 }, { id: 'c', label: 'Owners' }] }))));

  const badges = section('Chip, ConfidenceBadge, Kind', 'Certainty always has colour, shape and word',
    row(
      demo('Chip', Chip({ label: 'Default' })), demo('Accent', Chip({ label: 'Accent', tone: 'acc' })), demo('Healthy', Chip({ label: 'Healthy', tone: 'ok' })),
      demo('Caution', Chip({ label: 'Caution', tone: 'warn' })), demo('Risk', Chip({ label: 'Risk', tone: 'crit' })), demo('Outline', Chip({ label: 'monorepo · 5 modules', tone: 'line' })),
      demo('With icon', Chip({ label: 'Pinned', icon: 'check', tone: 'acc' }))),
    row(
      demo('Exact', ConfidenceBadge({ grade: 'exact' })), demo('High', ConfidenceBadge({ grade: 'high' })),
      demo('Medium', ConfidenceBadge({ grade: 'medium' })), demo('Low', ConfidenceBadge({ grade: 'low' }))),
    row(...['fn', 'Go', 'TS', 'rt', 'T', 'db', 'ev', 'PR', 'pk', 'lib'].map((k) => demo(k, Kind({ kind: k })))));

  const inputs = section('Toggle, Checkbox, Input', '',
    row(
      demo('Toggle on', Toggle({ label: 'Reduce motion', checked: true })), demo('Toggle off', Toggle({ label: 'High contrast' })),
      demo('Toggle disabled', Toggle({ label: 'Larger text', disabled: true })),
      demo('Checkbox on', Checkbox({ label: 'Include subfolders', checked: true })), demo('Checkbox off', Checkbox({ label: 'Include other repositories' })),
      demo('Checkbox disabled', Checkbox({ label: 'Not allowed', disabled: true }))),
    row(
      demo('Input', h('div', { class: 'gal-w280' }, Input({ label: 'Find a project', placeholder: 'Find a project, folder or module', icon: 'search' }))),
      demo('Focus ring', h('div', { class: 'gal-w280' }, Input({ label: 'Find a folder', value: 'capture', icon: 'search', focused: true }))),
      demo('With shortcut', h('div', { class: 'gal-w280' }, Input({ label: 'Search', placeholder: 'Search', kbd: '⌘K' }))),
      demo('Visible label', h('div', { class: 'gal-w240' }, Input({ label: 'Project name', value: 'payments-platform', showLabel: true }))),
      demo('Disabled', h('div', { class: 'gal-w240' }, Input({ label: 'Locked', value: 'read only', disabled: true }))),
      demo('Multi-line (textarea)', h('div', { class: 'gal-w280' }, Input({ label: 'Describe the change', placeholder: 'Describe the change', multiline: true, rows: 3, showLabel: true })))));

  const feedback = section('Banner, Meter, Avatar, Skeleton', '',
    h('div', { class: 'grid cols-2' },
      Banner({ tone: 'warn', title: 'Heads up.' }, ' The index is missing some folders.'),
      Banner({ tone: 'info', title: 'Good to know.' }, ' Folder numbers come from the last index.'),
      Banner({ tone: 'crit', title: 'The index is 3 hours old.' }, ' Answers may be missing recent changes.'),
      Banner({ tone: 'ok', title: 'All rules pass.' }, ' Nothing needs your attention.')),
    row(
      demo('Meter 6 px', h('div', { class: 'gal-w240' }, Meter({ value: 62, label: 'Indexed files' }))),
      demo('Large 10 px', h('div', { class: 'gal-w240' }, Meter({ value: 62, size: 'lg', label: 'Reading files', progress: true }))),
      demo('Healthy / caution / risk', h('div', { class: 'c g8 gal-w240' }, Meter({ value: 90, tone: 'ok', label: 'Exact share' }), Meter({ value: 50, tone: 'warn', label: 'Medium share' }), Meter({ value: 20, tone: 'crit', label: 'Low share' }))),
      demo('Stacked', h('div', { class: 'gal-w240' }, Meter({ size: 'lg', label: 'Certainty mix', segments: [{ value: 60, tone: 'ok', label: 'Exact' }, { value: 25, tone: 'acc', label: 'High' }, { value: 10, tone: 'warn', label: 'Medium' }, { value: 5, tone: 'crit', label: 'Low' }] })))),
    row(
      demo('Avatars', h('div', { class: 'r g8 ac' }, Avatar({ name: 'Sam Rivera', tone: 'a' }), Avatar({ name: 'Bea Chen', tone: 'b' }), Avatar({ name: 'Cal Ortiz', tone: 'c' }), Avatar({ name: 'Dee Park', tone: 'd' }), Avatar({ name: 'Eli Frost', tone: 'e' }), Avatar({ name: 'Alex Morgan', size: 'lg' }))),
      demo('Stack', AvatarStack({ people: [{ name: 'Sam Rivera' }, { name: 'Bea Chen' }, { name: 'Cal Ortiz' }, { name: 'Dee Park' }, { name: 'Eli Frost' }], max: 3 })),
      demo('Skeleton', h('div', { class: 'gal-w240' }, SkeletonLines({ widths: ['70%', '90%', '55%'] }))),
      demo('Skeleton bar', h('div', { class: 'gal-w240' }, Skeleton({ width: '180px', height: '22px' }))),
      demo('Deferred skeleton (after 150 ms)', h('div', { class: 'gal-w240' }, DeferredSkeleton({ rows: 3, label: 'Loading the gallery sample' })))));

  // --- code
  const code = section('CodeBlock, DiffBlock', '',
    h('div', { class: 'grid cols-2' },
      CodeBlock({ label: 'Source of PaymentService.Capture', lines: [
        { n: 140, spans: [['cm', '// Capture settles an authorised payment exactly once.']] },
        { n: 141, hl: true, spans: [['kw', 'func'], ' (s *PaymentService) ', ['fx', 'Capture'], '(ctx context.Context, id PaymentID) ', ['ty', 'error'], ' {'] },
        { n: 142, spans: ['    ', ['kw', 'return'], ' s.ledger.', ['fx', 'Post'], '(ctx, id, ', ['str', '"capture"'], ')'] },
        { n: 143, spans: ['}'] },
      ] }),
      DiffBlock({ label: 'Rename Capture to CapturePayment', lines: [
        { kind: 'del', n: 141, spans: [['cm', '// Capture settles an authorised payment exactly once.']] },
        { kind: 'add', n: 141, spans: [['cm', '// CapturePayment settles an authorised payment exactly once.']] },
        { kind: 'ctx', n: 142, spans: [['kw', 'func'], ' (s *PaymentService) Capture'] },
        { kind: 'del', n: 143, spans: ['    s.ledger.Post(ctx, id)'] },
        { kind: 'add', n: 143, spans: ['    s.ledger.PostCapture(ctx, id)'] },
      ] })));

  // --- layout
  const callers = [
    { from: 'CaptureHandler.Serve', to: 'Capture', grade: 'exact' }, { from: 'RetryWorker.Run', to: 'Capture', grade: 'high' }, { from: 'BillingClient.Capture', to: 'Capture', grade: 'medium' },
  ];
  const cols = [
    { key: 'from', label: 'From', mono: true, render: (r) => h('a', { class: 'lnk', href: '#/symbol/' + encodeURIComponent(r.from) }, r.from) },
    { key: 'to', label: 'To', mono: true }, { key: 'grade', label: 'How sure', render: (r) => ConfidenceBadge({ grade: r.grade }) },
  ];
  const layout = section('Card, Row, Table', 'Card padding 16, header 48, row 48 (dense 40), cell 8/16',
    h('div', { class: 'grid cols-3' },
      Card({ pad: true, label: 'Card with padding' }, h('div', { class: 'c g8' }, h('span', { class: 'lbl' }, 'Padded card'), h('span', { class: 'h3' }, 'Card padding is 16'), h('span', { class: 'sub sm' }, 'Gap between blocks is 16.'))),
      Card({ column: true, label: 'Card with rows' }, CardHeader({ title: 'Rows', actions: Button({ label: 'View all', size: 'sm' }) }),
        Row({ icon: 'folder', title: 'payments-platform', sub: 'Whole project · main', href: '#/folders', trailing: Chip({ label: 'monorepo · 5 modules', tone: 'line' }) }),
        Row({ kind: 'fn', mono: true, title: 'PaymentService.Capture', sub: 'internal/payments/service.go:142', href: '#/symbol/PaymentService.Capture', selected: true }),
        Row({ kind: 'Go', mono: true, title: 'checkout-api', dense: true, href: '#/folders', trailing: h('span', { class: 'sub sm' }, '4 modules') }),
        Row({ title: 'A static row', sub: 'No link, no handler', dense: true }),
        CardFoot({ text: 'Showing 4 of 4.' }, Button({ label: 'Show more', size: 'sm' }))),
      Card({ column: true, label: 'Card with stats' }, CardHeader({ title: 'Preview' }),
        h('div', { class: 'kpi' }, h('span', { class: 'lbl' }, 'Callers'), h('span', { class: 'big' }, '12'), h('span', { class: 'sub sm' }, 'across 4 services')),
        h('div', { class: 'r g16 pad' }, Stat({ value: 12, label: 'Callers' }), Stat({ value: 9, label: 'Tests' }), Stat({ value: 'High', label: 'Risk', tone: 'crit' })))),
    h('div', { class: 'grid cols-2' },
      Card({ column: true, clip: true }, CardHeader({ title: 'Table (48 px rows)' }),
        Table({ caption: 'Callers of PaymentService.Capture', columns: cols, rows: callers, rowKey: (r) => r.from, selectedKey: 'RetryWorker.Run' })),
      Card({ column: true, clip: true }, CardHeader({ title: 'Table, dense (40 px rows)', actions: Segmented({ items: [{ id: 'canvas', label: 'Canvas' }, { id: 'table', label: 'Table' }], selected: 'table', label: 'Display' }) }),
        Table({ caption: 'Callers of PaymentService.Capture, dense', columns: cols, rows: callers, rowKey: (r) => r.from, dense: true, selectedKey: 'CaptureHandler.Serve' }))),
    h('div', { class: 'c g4' }, PageHead({ title: 'Page heading', sub: 'The h1 that receives focus on every navigation.', actions: Button({ label: 'Action', variant: 'primary' }) })));

  // --- states
  const states = section('EmptyState, NotAvailable, ErrorState, Toast', 'Every state a screen can be in',
    h('div', { class: 'grid cols-4' },
      Card({ pad: true, class: 'gal-card-h196' }, EmptyState({ caption: 'Nothing yet', icon: 'logo', title: 'No index yet', text: 'Building one takes about a minute.', action: { label: 'Set up this project', href: '#/setup' }, card: true })),
      Card({ pad: true, class: 'gal-card-h196' }, h('div', { class: 'c g8' }, h('span', { class: 'lbl' }, 'Loading'), SkeletonLines({ widths: ['70%', '90%', '55%'] }), Meter({ value: 62, size: 'lg', label: 'Reading files', progress: true }), h('span', { class: 'sub sm' }, 'Reading files · 62%'))),
      Card({ pad: true, class: 'gal-card-h196' }, NotAvailable({ feature: 'Folders', enabledBy: 'Turns on when the index includes folder roll-ups.', card: true })),
      Card({ pad: true, class: 'gal-card-h196' }, EmptyState({ caption: 'No results', icon: 'search', title: 'Nothing matched “captur”', text: 'Did you mean Capture? 3 low-certainty results are hidden by your filter.', action: { label: 'Show them', onClick: noop }, card: true }))),
    h('div', { class: 'grid cols-2' },
      Card({ pad: true }, ErrorState({ error: new NetworkError('Could not reach the Studio server.', { tool: 'definition', args: { name: 'Capture' } }), onRetry: noop })),
      Card({ pad: true }, ErrorState({ error: new ApiError('The server answered 500.', { tool: 'callers', args: { name: 'Capture', depth: 2 }, status: 500 }), onRetry: noop })),
      Card({ pad: true }, ErrorState({ error: new ToolNotRegisteredError('not registered', { tool: 'busfactor', args: {}, status: 404 }) })),
      Card({ pad: true }, NotBuilt({ name: 'Graph' }))),
    row(
      demo('Toast', Toast({ message: 'Copied the context pack.' })), demo('Toast, ok', Toast({ message: 'Index refreshed.', tone: 'ok' })),
      demo('Toast, caution', Toast({ message: 'Writes are off on this server.', tone: 'warn' })), demo('Toast, risk', Toast({ message: 'Could not read the index.', tone: 'crit' })),
      demo('Live toast', Button({ label: 'Show a toast', onClick: () => toast('This is a toast. It leaves by itself.', { tone: 'ok' }) }))));

  // --- icons
  const iconGrid = section('Icons', 'icons.<name>() returns an SVG node',
    row(...ICON_NAMES.map((n) => h('div', { class: 'gal-icon' }, icons[n](), h('span', null, n)))),
    row(demo('14 px', icon('search', { size: 's' })), demo('16 px', icon('search')), demo('20 px', icon('search', { size: 'l' }))));

  // --- shell
  const samplePeople = { name: 'Alex Morgan', role: 'Admin · local' };
  const sampleIndex = { state: 'live', symbols: 12481, when: Date.now() - 2 * 60000, rev: '4f2a' };
  const common = { active: 'graph', scope: { name: 'payments-platform', sub: 'Whole project · main' }, index: sampleIndex, user: samplePeople, counts: { review: 3, policy: { n: 2, tone: 'crit' } }, onSearch: () => document.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', metaKey: true })) };
  const shell = section('Rail, RailSlim, TopBar, ScopeBar', 'Sample data, fictional',
    h('div', { class: 'r g16 as w' },
      demo('Rail, 232 px', h('div', { class: 'gal-frame rails' }, Rail(common))),
      demo('RailSlim, 64 px', h('div', { class: 'gal-frame rails' }, RailSlim(common))),
      demo('Rail, index unknown, no user', h('div', { class: 'gal-frame rails' }, Rail({ active: 'home' })))),
    demo('TopBar', h('div', { class: 'gal-frame' }, TopBar({ trail: [{ label: 'Overview', href: '#/' }, { label: 'Graph', href: '#/graph' }, { label: 'PaymentService.Capture' }], index: sampleIndex, canGoBack: true, canGoForward: false, writes: true, unread: 3, onSearch: noop }))),
    demo('TopBar, index unknown, writes off, nothing unread', h('div', { class: 'gal-frame' }, TopBar({ trail: [{ label: 'Overview' }], canGoBack: false, canGoForward: false }))),
    demo('ScopeBar', h('div', { class: 'gal-frame' }, ScopeBar({ path: [{ label: 'payments-platform', href: '#/folders' }, { label: 'services', href: '#/folders' }, { label: 'checkout-api' }], onChange: noop })),
    demo('ScopeBar, Graph form (badge and a button, no checkboxes)', h('div', { class: 'gal-frame' }, ScopeBar({ path: [{ label: 'payments-platform', href: '#/folders' }, { label: 'checkout-api' }], badge: 'New backend · folder graph, pins', action: { label: 'Open folder list', href: '#/folders' } }))));

  const pal = Palette({ getResults: paletteSample, onSelect: noop, onClose: noop, initialQuery: 'capture', footerLeft: h('span', { class: 'pal-ask' }, icon('sparkle', { size: 's' }), 'Ask in plain words: ', h('b', null, 'what breaks if I change capture?')) });
  const palette = section('Palette', 'The ⌘K overlay; data comes from the caller',
    Button({ label: 'Open the real palette (⌘K)', icon: 'search', onClick: () => document.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', metaKey: true })) }),
    h('div', { class: 'gal-frame gal-pal' }, pal.el));

  return h('div', { class: 'page' },
    PageHead({ title: 'Component gallery', sub: 'Every component in every state, at the mock’s measurements. Sample data is fictional.' }),
    tokens, buttons, seg, badges, inputs, feedback, code, layout, states, iconGrid, shell, palette);
}
