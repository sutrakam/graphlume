package pipeline

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// A route whose handler is defined in another file still gets the edge to
// the middleware named on it: the edge no longer waits for an in-file
// handler.
func TestRouteMiddlewareEdgeForAnOtherFileHandler(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"src/app.js": `const express = require('express');
const users = require('./users');
const app = express();

function requireUser(req, res, next) {
  next();
}

app.get('/me', requireUser, users.me);
`,
		"src/users.js": `exports.me = function (req, res) {
  res.json({});
};
`,
	})
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	edges, err := reg.Edges(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	syms, err := reg.Symbols(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	name := map[int64]string{}
	for _, s := range syms {
		name[s.ID] = s.Name
	}
	found := false
	for _, e := range edges {
		if e.Kind == model.EdgeExposes && e.Evidence.Detail == "middleware" && name[e.SrcID] == "GET /me" && name[e.DstID] == "requireUser" {
			found = true
		}
	}
	if !found {
		t.Fatal("no middleware edge from GET /me to requireUser")
	}
}
