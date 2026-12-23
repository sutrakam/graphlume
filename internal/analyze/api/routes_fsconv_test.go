package api

import "testing"

func TestNextPagesAndActions(t *testing.T) {
	page := "export default function Page() { return null }\n"
	wantRoutes(t, Extract("app/shop/(promo)/[id]/page.tsx", []byte(page)), "PAGE /shop/{id}")
	wantRoutes(t, Extract("app/page.tsx", []byte(page)), "PAGE /")
	// A page outside an app/ tree is not a route.
	wantRoutes(t, Extract("src/page.tsx", []byte(page)))

	actions := "'use server'\n\nexport async function createOrder(fd) {}\nexport const cancelOrder = async (id) => {}\nasync function helper() {}\n"
	rs := Extract("app/actions.ts", []byte(actions))
	wantRoutes(t, rs, "POST action:createOrder", "POST action:cancelOrder")
	if rs[0].Framework != FrameworkNext {
		t.Fatalf("framework %q", rs[0].Framework)
	}
	// No directive, no action.
	wantRoutes(t, Extract("app/actions.ts", []byte("export async function createOrder() {}\n")))
}

func TestSvelteKitRoutes(t *testing.T) {
	srv := "export const GET = () => new Response('x');\nexport async function POST({ request }) {}\n"
	wantRoutes(t, Extract("src/routes/api/items/[id]/+server.ts", []byte(srv)),
		"GET /api/items/{id}", "POST /api/items/{id}")
	wantRoutes(t, Extract("src/routes/(app)/blog/[...rest]/+server.js", []byte("export const GET = () => 1;\n")),
		"GET /blog/{rest*}")
	wantRoutes(t, Extract("src/routes/docs/[[lang]]/+page.ts", []byte("export const load = () => ({});\n")),
		"PAGE /docs/{lang?}")
	wantRoutes(t, Extract("src/lib/+server.ts", []byte(srv)))
}

func TestNuxtServerAPI(t *testing.T) {
	h := "export default defineEventHandler((event) => ({}))\n"
	wantRoutes(t, Extract("server/api/users/[id].get.ts", []byte(h)), "GET /api/users/{id}")
	wantRoutes(t, Extract("server/api/users/index.post.ts", []byte(h)), "POST /api/users")
	wantRoutes(t, Extract("server/api/ping.ts", []byte(h)), "ANY /api/ping")
	wantRoutes(t, Extract("server/api/files/[...path].ts", []byte(h)), "ANY /api/files/{path*}")
	wantRoutes(t, Extract("server/api/ping.ts", []byte("export const x = 1\n")))
	wantRoutes(t, Extract("lib/api/ping.ts", []byte(h)))
}

func TestRemixRoutes(t *testing.T) {
	both := "export async function loader() {}\nexport const action = async () => {}\n"
	wantRoutes(t, Extract("app/routes/users.$id.tsx", []byte(both)), "GET /users/{id}", "POST /users/{id}")
	wantRoutes(t, Extract("app/routes/_index.tsx", []byte("export function loader() {}\n")), "GET /")
	wantRoutes(t, Extract("app/routes/_auth.login.tsx", []byte("export function loader() {}\n")), "GET /login")
	wantRoutes(t, Extract("app/routes/files.$.tsx", []byte("export function loader() {}\n")), "GET /files/{*}")
	wantRoutes(t, Extract("app/routes/about.tsx", []byte("export default function About() {}\n")))
	wantRoutes(t, Extract("app/routes/users/route.tsx", []byte("export function loader() {}\n")), "GET /users")
}
