package infer

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// ripgrep crates/core: `mod version;` in flags/doc/mod.rs, `mod messages;` in
// main.rs and `mod stats;` in printer/src/lib.rs are package symbols. Before
// they were, `version::generate_digits()`, `crate::messages::set_messages()`
// and `stats.add_matches()` bound by the module's file and by the value's
// method; with the declarations as definitions all three went unbound
// (ripgrep: 23 call edges, every one of them correct, 20 of them proved by
// rust-analyzer). A `mod name;` is not where its functions are; an inline
// `mod name { ... }` is, and keeps binding.
func TestARustModDeclarationDoesNotHideTheModulesFile(t *testing.T) {
	const (
		help    = "crates/core/flags/doc/help.rs"
		docMod  = "crates/core/flags/doc/mod.rs"
		version = "crates/core/flags/doc/version.rs"
		mainRs  = "crates/core/main.rs"
		msgs    = "crates/core/messages.rs"
		lib     = "crates/printer/src/lib.rs"
		std     = "crates/printer/src/standard.rs"
		statsRs = "crates/printer/src/stats.rs"
	)
	idx := map[string][]registry.SymbolIndexEntry{
		"version":         {def(1, "package", docMod, "version", 2)},
		"generate_digits": {def(2, "function", version, "generate_digits", 3)},
		"messages":        {def(3, "package", mainRs, "messages", 4), def(4, "function", msgs, "messages", 5)},
		"set_messages":    {def(5, "function", msgs, "set_messages", 5)},
		"stats":           {def(6, "package", lib, "stats", 6)},
		"Stats":           {def(7, "class", statsRs, "Stats", 7)},
		"add_matches":     {def(8, "method", statsRs, "Stats.add_matches", 7)},
		"inline":          {def(9, "package", help, "inline", 1)},
		"helper":          {def(10, "function", help, "inline.helper", 1), def(11, "function", version, "helper", 3)},
	}
	files := []string{help, docMod, version, mainRs, msgs, lib, std, statsRs}
	r := New(idx, Options{Layout: NewLayout(files, nil)})

	fr := registry.FileRefs{
		FileID: 1, Path: help, Language: "rust",
		Refs: []registry.Reference{
			callRef(1, "generate_digits", model.ReceiverScope, "version", 38),
			callRef(2, "helper", model.ReceiverScope, "inline", 40),
		},
	}
	_, outs, _ := resolveOne(t, r, fr)
	if outs[1].SymbolID != 2 {
		t.Errorf("version::generate_digits(): %+v, want version.rs's function (2)", outs[1])
	}
	if outs[2].SymbolID != 10 {
		t.Errorf("inline::helper(): %+v, want the inline module's own function (10)", outs[2])
	}

	fr = registry.FileRefs{
		FileID: 4, Path: mainRs, Language: "rust",
		Refs: []registry.Reference{callRef(1, "set_messages", model.ReceiverScope, "crate::messages", 117)},
	}
	_, outs, _ = resolveOne(t, r, fr)
	if outs[1].SymbolID != 5 {
		t.Errorf("crate::messages::set_messages(): %+v, want messages.rs's function (5)", outs[1])
	}

	fr = registry.FileRefs{
		FileID: 8, Path: std, Language: "rust",
		Refs: []registry.Reference{callRef(1, "add_matches", model.ReceiverName, "stats", 790)},
	}
	_, outs, _ = resolveOne(t, r, fr)
	if outs[1].SymbolID != 8 {
		t.Errorf("stats.add_matches(): %+v, want Stats.add_matches (8): a module is never reached with a dot", outs[1])
	}
}
