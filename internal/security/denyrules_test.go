package security

import (
	"path"
	"strings"
	"testing"
)

// TestDenyRulesAreWhatTheClassifierRefuses: the rules the deny-list resource
// serves are the classifier's own tables, and each one, turned into a file
// name, is refused. A rule served but not enforced would tell a client a file
// is safe to ask for when it is not, or the reverse.
func TestDenyRulesAreWhatTheClassifierRefuses(t *testing.T) {
	r := SecretBearingRules()
	if len(r.Names) != len(sensitiveNames) || len(r.Extensions) != len(sensitiveExts) || len(r.Directories) != len(sensitiveDirs) {
		t.Fatalf("the rules are not the classifier's tables: %d/%d names, %d/%d extensions, %d/%d directories",
			len(r.Names), len(sensitiveNames), len(r.Extensions), len(sensitiveExts), len(r.Directories), len(sensitiveDirs))
	}
	example := func(glob string) string { return strings.ReplaceAll(glob, "*", "x") }
	for _, n := range r.Names {
		if !IsSecretBearingPath("pkg/" + n) {
			t.Errorf("name %q is served as refused but is not", n)
		}
	}
	for _, e := range r.Extensions {
		for _, p := range []string{"pkg/x" + e, "pkg/x" + e + ".example"} {
			if !IsSecretBearingPath(p) {
				t.Errorf("extension %q is served as refused but %s is not", e, p)
			}
		}
	}
	for _, d := range r.Directories {
		if !IsSecretBearingPath(d + "/config") {
			t.Errorf("directory %q is served as refused but %s/config is not", d, d)
		}
		for _, tmpl := range r.TemplateSuffixes {
			if IsSecretBearingPath(d + "/config" + tmpl) {
				t.Errorf("template suffix %q is served as not refused by a directory alone, but %s/config%s is", tmpl, d, tmpl)
			}
		}
	}
	for _, n := range r.Names {
		for _, tmpl := range r.TemplateSuffixes {
			base := n + tmpl
			if IsSecretBearingPath("pkg/"+base) != (matchesAny(r.Families, base) || hasExtensionThenSuffix(r.Extensions, base)) {
				t.Errorf("%s: a template of a name is refused only by a family or an extension", base)
			}
		}
	}
	for _, f := range r.Families {
		if !IsSecretBearingPath("pkg/" + example(f)) {
			t.Errorf("family %q is served as refused but %s is not", f, example(f))
		}
	}
	for _, s := range r.PublicSuffixes {
		if IsSecretBearingPath(".ssh/id_rsa" + s) {
			t.Errorf("public suffix %q is served as never refused but .ssh/id_rsa%s is", s, s)
		}
	}
	for _, list := range [][]string{r.Names, r.Extensions, r.Directories, r.Families, r.PublicSuffixes, r.TemplateSuffixes} {
		for i := 1; i < len(list); i++ {
			if list[i-1] >= list[i] {
				t.Errorf("rules are not sorted: %q before %q", list[i-1], list[i])
			}
		}
	}

	// The lists are copies: a caller changing one does not change what is refused.
	r.Names[0] = "changed"
	if SecretBearingRules().Names[0] == "changed" {
		t.Error("SecretBearingRules returned the classifier's own table")
	}
}

func matchesAny(globs []string, base string) bool {
	for _, g := range globs {
		if ok, _ := path.Match(g, base); ok {
			return true
		}
	}
	return false
}

func hasExtensionThenSuffix(exts []string, base string) bool {
	for _, e := range exts {
		if strings.Contains(base, e+".") {
			return true
		}
	}
	return false
}
