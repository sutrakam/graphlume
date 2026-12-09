package portal

import (
	"regexp"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/answercache"
)

// The page keeps some answers until the index changes. An incremental index
// keeps the index revision but changes what the server's answer cache is
// keyed on, so the page must follow the revision header the server sends,
// not overview's index_revision.
func TestPageForgetsKeptAnswersWhenTheServersRevisionMoves(t *testing.T) {
	js := asset(t, "app.js")
	if !strings.Contains(js, "res.headers.get('"+answercache.RevisionHeader+"')") {
		t.Fatalf("app.js does not read the %s header", answercache.RevisionHeader)
	}
	note := regexp.MustCompile(`(?s)function noteRevision\(res\) \{.*?\n\}`).FindString(js)
	if note == "" || !strings.Contains(note, "kept.clear()") {
		t.Fatalf("noteRevision does not empty kept:\n%s", note)
	}
	call := regexp.MustCompile(`(?s)async function callOnce\(tool.*?\n\}`).FindString(js)
	if !strings.Contains(call, "noteRevision(res)") {
		t.Fatal("callOnce() does not pass its responses to noteRevision")
	}
}

// The page never holds the hub token: the hub trades it for an HttpOnly
// session cookie, so the page neither stores nor sends it. A token left in
// the address is only taken out of it.
func TestPageNeverHoldsTheHubToken(t *testing.T) {
	js := asset(t, "app.js")
	if strings.Contains(js, "info.token") {
		t.Error("app.js still reads the token from the health answer")
	}
	for _, gone := range []string{"params.get('hub_token')", "HUB_TOKEN_KEY", "'X-GraphLume-Hub-Token'"} {
		if strings.Contains(js, gone) {
			t.Errorf("app.js still holds or sends the token: %q", gone)
		}
	}
	for _, want := range []string{"params.delete('hub_token')", "history.replaceState"} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js: %q is missing", want)
		}
	}
}

// The page names the fix for each state the hub reports with a code.
func TestPageNamesTheFixForEveryHubErrorCode(t *testing.T) {
	js := asset(t, "app.js")
	for _, code := range []string{"no_index", "index_corrupt", "path_missing", "schema_outdated", "schema_newer"} {
		if !strings.Contains(js, "'"+code+"'") {
			t.Errorf("app.js does not handle %s", code)
		}
	}
}
