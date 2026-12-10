package flags

import "testing"

func TestFlagDetectionSDKs(t *testing.T) {
	cases := []struct {
		name, src, flag, sdk, conf string
		want                       bool
	}{
		{"ld js", "import ld from 'launchdarkly-node-server-sdk'\nconst on = await ldClient.variation('new-checkout', user, false)", "new-checkout", LaunchDarkly, High, true},
		{"ld go", "ok, _ := client.BoolVariation(\"go-flag\", ctx, false)", "go-flag", LaunchDarkly, High, true},
		{"ld java", "// launchdarkly\nclient.boolVariation(\"java-flag\", ctx, false);", "java-flag", LaunchDarkly, High, true},
		{"unleash", "const unleash = require('unleash-client')\nif (unleash.isEnabled('beta-ui')) {}", "beta-ui", Unleash, High, true},
		{"openfeature ts", "import { OpenFeature } from '@openfeature/server-sdk'\nconst v = await client.getBooleanValue('of-flag', false)", "of-flag", OpenFeature, High, true},
		{"openfeature py", "from openfeature import api\nclient.get_string_value(\"py-flag\", \"x\")", "py-flag", OpenFeature, High, true},
		{"growthbook", "import { GrowthBook } from '@growthbook/growthbook'\nif (gb.isOn(\"gb-flag\")) {}", "gb-flag", GrowthBook, High, true},
		{"generic", "if flags.isEnabled(\"home-grown\") {}", "home-grown", Generic, Medium, true},
		{"generic snake", "if features.is_enabled('snake-flag'):", "snake-flag", Generic, Medium, true},
		{"variable arg", "if flags.isEnabled(name) {}", "name", "", "", false},
		{"typed getter without sdk", "x := cfg.StringValue(\"not-a-flag\")", "not-a-flag", "", "", false},
		{"no literal", "client.variation(key, user, false)", "key", "", "", false},
	}
	for _, c := range cases {
		got := Detect("f.txt", []byte(c.src))
		var hit *Check
		for i := range got {
			if got[i].Flag == c.flag {
				hit = &got[i]
			}
		}
		if !c.want {
			if hit != nil {
				t.Errorf("%s: unexpected check %+v", c.name, *hit)
			}
			continue
		}
		if hit == nil {
			t.Errorf("%s: flag %q not found in %+v", c.name, c.flag, got)
			continue
		}
		if hit.SDK != c.sdk || hit.Confidence != c.conf {
			t.Errorf("%s: got sdk=%s conf=%s, want %s/%s", c.name, hit.SDK, hit.Confidence, c.sdk, c.conf)
		}
	}
}

func TestFlagWhere(t *testing.T) {
	a := Detect("b.go", []byte("x.isEnabled(\"f\")\ny.isEnabled(\"g\")"))
	b := Detect("a.go", []byte("\nx.isEnabled(\"f\")"))
	got := Where(append(a, b...), "f")
	if len(got) != 2 || got[0].File != "a.go" || got[0].Line != 2 || got[1].File != "b.go" {
		t.Fatalf("got %+v", got)
	}
}
