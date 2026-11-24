// Click inventory loader shared by the Playwright generator (TypeScript) and `npm run inventory:status`
// (plain node), so both agree on what is "specified". CommonJS on purpose: both can require it.
//
// CSV columns (docs/internal/studio-click-inventory.csv). Today: board, id, kind, label, goes_to,
// state_handler. Plan 2.3 adds: expected_effect, test_id. Optional, for rows that need them:
//   accessible_name  the control's accessible name when it differs from the mock label
//                    ("Pull requests3" in the mock is "Pull requests, 3" in the product).
//                    Wrap in slashes for a regular expression: /^Pull requests/
//   role             override of the role implied by kind (link, button, switch, checkbox, tab, ...)
//   within           landmark that holds the control, as role:name, e.g. navigation:Main navigation
//   arrange          steps before the click: goto=#/graph ; press=Control+k ; click=button:Name
//   expected_effect  see inventory/effect.ts. Two whole-row forms besides the clause grammar:
//                    not-in-product=<reason>   a mock-only annotation (Backend board, "New backend" tags, the cover
//                                              board); the test is skipped and counted apart, never as a pass
//                    hidden:<capability>[; why=<text>]   the control exists in the product but is hidden while the
//                                              capability is off (writes, store, events, compare, identity,
//                                              tool:<name>, or a named condition); the test asserts it is absent
'use strict';

const fs = require('fs');

/** RFC 4180 style parser: quotes, doubled quotes, commas and newlines inside quotes. */
function parseCsv(text) {
  const rows = [];
  let row = [];
  let field = '';
  let quoted = false;
  for (let i = 0; i < text.length; i++) {
    const ch = text[i];
    if (quoted) {
      if (ch === '"') {
        if (text[i + 1] === '"') {
          field += '"';
          i++;
        } else quoted = false;
      } else field += ch;
    } else if (ch === '"') quoted = true;
    else if (ch === ',') {
      row.push(field);
      field = '';
    } else if (ch === '\n' || ch === '\r') {
      if (ch === '\r' && text[i + 1] === '\n') i++;
      row.push(field);
      field = '';
      if (row.some((c) => c !== '')) rows.push(row);
      row = [];
    } else field += ch;
  }
  if (field !== '' || row.length) {
    row.push(field);
    if (row.some((c) => c !== '')) rows.push(row);
  }
  return rows;
}

const ROLE_BY_KIND = { link: 'link', button: 'button', toggle: 'switch', checkbox: 'checkbox' };

function loadRows(file) {
  const table = parseCsv(fs.readFileSync(file, 'utf8'));
  const head = table.shift().map((h) => h.trim());
  const col = (r, name) => {
    const i = head.indexOf(name);
    return i < 0 ? '' : (r[i] || '').trim();
  };
  return table.map((r, n) => ({
    line: n + 2,
    board: col(r, 'board'),
    id: col(r, 'id'),
    kind: col(r, 'kind'),
    label: col(r, 'label'),
    goesTo: col(r, 'goes_to'),
    stateHandler: col(r, 'state_handler'),
    expectedEffect: col(r, 'expected_effect'),
    testId: col(r, 'test_id'),
    accessibleName: col(r, 'accessible_name'),
    role: col(r, 'role') || ROLE_BY_KIND[col(r, 'kind')] || 'button',
    within: col(r, 'within'),
    arrange: col(r, 'arrange') || col(r, 'start_route'),
  }));
}

/** The reason a row cannot be tested yet, or '' when it is specified. */
function unspecifiedReason(row) {
  if (!row.expectedEffect) return 'no expected_effect recorded';
  if (rowKind(row).kind === 'not-in-product') return '';
  if (!row.accessibleName && /\{\{/.test(row.label)) return 'label is a template placeholder; record accessible_name';
  return '';
}

/**
 * What a row's expected_effect says it is:
 *   { kind: 'unspecified' } | { kind: 'not-in-product', reason } | { kind: 'hidden', capability, reason } | { kind: 'specified' }
 */
function rowKind(row) {
  const e = (row.expectedEffect || '').trim();
  if (!e) return { kind: 'unspecified' };
  let m = /^not-in-product\s*=\s*(.+)$/s.exec(e);
  if (m) return { kind: 'not-in-product', reason: m[1].trim() };
  m = /^hidden:([^;]+)(?:;\s*why=(.*))?$/s.exec(e);
  if (m) return { kind: 'hidden', capability: m[1].trim(), reason: (m[2] || '').trim() };
  return { kind: 'specified' };
}

module.exports = { parseCsv, loadRows, unspecifiedReason, rowKind };
