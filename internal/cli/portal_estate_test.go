package cli

import (
	stdctx "context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/restapi"
	"github.com/satyendrakumarsingh/graphlume/internal/uihub"
)

// An estate file that cannot be read made openAgentServer fail, so the hub
// answered 502 for every page of the project. The portal keeps serving; the
// estate tool is absent and upkeep says why, which the Estate page shows.
func TestPortalRuntimeServesAProjectWhoseEstateFileIsBroken(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := isolate(t)
	seedIndex(t, root)
	writeFiles(t, root, map[string]string{".graphlume.yml": "estate: estate.yml\n", "estate.yml": "members: []\n"})

	g := &Global{Project: root, Quiet: true}
	cmd := NewRoot()
	cmd.SetArgs([]string{"--project", root, "--quiet", "version"})
	cmd.SetOut(io.Discard)
	if err := g.setup(cmd); err != nil {
		t.Fatal(err)
	}
	h, closeRT, err := portalRuntime(g)(stdctx.Background(), uihub.Project{ID: "broken-estate", Path: root})
	if err != nil {
		t.Fatalf("the portal runtime refused the project over its estate file: %v", err)
	}
	defer closeRT()

	post := func(tool string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, restapi.BasePath+"/tools/"+tool, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := post("estate"); rec.Code != http.StatusNotFound {
		t.Errorf("estate = %d; with no readable estate the tool is absent (404 unknown_tool)", rec.Code)
	}
	rec := post("upkeep")
	if rec.Code != http.StatusOK {
		t.Fatalf("upkeep = %d: %s", rec.Code, rec.Body)
	}
	var body struct {
		Result struct {
			Report struct {
				Evidence struct {
					Estate struct {
						Configured bool   `json:"configured"`
						Error      string `json:"error"`
					} `json:"estate"`
				} `json:"evidence"`
			} `json:"report"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Result.Report.Evidence.Estate.Configured || !strings.Contains(body.Result.Report.Evidence.Estate.Error, "lists no members") {
		t.Errorf("upkeep estate = %+v; the page needs the loader's reason", body.Result.Report.Evidence.Estate)
	}
}
