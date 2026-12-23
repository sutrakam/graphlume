package parse

import (
	"fmt"
	"sort"
	"testing"
)

// destructuredRows lists each call with its kind and, when the parser
// recorded one, the call its value came from.
func destructuredRows(res *Result) []string {
	var out []string
	for _, r := range res.References {
		if !isCallTag(r.Kind) {
			continue
		}
		row := fmt.Sprintf("%s %s at %d", r.Kind, r.Name, r.Range.Start.Line)
		if r.Value.Line != 0 {
			row += fmt.Sprintf(" from %d:%d", r.Value.Line, r.Value.Col)
		}
		out = append(out, row)
	}
	sort.Strings(out)
	return out
}

// `const { updateUser } = useUserStore()` at the top of a module (a Vue
// <script setup>) or in a function holds the member updateUser of what
// useUserStore returns: its call is marked destructured, with the producer's
// position. A renamed member (`{ a: b }`), two members, and a plain const
// holding the whole result are not.
func TestDestructuredMemberCallCarriesItsProducer(t *testing.T) {
	src := `import { useUserStore } from 'src/store/user'
const { updateUser } = useUserStore()
const { a: renamed } = useUserStore()
const { one, two } = useUserStore()
function login() {
  updateUser(null)
  renamed()
  one()
  const { save } = useStore()
  save()
}
`
	wantList(t, "calls", destructuredRows(parse(t, "src/pages/Login.ts", src)), []string{
		"reference.call one at 8",
		"reference.call renamed at 7",
		"reference.call useStore at 9",
		"reference.call useUserStore at 2",
		"reference.call useUserStore at 3",
		"reference.call useUserStore at 4",
		"reference.call.destructured.indirect save at 10 from 9:19",
		"reference.call.destructured.indirect updateUser at 6 from 2:23",
	})
}

// `const userStore = useUserStore()` at the top of a module (a Vue <script
// setup>) is assigned once: a call on userStore in a handler carries the
// producer's position. A module-level `let`, which any code may assign
// again, does not.
func TestModuleConstCallCarriesItsProducer(t *testing.T) {
	src := `import { useUserStore } from 'src/store/user'
const userStore = useUserStore()
let other = useUserStore()
async function onSubmit() {
  await userStore.updateUser(null)
  other.updateUser(null)
}
`
	wantList(t, "calls", destructuredRows(parse(t, "src/pages/Settings.ts", src)), []string{
		"reference.call updateUser at 5 from 2:18",
		"reference.call updateUser at 6",
		"reference.call useUserStore at 2",
		"reference.call useUserStore at 3",
	})
}
