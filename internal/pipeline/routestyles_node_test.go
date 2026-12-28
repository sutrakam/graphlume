package pipeline

type frameworkStyles struct {
	framework string
	styles    []routeStyle
}

var routeStyles = []frameworkStyles{
	{"hono", honoStyles}, {"express", expressStyles}, {"fastify", fastifyStyles}, {"koa", koaStyles}, {"nest", nestStyles},
	{"rocket", rocketStyles}, {"axum", axumStyles}, {"actix", actixStyles},
	{"net/http", netHTTPStyles}, {"echo", echoStyles}, {"gin", ginStyles}, {"chi", chiStyles},
	{"laravel", laravelStyles}, {"fastapi", fastapiStyles}, {"flask", flaskStyles}, {"django", djangoStyles},
	{"spring", springStyles}, {"ktor", ktorStyles}, {"vapor", vaporStyles},
}

const honoHead = "import { Hono } from 'hono';\n"

var honoStyles = []routeStyle{
	{name: "literal", src: "== a.ts\n" + honoHead + `
const app = new Hono();
app.get('/a', (c) => c.text('x'));
app.post('/b/:id', (c) => c.text('x'));
app.all('/any', (c) => c.text('x'));
export default app;
`, want: "GET /a; POST /b/:id; ANY /any"},
	{name: "constant", src: "== a.ts\n" + honoHead + "const P = '/c';\nconst app = new Hono();\napp.get(P, (c) => c.text('x'));\napp.get(`${P}/d`, (c) => c.text('x'));\nexport default app;\n",
		want: "GET /c; GET /c/d"},
	{name: "on", src: "== a.ts\n" + honoHead + `
const app = new Hono();
app.on('PATCH', '/cache', (c) => c.text('x'));
app.on(['PUT', 'DELETE'], '/post', (c) => c.text('x'));
app.on('GET', ['/x', '/y'], (c) => c.text('x'));
emitter.on('data', '/not-a-route', () => {});
`, want: "PATCH /cache; PUT /post; DELETE /post; GET /x; GET /y"},
	{name: "chained", src: "== a.ts\n" + honoHead + `
const app = new Hono()
  .get('/a', (c) => c.text('x'))
  .post('/b', (c) => c.text('x'));
app.get('/c', (c) => c.text('x')).delete('/d', (c) => c.text('x'));
export default app;
`, want: "GET /a; POST /b; GET /c; DELETE /d"},
	{name: "chained without a path", src: "== a.ts\n" + honoHead + `
const app = new Hono();
app
  .get('/e', (c) => c.text('x'))
  .post((c) => c.text('x'))
  .delete((c) => c.text('x'));
`, want: "GET /e; POST /e; DELETE /e"},
	{name: "base path of a variable", src: "== a.ts\n" + honoHead + `
const app = new Hono();
const v1 = app.basePath('/v1');
v1.get('/x', (c) => c.text('x'));
app.get('/y', (c) => c.text('x'));
`, want: "GET /v1/x; GET /y"},
	{name: "sub-app in the same file", src: "== a.ts\n" + honoHead + `
const app = new Hono();
const book = new Hono<{ Bindings: Env }>();
book.get('/', (c) => c.text('x'));
book.get('/:id', (c) => c.text('x'));
app.route('/book', book);
`, want: "GET /book; GET /book/:id"},
	{name: "sub-apps from other files", src: "== app.ts\n" + honoHead + `import books from './books';
import { users } from './users';
const app = new Hono();
app.route('/books', books).route('/users', users);
export default app;
== books.ts
` + honoHead + `
const app = new Hono()
  .get('/', (c) => c.text('x'))
  .post('/', (c) => c.text('x'));
export default app;
== users.ts
` + honoHead + `
export const users = new Hono();
users.get('/:id', (c) => c.text('x'));
`, want: "GET /books; POST /books; GET /users/:id"},
	{name: "chained mounts on the constructor", src: "== app.ts\n" + honoHead + `import books from './books';
const app = new Hono().basePath('/api').route('/books', books).get('/ping', (c) => c.text('x'));
export default app;
== books.ts
` + honoHead + `
const books = new Hono();
books.get('/:id', (c) => c.text('x'));
export default books;
`, want: "GET /api/books/:id; GET /api/ping"},
	{name: "openapi", src: `== a.ts
import { OpenAPIHono, createRoute } from '@hono/zod-openapi';
const app = new OpenAPIHono();
const route = createRoute({ method: 'get', path: '/users/{id}', responses: {} });
app.openapi(route, (c) => c.json({}));
app.openapi(createRoute({ method: 'post', path: '/users', responses: {} }), (c) => c.json({}));
`, want: "GET /users/{id}; POST /users"},
	{name: "prefix not read", src: "== a.ts\n" + honoHead + `
const app = new Hono();
const sub = new Hono();
sub.get('/x', (c) => c.text('x'));
app.route(cfg.base, sub);
`, want: "GET /…/x ?"},
}

const expressHead = "const express = require('express');\n"

var expressStyles = []routeStyle{
	{name: "literal", src: "== a.js\n" + expressHead + `
const app = express();
app.get('/a', h);
app.post('/b/:id', auth, h);
app.all('/any', h);
app.get('env');
`, want: "GET /a; POST /b/:id; ANY /any"},
	{name: "constant", src: "== a.js\n" + expressHead + "const P = '/c';\nconst ROUTES = { users: '/users' };\nconst app = express();\napp.get(P, h);\napp.get(`${P}/d`, h);\napp.get(P + '/e', h);\napp.get(ROUTES.users, h);\n",
		want: "GET /c; GET /c/d; GET /c/e; GET /users"},
	{name: "route chain", src: "== a.js\n" + expressHead + `
const app = express();
app.route('/book')
  .get((req, res) => { res.send('x'); })
  .post((req, res) => { res.send('x'); })
  .put(h);
`, want: "GET /book; POST /book; PUT /book"},
	{name: "chained", src: "== a.js\n" + expressHead + `
const app = express();
app.get('/a', h).post('/b', h);
app
  .put('/c', h)
  .delete('/d', h);
`, want: "GET /a; POST /b; PUT /c; DELETE /d"},
	{name: "array of paths", src: "== a.js\n" + expressHead + `
const app = express();
app.get(['/a', '/b'], h);
`, want: "GET /a; GET /b"},
	{name: "router in the same file", src: "== a.js\n" + expressHead + `
const app = express();
const router = express.Router({ mergeParams: true });
router.get('/x', h);
app.use('/api', auth, router);
`, want: "GET /api/x"},
	{name: "inline require", src: "== a.js\n" + expressHead + `
const app = express();
app.use('/users', require('./users'));
== users.js
` + expressHead + `
const router = express.Router();
router.get('/', h);
router.route('/:id').get(h).delete(h);
module.exports = router;
`, want: "GET /users; GET /users/:id; DELETE /users/:id"},
	{name: "routers three files deep", src: `== app.ts
import express from 'express';
import routes from './routes';
const app = express();
app.use('/api', routes);
== routes/index.ts
import { Router } from 'express';
import users from './users';
import { orders } from './orders';
const router = Router();
router.use('/users', users);
router.use('/orders', orders);
export default router;
== routes/users.ts
import { Router } from 'express';
const router = Router();
router.get('/:id', h);
export default router;
== routes/orders.ts
import { Router } from 'express';
export const orders = Router();
orders.post('/', h);
`, want: "GET /api/users/:id; POST /api/orders"},
	{name: "imported prefix object", src: `== app.ts
import express from 'express';
import { paths } from './paths';
import config from './config';
import { apiPrefix } from './paths';
import users from './users';
import orders from './orders';
import pets from './pets';
const app = express();
app.use(paths.users, users);
app.use(config.api.prefix, orders);
app.use(apiPrefix, pets);
== paths.ts
export const paths = { users: '/api/users' };
export const apiPrefix = '/api/pets';
== config.ts
export default { port: 3000, api: { prefix: '/api/orders' } };
== users.ts
import { Router } from 'express';
const router = Router();
router.get('/:id', h);
export default router;
== orders.ts
import { Router } from 'express';
const router = Router();
router.get('/:id', h);
export default router;
== pets.ts
import { Router } from 'express';
const router = Router();
router.get('/:id', h);
export default router;
`, want: "GET /api/users/:id; GET /api/orders/:id; GET /api/pets/:id"},
	{name: "camel-case prefix not read", src: "== app.js\n" + expressHead + `
const users = require('./users');
const { apiPrefix } = require('some-package');
const app = express();
app.use(apiPrefix, users);
== users.js
` + expressHead + `
const router = express.Router();
router.get('/:id', h);
module.exports = router;
`, want: "GET /…/:id ?"},
	{name: "imported path constant", src: "== app.js\n" + expressHead + `
const { USERS } = require('./paths');
const app = express();
app.get(USERS, h);
app.get(MISSING, h);
== paths.js
exports.USERS = '/users';
`, want: "GET /users; GET /… ?"},
	{name: "function that takes the app", src: "== app.js\n" + expressHead + `
const app = express();
require('./routes')(app);
== routes.js
module.exports = (app) => {
  app.get('/x', h);
  app.route('/y').post(h);
};
`, want: "GET /x; POST /y"},
	{name: "class", src: `== users.ts
import express, { Router } from 'express';
export class UsersRoute {
  public path = '/users';
  public router = Router();
  constructor() {
    this.router.get(this.path, h);
    this.router.get('/plain', h);
    this.router.post(` + "`${this.path}/:id`" + `, h);
  }
}
`, want: "GET /users ?; GET /plain ?; POST /users/:id ?"},
	{name: "router never mounted", src: "== users.js\n" + expressHead + `
const router = express.Router();
router.get('/:id', h);
module.exports = router;
== app.js
` + expressHead + `
const app = express();
app.get('/ok', h);
`, want: "GET /:id ?; GET /ok"},
}

var fastifyStyles = []routeStyle{
	{name: "shorthand", src: `== a.ts
import Fastify from 'fastify';
const fastify = Fastify({ logger: true });
fastify.get('/a', async () => ({}));
fastify.post('/b/:id', { schema: {} }, async () => ({}));
fastify.get<{ Querystring: Q }>('/c', async () => ({}));
fastify.all('/any', async () => ({}));
`, want: "GET /a; POST /b/:id; GET /c; ANY /any"},
	{name: "route object", src: `== a.js
const fastify = require('fastify')();
const U = '/u';
fastify.route({ method: 'GET', url: '/a', handler: h });
fastify.route({
  method: ['PUT', 'PATCH'],
  url: '/b',
  schema: { body: { type: 'object' } },
  handler: async function (request, reply) { return {}; },
});
fastify.route({ method: 'POST', url: U, handler: h });
`, want: "GET /a; PUT /b; PATCH /b; POST /u"},
	{name: "constant", src: "== a.js\nconst fastify = require('fastify')();\nconst P = '/c';\nfastify.get(P, h);\nfastify.get(`${P}/d`, h);\n",
		want: "GET /c; GET /c/d"},
	{name: "chained", src: `== a.js
const fastify = require('fastify')();
fastify
  .get('/a', h)
  .post('/b', h);
`, want: "GET /a; POST /b"},
	{name: "inline plugin", src: `== a.js
const fastify = require('fastify')();
fastify.register(async (instance, opts) => {
  instance.get('/a', h);
}, { prefix: '/v1' });
fastify.register(function (api, opts, done) {
  api.get('/b', h);
  api.register(async function (inner) {
    inner.get('/c', h);
  }, { prefix: '/in' });
  done();
}, { prefix: '/v2' });
fastify.get('/d', h);
`, want: "GET /v1/a; GET /v2/b; GET /v2/in/c; GET /d"},
	{name: "plugins from other files", src: `== app.ts
import Fastify from 'fastify';
import users from './users';
import { orders } from './orders';
const app = Fastify();
app.register(users, { prefix: '/users' });
app.register(orders, { prefix: '/orders' });
app.register(import('./pets'), { prefix: '/pets' });
== users.ts
import { FastifyInstance } from 'fastify';
export default async function routes(fastify: FastifyInstance, options: object) {
  fastify.get('/:id', async () => ({}));
}
== orders.ts
import { FastifyPluginAsync } from 'fastify';
export const orders: FastifyPluginAsync = async (app) => {
  app.post('/', async () => ({}));
};
== pets.ts
import type { FastifyPluginAsync } from 'fastify';
const pets: FastifyPluginAsync = async (server) => {
  server.get('/', async () => ({}));
};
export default pets;
`, want: "GET /users/:id; POST /orders; GET /pets"},
	{name: "plugins two files deep", src: `== app.js
const fastify = require('fastify')();
fastify.register(require('./api'), { prefix: '/api' });
== api.js
module.exports = async function (fastify, opts) {
  fastify.register(require('./users'), { prefix: '/users' });
};
== users.js
module.exports = async function (fastify, opts) {
  fastify.get('/:id', h);
};
`, want: "GET /api/users/:id"},
	{name: "autoload", src: `== app.js
const path = require('path');
const AutoLoad = require('@fastify/autoload');
module.exports = async function (fastify, opts) {
  fastify.register(AutoLoad, { dir: path.join(__dirname, 'routes'), options: Object.assign({}, opts) });
};
== routes/root.js
module.exports = async function (fastify, opts) {
  fastify.get('/', async () => ({}));
};
== routes/users/index.js
module.exports = async function (fastify, opts) {
  fastify.get('/:id', async () => ({}));
};
== routes/users/admin/index.js
module.exports = async function (fastify, opts) {
  fastify.get('/x', async () => ({}));
};
`, want: "GET /; GET /users/:id; GET /users/admin/x"},
	{name: "autoload with a prefix", src: `== src/app.ts
import { join } from 'node:path';
import autoload from '@fastify/autoload';
import Fastify from 'fastify';
const app = Fastify();
app.register(autoload, { dir: join(__dirname, 'routes'), options: { prefix: '/api' } });
== src/routes/users/index.ts
import { FastifyPluginAsync } from 'fastify';
const users: FastifyPluginAsync = async (fastify) => {
  fastify.get('/:id', async () => ({}));
};
export default users;
== src/routes/pets/index.ts
import { FastifyPluginAsync } from 'fastify';
export const autoPrefix = '/animals';
const pets: FastifyPluginAsync = async (fastify) => {
  fastify.get('/:id', async () => ({}));
};
export default pets;
`, want: "GET /api/users/:id; GET /api/animals/:id"},
	{name: "prefix not read", src: `== app.js
const fastify = require('fastify')();
fastify.register(require('./users'), { prefix: cfg.base });
== users.js
module.exports = async function (fastify, opts) {
  fastify.get('/:id', h);
};
`, want: "GET /…/:id ?"},
}

var koaStyles = []routeStyle{
	{name: "literal", src: `== a.js
const Koa = require('koa');
const Router = require('@koa/router');
const app = new Koa();
const router = new Router();
router.get('/a', h);
router.post('/b/:id', auth, h);
router.del('/c', h);
router.all('/any', h);
app.use(router.routes());
`, want: "GET /a; POST /b/:id; DELETE /c; ANY /any"},
	{name: "constant", src: "== a.js\nconst Router = require('@koa/router');\nconst router = new Router();\nconst P = '/c';\nrouter.get(P, h);\nrouter.get(`${P}/d`, h);\n",
		want: "GET /c; GET /c/d"},
	{name: "constructor prefix", src: `== a.js
const Router = require('@koa/router');
const router = new Router({ prefix: '/users' });
router.get('/', h);
router.get('/:id', h);
`, want: "GET /users; GET /users/:id"},
	{name: "prefix method", src: `== a.js
const Router = require('koa-router');
const router = new Router();
router.prefix('/things');
router.get('/:id', h);
`, want: "GET /things/:id"},
	{name: "named and several paths", src: `== a.js
const Router = require('koa-router');
const router = new Router();
router.get('user', '/users/:id', h);
router.get(['/a', '/b'], h);
router.register('/c', ['GET', 'POST'], h);
`, want: "GET /users/:id; GET /a; GET /b; GET /c; POST /c"},
	{name: "chained", src: `== a.js
const Router = require('koa-router');
const router = new Router();
router
  .get('/a', h)
  .put('/b', h);
`, want: "GET /a; PUT /b"},
	{name: "nested routers", src: `== a.js
const Router = require('koa-router');
const forums = new Router();
const posts = new Router();
posts.get('/:pid', h);
forums.use('/forums/:fid/posts', posts.routes(), posts.allowedMethods());
`, want: "GET /forums/:fid/posts/:pid"},
	{name: "routers from other files", src: `== app.js
const Koa = require('koa');
const Router = require('koa-router');
const users = require('./users');
const api = new Router({ prefix: '/api' });
api.use('/users', users.routes());
new Koa().use(api.routes());
== users.js
const Router = require('koa-router');
const router = new Router();
router.get('/:id', h);
module.exports = router;
`, want: "GET /api/users/:id"},
	{name: "koa-mount", src: `== app.js
const Koa = require('koa');
const mount = require('koa-mount');
const users = require('./users');
const app = new Koa();
app.use(mount('/users', users.routes()));
== users.js
const Router = require('koa-router');
const router = new Router();
router.get('/:id', h);
module.exports = router;
`, want: "GET /users/:id"},
	{name: "prefix not read", src: `== a.js
const Router = require('koa-router');
const router = new Router({ prefix: cfg.base });
router.get('/:id', h);
`, want: "GET /…/:id ?"},
}

const nestHead = "import { Controller, Get, Post, All, Put, Delete, Version } from '@nestjs/common';\n"

var nestStyles = []routeStyle{
	{name: "literal", src: "== a.controller.ts\n" + nestHead + `
@Controller('cats')
export class CatsController {
  @Get()
  all() {}
  @Get(':id')
  one() {}
  @Post('/x')
  async make(@Body() dto: Dto) {}
  @All('any')
  any() {}
}
`, want: "GET /cats; GET /cats/:id; POST /cats/x; ANY /cats/any"},
	{name: "no controller path", src: "== a.controller.ts\n" + nestHead + `
@Controller()
export class AppController {
  @Get()
  root() {}
  @Get('health')
  health() {}
}
`, want: "GET /; GET /health"},
	{name: "path option", src: "== a.controller.ts\n" + nestHead + `
@Controller({ path: 'dogs', host: 'x.example.com' })
export class DogsController {
  @Get(':id')
  one() {}
}
`, want: "GET /dogs/:id"},
	{name: "several paths", src: "== a.controller.ts\n" + nestHead + `
@Controller(['a', 'b'])
export class AbController {
  @Get(['x', 'y'])
  one() {}
}
`, want: "GET /a/x; GET /a/y; GET /b/x; GET /b/y"},
	{name: "constants", src: "== a.controller.ts\n" + nestHead + `import { ROUTES, BIRDS } from './routes';
const FISH = 'fish';
@Controller(FISH)
export class FishController {
  @Get(':id')
  one() {}
}
@Controller(BIRDS)
export class BirdsController {
  @Get(ROUTES.one)
  one() {}
}
== routes.ts
export const BIRDS = 'birds';
export const ROUTES = { one: 'one/:id' } as const;
`, want: "GET /fish/:id; GET /birds/one/:id"},
	{name: "global prefix", src: `== src/main.ts
import { NestFactory } from '@nestjs/core';
async function bootstrap() {
  const app = await NestFactory.create(AppModule);
  app.setGlobalPrefix('api');
  await app.listen(3000);
}
== src/a.controller.ts
` + nestHead + `
@Controller('cats')
export class CatsController {
  @Get(':id')
  one() {}
}
== package.json
{}
`, want: "GET /api/cats/:id"},
	{name: "versions", src: `== src/main.ts
import { NestFactory } from '@nestjs/core';
import { VersioningType } from '@nestjs/common';
async function bootstrap() {
  const app = await NestFactory.create(AppModule);
  app.enableVersioning({ type: VersioningType.URI });
  await app.listen(3000);
}
== src/a.controller.ts
` + nestHead + `
@Controller({ path: 'cats', version: '1' })
export class CatsController {
  @Get(':id')
  one() {}
}
@Controller('dogs')
export class DogsController {
  @Version('2')
  @Get(':id')
  one() {}
}
== package.json
{}
`, want: "GET /v1/cats/:id; GET /v2/dogs/:id"},
	{name: "router module", src: `== src/app.module.ts
import { Module } from '@nestjs/common';
import { RouterModule } from '@nestjs/core';
import { AdminModule } from './admin.module';
@Module({ imports: [AdminModule, RouterModule.register([{ path: 'admin', module: AdminModule }])] })
export class AppModule {}
== src/admin.module.ts
import { Module } from '@nestjs/common';
import { CatsController } from './a.controller';
@Module({ controllers: [CatsController] })
export class AdminModule {}
== src/a.controller.ts
` + nestHead + `
@Controller('cats')
export class CatsController {
  @Get(':id')
  one() {}
}
== package.json
{}
`, want: "GET /admin/cats/:id"},
}
