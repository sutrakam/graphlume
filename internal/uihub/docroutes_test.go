package uihub

import (
	"os"
	"regexp"
	"testing"
)

// TestPortalDocListsWriteRoutes keeps docs/portal-architecture.md honest: every
// route Handler registers with POST or DELETE must be named there with its path.
func TestPortalDocListsWriteRoutes(t *testing.T) {
	src, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := os.ReadFile("../../docs/portal-architecture.md")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`mux\.HandleFunc\("((?:POST|DELETE)) (/[^"]+)"`)
	found := re.FindAllStringSubmatch(string(src), -1)
	if len(found) < 5 {
		t.Fatalf("expected at least 5 write routes in server.go, found %d", len(found))
	}
	for _, m := range found {
		if !regexp.MustCompile(regexp.QuoteMeta(m[1]) + `[^\n]*` + regexp.QuoteMeta(m[2])).Match(doc) {
			t.Errorf("docs/portal-architecture.md does not list %s %s", m[1], m[2])
		}
	}
}
