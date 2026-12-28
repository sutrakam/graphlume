package cli

import (
	"runtime/debug"
	"slices"
	"strings"
	"testing"
)

// A binary from `go install ...@v1.0.1` reports v1.0.1; anything Go records
// that is not a release (a local build, a commit between tags, a dirty tree)
// leaves the version "dev", as before.
func TestModuleReleaseVersion(t *testing.T) {
	parallelTest(t)
	for v, want := range map[string]string{
		"v1.0.1":                               "v1.0.1",
		"v1.2.0-rc.1":                          "v1.2.0-rc.1",
		"(devel)":                              "",
		"":                                     "",
		"v1.0.1+dirty":                         "",
		"v1.0.2-0.20261127093000-0123456789ab": "",
		"v1.0.1-rc.1.0.20261127093000-0123456789ab": "",
		"v0.0.0-20261127093000-0123456789ab":        "",
		"1.0.1":                                     "",
	} {
		info := &debug.BuildInfo{Main: debug.Module{Path: "github.com/sutrakam/graphlume", Version: v}}
		if got := moduleReleaseVersion(info, true); got != want {
			t.Errorf("moduleReleaseVersion(%q) = %q, want %q", v, got, want)
		}
	}
	if got := moduleReleaseVersion(nil, false); got != "" {
		t.Errorf("without build information: %q, want empty", got)
	}
}

// TestBuildsWithDifferentTagsPrintDifferentVersions: two builds of
// one commit, one with -tags cgo_parser,embedmodel and one without, printed
// the same version line. The tags Go records are now part of it and of
// version --json.
func TestBuildsWithDifferentTagsPrintDifferentVersions(t *testing.T) {
	parallelTest(t)
	info := func(tags string) *debug.BuildInfo {
		bi := &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "CGO_ENABLED", Value: "1"}}}
		if tags != "" {
			bi.Settings = append(bi.Settings, debug.BuildSetting{Key: "-tags", Value: tags})
		}
		return bi
	}
	cases := []struct {
		tags string
		want []string
	}{
		{"", nil},
		{"embedmodel", []string{"embedmodel"}},
		{"embedmodel,cgo_parser", []string{"cgo_parser", "embedmodel"}},
		{"cgo_parser,embedmodel,cgo_parser", []string{"cgo_parser", "embedmodel"}},
		{"otel graphlume_nootlp", []string{"graphlume_nootlp", "otel"}},
		// The tags that choose the grammars are in every build and are not shown.
		{"grammar_subset,gotreesitter_no_copyleft,grammar_subset_go,grammar_subset_c_sharp", nil},
		{"grammar_subset,gotreesitter_no_copyleft,grammar_subset_go,embedmodel,cgo_parser", []string{"cgo_parser", "embedmodel"}},
	}
	lines := map[string]string{}
	for _, c := range cases {
		got := buildTags(info(c.tags), true)
		if !slices.Equal(got, c.want) {
			t.Errorf("buildTags(%q) = %v, want %v", c.tags, got, c.want)
		}
		line := versionLine(got)
		if prev, dup := lines[line]; dup && buildTagsText(got) != prev {
			t.Errorf("tags %q and %q print the same line %q", prev, c.tags, line)
		}
		lines[line] = buildTagsText(got)
	}
	if len(lines) != 4 {
		t.Errorf("distinct lines: %v", lines)
	}
	if got := versionLine(nil); strings.Contains(got, "tags") {
		t.Errorf("a build with no tags names some: %q", got)
	}
	if got := versionLine([]string{"cgo_parser", "embedmodel"}); !strings.HasSuffix(got, ", tags cgo_parser,embedmodel)") {
		t.Errorf("line = %q", got)
	}
	if buildTags(nil, false) != nil {
		t.Error("no build information gave tags")
	}
}

// TestVersionJSONNamesTheBuildTags: version --json carries build_tags.
func TestVersionJSONNamesTheBuildTags(t *testing.T) {
	saved := BuildTags
	t.Cleanup(func() { BuildTags = saved })
	BuildTags = []string{"cgo_parser", "embedmodel"}
	if got := versionDoc()["build_tags"]; got != "cgo_parser,embedmodel" {
		t.Errorf("build_tags = %q", got)
	}
}

// A binary built without the grammar tags says so, in text and in JSON, and a
// release build says nothing extra.
func TestVersionNamesAnUntaggedGrammarBuild(t *testing.T) {
	if got := grammarSetNote(true); got != "" {
		t.Errorf("release build note = %q, want none", got)
	}
	note := grammarSetNote(false)
	for _, want := range []string{"development", "do not redistribute", "scripts/grammar-tags.sh"} {
		if !strings.Contains(note, want) {
			t.Errorf("untagged build note %q does not say %q", note, want)
		}
	}
	old := grammarsLinked
	t.Cleanup(func() { grammarsLinked = old })
	grammarsLinked = false
	if got := versionDoc()["grammar_set"]; got != "development" {
		t.Errorf("grammar_set = %q, want development", got)
	}
	grammarsLinked = true
	if got := versionDoc()["grammar_set"]; got != "release" {
		t.Errorf("grammar_set = %q, want release", got)
	}
}

// Two builds stamped with one version number, days apart, printed the same
// line: the commit Go recorded tells them apart.
func TestVersionNamesTheCommitGoRecorded(t *testing.T) {
	set := func(kv ...string) *debug.BuildInfo {
		info := &debug.BuildInfo{}
		for i := 0; i < len(kv); i += 2 {
			info.Settings = append(info.Settings, debug.BuildSetting{Key: kv[i], Value: kv[i+1]})
		}
		return info
	}
	const rev = "0123456789abcdef0123456789abcdef01234567"
	for _, tc := range []struct {
		info *debug.BuildInfo
		ok   bool
		want string
	}{
		{set("vcs.revision", rev, "vcs.modified", "false"), true, "0123456789ab"},
		{set("vcs.revision", rev, "vcs.modified", "true"), true, "0123456789ab-dirty"},
		{set("vcs.modified", "true"), true, ""},
		{set("-tags", "x"), true, ""},
		{nil, false, ""},
	} {
		if got := recordedCommit(tc.info, tc.ok); got != tc.want {
			t.Errorf("recordedCommit(%+v) = %q, want %q", tc.info, got, tc.want)
		}
	}

	was := Commit
	t.Cleanup(func() { Commit = was })
	Commit = "0123456789ab"
	if got := versionText(NewRoot()); !strings.Contains(got, "(commit 0123456789ab") {
		t.Errorf("--version = %q, want the commit named", got)
	}
	Commit = "none"
	if got := versionText(NewRoot()); strings.Contains(got, "commit") {
		t.Errorf("--version = %q names a commit nobody recorded", got)
	}
}
