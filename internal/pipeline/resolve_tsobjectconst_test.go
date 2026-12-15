package pipeline

import (
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestScriptObjectConstantMembers: a top-level constant whose value is an
// object literal of functions is a namespace the file defines,
//
//	const c = { bold: (s) => ..., red: function (s) { ... } }
//	c.bold(x)
//
// and each function-valued entry is a method of it, as `c.bold = (s) => ...`
// written as a statement already is. An object literal anywhere else (an
// argument, a value inside a function) defines nothing.
func TestScriptObjectConstantMembers(t *testing.T) {
	got := langEdges(t, map[string]string{
		"scripts/release.ts": `const c = {
  bold: (s: string) => '[' + s + ']',
  red: function (s: string) { return s },
}

export const helpers = {
  shout: (s: string) => s.toUpperCase(),
}

function configure(o: object): void {}

function main(): void {
  const local = { quiet: (s: string) => s }
  configure({ loud: (s: string) => s })
  console.log(c.bold('a'), c.red('b'), helpers.shout('d'), local.quiet('e'))
}

main()
`,
	})
	medium := model.ConfidenceMedium
	wants := []want{
		{"scripts/release.ts:main", "scripts/release.ts:c.bold", medium},
		{"scripts/release.ts:main", "scripts/release.ts:c.red", medium},
		{"scripts/release.ts:main", "scripts/release.ts:helpers.shout", medium},
	}
	for _, e := range got {
		switch {
		case e.Dst == "scripts/release.ts:quiet", e.Dst == "scripts/release.ts:loud",
			e.Dst == "scripts/release.ts:local.quiet":
			t.Errorf("edge %s -> %s: an object literal inside a function defines nothing", e.Src, e.Dst)
		}
	}
	scoreEdges(t, got, wants, nil, []want{
		{Src: "", Dst: "scripts/release.ts:main"},
		{Src: "", Dst: "scripts/release.ts:configure"},
	})
}

// TestScriptConditionalFunctionConstant: `const run = dry ? dryRun : exec`
// holds one of two functions, and a file that invokes it by name calls it like
// a function, as it does a constant that holds what a call returned. A
// conditional of anything but two names (`cond ? 1 : 2`) stays no definition.
func TestScriptConditionalFunctionConstant(t *testing.T) {
	got := langEdges(t, map[string]string{
		"scripts/release.ts": `const isDryRun = process.argv.includes('--dry')
function dryRun(cmd: string): void { console.log(cmd) }
function exec(cmd: string): void { console.log(cmd) }
const runIfNotDry = isDryRun ? dryRun : exec
const level = isDryRun ? 1 : 2

export function main(): void {
  runIfNotDry('pnpm')
}
`,
	})
	wants := []want{
		{"scripts/release.ts:main", "scripts/release.ts:runIfNotDry", model.ConfidenceHigh},
	}
	for _, e := range got {
		if e.Dst == "scripts/release.ts:level" {
			t.Errorf("edge %s -> %s: a conditional of two values is no definition", e.Src, e.Dst)
		}
	}
	scoreEdges(t, got, wants, nil, nil)
}
