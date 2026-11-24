// The name of the project being looked at, for the scope bar and the scope picker.
// Sources, in order: the shell (the Overview screen or the capabilities named it), then the first words of the `overview`
// summary ("fixture-ws — 53 files, 291 symbols ..."). Never invented: when neither answers it stays "This project".
import { dataOf, hasTool, capabilities, isAbort } from '../../core/api.js';
import { sharedAnswer } from '../overview/shellfacts.js';
import { getShell, updateShell } from '../../core/shell.js';

export const DEFAULT_NAME = 'This project';
let cached = null;
let answeredWithoutName = false;
let inflight = null;

/** The summary line of `overview` starts with the project name followed by an em dash. */
export function nameFromSummary(summary) {
  const m = /^(.{1,80}?)\s+—\s+/.exec(String(summary || '').trim());
  return m ? m[1].trim() : '';
}

async function fetchName() {
  try {
    const caps = await capabilities();
    if (!hasTool(caps, 'overview')) { answeredWithoutName = true; return ''; }
    const name = nameFromSummary((dataOf(await sharedAnswer('overview')) || {}).summary); // the same answer boot asked for; not cancelled by a route change
    if (!name) answeredWithoutName = true;
    return name;
  } catch (err) {
    if (!isAbort(err)) answeredWithoutName = true; // a cancelled request is asked again later; a real failure is not hammered
    return '';
  }
}

/** @returns {Promise<string>} */
export async function projectName() {
  const s = getShell().scope.name;
  if (s && s !== DEFAULT_NAME) return s;
  if (cached) return cached;
  if (answeredWithoutName) return DEFAULT_NAME;
  inflight = inflight || fetchName().finally(() => { inflight = null; });
  const name = await inflight;
  if (name) {
    cached = name;
    if (getShell().scope.name === DEFAULT_NAME) updateShell({ scope: { name } });
    return name;
  }
  return DEFAULT_NAME;
}

/** Test hook. */
export function resetProjectName() { cached = null; answeredWithoutName = false; inflight = null; }
