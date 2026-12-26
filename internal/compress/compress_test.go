package compress

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"
)

func run(s string) string { return Run(s, Options{}) }

func has(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Errorf("lacks %q:\n%s", w, got)
		}
	}
}

func hasNot(t *testing.T, got string, bad ...string) {
	t.Helper()
	for _, w := range bad {
		if strings.Contains(got, w) {
			t.Errorf("still has %q:\n%s", w, got)
		}
	}
}

func TestEscapesAndOverwritesGo(t *testing.T) {
	got := run("\x1b[31mred\x1b[0m\x1b]0;title\x07 \x1b[2K\x1b[1Aok\x1b(B\rfinal line\r\nnext\x1b[?25l\n10%\r50%\r100% done\n")
	if got != "final line\nnext\n100% done\n[not shown: 3 status lines]" {
		t.Errorf("%q", got)
	}
}

func TestProgressGoesAndResultsStay(t *testing.T) {
	got := run("⠋ building...\n⠙ building…\n[=====>      ] 45%\n█████████░░░ 80% | 12/15\n 35% [######      ] eta 2s\n" +
		"go: downloading golang.org/x/net v0.1.0\nDownloading foo-1.2.whl (1.5 MB)\nReceiving objects:  45% (45/100)\n" +
		"Coverage: 85% of statements\n- a list item\n100% of tests passed\nDownloading is disabled\n")
	if got != "Coverage: 85% of statements\n- a list item\n100% of tests passed\nDownloading is disabled\n[not shown: 8 status lines]" {
		t.Errorf("%q", got)
	}
}

func TestPassingTestsAreCounted(t *testing.T) {
	var b strings.Builder
	for i := range 40 {
		fmt.Fprintf(&b, "=== RUN   TestA%d\n=== PAUSE TestA%d\n=== CONT  TestA%d\n--- PASS: TestA%d (0.00s)\n    --- PASS: TestA%d/sub (0.00s)\n", i, i, i, i, i)
	}
	got := run(b.String() + "PASS\nok  \texample.com/m\t0.2s\n?   \texample.com/n\t[no test files]\n")
	if got != "PASS\nok  \texample.com/m\t0.2s\n[not shown: 80 passing tests, 121 status lines]" {
		t.Errorf("%q", got)
	}
	got = run("tests/test_a.py ....s..x. [ 50%]\n........ [100%]\ntests/test_b.py ..F. [ 75%]\n\n\n\n12 passed in 0.3s\n")
	if got != "tests/test_b.py ..F. [ 75%]\n\n12 passed in 0.3s\n[not shown: 2 status lines]" {
		t.Errorf("%q", got)
	}
	hasNot(t, run(" ✓ src/a.test.ts (3 tests) 4ms\n × src/b.test.ts\n"), "✓")
}

func TestManyPassingPackagesAreOneLine(t *testing.T) {
	var b strings.Builder
	for i := range 30 {
		fmt.Fprintf(&b, "ok  \texample.com/m/p%d\t%d.5s\n", i, i)
	}
	b.WriteString("FAIL\texample.com/m/bad\t0.1s\nok  \texample.com/m/q\t(cached)\nFAIL\n")
	if got := run(b.String()); got != "FAIL\texample.com/m/bad\t0.1s\nok  \t31 packages (slowest example.com/m/p29 29.5s)\nFAIL" {
		t.Errorf("%q", got)
	}
}

// symbols is an index that knows two files.
func symbols(path string, line int, hint string) (string, string) {
	switch {
	case path == "charge_test.go" && strings.HasSuffix(hint, "billing"):
		return "TestCharge", "billing/charge_test.go"
	case strings.HasSuffix(path, "charge.go"):
		return "ChargeCard", "billing/charge.go"
	case strings.HasSuffix(path, "test_pay.py"):
		return "test_pay", "tests/test_pay.py"
	case strings.HasSuffix(path, "pay.test.ts"):
		return "pays", "src/pay.test.ts"
	}
	return "", ""
}

func TestGoBuildDiagnosticsAreGroupedWithTheirDefinitions(t *testing.T) {
	got := Run("# example.com/m/billing\nbilling/charge.go:12:5: undefined: x\nbilling/other.go:3:1: syntax error\nbilling/charge.go:14:2: undefined: y\n", Options{Symbol: symbols})
	want := "# example.com/m/billing\nbilling/charge.go:\n  12:5 in ChargeCard: undefined: x\n  14:2 in ChargeCard: undefined: y\nbilling/other.go:3:1: syntax error"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestGoTestFailuresFindTheirPackage(t *testing.T) {
	out := "=== RUN   TestCharge\n    charge_test.go:12: got 1, want 2\n--- FAIL: TestCharge (0.00s)\nFAIL\nFAIL\texample.com/m/billing\t0.01s\n" +
		"=== RUN   TestOther\n    other_test.go:5: no\n--- FAIL: TestOther (0.00s)\nFAIL\nFAIL\texample.com/m/other\t0.01s\nFAIL\n"
	got := Run(out, Options{Symbol: symbols})
	has(t, got, "[failures by file]\n  billing/charge_test.go: 12 TestCharge\n  other_test.go: 5\n",
		"billing/charge_test.go:12 in TestCharge: got 1, want 2", "--- FAIL: TestCharge", "other_test.go:5: no", "FAIL\texample.com/m/billing")
	// A panic's lines keep their order: they mean something only together.
	p := "panic: boom\n\ngoroutine 1 [running]:\nmain.f(...)\n\t/x/a.go:3 +0x1d\nmain.main()\n\t/x/b.go:9 +0x2\nexit status 2"
	if got := Run(p, Options{Symbol: symbols}); !strings.HasSuffix(got, p) {
		t.Errorf("%s", got)
	}
}

func TestPythonFailures(t *testing.T) {
	out := "=================================== FAILURES ===================================\n" +
		"____ test_pay ____\n\n    def test_pay():\n>       assert pay(1) == 2\nE       assert 1 == 2\n\ntests/test_pay.py:8: AssertionError\n" +
		"____ test_x ____\n\nTraceback (most recent call last):\n  File \"tests/test_x.py\", line 4, in test_x\n    boom()\nValueError: boom\n" +
		"tests/test_x.py:4: ValueError\nFAILED tests/test_pay.py::test_pay - assert 1 == 2\n"
	got := Run(out, Options{Symbol: symbols})
	has(t, got, "[failures by file]", "  tests/test_pay.py: 8 test_pay", "tests/test_pay.py:8 in test_pay: AssertionError",
		"  File \"tests/test_x.py\", line 4, in test_x\n    boom()\nValueError: boom", "E       assert 1 == 2")
}

func TestJavaScriptFailures(t *testing.T) {
	got := Run(" FAIL  src/pay.test.ts > pays\nAssertionError: expected 1 to be 2\n ❯ src/pay.test.ts:14:20\n     12| x\n\n FAIL  src/b.test.ts > b\nError: no\n ❯ src/b.test.ts:3:1\n", Options{Symbol: symbols})
	has(t, got, "[failures by file]\n  src/pay.test.ts: 14 pays\n  src/b.test.ts: 3\n", "AssertionError: expected 1 to be 2")
	got = Run("src/a.ts(3,5): error TS2322: Type 'x'.\nsrc/a.ts(9,1): error TS1005: ';' expected.\n", Options{})
	if got != "src/a.ts:\n  3:5: error TS2322: Type 'x'.\n  9:1: error TS1005: ';' expected." {
		t.Errorf("%q", got)
	}
	got = Run("/r/src/a.js\n  1:10  error  'x' is defined but never used  no-unused-vars\n  4:1   warning  Unexpected console  no-console\n\n/r/src/b.js\n  2:2  error  Bad  rule\n\n3 problems\n", Options{})
	has(t, got, "/r/src/a.js\n  1:10  error  'x'", "[failures by file]\n  /r/src/a.js: 1, 4\n  /r/src/b.js: 2\n", "3 problems")
}

func TestWhatIsNotAPlaceIsLeftAlone(t *testing.T) {
	for _, l := range []string{"12:34:56 started", "http://localhost:8080/x: up", "ratio 1.5:3 ok", "a:b:c", "see README.md for more", "10.20:30 x"} {
		if got := run(l); got != l {
			t.Errorf("%q became %q", l, got)
		}
		if r := Refs(l); len(r) != 0 && l != "http://localhost:8080/x: up" {
			t.Errorf("%q names %+v", l, r)
		}
	}
}

func TestRefs(t *testing.T) {
	for in, want := range map[string]Ref{
		"a/b.go:3:4: undefined: x":                   {Path: "a/b.go", Line: 3, Col: 4, Message: "undefined: x"},
		"    x_test.go:9: bad":                       {Path: "x_test.go", Line: 9, Message: "bad"},
		`C:\src\a.cs:7:1: error CS1002`:              {Path: `C:\src\a.cs`, Line: 7, Col: 1, Message: "error CS1002"},
		"src/a.tsx(3,5): error TS1: m":               {Path: "src/a.tsx", Line: 3, Col: 5, Message: "error TS1: m"},
		`  File "/r/a.py", line 12, in f`:            {Path: "/r/a.py", Line: 12},
		"    at Object.<anonymous> (src/a.js:10:3)":  {Path: "src/a.js", Line: 10, Col: 3},
		"    at file:///r/src/a.mjs:10:3":            {Path: "/r/src/a.mjs", Line: 10, Col: 3},
		"  --> src/main.rs:4:9":                      {Path: "src/main.rs", Line: 4, Col: 9},
		" ❯ src/a.test.ts:12:5":                      {Path: "src/a.test.ts", Line: 12, Col: 5},
		"\t/home/u/m/a.go:33 +0x1d":                  {Path: "/home/u/m/a.go", Line: 33},
		"\x1b[31msrc/a.c:1:2: error: no\x1b[0m":      {Path: "src/a.c", Line: 1, Col: 2, Message: "error: no"},
		"pkg/with space ignored/a.go is not a place": {},
	} {
		got := Refs(in)
		if want == (Ref{}) {
			if len(got) != 0 {
				t.Errorf("%q names %+v", in, got)
			}
			continue
		}
		if len(got) != 1 || got[0] != want {
			t.Errorf("%q: %+v, want %+v", in, got, want)
		}
	}
}

func TestDeduplicate(t *testing.T) {
	got := strings.Join(Deduplicate([]string{"same", "same", "same", "other", "2026-01-01 WARN retrying", "x", "2026-01-01 WARN retrying",
		"y", "2026-01-01 WARN retrying", "x", "}", "}", "}", "", "", "    at f (a.js:1:2)", "z", "    at f (a.js:1:2)"}), "\n")
	want := "same [repeated 3x]\nother\n2026-01-01 WARN retrying [repeated 3x]\nx\ny\nx\n}\n}\n}\n\n    at f (a.js:1:2) [repeated 2x]\nz"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestBudget(t *testing.T) {
	var b strings.Builder
	for i := range 5000 {
		if i == 2500 {
			b.WriteString("THE ERROR: assertion failed in the middle\n")
		}
		fmt.Fprintf(&b, "line %d of an ordinary log with words in it\n", i)
	}
	b.WriteString("FAIL: 1 of 5000")
	for _, tokens := range []int{60, 200, 1200, 5000} {
		got := Budget(b.String(), tokens)
		if Tokens(got) > tokens {
			t.Errorf("%d tokens for a budget of %d", Tokens(got), tokens)
		}
		if !strings.HasSuffix(got, "FAIL: 1 of 5000") {
			t.Errorf("budget %d: the end was cut: %q", tokens, got[max(0, len(got)-80):])
		}
		if tokens >= 200 {
			has(t, got, "line 0 of", "THE ERROR", " lines omitted ...]")
		}
		// Shown and omitted lines add up to the lines there were.
		total := 0
		for _, l := range strings.Split(got, "\n") {
			var n int
			if _, err := fmt.Sscanf(l, "[... %d lines omitted ...]", &n); err == nil {
				total += n
			} else {
				total++
			}
		}
		if total != 5002 {
			t.Errorf("budget %d accounts for %d of 5002 lines", tokens, total)
		}
	}
	if got := Budget("short", 50); got != "short" {
		t.Errorf("%q", got)
	}
	// One endless line, of characters wider than a byte.
	got := Budget(strings.Repeat("é", 20000), 100)
	if Tokens(got) > 100 || !strings.Contains(got, "bytes omitted") || strings.ContainsRune(got, '\uFFFD') {
		t.Errorf("%d bytes: %.60q", len(got), got)
	}
}

func TestDiffsKeepEveryLine(t *testing.T) {
	diff := "diff --git a/x b/x\n@@ -1,6 +1,6 @@\n {\n-  }\n-  }\n+  }\n+  }\n\n\n WARN same\n WARN same\n+a.go:1: x\n+a.go:2: y"
	for _, args := range [][]string{{"git", "diff"}, {"git", "show", "x"}, {"git", "log", "-p"}} {
		if got := Run("\x1b[1m"+diff+"\x1b[m\n", Options{Args: args}); got != diff {
			t.Errorf("%v: %q", args, got)
		}
	}
}

// An output that would come out much longer is shown as it came.
func TestNeverMuchLongerThanItCame(t *testing.T) {
	long := func(string, int, string) (string, string) {
		return strings.Repeat("N", 100), strings.Repeat("d/", 300) + "a.go"
	}
	for _, s := range []string{"a.go:1: x", "a.go:1: x\nsep\nb.go:2: y", "x", ""} {
		if got := Run(s, Options{Symbol: long}); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
}

func secret(t *testing.T, n int) string {
	t.Helper()
	for range 1000 {
		b := make([]byte, n)
		if _, err := rand.Read(b); err != nil {
			t.Fatal(err)
		}
		if s := base64.RawURLEncoding.EncodeToString(b); Entropy(s) >= minEntropy && !strings.HasPrefix(s, "-") {
			return s
		}
	}
	t.Fatal("no token of that entropy")
	return ""
}

func TestHighEntropySecretsAreRedacted(t *testing.T) {
	for range 20 {
		tok := secret(t, 48)
		for _, in := range []string{"Authorization: Bearer " + tok, "api_key=" + tok, `"apiKey": "` + tok + `"`, "token: " + tok,
			"export SECRET='" + tok + "'", "sk-" + tok, "ghp_" + tok, "eyJ" + tok + "." + tok + "." + tok, "curl -H 'X-Api-Key: " + tok + "' https://x"} {
			got := ScrubSecrets("before " + in + " after")
			if strings.Contains(got, tok) || !strings.HasPrefix(got, "before ") || !strings.HasSuffix(got, " after") || !strings.Contains(got, "REDACTED") {
				t.Errorf("%s\n became %s", in, got)
			}
		}
	}
	if got := ScrubSecrets("Authorization: Bearer " + secret(t, 64)); got != "Authorization: Bearer "+redacted {
		t.Errorf("%q", got)
	}
	// Formats too short for entropy to tell.
	hasNot(t, ScrubSecrets("key AKIAIOSFODNN7EXAMPLQ used"), "AKIAIOSFODNN7EXAMPLQ")
	hasNot(t, Run("log\ntoken="+secret(t, 48)+"\n", Options{}), secret(t, 48))
}

func TestOrdinaryTokensAreNot(t *testing.T) {
	for _, s := range []string{
		"internal/capability/tracelookup/tracelookup.go:42: undefined", "commit 3f786850e387550fdab836ed7e6dc881de23001b",
		"id 123e4567-e89b-12d3-a456-426614174000", "func TestRewrittenWordsAreTheOriginalWords(t *testing.T)",
		"sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		"github.com/sutrakam/graphlume/internal/hookrouter", "----------------------------------------",
		"token: unexpected identifier in the parser's input", "the tokenizer_configuration_file_name_is_missing here",
	} {
		if got := ScrubSecrets(s); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
	tok := secret(t, 48)
	if got := ScrubSecrets("a checksum " + tok); got != "a checksum "+tok {
		t.Errorf("a token nothing marks as a credential was hidden: %q", got)
	}
}

func TestBlobsAreCollapsed(t *testing.T) {
	b64 := strings.Repeat("QUJDRA", 1000)
	for in, want := range map[string]string{
		"data: " + b64 + " end":                              "data: [COLLAPSED_BLOB: 6KB] end",
		"a\n" + strings.Repeat("x", 2049) + "\nb":            "a\n[COLLAPSED_BLOB: 2KB]\nb",
		strings.Repeat("x", 2048):                            strings.Repeat("x", 2048),
		strings.Repeat("var a=function(b){c(b)}; ", 1)[:24]:  "var a=function(b){c(b)};",
		strings.Repeat(strings.Repeat("y", 100)+" ", 40):     "[COLLAPSED_BLOB: 4KB]",
		strings.Repeat("an ordinary long line of log ", 200): strings.Repeat("an ordinary long line of log ", 200),
	} {
		if got := CollapseBlobs(in); got != want {
			t.Errorf("%.40q became %.80q, want %.80q", in, got, want)
		}
	}
}

// An output too long to read whole is read at both ends, and every line it
// does not show is still counted.
func TestVeryLargeOutput(t *testing.T) {
	var b strings.Builder
	for i := range 40000 {
		fmt.Fprintf(&b, "2026-01-01T00:00:%02d INFO request %d served path/to/file_%d.go:%d: message\n", i%60, i, i%100, i%500+1)
	}
	start := time.Now()
	got := run(b.String())
	if Tokens(got) > 1200 {
		t.Errorf("%d tokens", Tokens(got))
	}
	t.Logf("%d KB in %s", b.Len()>>10, time.Since(start))
	total := 0
	for _, l := range strings.Split(got, "\n") {
		if m := omitted.FindStringSubmatch(l); m != nil {
			var n int
			_, _ = fmt.Sscan(m[1], &n)
			total += n
		} else {
			total++
		}
	}
	if total != 40000 {
		t.Errorf("accounts for %d of 40000 lines", total)
	}
}

func FuzzRun(f *testing.F) {
	f.Add("a.go:1: x\na.go:2: y\n\x1b[31m\r\n")
	f.Add(strings.Repeat("x", 3000))
	f.Add("\xff\xfe\x00 token=abc")
	f.Fuzz(func(t *testing.T, s string) {
		for _, o := range []Options{{MaxTokens: 60}, {MaxTokens: 60, Args: []string{"git", "diff"}}} {
			a := Run(s, o)
			if Tokens(a) > 60 {
				t.Fatalf("%d tokens", Tokens(a))
			}
			if a != Run(s, o) {
				t.Fatal("not the same twice")
			}
			if strings.ContainsRune(a, 0x1b) && strings.Contains(a, "\x1b[3") {
				t.Fatalf("an escape survived: %q", a)
			}
		}
	})
}

func BenchmarkRun(b *testing.B) {
	in := strings.Repeat("=== RUN   TestA\n--- PASS: TestA (0.00s)\n    a_test.go:12: got 1\n2026-01-01 WARN x\n", 2000)
	b.SetBytes(int64(len(in)))
	for b.Loop() {
		Run(in, Options{})
	}
}

// TestCargoAndMavenKeepTheFailure: hundreds of passing tests are counted, and
// the one that failed is printed whole.
func TestCargoAndMavenKeepTheFailure(t *testing.T) {
	var cargo, mvn strings.Builder
	cargo.WriteString("running 301 tests\n")
	for i := range 300 {
		fmt.Fprintf(&cargo, "test settle::case_%d ... ok\n", i)
		fmt.Fprintf(&mvn, "Downloading from central: https://repo/x%d.jar\n[INFO] Running com.pay.Case%dTest\n"+
			"[INFO] Tests run: 3, Failures: 0, Errors: 0, Skipped: 0, Time elapsed: 0.01 s -- in com.pay.Case%dTest\n", i, i, i)
	}
	cargo.WriteString("test settle::late ... FAILED\n\nthread 'settle::late' panicked at src/settle.rs:41:9:\n  left: 1\n right: 2\n")
	mvn.WriteString("[ERROR] Tests run: 1, Failures: 1, Errors: 0, Skipped: 0, Time elapsed: 0.01 s <<< FAILURE! -- in com.pay.SettleTest\n" +
		"org.opentest4j.AssertionFailedError: expected: <1> but was: <2>\n\tat com.pay.SettleTest.late(SettleTest.java:14)\n[INFO] BUILD FAILURE\n")
	for name, c := range map[string]struct {
		raw  string
		want []string
	}{
		"cargo": {cargo.String(), []string{"settle::late ... FAILED", "src/settle.rs:41:9", "left: 1", "300 passing tests"}},
		"mvn":   {mvn.String(), []string{"<<< FAILURE! -- in com.pay.SettleTest", "expected: <1>", "SettleTest.java:14", "BUILD FAILURE", "300 passing tests"}},
	} {
		got := Run(c.raw, Options{Args: []string{name, "test"}, MaxTokens: 1200})
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: lost %q:\n%s", name, w, got)
			}
		}
		if len(got) > 800 {
			t.Errorf("%s: %d bytes are left of %d:\n%s", name, len(got), len(c.raw), got)
		}
	}
}
