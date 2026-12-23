package api

import (
	"testing"
)

// Client requests are spelled like routes: `api.get('/x')`. Each of these
// files sends requests and serves none; every one used to be reported as
// endpoints the application serves (34 false endpoints across the sample
// applications of the client audit).
func TestExpressClientCallsAreNotRoutes(t *testing.T) {
	cases := map[string]string{
		// An axios instance made in the file.
		"src/lib/api-client.ts": `import Axios from 'axios';
export const api = Axios.create({ baseURL: '/api' });
api.interceptors.response.use((r) => r.data);
export const ping = () => api.get('/ping', { params: { a: 1 } });
`,
		// The same instance imported into a feature module.
		"src/features/discussions/api/update-discussion.ts": `import { api } from '@/lib/api-client';
export const updateDiscussion = ({ data, discussionId }) => {
  return api.patch(` + "`/discussions/${discussionId}`" + `, data);
};
export const getDiscussions = (page = 1) => {
  return api.get('/discussions', { params: { page } });
};
export async function login(data) {
  const response = await api.post('/auth/login', data);
  return response.user;
}
export const logout = () => api.post('/auth/logout');
`,
		// A SvelteKit fetch wrapper imported as a namespace.
		"src/routes/settings/+page.server.js": `import * as api from '$lib/api.js';
export const actions = {
	logout: async ({ cookies, locals }) => {
		cookies.delete('jwt', { path: '/' });
	},
	save: async ({ locals, request }) => {
		const body = await api.put('user', { user }, locals.user.token);
		api.post('articles/x/favorite', null, token).then(done);
	}
};
`,
		// Fire-and-forget calls on a module of request functions.
		"src/routes/article/[slug]/+page.server.js": `import * as api from '$lib/api.js';
export const actions = {
	default: async ({ locals, params }) => {
		if (favorited) {
			api.post(` + "`articles/${params.slug}/favorite`" + `, null, locals.user.token);
		} else {
			api.del(` + "`articles/${params.slug}/favorite`" + `, locals.user.token);
		}
	}
};
`,
		// The same, on a receiver of unknown origin.
		"src/favorite.js": `import backend from './backend';
export function toggle(slug, token) {
  backend.del(` + "`articles/${slug}/favorite`" + `, token);
  backend.post('/articles/x/favorite', null, token);
}
`,
		// An Apollo RESTDataSource.
		"src/datasources/launch.js": `const { RESTDataSource } = require('apollo-datasource-rest');
class LaunchAPI extends RESTDataSource {
  async getLaunchById({ launchId }) {
    const res = await this.get('launches', { flight_number: launchId });
    return res[0];
  }
}
`,
		// An apisauce client held on a class field.
		"app/services/api/index.ts": `import { ApisauceInstance, create } from "apisauce"
export class Api {
  apisauce: ApisauceInstance
  constructor() {
    this.apisauce = create({ baseURL: "x" })
  }
  async getEpisodes() {
    const response = await this.apisauce.get(
      ` + "`api.json?rss_url=x`" + `,
    )
    return response
  }
}
`,
		// An instance whose receiver name gives nothing away, unknown origin,
		// called with data.
		"src/sync.js": `import backend from './backend';
export function sync(items) {
  backend.post('/sync', { items });
  backend.put('/sync/flag', true);
}
`,
	}
	for path, src := range cases {
		// A SvelteKit +page.server.js is a page whatever its load requests:
		// its PAGE route is the file's place in the app, not one of the
		// client calls (routes_ui.go).
		var served []Route
		for _, r := range Extract(path, []byte(src)) {
			if r.Method != UIRouteMethod {
				served = append(served, r)
			}
		}
		if len(served) != 0 {
			t.Errorf("%s: client requests reported as served routes:\n  %v", path, routeFacts(served))
		}
	}
}

// Server shapes the classification must keep: a router whose origin the file
// shows, a router passed in as a parameter, a chained Router(), a wrapped
// call, and an inline handler.
func TestExpressServerShapesKept(t *testing.T) {
	src := `const express = require('express');
const router = express.Router();
module.exports = function (app) {
  app.get('/health', health);
};
router.get('/users/:id', asyncHandler(users.show));
router.post(
  '/users',
  auth.required,
  async (req, res) => {
    res.json(await create(req.body));
  },
);
export const api = Router()
  .get('/tags', listTags)
  .delete('/tags/:id', removeTag);
router.put('/users/:id', update.bind(ctrl));
`
	wantFacts(t, Extract("src/routes.js", []byte(src)),
		"4 GET /health express high health",
		"6 GET /users/:id express high show",
		"7 POST /users express high",
		"15 GET /tags express high listTags",
		"16 DELETE /tags/:id express high removeTag",
		"17 PUT /users/:id express high update",
	)
	for _, r := range Extract("src/routes.js", []byte(src)) {
		if r.Line == 7 {
			if r.InlineStart != 10 || r.InlineEnd != 12 {
				t.Errorf("inline handler span = %d-%d, want 10-12", r.InlineStart, r.InlineEnd)
			}
			if len(r.Middlewares) != 1 || r.Middlewares[0] != "required" {
				t.Errorf("middlewares = %v, want [required]", r.Middlewares)
			}
		}
	}
}
