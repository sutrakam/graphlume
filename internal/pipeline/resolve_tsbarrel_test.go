package pipeline

import (
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestTypeScriptBarrelFile follows a named import through a barrel that is a
// file rather than a directory's index: `import { isJSON } from
// '../src/dec/decorators'`, where decorators.ts defines nothing and says
// `export * from './IsJSON'`. The name is bound through the re-export chain,
// at high, to the one module-level definition it reaches.
//
// What it must not do: bind a name two re-exported files both define (`both`),
// a name the barrel's named export does not list (`hidden` lives in a file the
// barrel exports only `shown` from), or a name in a file the barrel never
// mentions (`stray`), on the strength of the barrel.
func TestTypeScriptBarrelFile(t *testing.T) {
	got := langEdges(t, map[string]string{
		"src/dec/IsJSON.ts": `export function isJSON(v: unknown): boolean { return typeof v === 'string' }
export function both(): number { return 1 }
`,
		"src/dec/IsInt.ts": `export function isInt(v: unknown): boolean { return typeof v === 'number' }
export function both(): number { return 2 }
`,
		"src/dec/named.ts": `export function shown(): number { return 3 }
export function hidden(): number { return 4 }
`,
		"src/dec/deep/leaf.ts": `export function leafFn(): number { return 5 }
`,
		"src/dec/deep/inner.ts": `export * from './leaf'
`,
		"src/dec/stray.ts": `export function stray(): number { return 6 }
export function helper(): number { return 7 }
`,
		"src/dec/decorators.ts": `export * from './IsJSON'
export * from './IsInt'
export { shown } from './named'
export * from './deep/inner'
`,
		"test/a.spec.ts": `import { isJSON, isInt, both, shown, hidden, leafFn, stray } from '../src/dec/decorators'

export function run(): void {
  isJSON('x')
  isInt(1)
  both()
  shown()
  hidden()
  leafFn()
  stray()
}
`,
	})
	high := model.ConfidenceHigh
	wants := []want{
		{"test/a.spec.ts:run", "src/dec/IsJSON.ts:isJSON", high},
		{"test/a.spec.ts:run", "src/dec/IsInt.ts:isInt", high},
		{"test/a.spec.ts:run", "src/dec/named.ts:shown", high},
		{"test/a.spec.ts:run", "src/dec/deep/leaf.ts:leafFn", high},
	}
	for _, e := range got {
		if e.Src != "test/a.spec.ts:run" || !e.Confidence.AtLeast(model.ConfidenceMedium) {
			continue
		}
		switch e.Dst {
		case "src/dec/IsJSON.ts:both", "src/dec/IsInt.ts:both", "src/dec/named.ts:hidden", "src/dec/stray.ts:stray":
			t.Errorf("edge %s -> %s at %s (%s): the barrel does not say so", e.Src, e.Dst, e.Confidence, e.Reason)
		}
	}
	scoreEdges(t, got, wants, nil, []want{
		{Src: "test/a.spec.ts:run", Dst: "src/dec/"},
	})
}
