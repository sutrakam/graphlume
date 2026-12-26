package cli

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The Commands page is drawn from this guide, so a command added to the CLI
// must be placed: on the portal page that answers it, or with a sentence that
// says when to run it.
func TestEveryCommandHasAPlaceInThePortal(t *testing.T) {
	root := NewRoot()
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	places := commandPlaces()
	known := map[string]bool{}
	for _, c := range root.Commands() {
		known[c.Name()] = true
		for _, sub := range c.Commands() {
			known[c.Name()+" "+sub.Name()] = true
		}
		if !inGuide(c) {
			continue
		}
		p, ok := places[c.Name()]
		if !ok {
			t.Errorf("command %q has no place on the portal's Commands page: add it to commandPlaces (internal/cli/portal_commands.go)", c.Name())
			continue
		}
		if p.page == "" && p.use == "" {
			t.Errorf("command %q is only in a shell, and the Commands page does not say when to use it", c.Name())
		}
	}
	for name := range places {
		if !known[name] {
			t.Errorf("commandPlaces names %q, which is not a command", name)
		}
	}
}

// Every page a command leads to is one the portal has.
func TestCommandPagesAreRoutesOfThePortal(t *testing.T) {
	js, err := os.ReadFile("../portal/assets/app.js")
	if err != nil {
		t.Fatal(err)
	}
	routes := map[string]bool{}
	for _, m := range regexp.MustCompile(`head === '([a-z]+)'`).FindAllStringSubmatch(string(js), -1) {
		routes[m[1]] = true
	}
	for name, p := range commandPlaces() {
		if p.page != "" && !routes[p.page] {
			t.Errorf("command %q leads to the portal page %q, which the portal does not have", name, p.page)
		}
	}
}

// The guide says what the command's help says, and nothing is left out of it.
func TestTheCommandGuideIsTheHelp(t *testing.T) {
	root := NewRoot()
	guide := buildCommandGuide(root)
	byName := map[string]guideCommand{}
	for _, c := range guide.Commands {
		byName[c.Name] = c
	}
	for _, c := range root.Commands() {
		if !inGuide(c) {
			continue
		}
		got, ok := byName[c.Name()]
		if !ok {
			t.Errorf("the guide leaves out %q", c.Name())
			continue
		}
		if got.Short != c.Short || !strings.HasPrefix(got.Usage, "graphlume "+c.Name()) || got.Group == "" {
			t.Errorf("guide entry %+v does not match the help of %q", got, c.Name())
		}
	}
	if got := byName["ui export"]; got.When == "" || got.Page != "" {
		t.Errorf("ui export = %+v; want a shell command with its own line", got)
	}
}
