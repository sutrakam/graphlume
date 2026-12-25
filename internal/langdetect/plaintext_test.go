package langdetect

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestSmallTextFilesArePlainText(t *testing.T) {
	det := mustDetector(t)
	detect := func(path, content string) Result {
		return det.DetectSized(path, []byte(content), int64(len(content)), nil)
	}
	prose := "Restart the ledger service after a schema change.\n"

	for path, content := range map[string]string{
		"LICENSE": prose, "NOTES.txt": prose, "TODO.txt": prose, "docs/llms.txt": "# GraphLume\n\n> A code graph.\n",
		"Procfile":          "web: bundle exec puma -C config/puma.rb\n",
		"CODEOWNERS":        "/internal/ @team/core\n",
		"scan.lexer":        "rule number: [0-9]+ -> emit(NUMBER)\n",
		"theories/Imp.v":    "Theorem t : True.\nProof. trivial. Qed.\n",
		"notes/日本語.txt":     "これは長い文章ですが空白がありませんそれでも検索できるはずです\n",
		"img/diagram.svg":   "<svg xmlns=\"http://www.w3.org/2000/svg\"><title>Payment retry flow</title><text x=\"4\">queue the refund</text></svg>\n",
		"shaders/notes.vp":  prose,
		"net/README.target": prose,
	} {
		if got := detect(path, content); got.Language != PlainText || got.Method != ByContent {
			t.Errorf("%s = %+v, want plain text by content", path, got)
		}
	}

	refused := map[string]string{
		"empty.txt":          "",
		"conan.lock":         prose,
		"go.sum":             prose,
		"app.min.xyz":        prose,
		"de.po":              "msgid \"pay\"\nmsgstr \"zahlen\"\n",
		"points.txt":         strings.Repeat("12.5 88.1 90.25\n", 50),
		"icon.svg":           "<svg viewBox=\"0 0 24 24\"><path d=\"M12.0 2.25 L4.75 19.5 12 15.25 19.25 19.5 88.5 91.25 100.125 200.5 300.75 12.5\"/></svg>",
		"SHA256SUMS":         strings.Repeat("de76b2686c788efcc2b985e0a9950d3b2dbd0d88fdfc0b7a79f0567c077cabcd  a.tgz\n", 5),
		"blob.txt":           strings.Repeat("QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVphYmNkZWZnaGlqa2xtbm9wcXJzdHV2d3h5\n", 5),
		"bundle.xyz":         strings.Repeat("a;b(c)", 200),
		"latin1.txt":         "caf\xe9 au lait\n",
		"control.txt":        "a\x01b words here\n",
		"key.txt":            "hunter2hunter2hunter2\n",
		".npmrc":             "registry=https://npm.example.com\n",
		"config/secrets.txt": prose, "deploy/secrets/readme.txt": prose, ".env.example": "API_HOST=example\n",
		"db_password.txt": prose, "api_token": prose, ".vault_pass": prose, "id_rsa": prose,
	}
	for path, content := range refused {
		if got := detect(path, content); got.Language != "" {
			t.Errorf("%s = %+v, want no language", path, got)
		}
	}

	// A folder named for secrets, and a file that is one word, whatever its name.
	for _, path := range []string{
		"vault/db.txt", ".vault/main", ".credentials/main", "credentials/prod", "deploy/prod-secrets/db", "secrets.d/db",
		"ops/creds/db", "private/notes", "Secret/a.txt", "secrets/prod", "secrets/prod.example", "api-keys/main",
		"passphrase.txt", "pwd.txt", "db-creds", "prod.api-key", "ACCESS_KEY", ".psql_history",
	} {
		if got := detect(path, prose); got.Language != "" {
			t.Errorf("%s = %+v, want no language", path, got)
		}
	}
	for path, word := range map[string]string{
		"db.txt": "hunter\n", "config/prod": "correct-horse", "VERSION": "ghp" + strings.Repeat("aB3", 12) + "\n",
	} {
		if got := detect(path, word); got.Language != "" {
			t.Errorf("%s holding one word = %+v, want no language", path, got)
		}
	}

	big := []byte(strings.Repeat(prose, 400))
	if got := det.DetectSized("big.txt", big[:HeadBytes], MaxPlainTextBytes+1, nil); got.Language != "" {
		t.Errorf("a file over the plain text limit = %+v, want no language", got)
	}
	// A head cut inside a character is still text.
	cut := append(bytes.Repeat([]byte("a word "), 100), "caf\xc3"...)
	if got := det.DetectSized("cut.txt", cut, 5000, nil); got.Language != PlainText {
		t.Errorf("a head that ends inside a character = %+v, want plain text", got)
	}
	// What no rule claimed keeps the name its content was recognised under.
	if got := detect("theories/Imp.v", "Theorem t : True.\nProof. trivial. Qed.\n"); got.Recognised != "coq" {
		t.Errorf("a recognised file lost its name: %+v", got)
	}
}

// The secret rules keep out only what would be plain text: files in source
// folders whose names merely resemble them, a version file, and any file whose
// name states its language are read.
func TestTheSecretRulesLeaveOtherFilesIn(t *testing.T) {
	det := mustDetector(t)
	for path, want := range map[string]struct{ content, language string }{
		"tokenizer/NOTES":      {"how words are cut\n", PlainText},
		"internal/token/NOTES": {"how words are cut\n", PlainText},
		"vaultclient/LICENSE":  {"permission is hereby granted\n", PlainText},
		"src/privateer/README": {"a sailing game\n", PlainText},
		".nvmrc":               {"v22.11.0\n", PlainText},
		"VERSION":              {"1.4.2\n", PlainText},
		"src/main/resources/META-INF/services/com.example.Provider": {"com.example.impl.DefaultProvider\n", PlainText},
		"build/Dockerfile.dev":  {"FROM scratch\n", "dockerfile"},
		"web/.gitignore":        {"dist\n", "gitignore"},
		"private/Dockerfile.ci": {"FROM scratch\n", "dockerfile"},
		"private/.gitignore":    {"dist\n", "gitignore"},
		"vault/main.go":         {"package vault\n", "go"},
		"keys/constraints.txt":  {"flask==3.0.0\n", "requirements"},
	} {
		if got := det.DetectSized(path, []byte(want.content), int64(len(want.content)), nil); got.Language != want.language {
			t.Errorf("%s = %+v, want %s", path, got, want.language)
		}
	}
}

// Every word the redactor takes as naming a credential in an assignment is one
// that keeps a file so named out of the plain text.
func TestSecretWordsCoverTheRedactors(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "security", "redact.go"))
	if err != nil {
		t.Fatal(err)
	}
	_, list, ok := strings.Cut(string(src), "var strongKeywords = []string{")
	list, _, closed := strings.Cut(list, "}")
	words := regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(list, -1)
	if !ok || !closed || len(words) < 5 {
		t.Fatal("the redactor's list of credential words is not where this test reads it")
	}
	for _, w := range words {
		if !namesSecret("config/" + w[1]) {
			t.Errorf("a file named %s would be plain text", w[1])
		}
	}
}

// A repository can turn the reading off for some files, or on for one that is
// refused.
func TestPlainTextFollowsOverrides(t *testing.T) {
	txt := func(rel string) bool { return strings.HasSuffix(rel, ".txt") }
	head := []byte("words worth finding\n")
	off := mustDetector(t, Override{Pattern: "*.txt", Match: txt, Language: NoLanguage})
	if got := off.DetectSized("a.txt", head, int64(len(head)), nil); got.Language != "" {
		t.Errorf("an override to none = %+v", got)
	}
	on := mustDetector(t, Override{Pattern: "*.txt", Match: txt, Language: "Text"})
	if got := on.DetectSized("a.txt", head, 1<<20, nil); got.Language != PlainText || got.Method != ByOverride {
		t.Errorf("an override to text = %+v", got)
	}
}
