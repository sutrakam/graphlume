package langdetect

import (
	"bytes"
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
		"yarn.lock":          prose,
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
		"db_password.txt": prose, "api_token": prose, ".bash_history": prose, ".vault_pass": prose, "id_rsa": prose,
	}
	for path, content := range refused {
		if got := detect(path, content); got.Language != "" {
			t.Errorf("%s = %+v, want no language", path, got)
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
