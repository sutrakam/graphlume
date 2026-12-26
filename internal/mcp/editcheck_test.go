package mcp

import (
	"context"
	"os"
	"strings"
	"testing"
)

// Every editor refuses new code that stands for code it leaves out, and code
// that does not parse, on a dry run too, and writes nothing. replace_body and
// insert_after once wrote both.
func TestEditorsRefusePlaceholdersAndBrokenCode(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	for name, c := range map[string]struct {
		args editArgs
		code string
	}{
		"edit placeholder":    {editArgs{Action: "edit_symbol", Name: "Add", Content: "\t// ... existing code ...\n\treturn a + b"}, "placeholder"},
		"replace placeholder": {editArgs{Action: "replace_body", Name: "Add", Content: "\t// rest of the function unchanged\n\treturn a"}, "placeholder"},
		"batch placeholder": {editArgs{Action: "batch_edit", Edits: []batchEditItem{
			{Name: "Add", Content: "\treturn b + a"}, {Name: "Multiply", Content: "\t// ...\n\treturn a"}}}, "placeholder"},
		"replace broken": {editArgs{Action: "replace_body", Name: "Add", Content: "\treturn a + (b"}, "syntax_error"},
		"insert broken":  {editArgs{Action: "insert_after", Name: "Add", Content: "func Sub(a, b int) int {"}, "syntax_error"},
	} {
		for _, dry := range []bool{true, false} {
			srv, file := editFixture(t, &countingRefresher{})
			c.args.DryRun = dry
			res, _, err := srv.graphlumeEdit(ctx, nil, c.args)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if res == nil || !res.IsError || !strings.Contains(resultText(res), "error_code: "+c.code) {
				t.Errorf("%s (dry_run %v): not refused as %s:\n%s", name, dry, c.code, resultText(res))
			}
			if got, _ := os.ReadFile(file); string(got) != editInitialContent {
				t.Errorf("%s: a refused edit changed the file:\n%s", name, got)
			}
		}
	}
}

func TestPlaceholderLines(t *testing.T) {
	parallelTest(t)
	for _, l := range []string{
		"// ...", "\t// ... existing code ...", "# ... rest of function ...", "/* ... */", "  # existing code here",
		"// rest of the code unchanged", "<!-- existing code ... -->", "-- ... remaining columns", "// … unchanged",
		"// your code here", "# implementation goes here", "{/* ... rest of JSX ... */}",
	} {
		if len(placeholders(l)) != 1 {
			t.Errorf("%q is not taken for a placeholder", l)
		}
	}
	for _, l := range []string{
		"// The rest of the function handles retries.", "// Rest of the body handles retries, then returns.", "x := append(a, b...) // ...",
		"...", "    ...", "#!/bin/sh", "// Same as above, but for writes.", "// previous implementation used a map...",
		"// TODO: implement backoff once the client supports it", "*p = existing", "// existing code paths call this twice",
		"// e.g. a, b, ...", "// Existing callers pass nil.",
		"// TODO: implement", "# existing logic", "# remaining logic", "// original implementation", " *   ...",
	} {
		if got := placeholders(l); len(got) != 0 {
			t.Errorf("%q is taken for a placeholder", l)
		}
	}
	// One the file already had may stay, and moving it is no new one.
	if got := newPlaceholder("// ...\na\n", "a\n// ...\n"); got != "" {
		t.Errorf("a placeholder that was there is refused: %q", got)
	}
}

func TestEditNamesTheSymbolItRead(t *testing.T) {
	parallelTest(t)
	ctx := context.Background()
	srv, file := editFixture(t, &countingRefresher{})
	hash := symbolHash(editInitialContent, 3, 5)
	for _, args := range []editArgs{
		{Action: "edit_symbol", Name: "Add", Content: "\treturn b + a"},
		{Action: "replace_body", Name: "Add", Content: "\treturn b + a"},
		{Action: "insert_after", Name: "Add", Content: "func Sub(a, b int) int { return a - b }"},
		{Action: "safe_delete", Name: "Add"},
		{Action: "batch_edit", Edits: []batchEditItem{{Name: "Add", Content: "\treturn b + a", Hash: "0000000000000000"}}},
	} {
		args.Hash = "0000000000000000"
		res, _, err := srv.graphlumeEdit(ctx, nil, args)
		if err != nil || !res.IsError || !strings.Contains(resultText(res), "error_code: symbol_changed") {
			t.Errorf("%s with another symbol's hash was not refused: %v\n%s", args.Action, err, resultText(res))
		}
	}
	if got, _ := os.ReadFile(file); string(got) != editInitialContent {
		t.Fatalf("a refused edit changed the file:\n%s", got)
	}
	res, _, err := srv.graphlumeEdit(ctx, nil, editArgs{Action: "edit_symbol", Name: "Add", Content: "\treturn b + a", Hash: hash})
	if err != nil || res.IsError {
		t.Fatalf("the right hash was refused: %v\n%s", err, resultText(res))
	}
}

// TestInsertingDeletesNothing: insert_after takes any comment, since no code
// is replaced by it.
func TestInsertingDeletesNothing(t *testing.T) {
	parallelTest(t)
	srv, file := editFixture(t, &countingRefresher{})
	res, _, err := srv.graphlumeEdit(context.Background(), nil, editArgs{Action: "insert_after", Name: "Add",
		Content: "// TODO: implement\n// ...\nfunc Sub(a, b int) int {\n\treturn a - b\n}"})
	if err != nil || res == nil || res.IsError {
		t.Fatalf("%v\n%s", err, resultText(res))
	}
	if got, _ := os.ReadFile(file); !strings.Contains(string(got), "return a - b") {
		t.Errorf("nothing was inserted:\n%s", got)
	}
}
