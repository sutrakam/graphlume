package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAPISaysWhichRoutesAreNotFullyRead: a route whose prefix is not known is
// listed with the reason beside it, in text and in JSON, and a route read
// whole is listed as before.
func TestAPISaysWhichRoutesAreNotFullyRead(t *testing.T) {
	parallelTest(t)
	root := isolate(t)
	src := "const express = require('express');\nconst app = express();\nconst users = express.Router();\n" +
		"users.get('/:id', function show(req, res) { res.end(); });\napp.get('/health', function health(req, res) { res.end(); });\n" +
		"app.use(config.apiPrefix, users);\n"
	if err := os.WriteFile(filepath.Join(root, "app.js"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	out, err := run(t, root, "api")
	if err != nil {
		t.Fatalf("api: %v\n%s", err, out)
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "GET /…/:id") && !strings.Contains(l, "not fully read") {
			t.Errorf("the row does not say so: %s", l)
		}
		if strings.HasPrefix(l, "GET /health") && strings.Contains(l, "not fully read") {
			t.Errorf("a route read whole is marked: %s", l)
		}
	}
	if !strings.Contains(out, "GET /…/:id") || !strings.Contains(out, "1 endpoint(s) were not fully read") {
		t.Errorf("the unread prefix is not reported:\n%s", out)
	}

	out, err = run(t, root, "api", "--json")
	if err != nil {
		t.Fatalf("api --json: %v\n%s", err, out)
	}
	var got struct {
		Endpoints []struct{ Signature, Confidence, Note string }
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	for _, e := range got.Endpoints {
		if noted := e.Note != ""; noted != strings.Contains(e.Signature, "…") || noted && e.Confidence == "high" {
			t.Errorf("%+v", e)
		}
	}
}
