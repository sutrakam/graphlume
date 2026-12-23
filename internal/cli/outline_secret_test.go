package cli

import (
	"strings"
	"testing"
)

func TestOutlineNeverPrintsASecretBearingFile(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"secrets/vault.py":      "API_KEY = \"synthetic_live_0001\"\n\ndef get():\n    return API_KEY\n",
		"config/credentials.py": "def load_creds():\n    return {\"key\": \"synthetic_cred_0002\"}\n",
		"terraform.tfstate":     `{"version": 4, "resources": [{"instances": [{"attributes": {"password": "tfstatePLAINTEXT99"}}]}]}`,
		"app/main.py":           "def boot():\n    return 1\n",
	})
	for _, p := range []string{"secrets/vault.py", "config/credentials.py", "terraform.tfstate"} {
		out, err := run(t, root, "outline", p)
		if err != nil {
			t.Fatalf("outline %s: %v\n%s", p, err, out)
		}
		if strings.Contains(out, "synthetic") || strings.Contains(out, "tfstatePLAINTEXT99") || strings.Contains(out, "def ") || !strings.Contains(out, "suppressed in full") {
			t.Errorf("outline %s served the file:\n%s", p, out)
		}
	}
	if out, err := run(t, root, "outline", "app/main.py"); err != nil || !strings.Contains(out, "def boot") {
		t.Errorf("an ordinary file must still be outlined: %v\n%s", err, out)
	}
}

// CLI end-to-end IN-D8: outline applied only the path rule, so the tokens in
// an ordinary file (49 in the fixture's settings.py, 46 in docs/README.md)
// were printed whole while the index held them redacted. The Claude Code hook
// serves outline in place of a file read.
func TestOutlineRedactsCredentialsInAnOrdinaryFile(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	token := "ghp_" + "F4k3T0kenQ9x7Zr2Lm8Vb5Ny1Wc6Dj3Hs0Pa"
	writeFiles(t, root, map[string]string{
		"app/settings.py": "GITHUB_TOKEN = \"" + token + "\"\n\ndef boot():\n    return GITHUB_TOKEN\n",
		"docs/README.md":  "# Setup\n\n## Rotate " + token + " now\n\nUse `" + token + "` here.\n",
	})
	for _, p := range []string{"app/settings.py", "docs/README.md"} {
		for _, args := range [][]string{{"outline", p}, {"--json", "outline", p}} {
			out, err := run(t, root, args...)
			if err != nil {
				t.Fatalf("%v: %v\n%s", args, err, out)
			}
			if strings.Contains(out, "F4k3T0ken") || !strings.Contains(out, "[REDACTED:github-token]") {
				t.Errorf("%v printed the credential:\n%s", args, out)
			}
		}
	}
	if out, _ := run(t, root, "outline", "app/settings.py"); !strings.Contains(out, "def boot") {
		t.Errorf("the outline itself is gone:\n%s", out)
	}
}
