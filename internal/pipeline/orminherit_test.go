package pipeline

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixtureHarness is a harness over testdata/ormregistry/<fixture>, indexed,
// resolved and bound, with the files it was made of.
func fixtureHarness(t *testing.T, fixture string) (*harness, map[string]string) {
	t.Helper()
	tree := map[string]string{}
	root := filepath.Join("testdata", "ormregistry", fixture)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		tree[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, tree)
	h.resolveAll()
	if _, err := h.reg.BindTableAccesses(context.Background(), h.runID); err != nil {
		t.Fatal(err)
	}
	return h, tree
}

// TestInheritedModelTables: the table nodes are those of the models that have
// one, and follow an edit to a base in another file.
func TestInheritedModelTables(t *testing.T) {
	sync := func(h *harness) {
		t.Helper()
		if _, err := Refresh(context.Background(), h.reg, h.runID, h.walker,
			RefreshOptions{RunningAs: harnessBuild, Engine: EngineV2}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(h *harness, when, want string) {
		t.Helper()
		if got := tableNodes(t, h); got != want {
			t.Errorf("%s, tables:\n%s\nwant:\n%s", when, got, want)
		}
	}

	h, tree := fixtureHarness(t, "djangobases")
	django := "billing_refund billing/models.py\nshop_customer shop/models.py\nshop_order shop/models.py"
	check(h, "django", django)
	const audit = "core/models/audit.py"
	h.write(audit, strings.ReplaceAll(tree[audit], "models.Model", "object"))
	sync(h)
	check(h, "with a base that is no model", "shop_customer shop/models.py")
	h.write(audit, tree[audit])
	sync(h)
	check(h, "with the base a model again", django)

	h, tree = fixtureHarness(t, "railsbases")
	check(h, "rails", "users app/models/user.rb")
	const user = "app/models/user.rb"
	h.write(user, strings.Replace(tree[user], "\n", "\n  self.abstract_class = true\n", 1))
	sync(h)
	check(h, "with User abstract", "admins app/models/admin.rb")
	h.write(user, tree[user])
	sync(h)
	check(h, "with User concrete again", "users app/models/user.rb")
}
