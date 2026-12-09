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
