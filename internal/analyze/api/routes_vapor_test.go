package api

import (
	"strings"
	"testing"
)

const vaporSrc = `import Vapor

func routes(_ app: Application) throws {
    app.get { req in
        "It works!"
    }
    app.get("hello", ":name") { req -> String in
        "Hello"
    }
    let api = app.grouped("api", "v1")
    let users = api.grouped("users")
    users.post(use: create)
    users.delete(":id", use: delete)
    app.on(.PATCH, "settings", use: update)
    try app.register(collection: TodoController())
}

struct TodoController: RouteCollection {
    func boot(routes: RoutesBuilder) throws {
        let todos = routes.grouped("todos")
        todos.get(use: index)
        todos.get(dynamicSegment, use: show)
    }
}
`

func TestVaporRoutes(t *testing.T) {
	wantFacts(t, Extract("Sources/App/routes.swift", []byte(vaporSrc)),
		"4 GET / vapor high",
		"7 GET /hello/:name vapor high",
		"12 POST /api/v1/users vapor high create",
		"13 DELETE /api/v1/users/:id vapor high delete",
		"14 PATCH /settings vapor high update",
		"21 GET /todos vapor medium index",
	)
	plain := strings.Replace(vaporSrc, "import Vapor\n", "import Foundation\n", 1)
	wantFacts(t, Extract("Sources/App/routes.swift", []byte(plain)))
}
