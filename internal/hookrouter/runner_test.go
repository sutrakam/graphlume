package hookrouter

import (
	"slices"
	"testing"

	"github.com/sutrakam/graphlume/internal/hookledger"
)

// A command is known by what it comes to, not only by its first words.
func TestCommandsBehindARunnerAreWrapped(t *testing.T) {
	r := router(t, &fakeIndex{}, Rules{})
	for cmd, wrapped := range map[string]bool{
		"python -m pytest": true, "python3.12 -m pytest tests -q": true, "uv run pytest": true, "uv run --frozen python -m pytest": true,
		"poetry run pytest": true, "npx jest": true, "npx -y vitest run": true, "npx tsc --noEmit": true, "npx eslint .": true,
		"node_modules/.bin/jest": true, "yarn test": true, "yarn run test": true, "yarn jest": true, "pnpm test": true, "pnpm exec vitest run": true,
		"bun test": true, "./gradlew test": true, "gradle --info :app:test": true, "./gradlew -p sub clean build": true, "./mvnw test": true,
		"mvn -q test": true, "mvn -pl core clean verify": true, "dotnet test": true, "rspec": true, "bundle exec rspec spec/a_spec.rb": true,
		"phpunit": true, "vendor/bin/phpunit --filter X": true, "cargo nextest run": true, "docker build .": true, "docker build -t x -f a/Dockerfile .": true,
		"git show HEAD": true, "git show --stat HEAD~2 -- a.go": true, "cd web && CI=1 npx jest": true, "vitest run": true, "vitest --watch=false": true,

		"vitest": false, "npx vitest": false, "npx vitest watch": false, "yarn vitest dev": false, "npx jest --watch": false, "npx jest --watchAll=true": false,
		"npx tsc -w": false, "npx tsc --noEmit --watch": false, "python -m pytest --pdb": false, "uv run pytest -f": false, "bun test --watch": false,
		"./gradlew test --continuous": false, "./gradlew -t test": false, "./gradlew bootRun": false, "./gradlew build bootRun": false, "mvn verify exec:run": false,
		"dotnet watch test": false, "docker build -": false, "docker build -o - .": false, "docker run -it x": false, "git show HEAD:secret.env": false,
		"python -m http.server": false, "npx cowsay": false, "npx --package x jest": false, "uv run --with x pytest": false,
		"uv run rm -rf x": false, "uv run git log": false, "npx": false, "yarn": false, "python x.py": false, "uv run graphlume status": false,
	} {
		got, route := routed(t, r, bash(cmd))
		if (got != "") != wrapped || wrapped && route != hookledger.RouteWrap {
			t.Errorf("%q: %q by %s, want it wrapped: %v", cmd, got, route, wrapped)
		}
	}
	// An entry that excludes the program excludes it behind a runner too.
	r.Config.Exclude = []string{"pytest"}
	if got, _ := routed(t, r, bash("uv run pytest")); got != "" {
		t.Error("excluded, and wrapped")
	}
	// A checkout's own file cannot have another command wrapped through one.
	r.Config.Exclude, r.Config.Wrap = nil, []string{"curl", "git", "rm"}
	for _, cmd := range []string{"uv run curl x", "npx git log", "poetry run rm x"} {
		if got, _ := routed(t, r, bash(cmd)); got != "" {
			t.Errorf("%q was wrapped", cmd)
		}
	}
}

func TestLeadsKeepTheCommandAsWritten(t *testing.T) {
	if got := leads("npx jest a.test.ts"); !slices.Equal(got, []string{"npx jest a.test.ts", "jest a.test.ts"}) {
		t.Errorf("%q", got)
	}
}

func TestRunsWrapper(t *testing.T) {
	for line, want := range map[string]bool{
		"graphlume hook wrap -- go test ./...": true, "cd x && A=1 /opt/bin/graphlume hook wrap -- make": true, "gl exec -- make | tail": true,
		"'/a b/graphlume' hook wrap -- make": true, "graphlume gain": false, "go test ./...": false, "cat graphlume": false, "graphlume hook": false,
	} {
		if RunsWrapper(line) != want {
			t.Errorf("%s: want %v", line, want)
		}
	}
}
