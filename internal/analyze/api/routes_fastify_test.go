package api

import "testing"

// A Fastify route plugin is a function of the instance and need not import
// Fastify; @fastify/autoload mounts it under its exported autoPrefix. The old
// gate on the file naming the package dropped every route here.
func TestFastifyPluginWithoutImport(t *testing.T) {
	src := `import S from 'fluent-json-schema'

export const autoPrefix = '/_app'

export default async function admin (fastify, opts) {
  const { authorize } = fastify
  fastify.addHook('onRequest', authorize)

  fastify.route({
    method: 'GET',
    path: '/refresh',
    schema: { response: { 200: S.object() } },
    handler: onRefresh
  })

  fastify.route({
    method: ['PUT', 'POST'],
    url: '/redirect',
    handler: async (req, reply) => {
      return { ok: true }
    }
  })

  fastify.route({
    method: 'DELETE',
    url: '/redirect',
    async handler (req, reply) {
      return {}
    }
  })
}
`
	got := Extract("routes/admin.js", []byte(src))
	wantFacts(t, got,
		"9 GET /_app/refresh fastify high onRefresh",
		"16 PUT /_app/redirect fastify high",
		"16 POST /_app/redirect fastify high",
		"24 DELETE /_app/redirect fastify high",
	)
	for _, r := range got {
		switch r.Line {
		case 16:
			if r.InlineStart != 19 || r.InlineEnd != 21 {
				t.Errorf("arrow handler span = %d-%d, want 19-21", r.InlineStart, r.InlineEnd)
			}
		case 24:
			if r.InlineStart != 27 || r.InlineEnd != 29 {
				t.Errorf("method handler span = %d-%d, want 27-29", r.InlineStart, r.InlineEnd)
			}
		}
	}
}

// The same object passed to a hapi server's route is hapi's, not Fastify's.
func TestFastifyNotReadInHapiFile(t *testing.T) {
	src := `const Hapi = require('@hapi/hapi');
module.exports = async (server, options) => {
  server.route({ method: 'GET', path: '/x', handler: show });
};
`
	for _, r := range Extract("routes/x.js", []byte(src)) {
		if r.Framework == FrameworkFastify {
			t.Errorf("hapi route read as Fastify: %+v", r)
		}
	}
}
