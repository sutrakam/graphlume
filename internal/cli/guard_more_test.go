package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/internal/diffguard"
)

// guardJSON is the report of guard diff with args.
func guardJSON(t *testing.T, root string, args ...string) guardDiffOutput {
	t.Helper()
	out, _ := run(t, root, append([]string{"--json", "guard", "diff"}, args...)...)
	var rep guardDiffOutput
	if err := json.Unmarshal([]byte(out[:strings.LastIndex(out, "}")+1]), &rep); err != nil {
		t.Fatalf("guard diff %v: %v\n%s", args, err, out)
	}
	return rep
}

func guardRules(rep guardDiffOutput) map[string]int {
	out := map[string]int{}
	for _, f := range rep.Findings {
		out[f.RuleID+" "+f.SymbolKey]++
	}
	return out
}

// TestGuardReportsTheFunctionsThatChanged: only the function edited counts
// for the blast radius, the invariants it is under are named, a linked test
// changed with it clears it, and --staged reads the index.
func TestGuardReportsTheFunctionsThatChanged(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	const pay = "package pay\n\nfunc Settle() int { return 1 }\n\nfunc Refund() int { return 2 }\n"
	var users strings.Builder
	users.WriteString("package pay\n")
	for _, n := range []string{"A", "B", "C"} {
		users.WriteString("\nfunc " + n + "() int { return Settle() + Refund() }\n")
	}
	const tests = "package pay\n\nfunc TestSettle() { Settle() }\n"
	writeFiles(t, root, map[string]string{"pay/pay.go": pay, "pay/users.go": users.String(), "pay/pay_test.go": tests, "go.mod": "module x\n\ngo 1.22\n"})
	gitRepo(t, root, nil)
	for _, args := range [][]string{{"init"}, {"index"},
		{"invariant", "add", "--target", "pay/pay.go::Settle", "--title", "Settle runs once", "--body", "b", "--severity", "block"},
		{"invariant", "add", "--target", "pay/pay.go::Refund", "--title", "Refund is idempotent", "--body", "b"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	write := func(rel, text string) {
		t.Helper()
		must(t, os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte(text), 0o600))
	}

	write("pay/pay.go", strings.Replace(pay, "return 1", "return 10", 1))
	got := guardRules(guardJSON(t, root, "--threshold", "2"))
	blast, inv := diffguard.RuleUncoveredBlastRadius, diffguard.RuleInvariantInScope
	if got[blast+" pay/pay.go::Settle"] != 1 || got[blast+" pay/pay.go::Refund"] != 0 {
		t.Errorf("blast radius of an edit to Settle: %v", got)
	}
	if got[inv+" pay/pay.go::Settle"] != 1 || got[inv+" pay/pay.go::Refund"] != 0 {
		t.Errorf("invariants of an edit to Settle: %v", got)
	}

	if rep := guardJSON(t, root, "--staged"); len(rep.Findings) != 0 || rep.FilesChecked != 0 {
		t.Errorf("nothing is staged, yet: %+v", rep)
	}

	write("pay/pay_test.go", tests+"\nfunc TestSettleTwice() { Settle() }\n")
	if got := guardRules(guardJSON(t, root, "--threshold", "2")); got[blast+" pay/pay.go::Settle"] != 0 {
		t.Errorf("a linked test changed with it, and Settle is still reported: %v", got)
	}

	// Staged: a credential in a file no grammar reads, then taken out of the
	// working tree. The commit would still hold it.
	write("deploy.conf", "aws_access_key_id = AKIA"+"Q3EGRTLXP7ZWM5NV\n")
	gitRun(t, root, "add", "deploy.conf")
	write("deploy.conf", "# the key is in the vault\n")
	rep := guardJSON(t, root, "--staged")
	if len(rep.Findings) != 1 || rep.Findings[0].RuleID != diffguard.RuleSecretAdded || rep.BlockCount != 1 {
		t.Errorf("a staged credential: %+v", rep)
	}
	if got := guardRules(guardJSON(t, root)); got[diffguard.RuleSecretAdded+" "] != 0 {
		t.Errorf("the working tree has no credential: %v", got)
	}
}

// TestPostToolEditNamesInvariants: an edit to a function an approved invariant
// is about repeats the invariant; an edit beside it does not.
func TestPostToolEditNamesInvariants(t *testing.T) {
	parallelTest(t)
	root := hookProject(t)
	charge := filepath.Join(root, "billing", "charge.go")
	if out, err := run(t, root, "invariant", "add", "--target", "billing/charge.go::ChargeCard", "--title", "Never retry a declined card", "--body", "Ask first.", "--severity", "block"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	const head = "package billing\n\n// ChargeCard charges a card once.\nfunc ChargeCard(amount int) error {\n\t"
	must(t, os.WriteFile(charge, []byte(head+"return retryCharge(amount)\n}\n\nfunc retryCharge(amount int) error { panic(amount) }\n"), 0o600))
	if out := postToolEdit(t, hookUntimed(), root, "Edit", charge); strings.Contains(out, "Never retry") {
		t.Errorf("an edit to retryCharge repeats ChargeCard's invariant: %s", out)
	}
	must(t, os.WriteFile(charge, []byte(head+"if amount == 0 {\n\t\treturn nil\n\t}\n\treturn retryCharge(amount)\n}\n\nfunc retryCharge(amount int) error { return nil }\n"), 0o600))
	if out := postToolEdit(t, hookUntimed(), root, "Edit", charge); !strings.Contains(out, "an approved invariant covers this edit (block, billing/charge.go::ChargeCard): Never retry a declined card. Ask first.") {
		t.Errorf("the invariant is not named: %q", out)
	}
}

// TestGuardReportsFormsAndRemovals: an arrow function that changed and a
// function that was taken away are reported with their callers, and the one
// left alone beside them is not.
func TestGuardReportsFormsAndRemovals(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	const auth = "export const authorize = (u) => {\n  return u.ok;\n};\nexport function gone(u) {\n  return u.no;\n}\nexport function same(u) {\n  return u.id;\n}\n"
	files := map[string]string{"src/auth.js": auth}
	for _, n := range []string{"a", "b", "c"} {
		files["src/"+n+".js"] = "import { authorize, gone, same } from './auth.js';\nexport function " + n + "(u) {\n  return authorize(u) && gone(u) && same(u);\n}\n"
	}
	writeFiles(t, root, files)
	gitRepo(t, root, nil)
	for _, args := range [][]string{{"init"}, {"index"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	head := strings.Replace(auth, "return u.ok", "return true", 1)
	head = strings.Replace(head, "export function gone(u) {\n  return u.no;\n}\n", "", 1)
	must(t, os.WriteFile(filepath.Join(root, "src", "auth.js"), []byte(head), 0o600))
	got := guardRules(guardJSON(t, root, "--threshold", "2"))
	blast := diffguard.RuleUncoveredBlastRadius + " src/auth.js::"
	if got[blast+"authorize"] != 1 || got[blast+"gone"] != 1 || got[blast+"same"] != 0 {
		t.Errorf("findings: %v", got)
	}
}

// TestGuardSecretsInRenamesAndEnvFiles: a file that only moved adds nothing,
// and a staged .env is not passed over.
func TestGuardSecretsInRenamesAndEnvFiles(t *testing.T) {
	parallelTest(t)
	root := t.TempDir()
	conf := "KEY = 'AKIA" + "Q3EGRTLXP7ZWM5NV'\nHOST = 'a'\nPORT = 1\nNAME = 'b'\n"
	writeFiles(t, root, map[string]string{"conf.py": conf})
	gitRepo(t, root, nil)
	must(t, os.MkdirAll(filepath.Join(root, "sub"), 0o750))
	gitRun(t, root, "mv", "conf.py", "sub/conf.py")
	if rep := guardJSON(t, root, "--staged"); len(rep.Findings) != 0 {
		t.Errorf("a renamed file: %+v", rep.Findings)
	}
	writeFiles(t, root, map[string]string{".env": "DB_PASSWORD=q8Zr!t2LmX9\n", ".env.example": "DB_PASSWORD=changeme\n"})
	gitRun(t, root, "add", "-f", ".env", ".env.example")
	rep := guardJSON(t, root, "--staged")
	if rep.BlockCount != 1 || len(rep.Findings) != 1 || rep.Findings[0].FilePath != ".env" || strings.Contains(rep.Findings[0].Message, "q8Zr") || len(rep.Skipped) != 0 {
		t.Errorf("a staged .env: %+v", rep)
	}
}
