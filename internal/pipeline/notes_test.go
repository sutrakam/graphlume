package pipeline

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
)

// TestNotesResolveNothingAgain: notes and data files named as modules the code
// imports, as receivers and as its own files come and go without a file
// resolved again, and the rows are those of a full index. A code file of the
// same name does resolve its importers.
func TestNotesResolveNothingAgain(t *testing.T) {
	tree := map[string]string{
		"py/app.py":       "import yaml\nfrom util import helper\n\ndef run(client):\n    client.send(yaml.load('x'))\n    return helper()\n",
		"py/util.py":      "def helper():\n    return 1\n",
		"web/app.ts":      "import React from 'react';\nimport { load } from './load';\nexport function App() { return React.createElement(load()); }\n",
		"web/load.ts":     "export function load() { return 'a'; }\n",
		"rs/Cargo.toml":   "[package]\nname = \"rs\"\n",
		"rs/src/lib.rs":   "use std::collections::HashMap;\npub mod items;\npub fn go(items: HashMap<String, u32>) { items.len(); items::list(); }\n",
		"rs/src/items.rs": "pub fn list() {}\n",
	}
	notes := treeWith(tree, "docs/yaml.md", "# Yaml\n\nCall load.\n")
	for p, body := range map[string]string{
		"docs/react.md": "# React\n", "docs/load.md": "# load\n", "docs/util.txt": "helper\n", "docs/client.rst": "Client\n======\n",
		"docs/items.yaml": "a: 1\n", "docs/collections.toml": "a = 1\n", "docs/self.csv": "a,b\n",
	} {
		notes[p] = body
	}
	check := func(name string, from, to map[string]string, again bool) {
		t.Run(name, func(t *testing.T) {
			tr := &SelectionTrace{}
			inc := oracleFull(t, from, false)
			stats := inc.refreshTo(from, to, false, tr)
			full := oracleFull(t, to, false)
			core, _ := registry.OracleSectionNames()
			for _, s := range inc.oracle(registry.OracleOptions{}).Diff(full.oracle(registry.OracleOptions{})) {
				for _, c := range core {
					if s == c {
						t.Errorf("%s", rowDiff(s, inc.oracleRows(s, registry.OracleOptions{}), full.oracleRows(s, registry.OracleOptions{})))
					}
				}
			}
			var old []string // resolved again without having changed
			for _, p := range stats.ReResolvedPaths {
				if from[p] == to[p] {
					old = append(old, p)
				}
			}
			if (len(old) > 0) != again {
				t.Errorf("resolved again: %v; selected %v", old, tr.Rules())
			}
		})
	}
	check("added", tree, notes, false)
	check("removed", notes, tree, false)
	check("a module added", tree, treeWith(tree, "py/yaml.py", "def load(x):\n    return x\n"), true)
	check("a manifest added", tree, treeWith(tree, "web/package.json", "{\"name\":\"web\"}\n"), true)
	check("a manifest that is text", tree, treeWith(tree, "py/requirements.txt", "yaml\n"), true)
}
