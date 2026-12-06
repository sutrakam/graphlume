export const meta = {
  name: 'v110-all',
  description: 'Plan, implement (TDD), review and verify all ten v1.1.0 batches in order',
  phases: [
    { title: 'Batches', detail: 'each batch: plan, implement, review, fix, verify' },
  ],
}

const RULES = 'Rules: repo /Users/satyendra/Documents/AI-TOOLS/graphlume, branch dev; never push/tag/PR/run CI on origin; commit as ' +
  'git -c user.name="Satyendra Singh" -c user.email="hi@satyendra.dev" commit, no AI attribution, no Co-Authored-By lines; ' +
  'commit only your task\'s files (leave untracked docs/design and docs/superpowers plan files alone unless the task says so); ' +
  'TDD; tests never touch the network; never run anything destructive on real user projects (copies under the scratchpad only); ' +
  'never pipe test output through tail/head before && (it hides failures); read files by line range only; ' +
  'run go test with -run on the touched package; master plan docs/superpowers/plans/2026-12-06-v1.1.0-master.md sections 1 and 2 apply; ' +
  'design plan docs/design/zero-node-unified-scip-plan.md (revision 4) defines the item ids.'

const BATCHES = [
  { n: 1, name: 'Quick fixes', items: 'C-15, A-1, A-3a, U-8, U-9, U-10, C-13',
    verify: 'go test -count=1 ./internal/download/... ./internal/pipeline/... ./internal/registry/... ./internal/cli/...; cd tests/portal && HOME=$HOME npx playwright test map-pipeline-proven --project=desktop-1280' },
  { n: 2, name: 'No npm', items: 'PR 1',
    verify: 'go test -count=1 ./internal/config/... ./internal/indexer/...; go run ./cmd/graphlume licenses --gate; a no-node/no-npm check with HOME set to a scratch dir' },
  { n: 3, name: 'Graph and storage correctness', items: 'A-2, A-3b, A-4, A-11',
    verify: 'go test -count=1 ./internal/graph/... ./internal/registry/... ./internal/store/... ./internal/mcp/...' },
  { n: 4, name: 'Verified downloads', items: 'PR 3',
    verify: 'go test -count=1 ./internal/indexer/... ./internal/archive/...; each new pin downloaded once by hand into a scratch dir and its digest compared with the pin' },
  { n: 5, name: 'One pack, full edition', items: 'PR 2a, PR 2b, U-12',
    verify: 'go test -count=1 ./internal/indexer/... ./internal/cli/...; build the host pack and install it with --from into a scratch HOME; full edition run with GRAPHLUME_OFFLINE=1 on a mixed fixture' },
  { n: 6, name: 'Performance', items: 'A-6, A-7, A-8, A-9, P-20',
    verify: 'go test -count=1 ./internal/registry/... ./internal/pipeline/... ./internal/graph/...; before/after timing on a repository copy under the scratchpad (skip and say so if none exists; never index a real project in place); incremental output byte-identical' },
  { n: 7, name: 'SCIP columns and consistency', items: 'A-5, A-10 (design note first)',
    verify: 'go test -count=1 ./internal/resolve/... ./internal/pipeline/...' },
  { n: 8, name: 'Portal and indexing', items: 'U-7, U-11, C-16',
    verify: 'go test -count=1 ./internal/portal/... ./internal/uihub/... ./internal/config/...; cd tests/portal && HOME=$HOME npm run test:ci' },
  { n: 9, name: 'Investigations', items: 'C-14, C-17 (findings first; fixes only where a cause is shown)',
    verify: 'go test -count=1 on the packages the fixes touch' },
  { n: 10, name: 'Containers and fallback', items: 'PR 4, A-12',
    verify: 'go test -count=1 ./internal/parse/...; docker build -f Dockerfile.full . (skip and say so if docker is not running); scripts/verify-zero-egress.sh' },
]

const PLAN = { type: 'object', properties: {
  planPath: { type: 'string' }, base: { type: 'string' },
  tasks: { type: 'array', items: { type: 'object', properties: { n: { type: 'number' }, title: { type: 'string' }, effort: { type: 'string' } }, required: ['n', 'title'] } },
}, required: ['planPath', 'base', 'tasks'] }
const DONE = { type: 'object', properties: { n: { type: 'number' }, ok: { type: 'boolean' }, commit: { type: 'string' }, tests: { type: 'string' }, note: { type: 'string' } }, required: ['n', 'ok'] }
const FINDINGS = { type: 'object', properties: { findings: { type: 'array', items: { type: 'object', properties: {
  file: { type: 'string' }, line: { type: 'number' }, severity: { type: 'string', enum: ['important', 'nit'] }, what: { type: 'string' }, why: { type: 'string' } },
  required: ['file', 'severity', 'what'] } } }, required: ['findings'] }
const VERIFY = { type: 'object', properties: { ok: { type: 'boolean' }, failing: { type: 'array', items: { type: 'string' } }, summary: { type: 'string' } }, required: ['ok', 'failing'] }

async function runBatch(B) {
  const b = B.n, tag = String(b).padStart(2, '0'), ph = `Batch ${b}: ${B.name}`
  phase(ph)
  const base0 = (args && args.fromBatch === b && args.base) ? args.base : null
  const plan = await agent(
    `${RULES}\nBatch ${b} (${B.name}), items ${B.items}.\n` +
    `If docs/superpowers/plans/2026-12-06-v1.1.0-batch-${tag}-*.md exists, read it and return its tasks. ` +
    `Otherwise write it with the superpowers:writing-plans skill: exact files and line ranges, full code for every step, ` +
    `the failing test first, exact go test -run commands, commit messages; no placeholders. Read only the code the items name ` +
    `(use the graphlume MCP tool or grep -n to find it). Do not commit the plan file. ` +
    `Return planPath, the current HEAD (git rev-parse HEAD) as base, and the ordered task list (effort "low" for mechanical edits).`,
    { label: `plan ${b}`, phase: ph, schema: PLAN })
  if (!plan) return { batch: b, ok: false, stage: 'plan' }
  if (base0) plan.base = base0 // review the whole batch, including tasks committed before this run

  const done = []
  const skipBelow = (args && args.fromBatch === b && args.fromTask) ? args.fromTask : 1
  if (skipBelow > 1) log(`Batch ${b}: tasks before ${skipBelow} are already committed; starting at task ${skipBelow}.`)
  for (const t of plan.tasks) {
    if (t.n < skipBelow) continue
    const r = await agent(
      `${RULES}\nImplement Task ${t.n} ("${t.title}") of ${plan.planPath} exactly as written, step by step, then commit. ` +
      `If a step is wrong for the code as it is now, make the smallest correct change and say so in note. ` +
      `Do not start other tasks. Return n, ok, commit sha, the test command you ran with its result, note.`,
      { label: `b${b} task ${t.n}`, phase: ph, schema: DONE, effort: t.effort === 'low' ? 'low' : undefined })
    done.push(r)
    if (!r || !r.ok) { log(`Batch ${b} task ${t.n} did not finish; stopping.`); return { batch: b, ok: false, stage: 'implement', plan: plan.planPath, base: plan.base, tasks: done } }
  }

  const review = await agent(
    `Repo /Users/satyendra/Documents/AI-TOOLS/graphlume. Review git diff ${plan.base}..HEAD for correctness bugs, broken invariants ` +
    `(master plan docs/superpowers/plans/2026-12-06-v1.1.0-master.md section 1), missing or weak tests, network use in tests, and security problems. ` +
    `Read only the diff and the lines around it. Report only real problems, severity important or nit.`,
    { label: `review ${b}`, phase: ph, schema: FINDINGS })
  let findings = (review ? review.findings : []).filter((f) => f.severity === 'important')
  for (let round = 1; round <= 2 && findings.length; round++) {
    await agent(`${RULES}\nFix these review findings with a failing test first where it applies, one commit:\n` + JSON.stringify(findings),
      { label: `b${b} fix ${round}`, phase: ph })
    const rr = await agent(`Repo /Users/satyendra/Documents/AI-TOOLS/graphlume. Re-review git diff ${plan.base}..HEAD for these findings only; return those still present:\n` + JSON.stringify(findings),
      { label: `b${b} re-review ${round}`, phase: ph, schema: FINDINGS })
    findings = (rr ? rr.findings : []).filter((f) => f.severity === 'important')
  }

  const verifyPrompt = `Repo /Users/satyendra/Documents/AI-TOOLS/graphlume. Run the batch ${b} verification and report: ${B.verify}. ` +
    `Run long suites with a generous timeout and read the full result (do not pipe through tail). Do not fix anything; list failing tests by name with one line each.`
  let verify = await agent(verifyPrompt, { label: `verify ${b}`, phase: ph, schema: VERIFY })
  if (!verify || !verify.ok) {
    await agent(`${RULES}\nBatch ${b} verification failed:\n${JSON.stringify(verify)}\nFind the cause (superpowers:systematic-debugging) and fix it with the smallest correct change, one commit. ` +
      `If a failure is pre-existing or unrelated to git diff ${plan.base}..HEAD, do not change it; say so.`, { label: `b${b} verify fix`, phase: ph })
    verify = await agent(verifyPrompt, { label: `re-verify ${b}`, phase: ph, schema: VERIFY })
  }
  const ok = !!(verify && verify.ok)
  if (findings.length) log(`Batch ${b}: ${findings.length} important finding(s) still open.`)
  return { batch: b, ok, plan: plan.planPath, base: plan.base, tasks: done, openFindings: findings, verify }
}

const results = []
const fromBatch = (args && args.fromBatch) || 1
for (const B of BATCHES) {
  if (B.n < fromBatch) continue
  const r = await runBatch(B)
  results.push(r)
  log(`Batch ${B.n} (${B.name}): ${r.ok ? 'done' : 'stopped at ' + (r.stage || 'verify')}`)
  if (!r.ok) break
}
return results