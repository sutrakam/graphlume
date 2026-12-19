package infra

import (
	"reflect"
	"testing"
)

func TestEntryCandidates(t *testing.T) {
	cases := []struct {
		cmd  string
		want []Entry
	}{
		{`["python", "app.py"]`, []Entry{{"app.py", true}}},
		{`["gunicorn", "app:app", "-b", "0.0.0.0:80"]`, []Entry{{"app.py", true}, {"app/__init__.py", true}}},
		{`uvicorn api.main:app --host 0.0.0.0`, []Entry{{"api/main.py", true}, {"api/main/__init__.py", true}}},
		{`["python", "-m", "worker.run"]`, []Entry{{"worker/run.py", true}, {"worker/run/__main__.py", true}}},
		{`["fastapi", "run", "--workers", "4"]`, []Entry{{"main.py", false}, {"app/main.py", false}, {"api/main.py", false}, {"app.py", false}, {"api.py", false}}},
		{`["fastapi", "run", "src/app.py"]`, []Entry{{"src/app.py", true}}},
		{`["dotnet", "Worker.dll"]`, []Entry{{"Program.cs", false}, {"Worker/Program.cs", false}, {"src/Worker/Program.cs", false}}},
		{`["node", "dist/server.js"]`, []Entry{{"dist/server.js", true}, {"src/server.ts", false}, {"src/server.js", false}}},
		{`/app/entrypoint.sh`, []Entry{{"app/entrypoint.sh", true}}},
		{`["sh", "-c", "python manage.py runserver"]`, []Entry{{"manage.py", true}}},
		{`["java", "-jar", "app.jar"]`, nil},
		{`["npm", "start"]`, nil},
		{`["python", "$APP"]`, nil},
	}
	for _, c := range cases {
		if got := EntryCandidates(c.cmd); !reflect.DeepEqual(got, c.want) {
			t.Errorf("EntryCandidates(%s) = %v, want %v", c.cmd, got, c.want)
		}
	}
}

func TestScriptRuns(t *testing.T) {
	cases := []struct {
		line, dir string
		want      []string
	}{
		{`uv run bash scripts/tests-start.sh "Coverage"`, "backend", []string{"backend/scripts/tests-start.sh"}},
		{`bash scripts/generate-client.sh`, "", []string{"scripts/generate-client.sh"}},
		{`./deploy.sh prod`, "", []string{"deploy.sh"}},
		{`cd tools && python gen.py --out x`, "", []string{"tools/gen.py"}},
		{`FOO=1 sudo sh -e ./ci/check.sh`, "", []string{"ci/check.sh"}},
		{`docker compose run --rm backend bash scripts/prestart.sh`, "", nil},
		{`bash -c "scripts/x.sh"`, "", nil},
		{`npm ci`, "frontend", nil},
		{`bash $SCRIPT`, "", nil},
		{`bash ../outside.sh`, "", nil},
	}
	for _, c := range cases {
		var got []string
		for _, op := range scriptRuns(c.line, c.dir, 1) {
			if op.Verb != OpRunScript {
				t.Fatalf("%q: verb %q", c.line, op.Verb)
			}
			got = append(got, op.Path)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("scriptRuns(%q, %q) = %v, want %v", c.line, c.dir, got, c.want)
		}
	}
}

func TestWorkflowLocalUsesAndComposeTarget(t *testing.T) {
	wf := []byte(`name: ci
on: push
jobs:
  build:
    uses: ./.github/workflows/build.yml
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: ./.github/actions/setup
      - run: bash scripts/test.sh
        working-directory: backend
`)
	f, ok := Parse(".github/workflows/ci.yml", wf)
	if !ok {
		t.Fatal("workflow not parsed")
	}
	var ops []Op
	for _, u := range f.Units {
		for _, op := range u.Ops {
			op.Line = 0
			ops = append(ops, op)
		}
	}
	want := []Op{
		{Verb: OpUses, Path: ".github/workflows/build.yml"},
		{Verb: OpUses, Path: ".github/actions/setup"},
		{Verb: OpRunScript, Path: "backend/scripts/test.sh"},
	}
	if !reflect.DeepEqual(ops, want) {
		t.Fatalf("ops %+v, want %+v", ops, want)
	}

	c, ok := Parse("docker-compose.yml", []byte("services:\n  vote:\n    build:\n      context: ./vote\n      target: dev\n"))
	if !ok || len(c.Units) != 1 || c.Units[0].Target != "dev" || c.Units[0].BuildContext != "./vote" {
		t.Fatalf("compose target not read: %+v", c.Units)
	}
}
