package api

import (
	"slices"
	"strings"
	"testing"
)

func uiSigs(routes []Route) []string {
	var out []string
	for _, r := range routes {
		if r.Method == UIRouteMethod {
			out = append(out, r.Signature()+" -> "+r.Handler+" ["+string(r.Framework)+"]")
		}
	}
	slices.Sort(out)
	return out
}

func assertUI(t *testing.T, got []Route, want ...string) {
	t.Helper()
	slices.Sort(want)
	if g := uiSigs(got); !slices.Equal(g, want) {
		t.Fatalf("ui routes:\n got  %q\n want %q", g, want)
	}
}

func TestUIRoutesVueRouterTable(t *testing.T) {
	src := `import { createRouter } from 'vue-router'
import Home from './pages/Home.vue'
export const routes = [
  { name: 'home', path: '/', component: Home },
  {
    name: 'article',
    path: '/article/:slug',
    component: () => import('./pages/Article.vue'),
    beforeEnter: () => ok() ? { name: 'home' } : true,
  },
  { path: '/admin-area', children: [
      { path: 'users', component: () => import('./pages/Users.vue') },
  ] },
]
router.push({ path: '/not-a-route' })
export default createRouter({ routes })
`
	assertUI(t, Extract("src/router.ts", []byte(src)),
		"PAGE / -> Home [vue-router]",
		"PAGE /article/:slug -> import:src/pages/Article [vue-router]",
		"PAGE /admin-area/users -> import:src/pages/Users [vue-router]",
	)
}

func TestUIRoutesAngularLazyChildren(t *testing.T) {
	src := `import { Routes } from '@angular/router';
import { ProfileComponent } from './pages/profile/profile.component';
export const routes: Routes = [
  { path: 'article/:slug', loadComponent: () => import('./features/article/article.component') },
  { path: 'profile', loadChildren: () => import('./features/profile/profile.routes') },
  { path: 'editor', children: [
      { path: ':slug', loadComponent: () => import('./editor.component').then(m => m.EditorComponent), canActivate: [requireAuth] },
  ] },
  { path: ':username', component: ProfileComponent },
];
`
	assertUI(t, Extract("src/app/app.routes.ts", []byte(src)),
		"PAGE /article/:slug -> import:src/app/features/article/article.component [angular-router]",
		"PAGE /profile -> children:src/app/features/profile/profile.routes [angular-router]",
		"PAGE /editor/:slug -> import:src/app/editor.component [angular-router]",
		"PAGE /:username -> ProfileComponent [angular-router]",
	)
}

func TestUIRoutesReactRouterConstantPaths(t *testing.T) {
	src := `import { createBrowserRouter } from 'react-router';
import { paths } from '@/config/paths';
export const router = createBrowserRouter([
  { path: paths.app.root.path, element: (<Guard><AppRoot /></Guard>), children: [
      { path: paths.app.discussion.path, lazy: () => import('./routes/app/discussion').then(convert(qc)) },
  ] },
  { path: '*', lazy: () => import('./routes/not-found') },
]);
`
	got := Extract("src/app/router.tsx", []byte(src))
	assertUI(t, got,
		"PAGE ${paths.app.root.path} -> AppRoot [react-router]",
		"PAGE ${paths.app.root.path}/${paths.app.discussion.path} -> import:src/app/routes/app/discussion [react-router]",
		"PAGE /* -> import:src/app/routes/not-found [react-router]",
	)
	for _, r := range got {
		if strings.Contains(r.Path, "${") && (!r.Dynamic || r.Confidence == "high") {
			t.Errorf("%s: a path read from a constant must be dynamic and below high, got dynamic=%v %s", r.Path, r.Dynamic, r.Confidence)
		}
	}
}

func TestUIRoutesJSX(t *testing.T) {
	rr := `import { Routes, Route } from "react-router-dom";
export function App() {
  return (
    <Routes>
      <Route path="/" element={<Layout />}>
        <Route index element={<Home />} />
        <Route path="teams/:id" element={<Team />} />
      </Route>
      <Route path="/about" Component={About} />
    </Routes>
  );
}
`
	assertUI(t, Extract("src/App.tsx", []byte(rr)),
		"PAGE / -> Layout [react-router]",
		"PAGE / -> Home [react-router]",
		"PAGE /teams/:id -> Team [react-router]",
		"PAGE /about -> About [react-router]",
	)

	nav := `import { createNativeStackNavigator } from "@react-navigation/native-stack"
const Stack = createNativeStackNavigator()
export const AppStack = () => (
  <Stack.Navigator>
    <Stack.Screen name="Welcome" component={WelcomeScreen} />
    <Stack.Screen name="Demo" component={DemoNavigator} />
  </Stack.Navigator>
)
`
	assertUI(t, Extract("app/navigators/AppNavigator.tsx", []byte(nav)),
		"PAGE Welcome -> WelcomeScreen [react-navigation]",
		"PAGE Demo -> DemoNavigator [react-navigation]",
	)
}

// A route table is read only in a file that imports a client router, and an
// object is a route only when it names what it shows.
func TestUIRoutesNegatives(t *testing.T) {
	noRouter := `export const menu = [ { path: '/settings', component: Settings } ]`
	assertUI(t, Extract("src/menu.ts", []byte(noRouter)))

	nothingShown := `import { useRouter } from 'vue-router'
const links = [ { path: '/admin', label: 'Admin' } ]
`
	assertUI(t, Extract("src/nav.ts", []byte(nothingShown)))
}

func TestUIRoutesSFCScriptOnly(t *testing.T) {
	src := `<template>
  <p>Don't read me: { path: '/x', component: X }</p>
</template>
<script setup lang="ts">
import { useRouter } from 'vue-router'
const extra = [ { path: '/inline', component: Inline } ]
</script>
`
	got := Extract("src/App.vue", []byte(src))
	assertUI(t, got, "PAGE /inline -> Inline [vue-router]")
	if got[0].Line != 6 {
		t.Errorf("line = %d, want 6", got[0].Line)
	}
}

func TestUIRoutesFileSystemPages(t *testing.T) {
	next := `export default function DiscussionPage() { return null }`
	assertUI(t, Extract("apps/web/src/app/app/discussions/[discussionId]/page.tsx", []byte(next)),
		"PAGE /app/discussions/{discussionId} -> DiscussionPage [nextjs]")

	assertUI(t, Extract("src/routes/editor/[slug]/+page.svelte", []byte("<script>let x</script>")),
		"PAGE /editor/{slug} -> import:src/routes/editor/[slug]/+page [sveltekit]")
	server := "import * as api from '$lib/api.js';\n\nexport async function load({ params }) {}\n"
	assertUI(t, Extract("src/routes/editor/[slug]/+page.server.js", []byte(server)),
		"PAGE /editor/{slug} -> load [sveltekit]")
}

func TestUIHelpers(t *testing.T) {
	paths := `export const paths = {
  app: { root: { path: '/app', getHref: () => '/app' },
         discussion: { path: 'discussions/:discussionId' } },
};`
	if v, ok := ConstMember(paths, "paths", []string{"app", "discussion", "path"}); !ok || v != "discussions/:discussionId" {
		t.Errorf("ConstMember = %q, %v", v, ok)
	}
	if _, ok := ConstMember(paths, "paths", []string{"app", "missing", "path"}); ok {
		t.Error("ConstMember found a key that does not exist")
	}
	imps := UIImports(`import A, { b, c as d } from './x'
import * as ns from "y"
import type { T } from 'z'`)
	if imps["A"].Spec != "./x" || !imps["A"].Default || imps["d"].Name != "c" || imps["ns"].Name != "*" || imps["T"].Spec != "z" {
		t.Errorf("UIImports = %+v", imps)
	}
	for src, want := range map[string]string{
		"export default class ArticleComponent {}": "ArticleComponent",
		"const R = () => null\nexport default R;":   "R",
		"export default defineComponent({})":        "",
		"export default function () {}":             "",
	} {
		if got := DefaultExportName(src); got != want {
			t.Errorf("DefaultExportName(%q) = %q, want %q", src, got, want)
		}
	}
	if got := JoinUIPath("/app", "discussions/:id"); got != "/app/discussions/:id" {
		t.Errorf("JoinUIPath = %q", got)
	}
	if got := JoinUIPath("/app", ""); got != "/app" {
		t.Errorf("JoinUIPath index = %q", got)
	}
}
