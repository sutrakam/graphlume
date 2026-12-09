package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
)

// A repository's .graphlume.yml may name an estate file inside the repository,
// but the members in that file are repository content too. Before this rule a
// cloned repository could list `index: /home/me/secret-repo/.graphlume/index.db`
// (or ../secret-repo) and `graphlume serve` would expose that repository's
// routes and calls to the agent. These tests pin the refusal and the user's
// way to opt in: naming the estate file in their own config.

// repoEstateFixture indexes app (the project) and lib beside it, and writes
// app/estate.yml listing app itself and lib through member.
func repoEstateFixture(t *testing.T, libIndex func(ws string) string) (project, estate string) {
	t.Helper()
	ws := isolate(t)
	indexGoModule(t, filepath.Join(ws, "lib"), goLibFiles)
	indexGoModule(t, filepath.Join(ws, "app"), goAppFiles)
	project = filepath.Join(ws, "app")
	estate = filepath.Join(project, "estate.yml")
	body := "members:\n  - name: app\n    index: .\n  - name: lib\n    index: " + libIndex(ws) + "\n"
	if err := os.WriteFile(estate, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	writeRepoConfig(t, project, "estate: estate.yml\n")
	return project, estate
}

func TestRepoEstateRefusesMembersOutsideTheRepository(t *testing.T) {
	parallelTest(t)
	cases := map[string]func(ws string) string{
		"absolute":        func(ws string) string { return filepath.Join(ws, "lib") },
		"absolute index":  func(ws string) string { return filepath.Join(ws, "lib", IndexDir, IndexFile) },
		"parent relative": func(string) string { return "../lib" },
	}
	for name, libIndex := range cases {
		t.Run(name, func(t *testing.T) {
			project, _ := repoEstateFixture(t, libIndex)
			_, _, err := openAgentServer(context.Background(), configuredGlobal(t, project),
				agentServerOptions{Profile: config.MCPFull})
			if err == nil {
				t.Fatal("a repository's estate opened an index outside the repository")
			}
			for _, want := range []string{`"lib"`, "outside the repository", "user config", "--estate"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("refusal omits %q:\n%v", want, err)
				}
			}
		})
	}
}

func TestRepoEstateRefusesAMemberBehindASymlink(t *testing.T) {
	parallelTest(t)
	project, _ := repoEstateFixture(t, func(string) string { return "vendored/lib" })
	if err := os.MkdirAll(filepath.Join(project, "vendored"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(filepath.Dir(project), "lib"), filepath.Join(project, "vendored", "lib")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	_, _, err := openAgentServer(context.Background(), configuredGlobal(t, project),
		agentServerOptions{Profile: config.MCPFull})
	if err == nil || !strings.Contains(err.Error(), `"lib"`) {
		t.Fatalf("a member reached through a symlink out of the repository was not refused: %v", err)
	}
}

func TestRepoEstateServesMembersInsideTheRepository(t *testing.T) {
	parallelTest(t)
	project, _ := repoEstateFixture(t, func(string) string { return "missing/.graphlume/index.db" })
	srv, _ := estateInvoker(t, configuredGlobal(t, project), agentServerOptions{Profile: config.MCPFull})
	if !toolListed(srv, "estate") {
		t.Error("an estate whose members are all inside the repository was not served")
	}
}

// The user's own config naming the same file is the opt-in: estates the user
// configures keep working with paths anywhere. serve then reads it as the
// user's estate; policy.contracts.estate goes through loadRepoEstateMembers,
// which honours the same opt-in.
func TestRepoEstateOutsideMembersNeedTheUsersOwnConfig(t *testing.T) {
	project, estate := repoEstateFixture(t, func(string) string { return "../lib" })

	g := configuredGlobal(t, project)
	_, err := loadRepoEstateMembers(g.Config(), estate, "policy.contracts.estate")
	if err == nil || !strings.Contains(err.Error(), `"lib"`) || !strings.Contains(err.Error(), "user config") {
		t.Fatalf("policy.contracts.estate read a member outside the repository: %v", err)
	}
	if strings.Contains(err.Error(), "--estate") {
		t.Errorf("the policy refusal suggests serve's flag, which policy check does not read:\n%v", err)
	}

	userHome := t.TempDir()
	t.Setenv("GRAPHLUME_CONFIG_HOME", userHome)
	if err := os.WriteFile(filepath.Join(userHome, "config.yml"), []byte("estate: "+estate+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	g = configuredGlobal(t, project)
	members, err := loadRepoEstateMembers(g.Config(), estate, "policy.contracts.estate")
	if err != nil {
		t.Fatalf("an estate the user's config names was refused: %v", err)
	}
	if len(members) != 2 {
		t.Errorf("members = %+v", members)
	}
	srv, _ := estateInvoker(t, g, agentServerOptions{Profile: config.MCPFull})
	if !toolListed(srv, "estate") {
		t.Error("an estate the user's config names was not served")
	}
}
