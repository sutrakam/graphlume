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
	idx := ormModelIndex{byClass: map[string][]ormModelDecl{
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
		"tag": {
			{path: "app/Tag.php", table: "tags"},
			{path: "app/models/tag.rb", table: "rb_tags"},
		},
		"article": {{path: "lib/legacy/article.rb", table: "legacy_articles"}},
	}, dbSets: map[string]string{"articlefavorites": "articlefavorites", "orders": ""}}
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
		// A PHP class imported by its namespace: PSR-4 names its file.
		{`app\\`, "tag", "app/Http/Controllers/Api/TagController.php", "tags"},
		// An EF Core DbSet property; one two contexts disagree on is refused.
		{"?efcore", "articlefavorites", "src/Features/Add.cs", "articlefavorites"},
		{"?efcore", "orders", "src/Features/Add.cs", ""},
		{"?efcore", "people", "src/Features/Add.cs", ""},
		// A Rails constant binds only to a model under app/models.
		{"?rails", "tag", "app/controllers/tags_controller.rb", "rb_tags"},
		{"?rails", "article", "app/controllers/articles_controller.rb", ""},
	}
	for _, c := range cases {
		if got, _ := idx.resolve(c.module, c.class, c.from); got != c.want {
			t.Errorf("resolve(%s, %s, %s) = %q, want %q", c.module, c.class, c.from, got, c.want)
		}
	}
}
