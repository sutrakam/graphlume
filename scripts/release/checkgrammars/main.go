// Command checkgrammars fails when a built GraphLume binary contains one of the
// grammars GraphLume does not ship: caddy, disassembly and jq (GPL-3.0) and nim
// (MPL-2.0). The release runs it on every binary it built.
//
//	go run ./scripts/release/checkgrammars BINARY...
//	go run ./scripts/release/checkgrammars -blobs DIR BINARY...
//
// It looks for two things in the file's bytes, whatever the platform it was
// built for:
//
//   - the grammar's table itself: the bytes of gotreesitter's
//     grammars/grammar_blobs/<name>.bin, which a build embeds whole. They are
//     read from the gotreesitter module go.mod pins (or from -blobs DIR);
//   - what the Go linker leaves behind when the grammar's code is compiled in:
//     the embedded file's name, the source file of its scanner, and the name of
//     its loader function. These survive -trimpath and -ldflags "-s -w".
//
// A binary built without the tags scripts/grammar-tags.sh prints fails on all
// four. The language's name alone ("nim", "jq") is not looked for: file-name
// tables and this program's own list contain it in every build.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const module = "github.com/odvcencio/gotreesitter"

// excluded are the grammars GraphLume does not ship and the licence each is
// left out for. It repeats internal/grammarset's list (a test holds the two
// equal) so that this program does not itself link gotreesitter's grammars.
var excluded = []struct{ name, licence string }{
	{"caddy", "GPL-3.0"},
	{"disassembly", "GPL-3.0"},
	{"jq", "GPL-3.0"},
	{"nim", "MPL-2.0"},
}

// finding is one trace of an excluded grammar in a binary.
type finding struct {
	grammar string
	what    string
}

// markers are the strings a build leaves in the binary when it compiles the
// grammar in.
func markers(name string) []string {
	out := []string{
		"grammar_blobs/" + name + ".bin",
		"grammars." + strings.ToUpper(name[:1]) + name[1:] + "Language",
	}
	// jq has no hand-ported scanner; the other three do.
	if name != "jq" {
		out = append(out, "grammars/runtime/"+name+"_scanner.go")
	}
	return out
}

// scan returns every trace of the named grammars in a binary's bytes. tables
// holds each grammar's table; a grammar with no table is checked by its
// markers alone.
func scan(binary []byte, names []string, tables map[string][]byte) []finding {
	var found []finding
	for _, name := range names {
		if table := tables[name]; len(table) > 0 && bytes.Contains(binary, table) {
			found = append(found, finding{name, fmt.Sprintf("the grammar table (%d bytes of %s.bin)", len(table), name)})
		}
		for _, m := range markers(name) {
			if bytes.Contains(binary, []byte(m)) {
				found = append(found, finding{name, "the string " + m})
			}
		}
	}
	return found
}

// blobDir is the directory gotreesitter keeps its grammar tables in, for the
// version go.mod pins.
func blobDir() (string, error) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", module).Output()
	if err != nil {
		return "", fmt.Errorf("go list -m %s: %w", module, err)
	}
	dir := strings.TrimSpace(string(out))
	if dir == "" {
		return "", fmt.Errorf("%s is not downloaded; run `go mod download`", module)
	}
	return filepath.Join(dir, "grammars", "grammar_blobs"), nil
}

func run(args []string) error {
	flags := flag.NewFlagSet("checkgrammars", flag.ContinueOnError)
	blobs := flags.String("blobs", "", "directory holding <name>.bin for each excluded grammar (default: the pinned gotreesitter module)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() == 0 {
		return fmt.Errorf("usage: checkgrammars [-blobs DIR] BINARY [BINARY ...]")
	}
	dir := *blobs
	if dir == "" {
		var err error
		if dir, err = blobDir(); err != nil {
			return err
		}
	}
	var names []string
	licences := map[string]string{}
	for _, e := range excluded {
		names = append(names, e.name)
		licences[e.name] = e.licence
	}
	tables := map[string][]byte{}
	for _, name := range names {
		// A table that is missing is an error, not a pass: without it the check
		// would rest on the strings alone and say nothing about the bytes.
		table, err := os.ReadFile(filepath.Join(dir, name+".bin")) //nolint:gosec // G304: the release script names the files to read
		if err != nil {
			return fmt.Errorf("the %s grammar table to look for: %w", name, err)
		}
		if len(table) == 0 {
			return fmt.Errorf("the %s grammar table in %s is empty", name, dir)
		}
		tables[name] = table
	}

	failed := false
	for _, path := range flags.Args() {
		binary, err := os.ReadFile(path) //nolint:gosec // G304: the release script names the files to read
		if err != nil {
			return err
		}
		found := scan(binary, names, tables)
		if len(found) == 0 {
			fmt.Printf("ok    %s: none of %s\n", path, strings.Join(names, ", "))
			continue
		}
		failed = true
		for _, f := range found {
			fmt.Printf("FAIL  %s: contains the %s grammar (%s): %s\n", path, f.grammar, licences[f.grammar], f.what)
		}
	}
	if failed {
		return fmt.Errorf("a binary contains a grammar GraphLume does not ship; build with -tags \"$(scripts/grammar-tags.sh)\"")
	}
	return nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "checkgrammars:", err)
		os.Exit(1)
	}
}
