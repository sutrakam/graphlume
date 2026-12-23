package multirepo

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An estate a repository's own .graphlume.yml names is repository content: a
// cloned repository must not be able to point it at another repository's index
// on the machine and have its routes and calls read out to an agent, a PR
// comment or SARIF. These pin LoadRepoEstate and CheckMembersInside, the two
// halves of that rule.

// repoWithEstate makes a repository root holding ci/estate.yml with body as
// its members, and a sibling directory outside the root.
func repoWithEstate(t *testing.T, members string) (root, estate, outside string) {
	t.Helper()
	base := t.TempDir()
	root = filepath.Join(base, "repo")
	outside = filepath.Join(base, "other")
	for _, d := range []string{filepath.Join(root, "ci"), filepath.Join(root, "services", "orders"), outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	estate = filepath.Join(root, "ci", "estate.yml")
	if err := os.WriteFile(estate, []byte("members:\n"+members), 0o600); err != nil {
		t.Fatal(err)
	}
	return root, estate, outside
}

func TestLoadRepoEstateKeepsMembersInsideTheRepository(t *testing.T) {
	root, estate, _ := repoWithEstate(t,
		"  - name: orders\n    index: ../services/orders\n"+
			"  - name: self\n    index: ../.graphlume/index.db\n"+
			"  - name: gone\n    index: ../services/gone/.graphlume/index.db\n")
	got, err := LoadRepoEstate(estate, root)
	if err != nil {
		t.Fatalf("members inside the repository were refused: %v", err)
	}
	if len(got) != 3 || got[0].Name != "gone" || got[1].Name != "orders" || got[2].Name != "self" {
		t.Fatalf("members = %+v", got)
	}
	realRoot, _ := filepath.EvalSymlinks(root)
	if want := filepath.Join(realRoot, "services", "orders"); got[1].Index != want {
		t.Errorf("orders index = %q, want %q", got[1].Index, want)
	}
}

func TestLoadRepoEstateRefusesIndexesOutsideTheRepository(t *testing.T) {
	_, _, outside := repoWithEstate(t, "  - name: x\n    index: x\n")
	victim := filepath.Join(outside, ".graphlume", "index.db")

	cases := []struct {
		name, index, want string
	}{
		{"absolute", victim, "absolute"},
		{"rooted", "/repo/services/orders", "absolute"},
		{"climbs out", "../../other/.graphlume/index.db", "outside the repository"},
		{"climbs out and back", "../../repo/../other", "outside the repository"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, estate, _ := repoWithEstate(t,
				"  - name: orders\n    index: ../services/orders\n"+
					"  - name: victim\n    index: "+tc.index+"\n")
			_, err := LoadRepoEstate(estate, root)
			var out *MemberOutsideRepoError
			if !errors.As(err, &out) {
				t.Fatalf("index %q was not refused as outside the repository: %v", tc.index, err)
			}
			if out.Member != "victim" || !strings.Contains(err.Error(), `"victim"`) ||
				!strings.Contains(err.Error(), tc.want) {
				t.Errorf("refusal does not name the member and the reason (%q): %v", tc.want, err)
			}
		})
	}
}

func TestLoadRepoEstateRefusesASymlinkOutOfTheRepository(t *testing.T) {
	root, estate, outside := repoWithEstate(t, "  - name: victim\n    index: ../vendor/other/.graphlume/index.db\n")
	if err := os.MkdirAll(filepath.Join(root, "vendor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "vendor", "other")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	_, err := LoadRepoEstate(estate, root)
	var out *MemberOutsideRepoError
	if !errors.As(err, &out) || out.Member != "victim" {
		t.Fatalf("a member reached through a symlink out of the repository was not refused: %v", err)
	}
}

// A member named by its repository directory is read from
// <dir>/.graphlume/index.db, which LoadRepoEstate never sees. The caller checks
// the final path again, and a .graphlume that is a symlink out is refused.
func TestCheckMembersInsideRefusesTheFinalIndexPath(t *testing.T) {
	root, estate, outside := repoWithEstate(t, "  - name: orders\n    index: ../services/orders\n")
	members, err := LoadRepoEstate(estate, root)
	if err != nil {
		t.Fatal(err)
	}
	inside := []EstateMember{{Name: "orders", Index: filepath.Join(members[0].Index, ".graphlume", "index.db")}}
	if err := CheckMembersInside(estate, root, inside); err != nil {
		t.Errorf("an index inside the repository was refused: %v", err)
	}

	if err := os.Symlink(outside, filepath.Join(members[0].Index, ".graphlume")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	err = CheckMembersInside(estate, root, inside)
	var out *MemberOutsideRepoError
	if !errors.As(err, &out) || out.Member != "orders" {
		t.Errorf("an index behind a symlinked .graphlume was not refused: %v", err)
	}
	if err := CheckMembersInside(estate, root, []EstateMember{{Name: "abs", Index: filepath.Join(outside, "index.db")}}); err == nil {
		t.Error("an absolute index outside the repository was not refused")
	}
}

// The operator's own estate is not held to the rule: LoadEstate still reads
// absolute and parent-relative paths, which is what `system --members` and a
// user-config estate rely on.
func TestLoadEstateStillAcceptsPathsOutsideItsDirectory(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "index.db")
	_, estate, _ := repoWithEstate(t,
		"  - name: a\n    index: "+abs+"\n  - name: b\n    index: ../../other\n")
	got, err := LoadEstate(estate)
	if err != nil {
		t.Fatalf("LoadEstate refused an operator's estate: %v", err)
	}
	if got[0].Index != abs {
		t.Errorf("absolute index = %q, want %q", got[0].Index, abs)
	}
}
