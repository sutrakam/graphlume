package diffguard

import (
	"context"
	"sort"
	"strings"
	"testing"
)

func TestChangedFunctions(t *testing.T) {
	e := NewEngine()
	const base = "package p\n\nfunc A() int { return 1 }\n\nfunc B() int { return 2 }\n\ntype T struct{}\n\nfunc (T) M() int { return 3 }\n\ntype U struct{}\n\nfunc (U) M() int { return 4 }\n"
	for name, c := range map[string]struct {
		head string
		want string
	}{
		"nothing":        {base, ""},
		"moved":          {strings.Replace(base, "func A", "// A is one.\n\nvar x int\n\nfunc A", 1), ""},
		"one body":       {strings.Replace(base, "return 2", "return 20", 1), "B"},
		"one of two M":   {strings.Replace(base, "return 4", "return 40", 1), "M"},
		"added":          {base + "\nfunc C() {}\n", "C"},
		"one is removed": {strings.Replace(base, "func A() int { return 1 }\n", "", 1), "A"},
	} {
		got, ok, err := e.ChangedFunctions(context.Background(), "p/p.go", []byte(base), []byte(c.head))
		if err != nil || !ok {
			t.Fatalf("%s: %v %v", name, ok, err)
		}
		if g := changedNames(got); g != c.want {
			t.Errorf("%s: changed %q, want %q", name, g, c.want)
		}
	}
	if _, ok, err := e.ChangedFunctions(context.Background(), "notes.md", nil, []byte("x")); ok || err != nil {
		t.Errorf("a file no grammar reads: %v %v", ok, err)
	}
}

func changedNames(names map[string]bool) string {
	var out []string
	for n, differs := range names {
		if differs {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

// TestChangedFunctionsReadsTheFormsTheIndexStores: a function the index holds
// in another form than a plain declaration is still seen to change, and an
// unchanged one beside it is still seen not to.
func TestChangedFunctionsReadsTheFormsTheIndexStores(t *testing.T) {
	const js = "export const arrow = async (u) => {\n  return u.a;\n};\nconst expr = function (u) { return u.b; };\nvar old = function* (u) { yield u.c; };\nexport function* gen(u) { yield u.d; }\nclass K { m(u) { return u.e; } }\nexport const same = () => 1;\nexport const LIMIT = 5;\n"
	const tsx = "class C {\n  @Guarded()\n  pay(): number { return 1; }\n  same(): number { return 2; }\n}\n"
	const py = "@requires_auth\n@traced\ndef pay():\n    return 1\n\ndef same():\n    return 2\n"
	const java = "class P { P(int a) { this.a = a; } void same() {} }\n"
	for _, c := range []struct{ path, base, from, to, want string }{
		{"a.js", js, "u.a", "true", "arrow"},
		{"a.js", js, "u.b", "true", "expr"},
		{"a.js", js, "u.c", "true", "old"},
		{"a.js", js, "u.d", "true", "gen"},
		{"a.js", js, "u.e", "true", "m"},
		{"a.ts", js, "u.a", "true", "arrow"},
		{"a.js", js, "LIMIT = 5", "LIMIT = 6", ""},
		{"a.js", js, "export const arrow = async (u) => {\n  return u.a;\n};\n", "", "arrow"},
		{"a.js", js, "const arrow", "const renamed", "arrow renamed"},
		{"a.ts", tsx, "  @Guarded()\n", "", "pay"},
		{"a.py", py, "@requires_auth\n", "", "pay"},
		{"a.py", py, "return 1", "return 3", "pay"},
		{"P.java", java, "= a;", "= 0;", "P"},
	} {
		if !strings.Contains(c.base, c.from) {
			t.Fatalf("%s holds no %q", c.path, c.from)
		}
		got, ok, err := NewEngine().ChangedFunctions(context.Background(), c.path, []byte(c.base), []byte(strings.Replace(c.base, c.from, c.to, 1)))
		if err != nil || !ok {
			t.Fatalf("%s: %v %v", c.path, ok, err)
		}
		if g := changedNames(got); g != c.want {
			t.Errorf("%s, %q to %q: changed %q, want %q", c.path, c.from, c.to, g, c.want)
		}
	}
	got, _, err := NewEngine().ChangedFunctions(context.Background(), "a.js", []byte(js), nil)
	if g := changedNames(got); err != nil || g != "arrow expr gen m old same" {
		t.Errorf("an emptied file: %v %q", err, g)
	}
}

// TestCheckSecretsNamesOnlyAddedOnes: a credential the change adds is flagged
// without its value; one that was there before, or only moved, is not.
func TestCheckSecretsNamesOnlyAddedOnes(t *testing.T) {
	key := "AKIA" + "Q3EGRTLXP7ZWM5NV"
	old := "package p\n\nconst a = \"" + key + "\"\n"
	if got := CheckSecrets("p/p.go", []byte(old), []byte("package p\n\nvar x int\n\nconst a = \""+key+"\"\n"), false); len(got) != 0 {
		t.Errorf("a credential that only moved is flagged: %+v", got)
	}
	got := CheckSecrets("p/p.go", []byte("package p\n"), []byte(old), false)
	if len(got) != 1 || got[0].RuleID != RuleSecretAdded || got[0].Severity != SeverityBlock || got[0].Line != 3 {
		t.Fatalf("an added credential: %+v", got)
	}
	if strings.Contains(got[0].Message, key) {
		t.Errorf("the finding repeats the credential: %s", got[0].Message)
	}
	if got := CheckSecrets("p/p_test.go", nil, []byte(old), true); len(got) != 1 || got[0].Severity != SeverityWarn {
		t.Errorf("a test file's credential: %+v", got)
	}
	if got := CheckSecrets("p/p.go", nil, []byte("package p\n\nfunc A() {}\n"), false); len(got) != 0 {
		t.Errorf("clean code is flagged: %+v", got)
	}
}

// TestOrdinaryCodeIsNotBlocked: a line that only talks of passwords, tokens
// and keys never stops a commit.
func TestOrdinaryCodeIsNotBlocked(t *testing.T) {
	for _, l := range []string{
		`PASSWORD = os.environ["DB_PASSWORD"]`, `PASSWORD_FIELD = "password_confirmation"`, `password_hash = "sha256"`,
		`url = f"https://{user}:{password}@{host}/x"`, `export const TOKEN_KEY = 'access_token'`,
		`const PasswordResetTokenPrefix = "pwreset"`, `var passwordError = "password must be at least 12 characters"`,
		`"password": "Enter your password"`, `API_KEY=your-api-key-here`, `aws_access_key_id = AKIA` + `IOSFODNN7EXAMPLE`,
		`aws_secret_access_key = wJalrXUtnFEMI/K7MDENG/bPxRfiCY` + `EXAMPLEKEY`, `POSTGRES_PASSWORD: postgres`,
	} {
		for _, f := range CheckSecrets("app/x.txt", nil, []byte(l+"\n"), false) {
			if f.Severity == SeverityBlock {
				t.Errorf("%s blocks: %s", l, f.Message)
			}
		}
	}
	// Two on one line: the one that blocks is the one reported.
	two := "password=hunter2hunter2 key=AKIA" + "Q3EGRTLXP7ZWM5NV\n"
	if got := CheckSecrets("app/x.txt", nil, []byte(two), false); len(got) != 1 || got[0].Severity != SeverityBlock {
		t.Errorf("a line with both: %+v", got)
	}
}

// TestIssuedKeyInsideAnotherValueBlocks: an issuer's key counts as one when the
// detector names the value by what is around it.
func TestIssuedKeyInsideAnotherValueBlocks(t *testing.T) {
	key := "ghp_" + "aB3dE5fG7hI9jK1lM3nO5pQ7rS9tU1vW3xY5"
	for _, l := range []string{"url = https://x:" + key + "@github.com/a/b.git", `TOKEN="Bearer ` + key + `"`, `password: "` + key + `"`} {
		got := CheckSecrets("app/x.txt", nil, []byte(l+"\n"), false)
		if len(got) != 1 || got[0].Severity != SeverityBlock || strings.Contains(got[0].Message, key) {
			t.Errorf("%s: %+v", l, got)
		}
		if got = CheckSecretFile(".env.example", nil, []byte(l+"\n"), true, false); len(got) != 1 {
			t.Errorf(".env.example with %s: %+v", l, got)
		}
	}
}

// TestReplacedPrivateKeyIsNew: every private key has the same first line, so a
// key is told from another by all of it.
func TestReplacedPrivateKeyIsNew(t *testing.T) {
	pem := func(c string) string {
		return "-----BEGIN RSA PRIVATE " + "KEY-----\n" + strings.Repeat(strings.Repeat(c, 64)+"\n", 4) + "-----END RSA PRIVATE " + "KEY-----\n"
	}
	if got := CheckSecretFile("tls/server.pem", []byte(pem("A")), []byte(pem("B")), false, false); len(got) != 1 || got[0].Severity != SeverityBlock {
		t.Errorf("a replaced key: %+v", got)
	}
	if got := CheckSecretFile("tls/server.pem", []byte(pem("A")), []byte("# moved\n"+pem("A")), false, false); len(got) != 0 {
		t.Errorf("the same key, moved: %+v", got)
	}
}

func TestCheckSecretFile(t *testing.T) {
	const real = "DB_PASSWORD=q8Zr!t2LmX9\n"
	key := "AWS_ACCESS_KEY_ID=AKIA" + "Q3EGRTLXP7ZWM5NV\n"
	for _, c := range []struct {
		path, base, head string
		added, test      bool
		want             string
	}{
		{".env", "", real, true, false, SeverityBlock},
		{".env", "", "PORT=80\n", true, false, SeverityWarn},
		{"tests/.env", "", real, true, true, SeverityWarn},
		{".env", "PORT=80\n", "PORT=81\n", false, false, ""},
		{".env", "PORT=80\n", "PORT=80\n" + real, false, false, SeverityBlock},
		{".env.example", "", "API_KEY=your-api-key-here\nDB_PASSWORD=changeme\n", true, false, ""},
		{".env.example", "", key, true, false, SeverityBlock},
	} {
		got := CheckSecretFile(c.path, []byte(c.base), []byte(c.head), c.added, c.test)
		sev := ""
		if len(got) > 0 {
			sev = got[0].Severity
		}
		if len(got) > 1 || sev != c.want {
			t.Errorf("%s (added %v): %+v, want %q", c.path, c.added, got, c.want)
		}
	}
}
