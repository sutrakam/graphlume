package pipeline

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// uiRoutes indexes tree and renders each page route as
// "PAGE /x -> handler (handler file) | layouts".
func uiRoutes(t *testing.T, tree map[string]string) []string {
	t.Helper()
	root := t.TempDir()
	writeTree(t, root, tree)
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	eps, err := reg.EndpointReport(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range eps {
		if !strings.HasPrefix(e.Signature, "PAGE ") {
			continue
		}
		row := e.Signature + " -> " + e.Handler + " (" + e.HandlerPath + ")"
		if len(e.Middleware) > 0 {
			row += " | " + strings.Join(e.Middleware, ", ")
		}
		got = append(got, row)
	}
	slices.Sort(got)
	return got
}

func wantUIRoutes(t *testing.T, got []string, want ...string) {
	t.Helper()
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("page routes:\n got  %q\n want %q", got, want)
	}
}

// Every client-side router: the route is bound to the component it shows,
// through the route file's import or the default export of a lazily imported
// file; a path read from a constant object in another file is substituted;
// a lazily loaded child table gets its parent's path; and a page that does
// not exist is not invented.
func TestBindUIRoutes(t *testing.T) {
	got := uiRoutes(t, map[string]string{
		"src/router.ts": `import { createRouter } from 'vue-router'
import Home from './pages/Home.vue'
export const routes = [
  { path: '/', component: Home },
  { path: '/article/:slug', component: () => import('./pages/Article.vue') },
]
export default createRouter({ routes })
`,
		"src/pages/Home.vue":    "<template><p>home</p></template>\n<script setup lang=\"ts\">\nconst a = 1\n</script>\n",
		"src/pages/Article.vue": "<template><p>article</p></template>\n<script setup lang=\"ts\">\nconst b = 2\n</script>\n",

		"src/app/app.routes.ts": `import { Routes } from '@angular/router';
export const routes: Routes = [
  { path: 'profile', loadChildren: () => import('./profile/profile.routes') },
];
`,
		"src/app/profile/profile.routes.ts": `import { Routes } from '@angular/router';
const routes: Routes = [
  { path: ':username', children: [
      { path: 'favorites', loadComponent: () => import('./favorites.component') },
  ] },
];
export default routes;
`,
		"src/app/profile/favorites.component.ts": "export default class FavoritesComponent {\n  n = 1\n}\n",

		"web/src/config/paths.ts": `export const paths = {
  app: { root: { path: '/app' }, discussion: { path: 'discussions/:discussionId' } },
};
`,
		"web/src/app/router.tsx": `import { createBrowserRouter } from 'react-router';
import { paths } from '@/config/paths';
export const router = createBrowserRouter([
  { path: paths.app.root.path, children: [
      { path: paths.app.discussion.path, lazy: () => import('./routes/discussion') },
  ] },
]);
`,
		"web/src/app/routes/discussion.tsx": "const DiscussionRoute = () => null;\nexport default DiscussionRoute;\n",

		"site/src/app/layout.tsx":                   "export default function RootLayout({ children }) { return children }\n",
		"site/src/app/app/layout.tsx":               "export default function AppLayout({ children }) { return children }\n",
		"site/src/app/app/users/page.tsx":           "export default function UsersPage() { return null }\n",
		"site/src/app/app/_components/x.tsx":        "export function X() { return null }\n",
	})
	wantUIRoutes(t, got,
		"PAGE / -> Home (src/pages/Home.vue)",
		"PAGE /article/:slug -> Article (src/pages/Article.vue)",
		"PAGE /profile/:username/favorites -> FavoritesComponent (src/app/profile/favorites.component.ts)",
		"PAGE /profile ->  ()",
		"PAGE /app/discussions/:discussionId -> DiscussionRoute (web/src/app/routes/discussion.tsx)",
		"PAGE /app/users -> UsersPage (site/src/app/app/users/page.tsx) | RootLayout (site/src/app/layout.tsx), AppLayout (site/src/app/app/layout.tsx)",
	)
}
