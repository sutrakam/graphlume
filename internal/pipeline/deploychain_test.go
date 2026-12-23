package pipeline

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sutrakam/graphlume/internal/store"
)

// The deploy chain of a small repository: a compose service built from a
// Dockerfile stage (by target), the file that stage's CMD runs, an override
// file's service without a build of its own, and a workflow that runs a
// script and uses a local action and a reusable workflow.
func TestBindDeployChain(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"docker-compose.yml": `services:
  vote:
    build:
      context: ./vote
      target: dev
  api:
    build: ./api
`,
		"docker-compose.override.yml": "services:\n  vote:\n    ports:\n      - \"8080:80\"\n",
		"vote/Dockerfile": `FROM python:3.11-slim AS base
WORKDIR /app
FROM base AS dev
CMD ["python", "app.py"]
FROM base AS final
CMD ["gunicorn", "app:app"]
`,
		"vote/app.py":                      "from flask import Flask\napp = Flask(__name__)\n",
		"api/Dockerfile":                   "FROM python:3.12\nCMD [\"fastapi\", \"run\"]\n",
		"api/app/main.py":                  "from fastapi import FastAPI\napp = FastAPI()\n",
		"scripts/test.sh":                  "#!/bin/sh\necho ok\n",
		".github/actions/setup/action.yml": "name: setup\nruns:\n  using: composite\n  steps: []\n",
		".github/workflows/build.yml":      "name: build\non: workflow_call\njobs:\n  b:\n    runs-on: ubuntu-latest\n    steps:\n      - run: echo hi\n",
		".github/workflows/ci.yml": `name: ci
on: push
jobs:
  call:
    uses: ./.github/workflows/build.yml
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: ./.github/actions/setup
      - run: bash scripts/test.sh
`,
	})
	dbPath := filepath.Join(t.TempDir(), "index.db")
	_, runID, _ := indexTree(t, root, dbPath)
	db, err := store.Open(context.Background(), store.Options{Path: dbPath})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.QueryContext(context.Background(), `
		SELECT e.kind || ' ' || a.name || ' (' || af.path || ') -> ' || b.name || ' (' || bf.path || ') ' || e.confidence
		  FROM edges_v e
		  JOIN symbols a ON a.id = e.src_id JOIN files af ON af.id = a.file_id
		  JOIN symbols b ON b.id = e.dst_id JOIN files bf ON bf.id = b.file_id
		 WHERE e.index_run_id = ? AND e.source = 'config' AND e.kind IN ('BUILDS', 'CALLS', 'TRIGGERS')
		   AND (e.kind <> 'TRIGGERS' OR e.detail LIKE 'uses:%')`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	slices.Sort(got)
	want := []string{
		"BUILDS dev (vote/Dockerfile) -> vote (docker-compose.override.yml) medium",
		"BUILDS dev (vote/Dockerfile) -> vote (docker-compose.yml) high",
		"BUILDS stage1 (api/Dockerfile) -> api (docker-compose.yml) high",
		"CALLS dev (vote/Dockerfile) -> (top level of vote/app.py) (vote/app.py) high",
		"CALLS final (vote/Dockerfile) -> (top level of vote/app.py) (vote/app.py) high",
		"CALLS stage1 (api/Dockerfile) -> (top level of api/app/main.py) (api/app/main.py) medium",
		"CALLS ci/test (.github/workflows/ci.yml) -> (top level of .github/actions/setup/action.yml) (.github/actions/setup/action.yml) high",
		"CALLS ci/test (.github/workflows/ci.yml) -> (top level of scripts/test.sh) (scripts/test.sh) high",
		"TRIGGERS ci/call (.github/workflows/ci.yml) -> build (.github/workflows/build.yml) high",
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("deploy chain:\n got  %q\n want %q", got, want)
	}
}
