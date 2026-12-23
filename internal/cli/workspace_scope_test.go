package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// goWorkMonorepo is a Go monorepo of two services and two libraries:
// orders needs money, billing needs ledger, and nothing needs billing.
func goWorkMonorepo(t *testing.T, extra map[string]string) string {
	t.Helper()
	root := isolate(t)
	files := map[string]string{
		"go.work":                  "go 1.22\n\nuse (\n\t./services/orders\n\t./services/billing\n\t./libs/money\n\t./libs/ledger\n)\n",
		"services/orders/go.mod":   "module example.com/orders\n\ngo 1.22\n\nrequire example.com/money v0.0.0\n",
		"services/orders/order.go": "package orders\n\nfunc PlaceOrder() {}\n",
		"services/billing/go.mod":  "module example.com/billing\n\ngo 1.22\n\nrequire example.com/ledger v0.0.0\n",
		"services/billing/bill.go": "package billing\n\nfunc SendInvoice() {}\n",
		"libs/money/go.mod":        "module example.com/money\n\ngo 1.22\n",
		"libs/money/money.go":      "package money\n\nfunc RoundCents() {}\n",
		"libs/ledger/go.mod":       "module example.com/ledger\n\ngo 1.22\n",
		"libs/ledger/ledger.go":    "package ledger\n\nfunc PostEntry() {}\n",
		"tools/release/release.go": "package main\n\nfunc main() {}\n",
	}
	for k, v := range extra {
		files[k] = v
	}
	for path, body := range files {
		full := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	return root
}

// indexedGoFiles lists the .go files the index holds.
func indexedGoFiles(t *testing.T, root string) []string {
	t.Helper()
	out, err := run(t, root, "--json", "query", "SELECT path FROM files WHERE index_run_id = :run AND path LIKE '%.go' ORDER BY path")
	if err != nil {
		t.Fatalf("query: %v\n%s", err, out)
	}
	var v struct {
		Rows []map[string]any `json:"rows"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var paths []string
	for _, r := range v.Rows {
		paths = append(paths, r["path"].(string))
	}
	sort.Strings(paths)
	return paths
}

// TestSparseWorkspaceExcludesSiblingServices: --workspace with a directory
// indexes that service and the library it requires, leaves the sibling
// service and the library only it needs out, and keeps files that belong
// to no member; a name from .graphlume.yml does the same.
func TestSparseWorkspaceExcludesSiblingServices(t *testing.T) {
	parallelTest(t)
	root := goWorkMonorepo(t, map[string]string{
		".graphlume.yml": "workspaces:\n  - name: orders\n    roots: [services/orders]\n",
	})
	want := []string{"libs/money/money.go", "services/orders/order.go", "tools/release/release.go"}

	for _, ws := range []string{"services/orders", "orders"} {
		out, err := run(t, root, "index", "--workspace", ws)
		if err != nil {
			t.Fatalf("index --workspace %s: %v\n%s", ws, err, out)
		}
		if got := indexedGoFiles(t, root); strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("--workspace %s indexed %v, want %v", ws, got, want)
		}
	}

	// Without the flag the whole repository is indexed again.
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if got := indexedGoFiles(t, root); len(got) != 5 {
		t.Fatalf("a full index holds %v", got)
	}
}

// TestWorkspaceFlagRefusals: a name nothing defines and no directory has,
// a root outside the repository, and a repository with no workspace
// manifests are each an error that says why, and nothing is indexed.
func TestWorkspaceFlagRefusals(t *testing.T) {
	parallelTest(t)
	root := goWorkMonorepo(t, nil)
	for ws, want := range map[string]string{
		"nope":  "is not a directory of this repository",
		"../up": "must stay inside the repository",
	} {
		if out, err := run(t, root, "index", "--workspace", ws); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("--workspace %s: err = %v, want %q\n%s", ws, err, want, out)
		}
	}

	plain := isolate(t)
	if err := os.MkdirAll(filepath.Join(plain, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, plain, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if _, err := run(t, plain, "index", "--workspace", "a"); err == nil || !strings.Contains(err.Error(), "no go.work") {
		t.Errorf("a repository with no manifests: err = %v", err)
	}
}
