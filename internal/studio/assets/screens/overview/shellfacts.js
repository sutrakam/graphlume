// What the Rail footer, the top-bar pill and the Rail's counts show, from real tool answers. Overview calls it with its own
// answers; app.js calls loadShellFacts() once at boot (the only place that does) so every screen has them, not only Overview.
import { updateShell } from '../../core/shell.js';
import { ask, capabilities, hasTool } from '../../core/api.js';
import { parseOverview, indexState, builtAt, parsePolicy } from './parse.js';

/** Put an `overview` answer into the shell: index state, symbol count, age, revision and the project name. */
export function applyOverview(o) {
  if (!o || !o.ok) return;
  const part = { index: { state: indexState(o), symbols: o.symbols, when: builtAt(o), rev: o.revision === undefined ? undefined : String(o.revision) } };
  if (o.project) part.scope = { name: o.project, sub: 'Whole project' };
  updateShell(part);
}

/** The Rail count for Rules: how many rules are failing. Left out when the policy tool is not there or says nothing. */
export function applyPolicy(p) {
  if (p) updateShell({ counts: { policy: p.failing ? { n: p.failing, tone: 'crit' } : undefined } });
}

/**
 * `ask()` with `detached: true`: this runs at boot, during the first navigation, and must not be cancelled by the route
 * scope. The answer is kept for 15 seconds and shared, so the shell, the Rail's scope name and the Overview screen do not
 * ask a slow tool twice. Throws what ask() throws (ToolNotRegisteredError, ApiError, NetworkError).
 */
const cache = new Map();
export function sharedAnswer(tool) {
  const hit = cache.get(tool);
  if (hit && Date.now() - hit.at < 15_000) return hit.p;
  const p = ask(tool, {}, { detached: true });
  cache.set(tool, { at: Date.now(), p });
  p.catch(() => cache.delete(tool));
  return p;
}

/** One look at the server: fills the shell from `overview` (and `policy` when it exists). Never throws. */
export async function loadShellFacts() {
  try {
    const caps = await capabilities();
    const [ov, pol] = await Promise.all([
      hasTool(caps, 'overview') ? sharedAnswer('overview').catch(() => null) : null,
      hasTool(caps, 'policy') ? sharedAnswer('policy').catch(() => null) : null,
    ]);
    if (ov && !ov.is_error) applyOverview(parseOverview(ov));
    if (pol && !pol.is_error) applyPolicy(parsePolicy(pol));
  } catch { /* the shell keeps saying "unknown": nothing is invented */ }
}
