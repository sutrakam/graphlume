package pipeline

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// tableEdges indexes testdata/ormregistry/<fixture> and returns every READS
// and WRITES edge into a table as "source KIND table confidence".
func tableEdges(t *testing.T, fixture string) []string {
	t.Helper()
	ctx := context.Background()
	root, err := filepath.Abs(filepath.Join("testdata", "ormregistry", fixture))
	if err != nil {
		t.Fatal(err)
	}
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	if _, err := reg.BindTableAccesses(ctx, runID); err != nil {
		t.Fatalf("BindTableAccesses: %v", err)
	}
	syms, err := reg.Symbols(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int64]model.Symbol{}
	for _, s := range syms {
		byID[s.ID] = s
	}
	edges, err := reg.Edges(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var out []string
	for _, e := range edges {
		if e.Kind != model.EdgeReads && e.Kind != model.EdgeWrites {
			continue
		}
		dst := byID[e.DstID]
		if dst.Kind != model.KindTable {
			continue
		}
		if e.Confidence == model.ConfidenceExact {
			t.Errorf("%s -> %s is exact: no compiler states a table access", byID[e.SrcID].Name, dst.Name)
		}
		line := byID[e.SrcID].Name + " " + string(e.Kind) + " " + dst.Name + " " + string(e.Confidence)
		if !seen[line] {
			seen[line] = true
			out = append(out, line)
		}
	}
	sort.Strings(out)

	// Nothing the run lists as a table is a class name left unbound.
	usage, err := reg.TableUsageReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, u := range usage {
		if strings.HasPrefix(u.Table, model.EntityRefPrefix) {
			t.Errorf("the table report lists a model reference as a table: %q", u.Table)
		}
		// A table reached through its model and by its own name is one row.
		if u.Declared && listed[u.Table] {
			t.Errorf("the table report lists %q twice", u.Table)
		}
		listed[u.Table] = listed[u.Table] || u.Declared
	}
	return out
}

func checkTableEdges(t *testing.T, fixture string, want []string) {
	t.Helper()
	got := tableEdges(t, fixture)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s table edges:\n got:\n  %s\nwant:\n  %s", fixture,
			strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// TestRegistryBindsORMUsesAcrossFiles: a model is declared in one file and
// queried from another, and the access is bound to the table the model's own
// file maps it to. One fixture per ORM. High when the source states the
// table's name, medium when the ORM's naming convention supplies it or the
// receiver is known by convention; never exact.
func TestRegistryBindsORMUsesAcrossFiles(t *testing.T) {
	for _, c := range []struct {
		fixture string
		want    []string
	}{
		{
			// A dynamic finder, a scope, a model with self.table_name, a
			// write through a variable and one through an association.
			// File.exists?, an undeclared Widget and a model's name inside a
			// string are no access.
			"activerecord", []string{
				"show READS articles medium",
				"recent READS articles medium",
				"authors READS users high",
				"destroy READS articles medium",
				"destroy WRITES articles medium",
				"comment WRITES comments medium",
			},
		},
		{
			// TableName is in another file than the struct, one that does
			// not import GORM. The store's own Company is another type, in
			// another package: it keeps GORM's default, which no table here
			// has. A Company of a module outside the repository, too.
			"gorm", []string{
				"Add WRITES corp_companies high",
				"List READS corp_companies high",
				"Orders WRITES orders low",
				"Users READS corp_users high",
				"Users WRITES corp_users high",
			},
		},
		{
			// Two models named Article in two apps: each view reaches the
			// one its import names, one of them under an alias.
			"django", []string{
				"latest READS blog_article medium",
				"remove WRITES blog_article medium",
				"stock READS shop_items high",
			},
		},
		{
			// Bases in other files. An abstract one, re-exported by its
			// package, leaves the table to its child; Django's own user is
			// one too. A proxy has its base's table and a child of a
			// concrete model its own. pydantic's models have none.
			"djangobases", []string{
				"customers READS shop_customer medium",
				"orders READS shop_order medium",
				"paid READS shop_order medium",
				"refunds READS billing_refund medium",
			},
		},
		{
			// An abstract class has no table and a model on a concrete one
			// shares its table. A class in app/models on something else is
			// no model.
			"railsbases", []string{
				"admins READS users medium",
				"index READS users medium",
			},
		},
		{
			// The Flask layout: db, Model and Column re-exported by an
			// application module. A class with a __tablename__ attribute in
			// a file that declares no model is not a table.
			"sqlalchemy", []string{
				"get_tags READS tags high",
			},
		},
		{
			// An entity imported under an alias and reached through an
			// injected Repository<T>. `req.tag = user.tag` is no write.
			"typeorm", []string{
				"findAll READS tag high",
				"add WRITES tag high",
			},
		},
		{
			// A client created in one module and imported under another
			// name; the model's table is its @@map(name: …). A member that
			// is not a model of the schema is no access.
			"prisma", []string{
				"DELETE WRITES posts medium",
				"GET READS posts medium",
				"POST WRITES posts medium",
			},
		},
		{
			// The knex instance is required from the module that makes it.
			// A call of the same shape on something else, and a table's name
			// in a sentence, are no access.
			"knex", []string{
				"list READS tags high",
				"add WRITES tags high",
				"joined READS sessions high",
				"joined READS tags high",
			},
		},
		{
			// A Spring Data repository in its own file: the inherited save
			// and findById on the injected repository, and the JPQL entity
			// name, all reach the entity's @Table. PlainDao is no
			// repository of this repository.
			"jpa", []string{
				"OwnerRepository READS owners high",
				"OwnerRepository WRITES owners high",
				"lookup READS owners high",
				"create WRITES owners high",
				"show READS owners high",
			},
		},
		{
			// DbSet properties on a context in another file, the chain
			// continued over lines. A DbSet parameter declares nothing, and
			// a property of the same name on another object is no access.
			"efcore", []string{
				"Find READS articles medium",
				"Add WRITES tags medium",
			},
		},
		{
			"exposed", []string{
				"all READS wish_list high",
				"remove WRITES wish_list high",
			},
		},
		{
			// $table states one name; the other is Laravel's plural. A
			// facade's static call is no access.
			"eloquent", []string{
				"index READS tags high",
				"joined READS articles high",
				"joined READS tags high",
				"store WRITES articles medium",
			},
		},
		{
			"ecto", []string{
				"list_comments READS comments high",
				"get_comment! READS comments high",
				"create_comment WRITES comments high",
			},
		},
		{
			// A repository bound to its entity in its constructor, and the
			// entity manager persisting a variable the file constructs.
			"doctrine", []string{
				"findLatest READS demo_post high",
				"create WRITES demo_post high",
			},
		},
	} {
		t.Run(c.fixture, func(t *testing.T) { checkTableEdges(t, c.fixture, c.want) })
	}
}
