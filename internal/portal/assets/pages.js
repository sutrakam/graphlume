/*
  The pages the portal added to answer what no agent tool answers, and the ones
  grouped with them: contract changes and deprecated code, languages, notes,
  stack traces, every command, and a search over every attached project.

  They are drawn with app.js's own parts, which it hands over: this file loads
  nothing itself, so the two cannot load each other in a circle.

  Three of them read routes that are not tools (/commands and /reports/…). The
  hub serves those; `graphlume view` and `serve --http` do not, and the page
  then says so instead of showing an empty answer.
*/

const VERDICT_TONE = { BREAKING: 'sev-bad', RISKY: 'sev-caution', SAFE: 'sev-good' };
const NOTE_STATES = {
  current: 'As written',
  stale: 'The code changed since',
  orphaned: 'What it is about is gone',
  unverified: 'Not checked against the code',
};
const TIER_WORDS = [
  ['typed', 'Typed', 'Definitions, imports and which method a call means, told apart by class or argument count. References can be very likely, and proven with a compiler indexer.'],
  ['resolved', 'Resolved', 'Definitions and imports. References connect across files.'],
  ['parsed', 'Parsed', 'Definitions and search. No reference from one file to another is claimed.'],
  ['text_only', 'Text only', 'Full-text search. No definitions.'],
];

export function extraPages(kit) {
  const { h, API, HUB, hub, ask, call, pending, nothing, copyable, answerBlock, emptyState, limitsNote,
    clientPaged, metric, plural, tabbed, withQuery, whereCell, hrefFor, symbolHref, fileHref, projectHref, kindWord } = kit;

  const title = (text, lede) => [h('h1', { class: 'page-title', text }), h('p', { class: 'lede', text: lede })];

  /* read asks one of the routes that are not tools. An error carries the
     server's own words: a report refuses with a reason a person can act on. */
  async function read(url) {
    const res = await fetch(url, { headers: { Accept: 'application/json' }, cache: 'no-store' });
    let body = null;
    try { body = await res.json(); } catch { /* the status says enough */ }
    if (res.ok && body) return body;
    const said = body && body.error;
    const err = new Error((typeof said === 'string' ? said : said && said.message) || `The server answered ${res.status}.`);
    err.status = res.status;
    err.code = (said && said.code) || (body && body.code) || '';
    throw err;
  }
  const report = (name, query = {}) => read(withQuery(`${API}/reports/${name}`, query));

  const needsHub = (what, command) => nothing(`${what} is shown by the hub`,
    'This page is served without one. Run this in the project and open it there, or read it in a shell:',
    copyable('graphlume ui'), copyable(command));

  /* textTable holds sentences, so its cells wrap where the lists of names cut. */
  const textTable = (headings, rows) => h('div', { class: 'table-wrap' }, h('table', { class: 'text-table' },
    h('thead', null, h('tr', null, headings.map((c) => h('th', { text: c })))),
    h('tbody', null, rows.map((cells) => h('tr', null, cells.map((c) => h('td', null, c)))))));

  // An answer that failed is never drawn as an empty one.
  const answered = (a, draw) => (a.failed ? emptyState(a) : draw(a));

  // ---------------------------------------------------------------- contracts

  function contractsView(params) {
    return [
      ...title('Contracts', 'What other code relies on: the exported functions, routes, messages and tables that changed since a revision, and the definitions marked deprecated that something still uses.'),
      ...tabbed('#/contracts', params, [
        { id: 'changes', label: 'Changes', lede: 'Each contract change since a revision, as breaking, risky or safe, with the code that still depends on it.', panel: () => changesPanel(params) },
        { id: 'deprecated', label: 'Deprecated', lede: 'Definitions marked deprecated, each followed by the callers left to move.', panel: () => pending(ask('deprecated', { limit: 100 }), 'the deprecated definitions',
          (a) => answerBlock(a, { relationship: 'Kind', why: 'Why it is listed' })) },
      ], 'Contracts'),
    ];
  }

  function changesPanel({ base = '' }) {
    if (!hub.on) return needsHub('The comparison', 'graphlume compat --base main');
    const field = h('input', { type: 'search', value: base, autocomplete: 'off', spellcheck: 'false',
      'aria-label': 'The revision to compare against', placeholder: 'A branch, tag or commit, for example main' });
    const form = h('form', { class: 'search', role: 'search', onsubmit: (e) => {
      e.preventDefault();
      if (field.value.trim()) location.hash = withQuery('#/contracts', { base: field.value.trim() });
    } }, field, h('button', { type: 'submit', class: 'top-action-btn', text: 'Compare' }));
    if (!base) {
      return h('div', null, form, nothing('Name the revision to compare against',
        'The index must hold that revision as well as this one. When it does not, the answer says so and how to index it.'));
    }
    const result = report('compat', { base }).catch((err) => { if (err.code === 'refused') return { refused: err.message }; throw err; });
    return h('div', null, form, pending(result, 'the contract changes', (r) => (r.refused ? refusedComparison(base, r.refused) : comparison(base, r))));
  }

  function refusedComparison(base, why) {
    const rev = /^[\w./@~^-]+$/.test(base) && !base.startsWith('-') ? base : 'main';
    return h('div', { class: 'state bad' },
      h('h2', { text: `This index cannot be compared with ${base}` }),
      h('p', { text: why.replace(/^compat: /, '') }),
      h('p', { text: 'Nothing can be concluded from this about the contracts. To compare with a revision this index does not hold, index it in a checkout of its own:' }),
      copyable(`git worktree add --detach ../at-base ${rev} && (cd ../at-base && graphlume init --index)\ngraphlume compat --base ${rev} --base-index ../at-base/.graphlume/index.db`));
  }

  function comparison(base, r) {
    const changes = r.changes || [];
    const notes = (r.notes || []).length ? h('div', { class: 'note caution' }, h('h3', { text: 'What this answer cannot see' }), r.notes.map((n) => h('p', { text: n }))) : null;
    if (!changes.length) {
      return [nothing(`No contract change found since ${base}`, 'No exported function, route, message or table this index can compare is different.'), notes];
    }
    return [
      h('div', { class: 'metric-cards' },
        metric(r.breaking, 'Breaking', 'Code that depends on it stops working', r.breaking ? 'val-bad' : 'val-ink'),
        metric(r.risky, 'Risky', 'May stop working: check each one'),
        metric(r.safe, 'Safe', 'Nothing has to change')),
      clientPaged(changes, 'changes', (rows) => textTable(['Verdict', 'What changed', 'Where', 'Still depends on it'], rows.map((c) => [
        h('span', { class: VERDICT_TONE[c.verdict] || '', text: c.verdict.charAt(0) + c.verdict.slice(1).toLowerCase() }),
        [h('span', { class: 'name', text: c.subject }), h('p', { class: 'why', text: c.message })],
        c.path ? whereCell(c.path, c.line) : '',
        readers(c)]))),
      notes,
    ];
  }

  function readers(c) {
    const list = c.readers || [];
    if (!list.length) return h('span', { class: 'why', text: 'None found' });
    return h('ul', { class: 'plain-list' }, list.map((reader) => {
      const at = reader.lastIndexOf(':');
      const path = reader.slice(0, at);
      const name = reader.slice(at + 1);
      return h('li', null, at > 0 ? h('a', { class: 'name', href: symbolHref(name, path), title: reader, text: name }) : reader);
    }), c.readers_omitted ? h('li', { class: 'why', text: `and ${c.readers_omitted} more` }) : null);
  }

  // ---------------------------------------------------------------- languages

  function languagesView() {
    const section = (heading, sub, body) => h('section', { class: 'section', 'aria-label': heading }, h('h2', { text: heading }), h('p', { class: 'sub', text: sub }), body);
    return [
      ...title('Languages', 'How each language is indexed, how sure its relationships can be, and what would make them surer.'),
      healthSwitch('#/languages'),
      section('In this project', 'How many of the references in each language are connected to what they name.',
        pending(ask('coverage'), 'the languages of this project', (a) => answered(a, () => {
          const rows = (a.items || []).filter((i) => i.kind === 'language');
          return rows.length
            ? h('div', { class: 'with-aside' }, textTable(['Language', 'How well connected'], rows.map((i) => [h('span', { class: 'name', text: i.name }), h('span', { class: 'why', text: i.why || '' })])), h('aside', null, limitsNote(a)))
            : emptyState(a);
        }))),
      section('Compiler indexers', 'A compiler proves what a call means, where the text alone leaves candidates. This asks the tools on this machine which are ready, so it can take a while.',
        hub.on ? pending(report('indexers'), 'the compiler indexers', indexerRows) : needsHub('The indexer list', 'graphlume indexers list')),
      section('Every language GraphLume reads', 'What it can do for each one before any compiler is involved.',
        hub.on ? pending(report('languages'), 'the language list', languageTiers) : needsHub('The language list', 'graphlume languages')),
    ];
  }

  function indexerRows(r) {
    const steps = new Map((r.steps || []).map((s) => [`${s.language}|${s.dir}`, s]));
    const rows = r.rows || [];
    const loose = r.unplanned || [];
    if (!rows.length && !loose.length) return nothing('No project a compiler could index was found', 'Compiler indexers need a project file, such as go.mod, package.json or pom.xml.');
    return [
      rows.length ? textTable(['Language', 'Where', 'Indexer', 'State', 'Files proven', 'What would raise it'], rows.map((row) => [
        h('span', { class: 'name', text: row.language }),
        h('span', { class: 'where', text: row.dir }),
        row.indexer || '',
        row.status,
        row.proof_pct == null ? '' : `${row.proof_pct.toFixed(row.proof_pct % 1 ? 1 : 0)}% of ${plural(row.files, 'file')}`,
        h('span', { class: 'why' }, sentence(raise(steps.get(`${row.language}|${row.dir}`), row)))])) : null,
      loose.length ? h('div', { class: 'note caution' }, h('h3', { text: 'Files no indexer covers' }),
        loose.map((l) => h('p', { text: `${l.language}: ${plural(l.files, 'file')}${l.dir && l.dir !== '.' ? ` in ${l.dir}` : ''}. ${sentence(l.why)}.` }))) : null,
      h('p', { class: 'sub', text: 'To run the ones that are ready, press Raise accuracy on Index Health, or run this. It asks before it installs anything.' }),
      copyable('graphlume enrich'),
    ];
  }

  const sentence = (text) => text.charAt(0).toUpperCase() + text.slice(1);

  function raise(step, row) {
    if (step) {
      if ((step.missing_tools || []).length) return `Install ${step.missing_tools.join(', ')}.`;
      if (step.needs_build_consent) return 'It has to run this repository’s own build. Allow that with graphlume enrich --allow-repo-build.';
      if (step.reason) return step.reason;
      if (step.needs_provision) return 'The indexer is not installed. graphlume enrich offers to install it.';
      if (step.advisory) return step.advisory;
    }
    if (row.proof_pct != null && row.proof_pct >= 100) return 'Nothing: every file is proven.';
    return row.checked_files ? 'Run the indexers again, so they cover what changed.' : 'Run the indexers: none of its files is proven yet.';
  }

  function languageTiers(r) {
    const lists = TIER_WORDS.map(([key, name, what]) => ({ name, what, langs: r[key] || [] }));
    const special = [
      ['No compiler indexer exists for', r.heuristic_only],
      ['A compiler indexer has to run the repository’s own build for', r.repo_build_only],
    ].filter(([, l]) => l && l.length);
    return [
      textTable(['Tier', 'What you get', 'Languages'], lists.map((t) => [
        h('span', { class: 'name', text: t.name }), h('span', { class: 'why', text: t.what }),
        h('details', null, h('summary', { text: plural(t.langs.length, 'language') }), h('p', { class: 'why', text: t.langs.join(', ') }))])),
      ...special.map(([lead, l]) => h('p', { class: 'sub', text: `${lead} ${l.join(', ')}.` })),
    ];
  }

  // ---------------------------------------------------------------- notes

  function notesView(params) {
    return [
      ...title('Notes', 'What people and agents wrote down about this code. None of it is proven by the index.'),
      ...tabbed('#/notes', params, [
        { id: 'notes', label: 'Notes', lede: 'Written about a symbol or a file, newest first. A note says when its code has changed since.', panel: () => notesPanel(params) },
        { id: 'lessons', label: 'Lessons', lede: 'What finished tasks said the context missed, and what helped.', panel: () => pending(ask('lessons'), 'the lessons', (a) => answered(a, lessonsPanel)) },
        { id: 'decisions', label: 'Decisions', lede: 'The architecture decision records kept in this repository.', panel: () => pending(ask('adr'), 'the decision records', (a) => answered(a, decisionsPanel)) },
      ], 'Notes'),
    ];
  }

  function notesPanel({ q = '', type = '' }) {
    if (!hub.on) return needsHub('The list of notes', 'graphlume note search');
    const go = (next) => { location.hash = withQuery('#/notes', { q, type, ...next }); };
    const field = h('input', { type: 'search', value: q, autocomplete: 'off', 'aria-label': 'Search the notes', placeholder: 'Words in a note, or what it is about' });
    const form = h('form', { class: 'search', role: 'search', onsubmit: (e) => { e.preventDefault(); go({ q: field.value.trim() }); } },
      field, h('button', { type: 'submit', class: 'top-action-btn', text: 'Search notes' }));
    return h('div', null, form, pending(report('notes', { q, type }), 'the notes', (r) => {
      const kinds = h('div', { class: 'seg page-switch', role: 'group', 'aria-label': 'Kind of note' }, [['', 'All'], ...(r.kinds || []).map((k) => [k, k.charAt(0).toUpperCase() + k.slice(1)])]
        .map(([k, label]) => h('button', { type: 'button', 'aria-pressed': String(type === k), onclick: () => go({ type: k }) }, label)));
      const notes = r.notes || [];
      if (!notes.length) {
        return [kinds, q || type
          ? nothing('No note matches', 'Try fewer words, or another kind.')
          : nothing('No notes yet', 'An agent writes one when it learns something the code does not say. To write one yourself:', copyable('graphlume note add path/to/file.go::Name "what is worth knowing"'))];
      }
      return [kinds,
        r.more ? h('p', { class: 'sub', text: `The ${notes.length} newest are listed and there are more. Search for a word to find the others.` }) : null,
        clientPaged(notes, 'notes', (rows) => textTable(['Note', 'About', 'Kind', 'State', 'Written'], rows.map((n) => [
          h('span', { class: 'note-text', text: n.text }),
          n.name ? h('div', null, h('a', { class: 'name', href: symbolHref(n.name, n.path), text: n.name }), whereCell(n.path)) : whereCell(n.path),
          h('span', { class: 'kindtag', text: n.kind }),
          h('span', { class: n.state === 'current' ? 'why whole' : 'sev-caution', text: NOTE_STATES[n.state] || n.state }),
          h('span', { class: 'why whole', text: n.created_at ? new Date(n.created_at * 1000).toLocaleDateString() : '' })])))];
    }));
  }

  function lessonsPanel(a) {
    if (!a.lessons) {
      return nothing('No lessons yet', 'A lesson records what a finished task needed that the context had left out. To record one:',
        copyable('graphlume lesson add --task "what the work was" --missed Name'));
    }
    const names = (heading, list, none) => h('section', { class: 'section', 'aria-label': heading }, h('h2', { text: heading }),
      (list || []).length ? textTable(['Name', 'Lessons'], list.map((n) => [h('a', { class: 'name', href: `#/search?q=${encodeURIComponent(n.name)}`, text: n.name }), String(n.count)])) : h('p', { class: 'sub', text: none }));
    return [
      h('p', { class: 'sub', text: `${plural(a.lessons, 'lesson')}; ${a.lessons_with_misses} named something the context had missed.` }),
      names('Missed most often', a.top_missed, 'No lesson named anything the context missed.'),
      names('Helped most often', a.top_used, 'No lesson named what helped.'),
      (a.recent_notes || []).length ? h('section', { class: 'section', 'aria-label': 'In their words' }, h('h2', { text: 'In their words' }),
        h('ul', { class: 'rows' }, a.recent_notes.map((n) => h('li', { class: 'plain-row', text: n })))) : null,
    ];
  }

  function decisionsPanel(a) {
    const list = a.adrs || [];
    if (!list.length) return nothing('No decision records found', 'Looked for Markdown files in docs/adr, docs/adrs, docs/decisions, doc/adr, adr and architecture/decisions.');
    return clientPaged(list, 'decisions', (rows) => textTable(['Decision', 'Status', 'Date', 'Where'], rows.map((d) => [
      [h('span', { class: 'name', text: d.number ? `${d.number}. ${d.title}` : d.title }), d.summary && h('p', { class: 'why', text: d.summary })],
      d.status || 'not stated', d.date || '', whereCell(d.path)])));
  }

  // ---------------------------------------------------------------- stack trace

  // The trace stays in the page: it may hold a request's data, and an address is kept in history.
  let pasted = '';

  /* Two pages that answer one question share one line of the sidebar, and
     each leads to the other. */
  const pageSwitch = (label, pages, current) => h('div', { class: 'seg page-switch', role: 'group', 'aria-label': label },
    pages.map(([href, text]) => h('button', {
      type: 'button', 'aria-pressed': String(href === current), onclick: () => { location.hash = href; } }, text)));
  const pathSwitch = (current) => pageSwitch('What to start from', [['#/path', 'Two symbols'], ['#/trace', 'A stack trace']], current);
  const healthSwitch = (current) => pageSwitch('What to check', [['#/doctor', 'This index'], ['#/languages', 'Languages and compilers']], current);

  function traceView() {
    const box = h('textarea', { id: 'trace-in', class: 'wide-text', rows: '8', spellcheck: 'false', 'aria-label': 'The stack trace',
      placeholder: 'Paste a Go panic, a Java or Kotlin exception, a Python traceback or a Node.js error' });
    box.value = pasted;
    const out = h('div');
    const find = () => {
      pasted = box.value;
      if (!pasted.trim()) { out.replaceChildren(nothing('Paste a trace first', 'The whole of it: the frames from libraries are recognised and set aside.')); return; }
      out.replaceChildren(pending(call('stacktrace', { trace: pasted }), 'the trace', traced, find));
    };
    const form = h('form', { onsubmit: (e) => { e.preventDefault(); find(); } }, box,
      h('div', { class: 'actions' }, h('button', { type: 'submit', class: 'btn', text: 'Find the code' })));
    if (pasted) find();
    return [
      ...title('Stack Trace', 'Paste a crash. Each frame is tied to the file and function it came from, the likeliest suspect first, with the tests that reach it.'),
      pathSwitch('#/trace'), form, out,
    ];
  }

  function traced(a) {
    const main = answerBlock(a, { relationship: 'Role', why: 'How it was matched' });
    // The tool call would repeat the whole trace, so the page gives the command that reads a file.
    const asides = main.querySelectorAll('aside .note');
    const last = asides[asides.length - 1];
    if (last) last.replaceChildren(h('h3', { text: 'The same from a shell' }), h('p', { text: 'Save the trace in a file, or pipe it in.' }), copyable('graphlume trace-lookup crash.txt'));
    return main;
  }

  // ---------------------------------------------------------------- commands

  function commandsView(params) {
    const head = title('Commands', 'What the graphlume command does, and when to reach for it. The text is the command’s own help.');
    if (!hub.on) return [...head, needsHub('The command list', 'graphlume --help')];
    return [...head, pending(read(`${API}/commands`), 'the commands', (guide) => commandList(guide.commands || [], params))];
  }

  function commandList(all, params) {
    const field = h('input', { type: 'search', value: params.q || '', autocomplete: 'off', 'aria-label': 'Filter the commands', placeholder: 'Filter, for example lock or export' });
    const slot = h('div');
    const status = h('p', { class: 'sub', role: 'status', 'aria-live': 'polite' });
    const show = () => {
      const words = field.value.trim().toLowerCase().split(/\s+/).filter(Boolean);
      const found = all.filter((c) => { const text = `${c.name} ${c.short} ${c.when || ''} ${(c.subcommands || []).map((s) => s.name).join(' ')}`.toLowerCase(); return words.every((w) => text.includes(w)); });
      const shell = found.filter((c) => !c.page);
      const paged = found.filter((c) => c.page);
      status.textContent = `${plural(shell.length, 'command')} you run in a shell, ${paged.length} with a page here`;
      const groups = [...new Set(shell.map((c) => c.group))];
      slot.replaceChildren(...[
        found.length ? null : nothing('No command matches', 'Try one word, such as index, lock or export.'),
        ...groups.map((g) => h('section', { class: 'section', 'aria-label': g }, h('h2', { text: g }),
          h('ul', { class: 'rows' }, shell.filter((c) => c.group === g).map(shellCommand)))),
        paged.length ? h('section', { class: 'section', 'aria-label': 'Commands with a page here' }, h('h2', { text: 'Commands with a page here' }),
          h('p', { class: 'sub', text: 'The page shows the same answer.' }),
          textTable(['Command', 'What it does', 'In the portal'], paged.map((c) => [
            h('code', { text: `graphlume ${c.name}` }), h('span', { class: 'why', text: c.short }),
            [h('a', { class: 'name', href: `#/${c.page}`, text: pageName(c.page) }), c.when && h('p', { class: 'why', text: c.when })]]))) : null,
      ].filter(Boolean));
    };
    field.addEventListener('input', show);
    show();
    return [h('div', { class: 'search' }, field), status, slot];
  }

  function shellCommand(c) {
    const subs = c.subcommands || [];
    return h('li', { class: 'cmd-row' },
      copyable(c.usage),
      h('div', null,
        h('p', { text: `${c.short}.` }),
        c.when && h('p', { class: 'why', text: c.when }),
        c.example || subs.length ? h('details', null, h('summary', { text: subs.length ? plural(subs.length, 'subcommand') : 'Examples' }),
          subs.length ? h('dl', { class: 'sub-list' }, subs.map((s) => [h('dt', { text: s.name }), h('dd', { text: s.short })])) : null,
          c.example ? copyable(c.example.replace(/^ {2}/gm, '')) : null) : null));
  }

  function pageName(page) {
    const link = document.querySelector(`.side a[data-section="${page}"] .n`);
    if (link) return link.textContent;
    return { trace: 'Stack Trace', languages: 'Languages' }[page] || 'Home';
  }

  // ---------------------------------------------------------------- every project

  /* scopeSwitch is the choice between this project and every attached one,
     shown only where the hub serves more than one. */
  function scopeSwitch(q, all) {
    if (!hub.on || hub.projects.filter((p) => p.attached).length < 2) return null;
    return h('div', { class: 'seg page-switch', role: 'group', 'aria-label': 'Where to search' },
      [['', 'This project'], ['all', 'All projects']].map(([value, label]) => h('button', {
        type: 'button', 'aria-pressed': String(all === (value === 'all')), onclick: () => { location.hash = withQuery('#/search', { q, in: value }); } }, label)));
  }

  function allProjectsView({ q }) {
    return [
      h('h1', { class: 'page-title', text: `Results for ${q}` }),
      scopeSwitch(q, true),
      hub.on ? pending(read(`${HUB}/search?${new URLSearchParams({ q, limit: '50' })}`), 'every attached project', (r) => projectHits(q, r))
        : nothing('Only the hub searches several projects', 'This page is served without one. Run this in the project:', copyable('graphlume ui')),
    ];
  }

  function projectHits(q, r) {
    const items = r.items || [];
    const asked = r.projects || [];
    const refused = asked.filter((p) => p.code || p.error);
    const names = new Map(hub.projects.map((p) => [p.id, p.name || p.id]));
    const nameOf = (id) => names.get(id) || id;
    const detached = hub.projects.filter((p) => !p.attached).length;
    const everyone = refused.length < asked.length;
    return [
      items.length
        ? h('section', { class: 'section', 'aria-label': 'Matches' }, h('h2', { text: 'Matches' }),
          h('p', { class: 'sub', text: `${r.truncated ? 'The best' : 'All'} ${items.length} across the projects, the closest first. A text match says the words appear, nothing more.` }),
          clientPaged(items, 'matches', (rows) => textTable(['Project', 'Match', 'How it matched'], rows.map((i) => [
            h('a', { class: 'name', href: projectHref(i.project), text: nameOf(i.project) }),
            matchCell(i),
            h('span', { class: 'why', text: i.why || '' })]))))
        : everyone
          ? nothing(`No attached project that answered mentions ${q}`, refused.length ? 'Some could not answer: see below.' : 'Names and words are matched as they are written in the code.')
          : h('div', { class: 'state bad' }, h('h2', { text: 'No project could answer' }), h('p', { text: 'Nothing can be concluded from this: it is a failure to answer, not an empty answer.' })),
      h('section', { class: 'section', 'aria-label': 'Projects asked' }, h('h2', { text: 'Projects asked' }),
        textTable(['Project', 'Answer'], asked.map((p) => [
          h('a', { class: 'name', href: `${projectHref(p.project)}#/search?q=${encodeURIComponent(q)}`, text: nameOf(p.project) }),
          p.code || p.error
            ? h('span', { class: 'sev-caution', text: `Not searched: ${p.error || String(p.code).replace(/_/g, ' ')}` })
            : `${plural(p.count, 'match', 'matches')}${p.truncated ? ', and there are more in that project' : ''}`])),
        detached ? h('p', { class: 'sub' }, `${plural(detached, 'registered project')} ${detached === 1 ? 'is' : 'are'} not attached to this portal, so not searched. `, h('a', { href: '#/indexes', text: 'Attach one on Indexes' }), '.') : null),
    ];
  }

  function matchCell(i) {
    const at = projectHref(i.project);
    const inside = hrefFor(i, i.path) || (i.path ? fileHref(i.path) : '');
    const label = i.kind === 'file' || !i.name ? i.path : i.name;
    return [
      inside ? h('a', { class: 'name', href: at + inside, text: label }) : h('span', { class: 'name', text: label }),
      i.kind !== 'file' && i.path ? h('p', { class: 'where', text: `${kindWord(i.kind)} · ${i.path}${i.line ? `:${i.line}` : ''}` }) : null,
    ];
  }

  /* withSwitch puts a page's switch under its heading, before what it shows. */
  function withSwitch(nodes, choice) {
    if (!choice) return nodes;
    const at = nodes[1] && nodes[1].className === 'lede' ? 2 : 1;
    return [...nodes.slice(0, at), choice, ...nodes.slice(at)];
  }

  return { contractsView, languagesView, notesView, traceView, pathSwitch, healthSwitch, commandsView, allProjectsView, scopeSwitch, withSwitch };
}
