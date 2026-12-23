package registry

import "testing"

func TestMatchGatewayReachesOnlyTheNamedServicesRoutesUnderThePrefix(t *testing.T) {
	routes := []routeCandidate{
		{id: 1, file: "backend/python/user-service/app/api/routes/users.py", segs: canonSegments("/api/users")},
		{id: 2, file: "backend/python/user-service/app/api/routes/users.py", segs: canonSegments("/api/users/{user_id}/role")},
		{id: 3, file: "backend/python/task-service/app/api/routes/users.py", segs: canonSegments("/api/users/{user_id}")},
		{id: 4, file: "backend/python/user-service/app/api/routes/auth.py", segs: canonSegments("/api/auth/login")},
		{id: 5, file: "backend/python/user-service/app/api/routes/x.py", segs: canonSegments("/api/usersx")},
	}
	got := matchGateway(routes, "/api/users", "user-service")
	if len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Errorf("matched %v, want [1 2]", got)
	}
	if got := matchGateway(routes, "/api/users", "billing-service"); len(got) != 0 {
		t.Errorf("a service with no routes here matched %v", got)
	}
}

func TestORMModelResolution(t *testing.T) {
	idx := ormModelIndex{
		"user": {
			{path: "backend/python/user-service/app/domain/models.py", table: "users"},
			{path: "backend/python/task-service/app/domain/models.py", table: "task_users"},
		},
		"userentity": {
			{path: "src/User/user.entity.ts", table: "user"},
			{path: "other/pkg/user.entity.ts", table: "users_other"},
		},
		"localtask": {{path: "app/src/main/java/a/data/LocalTask.kt", table: "task"}},
		"order": {
			{path: "svc/a/models.py", table: "orders"},
			{path: "svc/b/models.py", table: "orders_b"},
		},
	}
	cases := []struct {
		module, class, from, want string
	}{
		// The import path names a file in two services; the nearer one wins.
		{"app.domain.models", "User", "backend/python/user-service/app/services/people.py", "users"},
		{"app.domain.models", "User", "backend/python/task-service/app/services/t.py", "task_users"},
		// Relative import, resolved against the importing file.
		{"..domain.models", "User", "backend/python/user-service/app/services/people.py", "users"},
		// No import match (re-exported), nearest by tree.
		{"app.models", "User", "backend/python/user-service/app/x.py", "users"},
		// Two equally near declarations naming different tables: refused.
		{"models", "Order", "svc/c/x.py", ""},
		// A class nothing maps to a table.
		{"app.domain.models", "Widget", "backend/python/user-service/app/x.py", ""},
		// A TypeORM entity imported by a relative specifier; the staged
		// module and class arrive lower-cased.
		{"./user.entity", "userentity", "src/user/User.service.ts", "user"},
		{"../user/user.entity", "UserEntity", "src/profile/profile.service.ts", "user"},
		{"src/user/user.entity", "UserEntity", "src/profile/profile.service.ts", "user"},
		// A Room entity, staged with no module: matched by name.
		{"", "LocalTask", "app/src/main/java/a/TaskDao.kt", "task"},
	}
	for _, c := range cases {
		if got, _, _ := idx.resolve(c.module, c.class, c.from, ""); got != c.want {
			t.Errorf("resolve(%s, %s, %s) = %q, want %q", c.module, c.class, c.from, got, c.want)
		}
	}
}

// TestORMModelResolutionByFamilyAndCertainty: a use binds only to a model of
// its own ORM; by name alone it is as sure as the declaration when one table
// answers to the name and the declaration states it, and one step weaker
// when the name was derived by convention, when two classes share the name,
// or when the file's import path matched no declaration.
func TestORMModelResolutionByFamilyAndCertainty(t *testing.T) {
	idx := ormModelIndex{
		"user": {
			{path: "app/models/user.rb", table: "users", family: "activerecord"},
			{path: "src/main/java/app/User.java", table: "app_user", family: "jpa", certain: true},
		},
		"tag": {{path: "app/Tag.php", table: "tags", family: "eloquent", certain: true}},
		"article": {
			{path: "blog/models.py", table: "blog_article", family: "django"},
			{path: "shop/models.py", table: "shop_items", family: "django", certain: true},
		},
		"report": {
			{path: "a/report.rb", table: "reports", family: "activerecord", certain: true},
			{path: "b/report.rb", table: "legacy_reports", family: "activerecord", certain: true},
		},
	}
	cases := []struct {
		module, class, from, family string
		want                        string
		weak                        bool
	}{
		// The same class name in two ORMs: each use reaches its own.
		{ormGuessModule, "User", "app/controllers/users_controller.rb", "activerecord", "users", true},
		{ormGuessModule, "User", "src/main/java/app/UserController.java", "jpa", "app_user", false},
		// A stated table, one declaration: as sure as the declaration.
		{ormGuessModule, "Tag", "app/Http/Controllers/TagController.php", "eloquent", "tags", false},
		// No model of that ORM answers to the name.
		{ormGuessModule, "Tag", "app/controllers/tags_controller.rb", "activerecord", "", false},
		// Two models of one name: the import path decides, and a
		// convention-derived table name is weak.
		{".models", "Article", "blog/views.py", "django", "blog_article", true},
		{"shop.models", "Article", "blog/views.py", "django", "shop_items", false},
		// Two models of one name, neither nearer: refused.
		{ormGuessModule, "Report", "c/job.rb", "activerecord", "", false},
		// Nearer wins, and says it chose among several.
		{ormGuessModule, "Report", "a/job.rb", "activerecord", "reports", true},
		// An entity no file declares: the naming strategy's table, weak.
		{ormFallbackPrefix + "order_item", "OrderItem", "src/main/java/app/OrderRepository.java", "jpa", "order_item", true},
		// A qualified spelling is matched by its last segment.
		{ormGuessModule, "Blog::Tag", "x.php", "eloquent", "tags", false},
	}
	for _, c := range cases {
		got, how, weak := idx.resolve(c.module, c.class, c.from, c.family)
		if got != c.want || (got != "" && weak != c.weak) {
			t.Errorf("resolve(%q, %s, %s, %s) = %q weak=%v (%s), want %q weak=%v",
				c.module, c.class, c.from, c.family, got, weak, how, c.want, c.weak)
		}
	}
}

// TestORMModelResolutionByHint: what the using file says beyond the class's
// name. A PHP `use` names the namespace, and PSR-4 the file under it; an
// Elixir alias names the schema's full module; an EF Core DbSet is known by
// its property's name, and one two contexts map to different tables is
// refused; a Rails constant used in the application binds only to a model
// under app/models.
func TestORMModelResolutionByHint(t *testing.T) {
	idx := ormModelIndex{
		"tag": {
			{path: "app/Tag.php", table: "tags", family: "eloquent"},
			{path: "app/Legacy/Tag.php", table: "legacy_tags", family: "eloquent"},
			{path: "app/models/tag.rb", table: "rb_tags", family: "activerecord"},
		},
		"post":    {{path: "src/Entity/Post.php", table: "symfony_demo_post", family: "doctrine", certain: true}},
		"article": {{path: "lib/legacy/article.rb", table: "legacy_articles", family: "activerecord"}},
		"comment": {
			{path: "lib/real_world/blog/comment.ex", table: "comments", family: "ecto", certain: true, qual: "realworld.blog.comment"},
			{path: "lib/real_world/forum/comment.ex", table: "forum_comments", family: "ecto", certain: true, qual: "realworld.forum.comment"},
		},
		"articlefavorites": {{path: "src/Infrastructure/ConduitContext.cs", table: "articlefavorites", family: "efcore"}},
		"orders": {
			{path: "src/A/AContext.cs", table: "orders", family: "efcore"},
			{path: "src/B/BContext.cs", table: "orders_b", family: "efcore"},
		},
	}
	cases := []struct {
		module, class, from, family, want string
	}{
		// A PHP class imported by its namespace: PSR-4 names its file, under
		// whatever directory the root namespace maps to.
		{`?app\`, "tag", "app/Http/Controllers/Api/TagController.php", "eloquent", "tags"},
		{`?app\legacy\`, "tag", "app/Http/Controllers/Api/TagController.php", "eloquent", "legacy_tags"},
		{`?app\entity\`, "post", "src/Controller/BlogController.php", "doctrine", "symfony_demo_post"},
		// An Elixir alias's full module picks that schema.
		{ormGuessModule, "realworld.forum.comment", "lib/real_world/forum.ex", "ecto", "forum_comments"},
		{ormGuessModule, "realworld.blog.comment", "lib/real_world/forum.ex", "ecto", "comments"},
		// An EF Core DbSet property; one two contexts disagree on is refused.
		{ormGuessModule, "articlefavorites", "src/Features/Add.cs", "efcore", "articlefavorites"},
		{ormGuessModule, "orders", "src/Features/Add.cs", "efcore", ""},
		{ormGuessModule, "people", "src/Features/Add.cs", "efcore", ""},
		// A Rails constant binds only to a model under app/models.
		{ormGuessModule, "tag", "app/controllers/tags_controller.rb", "activerecord", "rb_tags"},
		{ormGuessModule, "article", "app/controllers/articles_controller.rb", "activerecord", ""},
	}
	for _, c := range cases {
		if got, how, _ := idx.resolve(c.module, c.class, c.from, c.family); got != c.want {
			t.Errorf("resolve(%q, %s, %s, %s) = %q (%s), want %q", c.module, c.class, c.from, c.family, got, how, c.want)
		}
	}
}
