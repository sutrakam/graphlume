package api

import (
	"strings"
	"testing"
)

const hapiSrc = `const Hapi = require('@hapi/hapi');

const init = async () => {
  const server = Hapi.server({ port: 3000 });
  server.route({
    method: 'GET',
    path: '/users/{id}',
    handler: getUser,
  });
  server.route([
    { method: ['PUT', 'PATCH'], path: '/users/{id}', handler: updateUser },
    {
      method: '*',
      path: '/{any*}',
      handler: notFound,
    },
  ]);
  await server.start();
};
`

func TestHapiRoutes(t *testing.T) {
	wantFacts(t, Extract("server.js", []byte(hapiSrc)),
		"5 GET /users/{id} hapi high getUser",
		"11 PUT /users/{id} hapi high updateUser",
		"11 PATCH /users/{id} hapi high updateUser",
		"12 ANY /{any*} hapi high notFound",
	)
	plugin := `const Boom = require('@hapi/boom');

exports.plugin = {
  name: 'orders',
  register: async (server) => {
    server.route({ method: 'POST', path: '/orders', handler: create });
  },
};
`
	wantFacts(t, Extract("plugins/orders.js", []byte(plugin)), "6 POST /orders hapi medium create")
	plain := strings.Replace(hapiSrc, "require('@hapi/hapi')", "require('./http')", 1)
	wantFacts(t, Extract("server.js", []byte(plain)))
}
