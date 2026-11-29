'use strict';
// GraphLume's driver for svelte2tsx (internal/pipeline/svelteshadow.go).
//
//   node svelte2tsx.cjs <svelte2tsx package directory> <work directory>
//
// <work>/manifest.json lists the components:
//   [{"n": 0, "filename": "src/Counter.svelte", "ts": true}, ...]
// Component n's text is <work>/in/<n>.svelte. For each, <work>/out/<n>.ts gets
// the TypeScript svelte2tsx makes of it and <work>/out/<n>.map.json the source
// map from that text back to the component. A component svelte2tsx refuses
// gets neither, and one line on stderr. Nothing is read from or written to the
// repository, and nothing of it runs: a component is parsed, not executed.
const fs = require('fs');
const path = require('path');

const [moduleDir, work] = process.argv.slice(2);
const { svelte2tsx } = require(moduleDir);
const jobs = JSON.parse(fs.readFileSync(path.join(work, 'manifest.json'), 'utf8'));
const out = path.join(work, 'out');
fs.mkdirSync(out, { recursive: true });
for (const job of jobs) {
	const source = fs.readFileSync(path.join(work, 'in', job.n + '.svelte'), 'utf8');
	try {
		const result = svelte2tsx(source, { filename: job.filename, isTsFile: job.ts, mode: 'ts' });
		fs.writeFileSync(path.join(out, job.n + '.ts'), result.code);
		fs.writeFileSync(path.join(out, job.n + '.map.json'), JSON.stringify(result.map));
	} catch (err) {
		const message = String((err && err.message) || err).split('\n')[0];
		process.stderr.write(job.filename + ': ' + message + '\n');
	}
}
