package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/grammarset"
)

// The list this program looks for is the list GraphLume excludes.
func TestExcludedMatchesGrammarset(t *testing.T) {
	var names []string
	for _, e := range excluded {
		names = append(names, e.name)
		if licence, ok := grammarset.ExcludedLicence(e.name); !ok || licence != e.licence {
			t.Errorf("%s: licence %q here, %q (excluded %v) in internal/grammarset", e.name, e.licence, licence, ok)
		}
	}
	if got := strings.Join(grammarset.Excluded(), ","); got != strings.Join(names, ",") {
		t.Errorf("excluded = %v, internal/grammarset excludes %v", names, got)
	}
}

func TestScanFindsATableAndEachMarker(t *testing.T) {
	names := []string{"caddy", "disassembly", "jq", "nim"}
	tables := map[string][]byte{}
	for i, name := range names {
		tables[name] = bytes.Repeat([]byte{byte(0xA0 + i), 0x01, 0x7F}, 40)
	}
	pad := bytes.Repeat([]byte{0}, 64)

	// The names alone, as a file-name table or a list holds them, are no finding.
	clean := append(append([]byte{}, pad...), []byte("caddy\x00disassembly\x00jq\x00nim\x00.nim\x00Caddyfile\x00grammar_blobs/go.bin")...)
	if found := scan(clean, names, tables); len(found) != 0 {
		t.Fatalf("a binary with the names only: %v", found)
	}

	for _, name := range names {
		withTable := append(append(append([]byte{}, pad...), tables[name]...), pad...)
		found := scan(withTable, names, tables)
		if len(found) != 1 || found[0].grammar != name {
			t.Errorf("%s: its table in the binary gave %v", name, found)
		}
		for _, m := range markers(name) {
			withMarker := append(append(append([]byte{}, pad...), []byte(m)...), pad...)
			found := scan(withMarker, names, tables)
			if len(found) != 1 || found[0].grammar != name {
				t.Errorf("%s: the string %q in the binary gave %v", name, m, found)
			}
		}
	}
	if got := len(markers("jq")); got != 2 {
		t.Errorf("jq has %d markers, want 2 (it has no scanner)", got)
	}
}

// A table that cannot be read fails the run: the check does not pass on the
// strings alone.
func TestRunFailsWithoutTheTables(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "graphlume")
	if err := os.WriteFile(bin, []byte("nothing"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-blobs", dir, bin}); err == nil {
		t.Fatal("run passed with no grammar tables to look for")
	}
	for _, e := range excluded {
		if err := os.WriteFile(filepath.Join(dir, e.name+".bin"), []byte("table-of-"+e.name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := run([]string{"-blobs", dir, bin}); err != nil {
		t.Fatalf("a clean binary: %v", err)
	}
	if err := os.WriteFile(bin, []byte("xx table-of-jq xx"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-blobs", dir, bin}); err == nil {
		t.Fatal("run passed a binary that holds the jq table")
	}
}
