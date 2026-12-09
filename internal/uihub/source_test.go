package uihub

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// sourceHub is a hub over a real index that stores one file's redacted text
// while the working copy still holds the raw secret.
func sourceHub(t *testing.T, stored string) *hubFixture {
	t.Helper()
	cat, ids := fixture(t)
	ctx := context.Background()
	ps, err := cat.Load()
	if err != nil {
		t.Fatal(err)
	}
	var root string
	for _, p := range ps {
		if p.ID == ids.indexed {
			root = p.Path
		}
	}
	if err := os.WriteFile(filepath.Join(root, "conf.go"), []byte("package conf\n\nconst key = \"AKIARAWSECRET123456\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dbPath := testIndexPath(root)
	if err := os.Remove(dbPath); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(ctx, store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Migrate(ctx, db.DB, func() int64 { return 0 }); err != nil {
		t.Fatal(err)
	}
	reg := registry.New(db)
	run, err := reg.BeginRun(ctx, "auto", "aaaa111")
	if err != nil {
		t.Fatal(err)
	}
	w, err := reg.NewWriter(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	id, err := w.AddFile(ctx, &model.File{Path: "conf.go", Language: "go", ContentHash: "h"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.IndexFileText(ctx, id, "conf.go", stored); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if err := reg.CommitRun(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	f := newFakeBuilds()
	rts := NewRuntimes(context.Background(), f.build, Config{Max: 4, Idle: time.Hour})
	live := NewLive(cat, rts.Retire)
	srv := httptest.NewServer(Handler(Options{Catalog: cat, Live: live, Runtimes: rts, HomeProject: ids.indexed,
		Version: "test", Token: "t0k3n", Addr: func() string { return "127.0.0.1:0" }}))
	t.Cleanup(srv.Close)
	return &hubFixture{srv: srv, cat: cat, ids: ids, f: f, rts: rts, token: "t0k3n"}
}

type sourceAnswer struct {
	Path       string `json:"path"`
	From       int    `json:"from"`
	To         int    `json:"to"`
	TotalLines int    `json:"total_lines"`
	Lines      []struct {
		N    int    `json:"n"`
		Text string `json:"text"`
	} `json:"lines"`
}

// TestSourceViewServesRedactedText: the source view answers from the text the
// index stored, which was redacted when it was indexed, and never from the
// working copy, which still holds the secret.
func TestSourceViewServesRedactedText(t *testing.T) {
	t.Parallel()
	stored := "package conf\n\nconst key = \"[REDACTED]\"\nvar a = 1\nvar b = 2\n"
	h := sourceHub(t, stored)
	base := "/p/" + h.ids.indexed + "/api/v1/source?path=conf.go"

	code, body := h.do(t, http.MethodGet, base, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	if strings.Contains(body, "AKIARAWSECRET") {
		t.Fatalf("the raw disk text leaked: %s", body)
	}
	var a sourceAnswer
	if err := json.Unmarshal([]byte(body), &a); err != nil {
		t.Fatal(err)
	}
	if a.TotalLines != 5 || len(a.Lines) != 5 || a.Lines[2].N != 3 || !strings.Contains(a.Lines[2].Text, "[REDACTED]") {
		t.Fatalf("unexpected answer: %s", body)
	}

	code, body = h.do(t, http.MethodGet, base+"&from=4&to=5", nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	a = sourceAnswer{}
	if err := json.Unmarshal([]byte(body), &a); err != nil {
		t.Fatal(err)
	}
	if a.From != 4 || a.To != 5 || len(a.Lines) != 2 || a.Lines[0].N != 4 || a.Lines[0].Text != "var a = 1" {
		t.Fatalf("range: %s", body)
	}

	if code, _ := h.do(t, http.MethodGet, "/p/"+h.ids.indexed+"/api/v1/source?path=nope.go", nil); code != http.StatusNotFound {
		t.Fatalf("a file with no stored text: %d", code)
	}
	if code, _ := h.do(t, http.MethodGet, "/p/"+h.ids.indexed+"/api/v1/source", nil); code != http.StatusBadRequest {
		t.Fatalf("no path: %d", code)
	}
}
