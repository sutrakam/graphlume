package api

import "testing"

const playRoutesSrc = `# Routes
# This file defines all application routes (Higher priority routes first)

GET     /                           controllers.HomeController.index()
GET     /clients/:id                controllers.Clients.show(id: Long)
POST    /clients                    @controllers.Clients.create()
+ nocsrf
DELETE  /clients/$id<[0-9]+>        controllers.Clients.delete(id: Long)
HEAD    /clients                    controllers.Clients.head()
->      /api                        api.Routes
GET     /assets/*file               controllers.Assets.versioned(path="/public", file: Asset)
`

func TestPlayRoutes(t *testing.T) {
	wantFacts(t, Extract("conf/routes", []byte(playRoutesSrc)),
		"4 GET / play high index",
		"5 GET /clients/:id play high show",
		"6 POST /clients play high create",
		"8 DELETE /clients/$id<[0-9]+> play high delete",
		"11 GET /assets/*file play high versioned",
	)
	wantFacts(t, Extract("modules/api/conf/api.routes", []byte("GET  /orders  api.Orders.list()\n")),
		"1 GET /orders play medium list")
	// The same lines anywhere but conf/ are text.
	wantFacts(t, Extract("docs/routes", []byte(playRoutesSrc)))
	wantFacts(t, Extract("conf/routes.txt", []byte(playRoutesSrc)))
}
