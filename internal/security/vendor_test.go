package security

import (
	"strings"
	"testing"
)

func vendorSamples() map[string]struct {
	text string
	want Category
} {
	return map[string]struct {
		text string
		want Category
	}{
		"openai":    {`client := openai.New("sk-proj-` + strings.Repeat("A1b2", 12) + `")`, CategoryOpenAIKey},
		"anthropic": {`key = "sk-ant-api03-` + strings.Repeat("x9Y8", 20) + `"`, CategoryAnthropicKey},
		"gitlab":    {`token: glpat-` + strings.Repeat("a1B2", 5), CategoryGitLabToken},
		"npm":       {`//registry.npmjs.org/:_authToken=npm_` + strings.Repeat("Ab12", 9), CategoryNPMToken},
		"pypi":      {`password = pypi-AgEIcHlwaS5vcmc` + strings.Repeat("Ab1_", 15), CategoryPyPIToken},
		"hf":        {`HF = "hf_` + strings.Repeat("aB3d", 9) + `"`, CategoryHuggingFaceToken},
		"sendgrid":  {`SG.` + strings.Repeat("aB3d", 5) + "ab." + strings.Repeat("Xy9Z", 10) + "abc", CategorySendGridKey},
		"do":        {`dop_v1_` + strings.Repeat("a1b2c3d4", 8), CategoryDigitalOceanToken},
		"shopify":   {`shpat_` + strings.Repeat("a1b2c3d4", 4), CategoryShopifyToken},
		"azure":     {`DefaultEndpointsProtocol=https;AccountName=x;AccountKey=` + strings.Repeat("Ab3+", 21) + "==;", CategoryAzureStorageKey},
		"twilio":    {`SK` + strings.Repeat("a1b2c3d4", 4), CategoryTwilioKey},
	}
}

func TestVendorTokensRedacted(t *testing.T) {
	for name, c := range vendorSamples() {
		out, findings := Redact(c.text)
		if len(findings) == 0 || out == c.text {
			t.Errorf("%s: not redacted: %q", name, out)
			continue
		}
		if !strings.Contains(out, "[REDACTED:"+string(c.want)+"]") {
			t.Errorf("%s: want a %s placeholder, got %q", name, c.want, out)
		}
		// Redaction stays idempotent with the new detectors.
		if again, f := Redact(out); again != out || len(f) != 0 {
			t.Errorf("%s: second pass changed the text: %q -> %q (%v)", name, out, again, f)
		}
	}
}

func TestVendorDetectorsIgnoreLookalikes(t *testing.T) {
	for _, text := range []string{
		`class="sk-progress"`,
		`SG. Smith said`,
		`const hf_mode = 1`,
		`glpat`,
		`const task-runner-for-the-background-worker-queue-v2 = 1`,
		`TASK` + strings.Repeat("a1b2c3d4", 4),
		`hf_someVeryLongIdentifierNameForTheCache_x`,
	} {
		if _, f := Redact(text); len(f) != 0 {
			t.Errorf("false positive on %q: %v", text, f)
		}
	}
}

func TestVendorGuardsAreSound(t *testing.T) {
	for name, c := range vendorSamples() {
		sig := prescan(c.text)
		for i := range detectors {
			d := &detectors[i]
			if d.cat != c.want || d.guard(c.text, sig) {
				continue
			}
			t.Errorf("%s: guard for %s skipped its own sample", name, d.cat)
		}
	}
}

func TestRedactorVersion(t *testing.T) {
	if RedactorVersion != 3 {
		t.Errorf("RedactorVersion = %d, want 3", RedactorVersion)
	}
}
