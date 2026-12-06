package indexer

import (
	"errors"
	"strings"
	"testing"
)

// A Homebrew cask shipped as a .pkg runs the system installer, which stops
// for an administrator password; the offer says so before the yes.
func TestToolchainOfferSaysWhenTheInstallerAsksForAPassword(t *testing.T) {
	brewHere := SetupEnv{GOOS: "darwin", LookPath: func(name string) (string, error) {
		if name == "brew" {
			return "/opt/homebrew/bin/brew", nil
		}
		return "", errors.New("not found")
	}}
	const want = "administrator password"
	for _, tc := range []struct {
		tool  Tool
		lang  Language
		env   SetupEnv
		asked bool
	}{
		{ToolDotnet, LangCSharp, brewHere, true},
		{ToolJava, LangJava, brewHere, true},
		{ToolNode, LangTypeScript, brewHere, false},
		{ToolGo, LangGo, brewHere, false},
		{ToolDotnet, LangCSharp, SetupEnv{GOOS: "linux"}, false}, // a download page: no Homebrew run
	} {
		it, ok := toolchainItem(tc.tool, tc.lang, tc.env)
		if !ok {
			t.Fatalf("%s: no offer", tc.tool)
		}
		got := strings.Contains(strings.Join(it.Notes, "\n"), want)
		if got != tc.asked {
			t.Errorf("%s on %s: notes %q mention the password = %v, want %v", tc.tool, tc.env.GOOS, it.Notes, got, tc.asked)
		}
	}
}

func TestNodeOfferOnMuslSaysWhyThereIsNoDownload(t *testing.T) {
	saved := muslHost
	t.Cleanup(func() { muslHost = saved })
	muslHost = func() bool { return true }
	it, ok := toolchainItem(ToolNode, LangTypeScript, SetupEnv{GOOS: "linux"})
	if !ok || it.Kind == SetupManagedNode || !strings.Contains(strings.Join(it.Notes, "\n"), "musl") {
		t.Fatalf("offer = %+v", it)
	}
}
