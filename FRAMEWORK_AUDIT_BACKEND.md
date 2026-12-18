# Backend framework audit on public projects

Audited commit: `d2f9720c` (branch `audit/e2e-perf-accuracy-fixes`). This document measures and designs; no product code was changed.
Every number, score and quoted answer below was observed on this machine and is marked **[MEASURED LOCALLY]** where it is a count. Proposals in the DESIGN section are designs, not measurements.

## 1. Method

- **Binary.** Built as releases are: `CGO_ENABLED=0 GOARCH=arm64 go build -tags "$(scripts/grammar-tags.sh)" ./cmd/graphlume` (Go 1.26.12, module cache read offline).
- **Repos.** 23 public repositories, `git clone --depth 1` from github.com, SHAs in section 2. No repository build or install script was run; nothing was installed from the network.
- **Isolation.** Every graphlume command ran with `HOME` (and Go/XDG caches) under `/tmp/graphlume-competitive-bench/frameworks-be/home`.
- **Index.** `graphlume index --full -q` per repository (all 23 returned rc=0 [MEASURED LOCALLY]).
- **Truth sets.** Written by reading the application source before asking GraphLume, 8 questions per framework with file, symbol and evidence lines (`results/<repo>/truth.json`):
  a1 route → handler; a2 route → handler through a prefix, group, nested router or annotation composition; b middleware/guard/filter for a route applied at group, controller or global level; c handler → table/model; d dependency injection or wiring; e callers through the framework's indirection; f config/env key → reader; g negative (a route that does not exist).
  FastAPI got 3 harder questions (h1 sub-app mount, h2 class-based dependency, h3 websocket) and gRPC Go 4 (r1 implementation, r2 registration, r3 interceptor, r4 negative).
- **Asking.** Through the MCP server over stdio (`graphlume serve --profile full`) with the benchmark's `mcpclient.py`, in the style of the `crosslayer` suite: `context` with the plain question first, then the specific tool (`endpoints`, `callers`, `callees`, `explore`, `references`, `tables`, `config`, `implementations`, `search`, `symbol`). Every call and its full answer is logged in `results/<repo>/calls.jsonl`.
- **Scoring.** hit: the expected file and symbol (and for a2 the full served path) is stated by a tool an agent would call. partial: the expected file surfaces but the link asked about is not stated (wrong or missing prefix, "no handler recorded", found by text match only). miss: nothing useful. wrong: a confident answer naming something else. Negative: correct-empty or invented.
  Four cells marked `*` were lowered from hit to partial by the coordinator so that one rule holds everywhere: a route shown without the application-level prefix it is served under is partial.
- **Root cause.** For every non-hit the index (`.graphlume/index.db`) was queried and the responsible code located; file:line references are relative to the repository root.
- **Compiler path.** After the heuristic answers were recorded (index copied to `results/<repo>/graphlume-heuristic/`), `graphlume resolve --foreground -q` ran with no build consent and the non-hits were asked again.
- **Who measured.** Rails by the coordinating session; the other frameworks by five parallel sub-sessions following one written procedure (`BRIEF.md` in the data directory). The coordinator spot-checked 23 of the cited file:line references against the source; one line number was corrected (`goNewRouter` is `gomount.go:94`).

Limits of this audit:
- One application per framework, 8 questions each: the scores describe these applications, not the framework in general.
- Several applications lack a pattern, so a closest analogue was used and is named in `audit.json`: Sinatra (no namespace, database, DI or ENV read; a2 is n/a), chi (no database, no DI), Ktor `mvc-web` (no `authenticate`, no DI container), Express/Koa/Next.js d (module singleton), Fastify c (Elasticsearch, not SQL), Django d (dotted-string setting), Rails d (`devise_for` controller override).
- The default MCP profile (`minimal`) does not expose `endpoints`, `tables`, `config` or `implementations`: a call to `endpoints` on a default `graphlume serve` returned `unknown tool "endpoints"` [MEASURED LOCALLY]. Nearly every route hit below came from `endpoints`; `context` alone rarely named a handler method.

## 2. Repositories

| Repo dir | URL | SHA | Framework | Version (as read from the manifest) |
|---|---|---|---|---|
| rails | https://github.com/gothinkster/rails-realworld-example-app | a2ae4fff78b3 | Rails | rails 4.2.6 (Gemfile.lock:97) |
| sinatra | https://github.com/sinatra/sinatra-recipes | 86827b8d3998 | Sinatra | sinatra 4.2.0 (Gemfile.lock:47; Gemfile:5 unpinned) |
| django | https://github.com/gothinkster/django-realworld-example-app | 29c9d42831fa | Django + DRF | Django==1.10.5, djangorestframework==3.4.4 (requirements.txt) |
| flask | https://github.com/gothinkster/flask-realworld-example-app | 4b95fb2227df | Flask | Flask ==1.0.2, flask-jwt-extended ==3.10.0, flask-sqlalchemy ==2.3.2, sqlalchemy ==1.2.9 (Pipfile.lock; requi… |
| express | https://github.com/gothinkster/node-express-realworld-example-app | 30b68e1e8814 | Express | express ~4.18.1, @prisma/client ^4.16.1, express-jwt ^8.4.1 (package.json:17-23) |
| nestjs | https://github.com/lujakob/nestjs-realworld-example-app | c1c2cc4e448b | NestJS | @nestjs/core ^7.0.5, @nestjs/typeorm ^7.0.0, typeorm ^0.2.24 (package.json:26-46) |
| nextjs | https://github.com/shadcn-ui/taxonomy | 298a8857c712 | Next.js route handlers | next 13.3.2-canary.13, next-auth 4.22.1, @prisma/client ^4.13.0, @t3-oss/env-nextjs ^0.2.2 (package.json:30-7… |
| koa | https://github.com/gothinkster/koa-knex-realworld-example | 602e234139c4 | Koa | koa ^2.6.2, koa-router ^7.4.0, knex 0.19.5 (package.json:68-75) |
| fastify | https://github.com/delvedor/fastify-example | d87b6586d09d | Fastify | fastify ^4.9.2, @fastify/autoload ^5.4.1, @fastify/env ^4.1.0, fastify-plugin ^4.3.0 (package.json:31-48) |
| spring | https://github.com/spring-projects/spring-petclinic | 3be767b4d6eb | Spring Boot | spring-boot-starter-parent 4.2.0 (pom.xml:7-8) |
| ktor | https://github.com/ktorio/ktor-samples | 61514268dad1 | Ktor | io.ktor.plugin 3.6.3 (mvc-web/build.gradle.kts:8); Exposed 0.61.0 (mvc-web/gradle.properties:3 exposed_versio… |
| aspnet | https://github.com/gothinkster/aspnetcore-realworld-example-app | 0b3599256ed4 | ASP.NET Core MVC | net10.0 (Directory.Build.props:3 TargetFramework); Microsoft.AspNetCore.Authentication.JwtBearer / EF Core 10… |
| minimalapi | https://github.com/davidfowl/TodoApi | 307a1eadbbd7 | ASP.NET Core minimal APIs | net9.0 (Directory.Build.props:4 TargetFramework); Microsoft.AspNetCore.* / EF Core 9.0.8 (Directory.Packages.… |
| gin | https://github.com/gothinkster/golang-gin-realworld-example-app | de2be2ab8832 | Gin | github.com/gin-gonic/gin v1.10.0 (go.mod:6) |
| echo | https://github.com/xesina/golang-echo-realworld-example-app | e578590b51e9 | Echo | github.com/labstack/echo/v4 v4.1.16 (go.mod:10); github.com/jinzhu/gorm v1.9.8 |
| chi | https://github.com/go-chi/chi | 7a71d40988a6 | net/http + chi | github.com/go-chi/chi/v5 at repo HEAD 7a71d40 (go.mod: module github.com/go-chi/chi/v5, go 1.24); the example… |
| axum | https://github.com/launchbadge/realworld-axum-sqlx | f1b256547732 | Axum | axum 0.3.4 (Cargo.toml:16), sqlx 0.5, clap 3.0.0-beta.5 |
| actix | https://github.com/snamiki1212/realworld-v1-rust-actix-web-diesel | 1b844c094208 | Actix-web | actix-web 4.3 (Cargo.toml:14), diesel 2.1.0 |
| laravel | https://github.com/gothinkster/laravel-realworld-example-app | e45c37c8a5f5 | Laravel | laravel/framework 5.5.* (composer.json:10), locked v5.5.45 (composer.lock:472) |
| symfony | https://github.com/symfony/demo | 2057831c670e | Symfony | symfony/framework-bundle ^8 (composer.json:25), locked v8.2.2 (composer.lock:3770); doctrine/orm ^3.8 (compos… |
| phoenix | https://github.com/gothinkster/elixir-phoenix-realworld-example-app | 8620fb282970 | Phoenix | phoenix ~> 1.3.0 (mix.exs:41), locked 1.3.4 (mix.lock:35); ecto 2.2.11 (mix.lock:14) |
| fastapi | https://github.com/fastapi/fastapi | be154114d8e4 | FastAPI | fastapi 0.168.3 (fastapi/__init__.py __version__; pyproject.toml version is dynamic from that file) |
| grpcgo | https://github.com/grpc/grpc-go | 80aaccd1c867 | gRPC Go | google.golang.org/grpc at repo HEAD (go.mod:1 module google.golang.org/grpc, go 1.26.0); examples use the in-… |

## 3. Scores

Frameworks covered with the full 8 questions: 21 [MEASURED LOCALLY]. Plus FastAPI (3 harder patterns) and gRPC Go (4 questions).

| Framework | a1 route | a2 composed route | b middleware/guard | c handler→table | d DI/wiring | e callers | f config | g negative | hits/8 |
|---|---|---|---|---|---|---|---|---|---|
| Rails | partial | partial | miss | partial | partial | hit | partial | correct-empty | 2 |
| Sinatra | partial | n/a | miss | partial | partial | miss | partial | correct-empty | 1 |
| Django + DRF | partial | partial | miss | partial | partial | hit | partial | correct-empty | 2 |
| Flask | partial | partial | miss | partial | partial | hit | partial | correct-empty | 2 |
| Express | partial | partial | partial | partial | wrong | hit | partial | correct-empty | 2 |
| NestJS | hit | hit | partial | partial | hit | hit | partial | correct-empty | 5 |
| Next.js route handlers | hit | hit | partial | partial | hit | hit | partial | correct-empty | 5 |
| Koa | partial | partial | miss | miss | wrong | hit | wrong | correct-empty | 2 |
| Fastify | partial | partial | partial | partial | partial | partial | partial | correct-empty | 1 |
| Spring Boot | hit | hit | partial | partial | hit | hit | partial | correct-empty | 5 |
| Ktor | partial | partial | partial | partial | hit | hit | partial | correct-empty | 3 |
| ASP.NET Core MVC | partial* | partial* | partial | partial | hit | miss | partial | correct-empty | 2 |
| ASP.NET Core minimal APIs | miss | partial | partial | partial | partial | hit | partial | correct-empty | 2 |
| Gin | hit | hit | partial | hit | hit | hit | hit | correct-empty | 7 |
| Echo | hit | partial | partial | hit | partial | hit | partial | correct-empty | 4 |
| net/http + chi | hit | hit | hit | hit | hit | hit | partial | correct-empty | 7 |
| Axum | hit | partial | partial | hit | hit | hit | partial | correct-empty | 5 |
| Actix-web | miss | partial | miss | partial | hit | hit | hit | correct-empty | 4 |
| Laravel | partial* | partial | miss | miss | partial | hit | miss | invented | 1 |
| Symfony | partial* | partial | miss | partial | hit | hit | partial | correct-empty | 3 |
| Phoenix | hit | hit | miss | partial | partial | hit | partial | correct-empty | 4 |
| **Total (21)** | 11 partial, 8 hit, 2 miss | 14 partial, 6 hit, 1 n/a | 11 partial, 9 miss, 1 hit | 15 partial, 4 hit, 2 miss | 10 hit, 9 partial, 2 wrong | 18 hit, 2 miss, 1 partial | 17 partial, 2 hit, 1 wrong, 1 miss | 20 correct-empty, 1 invented | |

Overall, 168 question slots: 78 partial, 49 hit, 20 correct-empty, 16 miss, 3 wrong, 1 n/a, 1 invented [MEASURED LOCALLY]

Additional sets [MEASURED LOCALLY]:

| Set | Scores |
|---|---|
| FastAPI harder patterns | h1 sub-app mount: partial; h2 class-based dependency: hit; h3 websocket: hit |
| gRPC Go | r1 implementation: partial; r2 registration: hit; r3 interceptor: partial; r4 negative: correct-empty |

What the table says:
- **Callers (e) is the strong column**: 18 of 21 hit.
- **Negatives (g) are safe on `endpoints`**: 20 of 21 correct-empty. The one invention is Laravel (`'except' => [...]` in the options array is not read). In all 21, `context` listed neighbouring routes under "verdict: strong" and never said the route is absent.
- **Middleware/guards (b) is the weakest column**: 1 hit of 21 (chi).
- **Handler → table (c)**: 4 hits, all Go or Rust. Every other ORM reader lost the access because it is gated per file.
- **Config (f)**: 2 hits. Only Go, Java, Python and JavaScript have read patterns.
- **Wrong answers**: 3, all in Express/Koa (`definition` of a module singleton falls through to an unrelated manifest/YAML key; `config` says "never read" for a key whose 3 reads are in the index).

### Compiler path [MEASURED LOCALLY]

| Language | What ran | Effect on the non-hits |
|---|---|---|
| Go (gin, echo, chi, grpcgo) | built-in go/types pass, dependencies stubbed (no module download) | echo d and f became hits; gRPC r1 became a type-level hit (`implementations` exact), endpoint still bound to the proto; gin unchanged; chi example app not type-checked (`_examples/`, own module) |
| Python (django, flask, fastapi) | scip-python 0.6.6 already on PATH | no score changed; some references became exact |
| TypeScript/JavaScript (5 repos) | scip-typescript v0.3.14 already on PATH | no score changed; NestJS b gained an exact reference to the middleware class, still no route link |
| Ruby (rails, sinatra) | not run: "scip-ruby is not installed" | none |
| Rust (axum, actix) | not run: "rust-analyzer is not installed" | none |
| Java/Kotlin (spring, ktor) | not run: scip-java needs `--allow-repo-build` | none |
| C# (aspnet, minimalapi) | not run: "dotnet is not installed" | none |
| PHP, Elixir (laravel, symfony, phoenix) | resolve rc=0, no compiler for the language | none |

The compiler path fixes type questions (interface → implementation, variable reads). It did not close a single route, prefix, middleware, table or config gap, because those are framework semantics that no type checker states.

## 4. Every non-hit: question, expected, got, root cause

Generated from `results/<repo>/audit.json`; long answers are cut with "…" and are complete in the data directory.

### Rails — `rails`

- **a1 — partial.** Which controller action serves GET /api/tags?
  - Expected: TagsController#index (app/controllers/tags_controller.rb)
  - Got: endpoints query /api/tags -> 0 endpoints; query /tags -> GET /tags -> TagsController.index [high]. Handler right, /api scope prefix missing.
  - Root cause: scope takes its segment only from a quoted first string (railsFirstStr); a symbol first argument (:api) is accepted only for namespace — `internal/analyze/api/routes_rails.go:178-182`, `internal/analyze/api/routes_rails.go:32`
  - Compiler path: did not run: scip-ruby (ruby): not run: scip-ruby is not installed
- **a2 — partial.** Which controller action serves POST /api/articles/:article_slug/favorite?
  - Expected: FavoritesController#create (app/controllers/favorites_controller.rb)
  - Got: POST /articles/:article_id/favorite config/routes.rb:14 (no handler recorded: the route hands FavoriteController.create to the framework)
  - Root cause: singular `resource :favorite` maps to FavoritesController in Rails (controller name is pluralised); railsController camel-cases the name as written. param: is captured by railsOptStr (:29) but not consumed, so :id/:article_id are emitted instead of :slug/:article_slug. Plus the scope prefix gap of a1. — `internal/analyze/api/routes_rails.go:242`, `internal/analyze/api/routes_rails.go:92-96`, `internal/analyze/api/routes_rails.go:217-222`, `internal/analyze/api/routes_rails.go:244-246`
  - Compiler path: did not run
- **b — miss.** Which before_action filters run before DELETE /api/articles/:slug (ArticlesController#destroy)?
  - Expected: authenticate_user! (controller level) + underscore_params!, authenticate_user (ApplicationController) (app/controllers/application_controller.rb)
  - Got: explore(ArticlesController.destroy): 0 callers, 0 callees, endpoint only; callers/references(authenticate_user!) = 0 (INCOMPLETE: name appears in 5 other places not recorded as calls)
  - Root cause: no code handles before_action/skip_before_action: grep over internal/**/*.go (non-test) finds nothing — `internal/analyze/api/routes_rails.go (no before_action handling)`
  - Compiler path: did not run
- **c — partial.** Which database table/model does ArticlesController#show read?
  - Expected: Article / table articles (app/models/article.rb)
  - Got: context lists class Article by name match; tables: `articles (0 read(s), 0 write(s))`; callees(ArticlesController.show) = 0
  - Root cause: the reader is gated per file on ApplicationRecord/ActiveRecord::Base and only matches models declared in the same file, so Model.x calls in controllers are dropped; dynamic finders (find_by_slug!, find_by_username!) are not in the method set — `internal/analyze/db/orm_activerecord.go:28`, `internal/analyze/db/orm_activerecord.go:20-25`
  - Compiler path: did not run
- **d — partial.** Which controller does devise_for wire in for sessions (POST /api/users/login)?
  - Expected: SessionsController#create (app/controllers/sessions_controller.rb)
  - Got: context lists class SessionsController by name match; endpoints query login/users -> 0; references(SessionsController) = 0 (1 unresolved)
  - Root cause: devise_for :users, controllers: {sessions: :sessions}, path_names: {sign_in: :login} is not read; no route and no controller override binding — `internal/analyze/api/routes_rails.go:113 (extractRails has no devise_for case)`
  - Compiler path: did not run
- **f — partial.** Where is the secret_key_base secret read (and which env var feeds it in production)?
  - Expected: ApplicationController#authenticate_user :22 and User#generate_jwt app/models/user.rb:23; ENV["SECRET_KEY_BASE"] config/secrets.yml:22 (app/controllers/application_controller.rb)
  - Got: context names User.generate_jwt and ApplicationController.authenticate_user as text matches; config(secret_key_base) and config(SECRET_KEY_BASE): no such key; search finds the 2 lines
  - Root cause: no Ruby usage pattern (ENV[...], ENV.fetch, Rails.application.secrets.x / credentials.x); config/secrets.yml is excluded as secret-bearing so the key is not declared either — `internal/analyze/config/config.go:515-535`
  - Compiler path: did not run

### Sinatra — `sinatra`

- **a1 — partial.** Which code handles GET /activity?
  - Expected: the block of `get '/activity' do` (app.rb:142-151); it calls helpers get_authors and get_activity_by_author (app.rb)
  - Got: the route is located exactly (GET /activity app.rb:142) and honestly reported as having no named handler; the block body is not a symbol, so what the route does (its calls to get_authors / get_activity_by_author) is not reachable…
  - Root cause: In classic and modular Sinatra the handler IS the block. With no symbol for it, the endpoint is a dead end in the graph: no callees, no impact from helpers back to routes. — `internal/analyze/api/routes_sinatra.go:60-65 (Route is emitted with Line only and no Hand…`, `internal/parse/lang_ruby_bare.go:27-29 (bare receiverless calls are read in method bodies…`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0; it printed: "Compiler: scip-ruby (ruby): not run: scip-ruby is …
- **b — miss.** Which before filter runs for GET /p/:topic/:article?
  - Expected: `before '/p/:topic/:article' do` (app.rb:47-50), which calls helper prepare_title; in production also the unconditional `before do` at app.rb:31 and `use Rack::Cache` at :29 (app.rb)
  - Got: no tool states a before filter for the route; the filter bodies are visible only as '(top level) app.rb:49,54' callers of prepare_title
  - Root cause: Sinatra filters are top-level DSL blocks with an optional path pattern; matching the pattern against route paths (same literal, or a pattern prefix/glob) is what links them to routes. — `internal/analyze/api/routes_sinatra.go:23-29, 60 (only get/post/put/patch/delete are matc…`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0; it printed: "Compiler: scip-ruby (ruby): not run: scip-ruby is …
- **c — partial.** Which external data source does the GET /activity handler read (through its helpers)?
  - Expected: helper commits -> settings.github_connection.get('/repos/sinatra/sinatra-recipes/commits') (GitHub API, https://api.github.com/) (app.rb)
  - Got: helper chain get_authors/get_activity -> commits is bound at high and explore shows the source line with the GitHub path, but the route->helper hop is missing and no tool reports the outbound HTTP call as such
  - Root cause: Analogue question (no DB in this app). The index already knows the outbound call; the gap is presentation plus the missing route-block -> helper edge. — `internal/registry/clientcalls.go (client calls are kept for matching against endpoints; a…`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0; it printed: "Compiler: scip-ruby (ruby): not run: scip-ruby is …
- **d — partial.** What object is settings.github_connection, and where is it wired?
  - Expected: Faraday.new('https://api.github.com/') built in the `configure do` block and registered with `set :github_connection, github_connection` (app.rb)
  - Got: only full-text search reaches app.rb:16 (the Faraday.new line); no symbol for the setting, no link between `set :github_connection` and `settings.github_connection`
  - Root cause: Analogue question (Sinatra has no container). — `no code handles Sinatra `set :name, value` / `settings.name`: grep -rn 'settings\\.' inte…`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0; it printed: "Compiler: scip-ruby (ruby): not run: scip-ruby is …
- **e — miss.** Who calls the helper get_authors?
  - Expected: the GET /activity route block (app.rb:144) (app.rb)
  - Got: 0 callers recorded; the answer is honest about it (INCOMPLETE, 'its name appears in 1 other place(s) that are not recorded as calls') but does not say where
  - Root cause: `@authors = get_authors` inside a route block is a receiverless, argument-less call — an `identifier` node to the grammar. The bare-call pass deliberately skips DSL blocks, which in Sinatra are exactly where handlers live. — `internal/parse/lang_ruby_bare.go:27-29 and :63-66 (find() visits only `method` / `singlet…`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0; it printed: "Compiler: scip-ruby (ruby): not run: scip-ruby is …
- **f — partial.** Where is the Sinatra setting :menu read?
  - Expected: `settings.menu.each` in the inline slim layout template (app.rb:196); set at app.rb:44 (app.rb)
  - Got: found only by full-text search (app.rb:196, inside the inline slim template after __END__); config knows nothing of Sinatra settings
  - Root cause: Analogue question (the app reads no ENV). Note the same table means a Ruby ENV['DATABASE_URL'] read would also be missed. — `internal/analyze/config/config.go:515-535 (usagePatterns: no Ruby pattern at all — neithe…`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0; it printed: "Compiler: scip-ruby (ruby): not run: scip-ruby is …

### Django + DRF — `django`

- **a1 — partial.** Which view handles POST /api/users/login?
  - Expected: LoginAPIView.post (conduit/apps/authentication/views.py)
  - Got: No endpoint for any django.conf.urls.url() route (0 of 9). Handler class surfaces only by name/text match in context and by full-text search of urls.py:10.
  - Root cause: The Django urlconf reader recognises path() and re_path() only. This app (Django 1.10) declares every route with django.conf.urls.url(regex, view), so no route is extracted. Also regex paths with named groups (?P<name>...) and the optional-slash suffix /?$ are not normalised (only leading ^ and trailing $ are stripped at routes… — `internal/analyze/api/routes.go:1202 (djangoPath regex `^(?:re_)?path\s*\(` — only path()/…`, `internal/analyze/api/routes.go:1240 (extractDjango uses only djangoPath)`, `internal/analyze/api/routes.go:1257 (handler = class name via lastIdent; no per-verb meth…`
  - Compiler path: ran, unchanged
- **a2 — partial.** Which handler serves GET /api/articles/{slug}?
  - Expected: ArticleViewSet.retrieve (conduit/apps/articles/views.py)
  - Got: Right handler ArticleViewSet.retrieve, but path is /articles/{pk}: the /api prefix from conduit/urls.py is missing and lookup_field='slug' is ignored.
  - Root cause: Three gaps: (1) url() spelling not accepted for include mounts, so the composed /api prefix is lost; (2) the detail parameter is always {pk}; (3) the viewset's methods are looked up only in urls.py, the class lives in views.py, so the fallback emits all six standard actions including two the class does not have. — `internal/analyze/api/routes_drf.go:22 (drfIncludeURL requires `(?:re_)?path(`; `url(r'^',…`, `internal/analyze/api/pymount.go:76 (pyDjangoInclude requires `(?:re_)?path(`; `url(r'^api…`, `internal/analyze/api/routes_drf.go:185 (detail path hard-coded root + "/{pk}"; lookup_fie…`, `internal/analyze/api/routes_drf.go:60-124 (drfViewSets reads only classes in the SAME fil…`, `internal/analyze/api/routes_drf.go:166-171 (viewset class not in the file -> all six stan…`
  - Compiler path: ran, unchanged
- **b — miss.** Which authentication class and permission run for GET /api/user?
  - Expected: JWTAuthentication.authenticate (conduit/apps/authentication/backends.py)
  - Got: Nothing links the route or view to JWTAuthentication (global DRF setting); IsAuthenticated appears only inside the view's source excerpt. No endpoint exists for /user at all.
  - Root cause: No reader exists for DRF class attributes permission_classes/authentication_classes or for the REST_FRAMEWORK settings dict's dotted-path strings (DEFAULT_AUTHENTICATION_CLASSES / DEFAULT_PERMISSION_CLASSES), nor for Django MIDDLEWARE. — `internal/analyze/api/routes.go:1202 (route not extracted)`, `no code handles DRF guards: grep -rn 'permission_classes|authentication_classes|DEFAULT_A…`, `internal/analyze/api/pydepends.go + internal/pipeline/pydepends.go (the only Python guard…`
  - Compiler path: ran, unchanged
- **c — partial.** Which database model/table does the handler for DELETE /api/articles/{article_slug}/comments/{comment_pk} touch?
  - Expected: Comment (conduit/apps/articles/models.py)
  - Got: Model Comment / table articles_comment and the view class both surface, but the table shows 0 reads / 0 writes and no tool states that destroy touches it. callees binds comment.delete() (a model instance delete) to an unrelated v…
  - Root cause: Django ORM call sites are only recognised in the file that declares the model. Views that import the model (`from .models import Comment`) and call Comment.objects.get / queryset = Comment.objects.all() / instance.delete() produce no table access. — `internal/analyze/db/orm_django.go:30 (ormGated(src, "django.db", "from django"): views.py…`, `internal/analyze/db/orm_django.go:39-66 (entities = model classes declared in THIS file; …`, `internal/analyze/db/orm_lines.go:71 (ormSites: per-file receiver map)`, `internal/analyze/db/orm_django.go:42 (`strings.Contains(m[2], "Model")` also accepts seri…`
  - Compiler path: ran, changed: partial (better evidence, same score) — references Comment: 'conduit/apps/articles/views.py: - references CommentsDestroyAPIView.destroy :151,152 (*)' [confide…
- **d — partial.** Which concrete function is wired as the DRF exception handler (REST_FRAMEWORK EXCEPTION_HANDLER)?
  - Expected: core_exception_handler (conduit/apps/core/exceptions.py)
  - Got: The function and the settings constant both surface in context by name match, but no tool states that the setting wires the function (references: 0).
  - Root cause: Django/DRF wire implementations by dotted module path strings in settings.py (REST_FRAMEWORK, MIDDLEWARE, AUTHENTICATION_BACKENDS, AUTH_USER_MODEL). No extractor resolves such strings to symbols. — `no code handles dotted-path strings in Python settings: grep -rn 'EXCEPTION_HANDLER|DEFAU…`, `internal/analyze/di/di.go:1-17 (DI reader is Java Spring/Lombok only)`
  - Compiler path: ran, unchanged
- **f — partial.** Where is the SECRET_KEY setting read?
  - Expected: JWTAuthentication._authenticate_credentials, User._generate_jwt_token (conduit/apps/authentication/backends.py + conduit/apps/authentication/models.py)
  - Got: context names both reading classes and the right member functions, but only as full-text matches; config says the key is neither declared nor read, references says 0.
  - Root cause: Django settings are Python module constants read through `from django.conf import settings; settings.NAME`. Neither side is modelled as configuration, and the attribute read is not bound to the settings.py constant. — `internal/analyze/config/config.go:514-535 (usagePatterns: Python has only os.environ / os…`, `internal/analyze/config/config.go formatOf/declaration readers (declarations come only fr…`
  - Compiler path: ran, unchanged

### Flask — `flask`

- **a1 — partial.** Which function handles POST /api/users/login?
  - Expected: login_user (conduit/user/views.py)
  - Got: Right handler login_user, but the route is reported as GET (it is POST); filtering endpoints by method POST returns nothing.
  - Root cause: Flask's methods= accepts any iterable; the reader only parses a [..] list, so a tuple (or set) silently falls back to GET and the POST/PUT/DELETE routes are mislabelled and collapse onto the GET symbol of the same path. — `internal/analyze/api/routes.go:857 (pyMethodsArg = `methods\s*=\s*\[([^\]]*)\]` — list li…`, `internal/analyze/api/routes.go:1061-1062 (verb defaults to GET when pyMethodsArg does not…`
  - Compiler path: ran, unchanged
- **a2 — partial.** Which function serves DELETE /api/articles/<slug>/comments/<cid>, and through which blueprint registration is it mounted?
  - Expected: delete_comment_on_article (conduit/articles/views.py)
  - Got: Right full path and handler, wrong method (GET instead of DELETE). The blueprint registration (conduit/app.py:46) is not stated by any answer; path is right only because this app uses no url_prefix.
  - Root cause: Same tuple methods= gap as a1. The app has no url_prefix so blueprint prefix composition is untested here. — `internal/analyze/api/routes.go:857`, `internal/analyze/api/routes.go:1061-1062`, `internal/analyze/api/pymount.go:77 (pyMountChild captures the dotted child `articles.view…`
  - Compiler path: ran, unchanged
- **b — miss.** Which authentication guard runs for PUT /api/user, and which app-level callback loads the user for it?
  - Expected: jwt_required (flask_jwt_extended decorator) ; jwt_identity (conduit/user/views.py + conduit/utils.py)
  - Got: Neither @jwt_required nor the global user loader jwt_identity is connected to the route or named in any answer.
  - Root cause: Flask guards are stacked decorators (@jwt_required, @login_required) or app/blueprint hooks (before_request, extension callbacks). None of these is read as a guard of the route. — `internal/analyze/api/routes.go:1046-1049 (Python route middlewares come only from Depends…`, `internal/analyze/api/routes.go:1166-1190 (pyHandlerAfter walks over the stacked decorator…`, `no code handles Flask hooks: grep -rn 'before_request|jwt_required|login_required|user_lo…`
  - Compiler path: ran, changed: miss (score unchanged) — references jwt_identity now: '- references (top level) conduit/extensions.py:49 [confidence=high source=compiler]'; explore update_use…
- **c — partial.** Which database table/model does the handler for GET /api/tags read?
  - Expected: Tags (conduit/articles/models.py)
  - Got: Model class Tags surfaces in context by name match only; no table 'tags' exists in the index (none of the 5 __tablename__ models or 3 db.Table association tables is declared) and no answer links get_tags to it.
  - Root cause: The SQLAlchemy reader is gated on a direct sqlalchemy import per file. The common Flask layout re-exports db/Model/Column from an app module (conduit.database / conduit.extensions), so model files and view files are skipped entirely. — `internal/analyze/db/orm_sqlalchemy.go:111-125 (usesSQLAlchemy: the file must itself `impo…`, `internal/analyze/db/orm_sqlalchemy.go:240-244 (Core tables need a bare `x = Table(`; `db.…`, `internal/analyze/db/orm_sqlalchemy.go:529-533 (the `Model.query...` reader exists but run…`
  - Compiler path: ran, changed: partial (better evidence) — references Tags now lists 'conduit/articles/views.py: - references get_tags :129 (*)' [confidence=exact source=compiler]; tables st…
- **d — partial.** Which concrete class implements save() called on the Article in favorite_an_article (the model base class injected into SQLAlchemy)?
  - Expected: CRUDMixin.save (conduit/extensions.py)
  - Got: context surfaces CRUDMixin (member save) by name match, but no relation says Article derives from it or that article.save() binds to CRUDMixin.save; callers(save) honestly reports 41 unattributed references.
  - Root cause: The base class arrives through two indirections: db = SQLAlchemy(model_class=CRUDMixin) then Model = db.Model. Nothing follows a class alias assigned from an attribute of a constructed object, so the hierarchy Article -> CRUDMixin is unknown and member calls on query results stay ambiguous. — `no code handles SQLAlchemy(model_class=X): grep -rn 'model_class' --include='*.go' intern…`, `internal/analyze/di/di.go:1-17 (DI reader covers Java Spring/Lombok only)`
  - Compiler path: ran, unchanged
- **f — partial.** Where is the CORS_ORIGIN_WHITELIST config key read?
  - Expected: register_blueprints (conduit/app.py)
  - Got: context puts the reading function first, but as a full-text match; the config tool says the key is neither declared nor read. (os.environ keys CONDUIT_SECRET / DATABASE_URL are found by config.)
  - Root cause: Flask configuration is a config class loaded with app.config.from_object and read through app.config[...] / app.config.get(...). Neither the class attributes (declarations) nor the app.config reads are modelled. — `internal/analyze/config/config.go:527-528 (Python usage patterns: os.environ / os.getenv …`, `internal/analyze/config/config.go:535 (generic `(?:^|[^\w.])config\.(?:Get\w*|get)\(` req…`
  - Compiler path: ran, unchanged

### Express — `express`

- **a1 — partial.** Which function handles GET / ?
  - Expected: anonymous arrow handler at src/main.ts:21 (src/main.ts)
  - Got: GET / at src/main.ts:21 is listed (right place); handler is an anonymous inline arrow, so endpoints says 'no handler recorded'. Scored partial by the brief's rule for 'no handler recorded'; the location given is the handler's loc…
  - Root cause: An inline arrow/function handler has no symbol; the endpoint is not linked to the code range of the arrow, so explore/callees of the endpoint are empty (0 callees) although the body calls services. — `internal/analyze/api/routes.go:1358-1381 (expressHandlerAndMiddlewares: only bare identif…`, `internal/mcp/discovery.go:225-229 (rendering of the missing handler)`
  - Compiler path: ran, unchanged
- **a2 — partial.** What is the full URL path of the endpoint that adds a comment to an article, and which function handles it?
  - Expected: anonymous async arrow handler at article.controller.ts:173 (calls addComment) (src/app/routes/article/article.controller.ts)
  - Got: POST /articles/:slug/comments at article.controller.ts:170 - the /api mount prefix is missing (endpoints query '/api' matches nothing) and no handler: 'the route hands slug to the framework'. callers(addComment) shows the call at…
  - Root cause: Two independent gaps. (1) Mount composition handles `parent.use('/prefix', child)` with identifier receivers only; this app builds the tree with chained calls on a `Router()` expression, an anonymous default-exported router and prefix-less mounts, so the '/api' prefix never reaches the leaf routers. (2) The handler reader has n… — `internal/analyze/api/jsmount.go:64 (jsUseStart needs `<ident>.use(`: `Router().use('/api'…`, `internal/analyze/api/jsmount.go:119-127 (parseUse rejects a use() with fewer than 2 argum…`, `internal/analyze/api/jsmount.go:70 (jsExportDefault reads only `export default <ident>`; …`, `internal/analyze/api/routes.go:1358-1381 (expressHandlerAndMiddlewares splits the remaini…`
  - Compiler path: ran, unchanged
- **b — partial.** Which middleware runs before the GET /api/tags handler?
  - Expected: cors(), bodyParser.json(), bodyParser.urlencoded() applied with app.use; auth.optional (express-jwt) on the route (src/main.ts (app level) and src/app/routes/auth/auth.ts (route level))
  - Got: No middleware is reported for the route. The route-level `auth.optional` leaks only as a mislabel ('the route hands optional to the framework') and in the verbatim route line; the app-level cors/bodyParser (src/main.ts:13-15) are…
  - Root cause: Express middleware is modelled only as named in-repo functions listed before a named handler in the same file. Application-level app.use() middleware in the entry file, middleware that is a member of an object (auth.required / auth.optional) and middleware from packages (cors(), bodyParser.json(), expressjwt(...)) have no repre… — `internal/analyze/api/routes.go:1301-1317 (appMiddlewares is collected per file: app.use()…`, `internal/analyze/api/routes.go:1358-1381 (with an inline handler the middleware identifie…`, `internal/pipeline/sink.go:535-539 (a middleware name is kept only if it resolves to an in…`
  - Compiler path: ran, unchanged
- **c — partial.** Which database table/model does the GET /api/tags handler read?
  - Expected: getTags -> prisma.tag.findMany (src/app/routes/tag/tag.service.ts)
  - Got: tables: table tag has 1 read, declared by src/prisma/schema.prisma:37 - but neither tables, explore nor callees (even with min_confidence=low) says who reads it; the endpoint has no link to getTags.
  - Root cause: A typed Prisma client call on a model declared in schema.prisma is as certain as a literal table name, yet it is stored as a low-confidence 'dynamically assembled SQL' read and filtered out of context/explore/callees; the tables tool counts it but does not say where it is. Combined with the missing endpoint->inline-handler link… — `internal/analyze/db/orm_prisma.go:213 (prismaClientStatements emits every `prisma.<model>…`, `internal/registry/dataaccess.go:207-213 (certain==0 => ConfidenceLow, detail '(dynamicall…`, `internal/mcp/discovery.go:321-325 (tables renders only '%d read(s), %d write(s)' per tabl…`, `internal/analyze/api/routes.go:1358-1381 (inline handler not linked, so route -> getTags …`
  - Compiler path: ran, unchanged
- **d — WRONG.** Which object is the `prisma` client that getTags in tag.service.ts uses, and where is it created?
  - Expected: prisma (default export) (src/prisma/prisma-client.ts)
  - Got: definition(prisma) answers with the package.json key: 'prisma (dependency) at package.json:11'; references/implementations say 'The only definition of "prisma" is a dependency at package.json:11'. The real object, const prisma at…
  - Root cause: Module-level singletons whose value is not a literal or a function (a `||` fallback with `new PrismaClient()`, an object literal, a call chain) are not indexed, so the hand-rolled 'DI' of a Node app - one shared instance default-exported from a module - has no definition to point at, and the lookup falls through to an unrelated… — `internal/parse/backend_cgo.go:204-205 (typescript definitions: a top-level `const` is a c…`, `internal/parse/queries.go:133-140 (typescript supplement: otherwise a const/let declarato…`
  - Compiler path: ran, unchanged
- **f — partial.** Where is the JWT_SECRET environment variable read?
  - Expected: auth (required/optional), generateToken (src/app/routes/auth/auth.ts, src/app/routes/auth/token.utils.ts)
  - Got: config finds key JWT_SECRET with the right count (3 readers) but prints one location that does not exist: src/app/routes/auth/token.utils.ts:21 (that file has 8 lines; real reads are auth.ts:16, auth.ts:21, token.utils.ts:4). aut…
  - Root cause: Rendering/query bug, not an extraction gap: the three reads are indexed, but the answer collapses them into one fabricated path:line and never lists the readers. — `internal/registry/configdeps.go:286 (SELECT ... COALESCE(MAX(f.path), ''), MAX(u.start_li…`, `internal/registry/configdeps.go:360 (same aggregation for the single-key lookup)`, `internal/mcp/discovery.go:533 (renders the single k.FilePath:k.Line; the per-reader list …`
  - Compiler path: ran, unchanged

### NestJS — `nestjs`

- **b — partial.** Which middleware runs before GET /articles/feed?
  - Expected: AuthMiddleware.use (src/user/auth.middleware.ts)
  - Got: No tool names AuthMiddleware for the route. context surfaces ArticleModule.configure (where it is applied) by text match only; references(AuthMiddleware) = 0; explore of the handler lists no middleware.
  - Root cause: No code handles NestJS middleware/guards: grep for forRoutes|MiddlewareConsumer|UseGuards under internal/ finds only a comment at routes.go:1414. consumer.apply(X).forRoutes({path, method}|Controller|'path') in a module's configure() is never read, and @UseGuards/@UseInterceptors are skipped as decorators between the verb and t… — `internal/analyze/api/routes.go:1470 (extractNest; the Route built at :1552-1559 never set…`, `internal/analyze/api/routes.go:116 (Route.Middlewares, filled only by the Go-router reade…`, `internal/pipeline/sink.go:535-551 (the only writer of 'middleware' EXPOSES edges; consume…`
  - Compiler path: ran, changed: still partial, but now reachable in one more hop: references(AuthMiddleware) -> '- references ArticleModule.configure src/article/article.module.ts:22 [confide…
- **c — partial.** Which database table does the GET /tags handler read?
  - Expected: TagEntity (src/tag/tag.entity.ts)
  - Got: Table 'tag' is known (declared, src/tag/tag.entity.ts) but with 0 reads/0 writes; no tool links TagController.findAll/TagService.findAll to it. callees(TagService.findAll) = 0.
  - Root cause: The TypeORM reader is per-file. In a NestJS app entities live in *.entity.ts and repositories are injected into *.service.ts, so the service file has `Repository<TagEntity>` but no @Entity and the reader exits before looking at receivers. Every repository read/write in this app (about 45 sites) is therefore dropped. — `internal/analyze/db/orm_typeorm.go:28-60 (typeORMStatements builds byClass only from @Ent…`, `internal/analyze/db/orm_typeorm.go:61-68 (Repository<T> / getRepository(T) receivers kept…`, `internal/analyze/db/orm_typeorm.go:18 (typeormRepoType needs name and Repository<T> on on…`
  - Compiler path: ran, unchanged
- **f — partial.** Where is the SECRET config value read?
  - Expected: AuthMiddleware.use, UserService.generateJWT, BaseController.getUserIdFromToken, User decorator (src/user/auth.middleware.ts, src/user/user.service.ts, src/shared/base.controller.ts, src/user/user.decorator.ts)
  - Got: config: 0 keys; references: no symbol SECRET. The four reading files surface only through full-text (context 'its text matches the task', search full-text match with the lines).
  - Root cause: Mostly a property of the repository (the defining file is absent), not a framework gap. The only missing product behaviour: an `exports.NAME = <literal>` in a .js file is not a constant symbol, and a *.ts.example file is not read as a declaration of the module it templates. — `internal/parse/lang_javascript.go:859-882 (CommonJS export handling: `exports.x = <functi…`
  - Compiler path: ran, unchanged

### Next.js route handlers — `nextjs`

- **b — partial.** Which middleware runs for requests to /dashboard/billing?
  - Expected: middleware (default export withAuth(async function middleware(req) {...})) (middleware.ts)
  - Got: No tool links middleware.ts to the route. context lists '- method authorized middleware.ts:34-39' by text match; symbol(middleware) = 0 definitions; the matcher is found only by full-text search.
  - Root cause: No code handles Next.js middleware: the default export of middleware.ts and config.matcher (path patterns '/dashboard/:path*') are never matched against the file-system endpoints, and a function expression used as a call argument has no symbol to link to. — `internal/analyze/api/routes_fsconv.go (file-system route reader: handles app/**/route.*, …`, `internal/pipeline/sink.go:535-551 (the only 'middleware' edge writer, fed by Route.Middle…`
  - Compiler path: ran, unchanged
- **c — partial.** Which database table does the DELETE /api/posts/[postId] handler write?
  - Expected: DELETE -> db.post.delete (app/api/posts/[postId]/route.ts)
  - Got: context lists '- class Post prisma/schema.prisma:75-87' and '- function DELETE app/api/posts/[postId]/route.ts:14-42' by name match, but no write is recorded: tables says 'table posts (0 read(s), 0 write(s))'; explore(DELETE) sho…
  - Root cause: Three things: the Prisma client reader is gated on evidence inside the same file, so handlers that import a re-exported client under another name are skipped entirely; `@@map(name: "...")` is not parsed, so the model and the migration-declared table are not unified; and what is recorded is low confidence. Route -> table therefo… — `internal/analyze/db/orm_prisma.go:222-236 (usesPrisma is per file: needs '@prisma/client'…`, `internal/analyze/db/orm_prisma.go:171-174 (prismaClientStatements returns nil when the ga…`, `internal/analyze/db/orm_prisma.go:98-99 (@@map is read only as `@@map("name")`; the named…`, `internal/analyze/db/orm_prisma.go:213 (client access is emitted for snakeCase(model) with…`
  - Compiler path: ran, unchanged
- **f — partial.** Where is the STRIPE_WEBHOOK_SECRET environment variable read?
  - Expected: env (createEnv runtimeEnv), POST (env.mjs, app/api/webhooks/stripe/route.ts)
  - Got: config knows the key (declared .env.example:33, 1 reader) but does not print where the reader is; env.mjs and the webhook handler surface in context/search as text matches. The consumer env.STRIPE_WEBHOOK_SECRET (route.ts:18) is …
  - Root cause: The read at env.mjs:37 is indexed but not shown: the config answer gives the count and the declaration file. The real consumer goes through the exported `env` object (t3-oss createEnv), a one-hop indirection that is not modelled. — `internal/mcp/discovery.go:536 (a declared-and-read key renders '%d read(s); declared in %…`, `internal/registry/configdeps.go:286,360 (the key row carries one path/line, not the reade…`, `internal/analyze/config/config.go (usage mechanisms are process.env and similar direct lo…`
  - Compiler path: ran, unchanged

### Koa — `koa`

- **a1 — partial.** Which function handles GET /tags?
  - Expected: get (method of the module.exports object) (src/controllers/tags-controller.js)
  - Got: endpoint GET /tags at src/routes/tags-router.js:5 with 'no handler recorded: the route hands get to the framework'; context lists method get src/controllers/tags-controller.js:4-8 among six other methods named get, unlinked. (No …
  - Root cause: The handler is `ctrl.get` where `ctrl = require("../controllers").tags`, controllers/index.js exports `{ users, tags, profiles, articles }` and tags-controller.js exports an object literal with method get. Nothing follows receiver -> require() -> member -> module.exports object -> method; the fallback is a repository-wide uniqu… — `internal/analyze/api/routes.go:1358-1381 (expressHandlerAndMiddlewares keeps only lastIde…`, `internal/registry/handlers.go:95-135 (cross-file handler binding by bare method name: exa…`, `internal/analyze/api/routes_koa.go:32-67 (extractKoa only relabels extractExpress routes;…`
  - Compiler path: ran, unchanged
- **a2 — partial.** What is the full URL path of the endpoint that adds a comment to an article, and which function handles it?
  - Expected: post (src/controllers/comments-controller.js)
  - Got: endpoint POST /articles/:slug/comments at src/routes/articles-router.js:23: no /api prefix (query '/api' matches nothing), no handler ('hands post to the framework'). context lists method post src/controllers/comments-controller.…
  - Root cause: koa-router composition by `.routes()` values is not followed: `parent.use(child)`/`parent.use('/p', child.routes())`, `module.exports = router.routes()` and `app.use(routes.routes())` are all outside the mount reader's shapes, so the /api prefix is lost; `router.del` is not a known verb, so every DELETE route is missing; and ne… — `internal/analyze/api/jsmount.go:119-127 (parseUse: `api.use(users)` has one argument and …`, `internal/analyze/api/jsmount.go:140-142 (parseUse: in `router.use("/api", api.routes())` …`, `internal/analyze/api/jsmount.go:68 (jsModuleExports reads `module.exports = <ident>` only…`, `internal/analyze/api/routes_koa.go:37-43 (only `new Router({ prefix })` and `router.prefi…`, `internal/analyze/api/routes.go:1270-1271 (expressRouteStart/expressPath verb list `get|po…`
  - Compiler path: ran, unchanged
- **b — miss.** Which middleware runs before the GET /api/articles/feed handler?
  - Expected: auth (auth-required-middleware) on the route; app.use chain: camelizeMiddleware, error, jwt, userMiddleware, pagerMiddleware (+ external responseTime, xRequestId, logger, helmet, cors, bodyParser) (src/middleware/auth-required-mi…
  - Got: No middleware reported by any tool: none of src/middleware/*.js or src/lib/app.js is in the context pack, endpoints/explore show only the route. The word `auth` is visible only in the verbatim route line under SOURCE EVIDENCE.
  - Root cause: Route-level middleware is only linkable when its local name equals an indexed function name; a default-export/require alias is not followed. Application-level `app.use(mw)` chains in a different file than the routes are never associated with routes. — `internal/pipeline/sink.go:535-539 (middleware name `auth` is looked up as a symbol name, …`, `internal/analyze/api/routes.go:1301-1317 (app.use() middleware is collected per file; src…`, `internal/analyze/api/routes_koa.go:32-67 (no koa-specific middleware handling)`
  - Compiler path: ran, unchanged
- **c — miss.** Which database table does the GET /api/tags handler read?
  - Expected: get -> db("tags").pluck("name") (src/controllers/tags-controller.js)
  - Got: tables: '0 table(s).' for the whole repository (7 knex tables exist). context lists the handler method get src/controllers/tags-controller.js:4-8 and the endpoint, with no table; explore(get) shows definition only.
  - Root cause: The knex reader is gated per file on importing the 'knex' package. In the usual layout (one db module creates the instance, everyone else requires it; migrations get knex injected) no file that queries passes the gate, so the whole data layer is invisible, and multi-line `knex.schema\n.createTable(...)` chains would not match e… — `internal/analyze/db/orm_knex.go:29-32 (knexStatements returns nil unless the file itself …`, `internal/analyze/db/orm_knex.go:16-17 (knexInstance: receivers are `knex` or a variable a…`, `internal/analyze/db/orm_knex.go:17-18,43-48 (knexSchema is matched line by line as `.sche…`
  - Compiler path: ran, unchanged
- **d — WRONG.** What is the `db` object the controllers call, and where is it created?
  - Expected: db (src/lib/db.js)
  - Got: definition(db) answers with configuration keys: '- configuration db config/custom-environment-variables.yml:14' and 'config/default.yml:14'; references with path src/lib/db.js says no definition of db is in that file. The knex in…
  - Root cause: A CommonJS module whose whole purpose is to export one instance (`const db = knex(cfg); module.exports = db`) leaves no symbol, so the shared-singleton wiring of a Node app cannot be asked about and the name falls through to unrelated config keys. (Line numbers for the refiner are where the documented rule lives; the exact drop… — `internal/parse/lang_javascript.go:104-116 (the top-level const/var -> constant/variable c…`, `internal/parse/lang_javascript.go:730-760 (refiner rules: a top-level name is kept as a d…`
  - Compiler path: ran, unchanged
- **f — WRONG.** Where is the `secret` config key read?
  - Expected: top level of app.js, generateJWTforUser, jwt middleware options (src/lib/app.js, src/lib/utils.js, src/middleware/jwt-middleware.js)
  - Got: config(key=secret): 'secret: 0 reader(s), declared at config/default.yml:12' with the note 'Declared and never read by any code this scan recognises — either dead configuration or a lookup this scan cannot see.' The key is read a…
  - Root cause: Report bug: when a key is declared in more than one config file (the normal node-config layout: default.yml + custom-environment-variables.yml + per-environment files) and the reads are bound to a declaration other than the one the name-keyed map kept, the reads vanish and the key is reported as dead configuration. — `internal/registry/configdeps.go:268-279 (declarations are stored in a map keyed by key NA…`, `internal/registry/configdeps.go:297-300 (byID is built from that map, so it knows only th…`, `internal/registry/configdeps.go:311-316 (`if boundID > 0 { if u, ok := byID[boundID]; ok …`
  - Compiler path: ran, unchanged

### Fastify — `fastify`

- **a1 — partial.** Which function handles GET /status?
  - Expected: onStatus (routes/status.js)
  - Got: No endpoint for /status (endpoints lists only 2 routes for the whole app, both in routes/frontend.js). The handler function onStatus routes/status.js:78 is found by name (context, symbol) but nothing says it is a route handler; c…
  - Root cause: A Fastify route plugin is `export default async function (fastify, opts) { fastify.route({...}) }` and needs no fastify import: routes/status.js imports fs, fluent-json-schema, desm; routes/admin.js imports fluent-json-schema; routes/redirect/index.js imports 'fastify-piscina' (not matched by `fastify|@fastify/...`). Only route… — `internal/analyze/api/routes_fastify.go:13 (fastifyImport: the file must contain the strin…`, `internal/analyze/api/routes_fastify.go:23-25 (extractFastify returns nil when that litera…`
  - Compiler path: ran, unchanged
- **a2 — partial.** What is the full URL path of the endpoint that adds a new redirect, and which function handles it?
  - Expected: onAddRedirect (routes/admin.js)
  - Got: No endpoint (query 'redirect' matches nothing; no '/_app' anywhere). The handler function onAddRedirect routes/admin.js:95 surfaces by name in context/symbol/explore, with no route, method or path.
  - Root cause: Two gaps: the per-file import gate hides the route, and Fastify's prefix composition (autoPrefix export, register({prefix}), autoload dirNameRoutePrefix) is not modelled at all, so even indexed routes have the bare path. — `internal/analyze/api/routes_fastify.go:13,23-25 (import-literal gate drops routes/admin.j…`, `internal/analyze/api/routes_fastify.go:22-64 (extractFastify: path is the literal url/pat…`, `internal/analyze/api/routes_fastify.go:14 (only the `.route({...})` form is read here; sh…`
  - Compiler path: ran, unchanged
- **b — partial.** Which hook runs before the PUT /_app/redirect handler to authorize the request?
  - Expected: authorize (plugins/authorization.js)
  - Got: No hook relation is indexed. context lists function admin (routes/admin.js:11-294) by text match; `authorize` (plugins/authorization.js:91) appeared only when the question itself contained the word 'authorize', and not for the ne…
  - Root cause: Fastify hooks are not modelled: a plugin-scoped addHook applies to every route registered in that plugin (encapsulation), and the hook function here arrives through a decorator (`const { authorize } = fastify`), a second indirection that is also not modelled (see d). — `internal/analyze/api/routes_fastify.go:22-64 (no reading of fastify.addHook('onRequest'|'…`, `internal/pipeline/sink.go:535-551 (only writer of 'middleware' edges)`, `grep -rn 'addHook' internal --include=*.go: no match outside tests`
  - Compiler path: ran, unchanged
- **c — partial.** Which data store / index does the PUT /_app/redirect handler write to?
  - Expected: onAddRedirect -> elastic.create({ index: indices.SHORTURL }) (routes/admin.js)
  - Got: Analogue question (Elasticsearch index, no SQL). tables: '0 table(s).'; context lists function admin and function onAddRedirect (routes/admin.js) and ElasticsearchStore (rate-limit plugin), no data store; the index name is reacha…
  - Root cause: Out of the product's current scope rather than a defect: document-store clients (`client.create/update/delete/search({ index })`) are not data-access sites. Scored on the analogue as observed. — `internal/analyze/db/orm.go:115-160 (dispatch table of data-access readers: SQL and ORMs o…`
  - Compiler path: ran, unchanged
- **d — partial.** What is the `elastic` object that routes/admin.js takes from the fastify instance, and where is it provided?
  - Expected: elasticsearch plugin: fastify.decorate('elastic', client) (plugins/elasticsearch.js)
  - Got: definition(elastic): 'No symbol named "elastic" in the index.' context lists function elasticsearch plugins/elasticsearch.js:18-86 as a text match (the plugin that decorates), and full-text search finds plugins/elasticsearch.js:6…
  - Root cause: Fastify's dependency injection is the decorator registry: `fastify.decorate('name', value)` in a plugin, consumed as `fastify.name`, `this.name` or a destructuring `const { name } = fastify`. Neither side is recorded, so 'what is fastify.X / who provides it / who uses it' has no graph answer. — `no code handles fastify.decorate/decorateRequest/decorateReply: grep -rn 'decorate(' inte…`, `internal/analyze/api/routes_fastify.go:22-64 (the only Fastify-specific code, routes only)`
  - Compiler path: ran, unchanged
- **e — partial.** Who calls isUserAllowed?
  - Expected: authorize, onLoginCallback (plugins/authorization.js, routes/frontend.js)
  - Got: callers(isUserAllowed): 0 callers recorded, with the warning that 2 of 2 references spelled isUserAllowed are unresolved. context lists onLoginCallback (routes/frontend.js:72-96) and the enclosing plugin function authorization as…
  - Root cause: Calls through a decorator (`fastify.isUserAllowed(...)`, `this.isUserAllowed(...)`) have a receiver whose type the heuristic cannot know; without reading `fastify.decorate('isUserAllowed', isUserAllowed)` there is nothing to bind them to. The tool reports this honestly as INCOMPLETE rather than as zero. — `no code handles fastify.decorate: grep -rn 'decorate(' internal --include=*.go finds noth…`
  - Compiler path: ran, unchanged
- **f — partial.** Where is the COOKIE_SECRET configuration value read?
  - Expected: authorization (plugin function) (plugins/authorization.js)
  - Got: config(COOKIE_SECRET): '0 reader(s), declared at .env.template:7' with the note 'Declared and never read by any code this scan recognises — either dead configuration or a lookup this scan cannot see.' context lists function autho…
  - Root cause: With @fastify/env the application never touches process.env: keys are declared in a JSON schema passed to register(Env) and read as fastify.config.KEY (often after `const { config } = fastify`). Every key of this app (8 in app.js) is therefore reported as declared-and-never-read. — `internal/analyze/config/config.go:530-531 (JS usage patterns are `process.env.NAME` and `…`, `no code handles @fastify/env: `fastify.config.NAME`, `const { NAME } = fastify.config` an…`
  - Compiler path: ran, unchanged

### Spring Boot — `spring`

- **b — partial.** What runs before the handler of GET /owners/{ownerId}/pets/{petId}/edit (PetController.initUpdateForm)?
  - Expected: PetController.findOwner / findPet / populatePetTypes (@ModelAttribute), initOwnerBinder / initPetBinder (@InitBinder); globally LocaleChangeInterceptor via WebConfiguration.addInterceptors (src/main/java/org/springframework/sampl…
  - Got: context surfaces class PetController and names members findPet/initOwnerBinder as text-relevant, but no tool states that @ModelAttribute/@InitBinder methods or the LocaleChangeInterceptor run before the handler; explore says '0 c…
  - Root cause: No code handles Spring's pre-handler hooks: `grep -rnE 'ModelAttribute|InitBinder|addInterceptor|HandlerInterceptor' internal` (excluding tests/testdata) finds nothing. The Spring route reader emits only endpoint -> handler. — `internal/analyze/di/di.go:74 (the only mention of ControllerAdvice in product code: a ste…`
  - Compiler path: did not run: resolve printed: 'Compiler: scip-java (java): not run: indexing Java runs the repository's own Maven or Gradl…
- **c — partial.** Which database table does the handler of POST /owners/new (OwnerController.processCreationForm) write to?
  - Expected: Owner (@Entity, @Table(name="owners")) via OwnerRepository.save (src/main/java/org/springframework/samples/petclinic/owner/Owner.java)
  - Got: context lists OwnerController, class Owner and table owners as name matches; tables(owners) says '0 read(s), 0 write(s)'; callees(processCreationForm) lists only BaseEntity.getId (owners.save missing); tables(owner) reports a pha…
  - Root cause: Two gaps. (1) The JPA reader is per-file: OwnerRepository.java does not contain the Owner entity, so JpaRepository<Owner,Integer> maps to the conventional table 'owner' instead of Owner.java's @Table(name="owners"); the access never binds to the declared table and is reported as a foreign table. (2) Inherited Spring Data method… — `internal/analyze/db/orm_jpa.go:88-96 (jpaStatements builds the entity index from the ONE …`, `internal/analyze/db/orm_jpa.go:160-164 (tableFor falls back to jpaDefaultTable when the e…`, `internal/analyze/db/orm_jpa.go:169-173 (jpaDefaultTable = snakeCase(type name), marked ce…`, `internal/analyze/db/orm_jpa.go:255 (jpaRepositoryAccesses attaches accesses to the reposi…`
  - Compiler path: did not run: scip-java not run: needs the repository's Maven/Gradle build (--allow-repo-build), see resolve.log
- **f — partial.** Where is the configuration key `database` defined and read? (no Java code reads config keys via @Value/Environment in this app; the closest analogue is the property plac…
  - Expected: database (src/main/resources/application.properties)
  - Got: config(database): 'database: 0 reader(s), declared at src/main/resources/application.properties:2' - declaration found, the two ${database} reads on lines 3-4 not recorded. config(MYSQL_URL): 'Found no configuration key named "MY…
  - Root cause: Property-placeholder reads inside configuration values (`${database}` in application.properties, `${MYSQL_URL:default}` env fallbacks in application-*.properties) are not recorded as usages; only Java-source read patterns are. Also no code models Spring Boot's relaxed binding of spring.* keys (@ConfigurationProperties). — `internal/analyze/config/config.go:523-525 (Java usage patterns: only @Value("${...}"), Sy…`, `internal/analyze/config/config.go:170 (flatKeys reads KEY=value declarations from .proper…`
  - Compiler path: did not run: scip-java not run (needs repo build); a compiler index would not cover .properties placeholders anyway

### Ktor — `ktor` (mvc-web)

- **a1 — partial.** In the mvc-web sample, what handles GET /wish/list?
  - Expected: get("list") lambda at Routing.kt:32 inside Application.configureRouting (calls WishController.getWishList) (mvc-web/src/main/kotlin/com/example/plugins/Routing.kt)
  - Got: endpoints: 'endpoint GET /wish/list mvc-web/src/main/kotlin/com/example/plugins/Routing.kt:32 (no handler recorded: the route is real, but the framework's syntax did not name the function)' - composed path and exact file:line, no…
  - Root cause: Ktor handlers are trailing lambdas; the reader records the route line only and never links the route to the enclosing function (Application.configureRouting) or to the calls made inside the lambda's braces. — `internal/analyze/api/routes_ktor.go:62-65 (extractKtor appends Route{Method, Path, Framew…`, `internal/mcp/discovery.go:225 (empty handler rendered as 'the framework's syntax did not …`
  - Compiler path: did not run: resolve printed: 'Compiler: scip-java (java): not run: indexing Java runs the repository's own Maven or Gradl…
- **a2 — partial.** In the mvc-web sample, what handles POST /wish/cancel?
  - Expected: post("cancel") lambda at Routing.kt:36 inside Application.configureRouting (calls WishController.deleteFromWishList) (mvc-web/src/main/kotlin/com/example/plugins/Routing.kt)
  - Got: endpoints: 'endpoint POST /wish/cancel mvc-web/src/main/kotlin/com/example/plugins/Routing.kt:36 (no handler recorded ...)' - route("wish") + post("cancel") composed correctly, no handler. explore(configureRouting) lists callee W…
  - Root cause: See a1: no handler concept for Ktor lambdas. — `internal/analyze/api/routes_ktor.go:62-65`, `internal/mcp/discovery.go:225`
  - Compiler path: did not run: scip-java not run: needs the repository's Gradle build (--allow-repo-build), see resolve.log
- **b — partial.** In the mvc-web sample, which installed plugins / interceptors apply to POST /wish/make (what handles its exceptions)?
  - Expected: install(StatusPages) { exception<Throwable> { ... } } in Application.configureRouting; also install(FreeMarker) in Application.configureTemplating (mvc-web/src/main/kotlin/com/example/plugins/Routing.kt)
  - Got: No tool states that StatusPages (exception<Throwable> handler) or FreeMarker is installed for the route. callees(configureRouting) lists only the 4 WishController calls; install(StatusPages) at Routing.kt:15 is found only by full…
  - Root cause: No code handles Ktor plugins or authenticate scopes: `grep -rn 'install(' internal/analyze internal/pipeline` (non-test) finds nothing; `authenticate` appears nowhere in routes_ktor.go. — `internal/analyze/api/routes_ktor.go:10-19 (the reader knows routing { }, route("..") { } …`, `internal/analyze/api/routes_ktor.go:74-76 (any other `{` just pushes a frame that inherit…`
  - Compiler path: did not run: scip-java not run (needs repo Gradle build), see resolve.log
- **c — partial.** In the mvc-web sample, which database table does POST /wish/cancel end up modifying?
  - Expected: object Wishlists : Table() (Exposed), deleted from in WishlistDAOFacadeImpl.deleteWish (mvc-web/src/main/kotlin/com/example/model/dao/wishlist/Wishlists.kt)
  - Got: tables(query=wish): 'table wishlists (0 read(s), 0 write(s); declared in this repository)' - the table is known, nothing is recorded as writing it. trace(configureRouting -> WishlistDAOFacadeImpl.deleteWish): 'No route found ... …
  - Root cause: Three breaks on the path route -> table: (1) no route->function edge; (2) trace does not hop from an interface method to the implementing override although callers notes know the dispatch; (3) the Exposed reader is per-file, so `Wishlists.deleteWhere { }` in WishlistDAOFacadeImpl.kt is not an access because `object Wishlists : … — `internal/analyze/db/orm_exposed.go:27-41 (table objects collected from the file being rea…`, `internal/analyze/db/orm_lines.go:71 (ormSites receiver map is file-local)`, `internal/analyze/api/routes_ktor.go:62-65 (route has no handler, so a route->table path c…`
  - Compiler path: did not run: scip-java not run (needs repo Gradle build), see resolve.log
- **f — partial.** In the mvc-web sample, where is the config key ktor.application.datasource.url read?
  - Expected: Application.module (mvc-web/src/main/kotlin/com/example/MVCApplication.kt)
  - Got: config: 'ktor.application.datasource.url: 0 reader(s), declared at mvc-web/src/main/resources/application.yaml:6' and config(query=datasource) labels all three keys 'unread: ... read by no code this scan recognises'. The read at …
  - Root cause: Ktor's ApplicationConfig reads (environment.config.property("a.b").getString(), propertyOrNull, config("a")) are not recognised as configuration usages, so a declared-and-read key is reported as unread. — `internal/analyze/config/config.go:515-534 (usagePatterns: no Kotlin/Ktor pattern; the gen…`
  - Compiler path: did not run: scip-java not run (needs repo Gradle build), see resolve.log

### ASP.NET Core MVC — `aspnet` (src/Conduit)

- **a1 — partial.** Which controller action handles GET /user?
  - Expected: UserController.GetCurrent (src/Conduit/Features/Users/UserController.cs)
  - Got: endpoints: GET /user -> UserController.GetCurrent (UserController.cs:15, high). context listed class UserController with members 'GET /user, GetCurrent' (third row, after CommentsController and ArticlesController).
  - Root cause: lowered from hit by the coordinator: the handler is right but the path is shown without the application-level prefix it is served under; cause as in this framework's prefix entry and gap B in section 6
  - Compiler path: did not run: see the framework's a2 entry
- **a2 — partial.** Which controller action handles GET /articles/feed?
  - Expected: ArticlesController.GetFeed (src/Conduit/Features/Articles/ArticlesController.cs)
  - Got: endpoints: GET /articles/feed -> ArticlesController.GetFeed (ArticlesController.cs:24, high): [Route]+[HttpGet("feed")] composed. NOT stated: the served path is /api/articles/feed (ApiRoutePrefixConvention added in Program.cs:52-…
  - Root cause: lowered from hit by the coordinator: the handler is right but the path is shown without the application-level prefix it is served under; cause as in this framework's prefix entry and gap B in section 6
  - Compiler path: did not run: see the framework's a2 entry
- **b — partial.** Which authorization/filters/middleware run before PUT /user (UserController.UpdateUser)?
  - Expected: [Authorize(AuthenticationSchemes = JwtIssuerOptions.Schemes)] on class UserController; globally ValidatorActionFilter (opt.Filters.Add) and ErrorHandlingMiddleware (app.UseMiddleware) (src/Conduit/Features/Users/UserController.cs)
  - Got: No tool states the guard. endpoints/explore(UpdateUser) give the handler only ('0 caller(s), 0 callee(s)'). explore(UserController) shows the class-level '[Authorize(AuthenticationSchemes = JwtIssuerOptions.Schemes)]' line only a…
  - Root cause: No code handles ASP.NET guards or pipeline: `grep -rnE 'Authorize|RequireAuthorization|AddEndpointFilter|UseMiddleware' internal/analyze internal/pipeline` (non-test) finds nothing. Class-level and action-level [Authorize], global MVC filters (opt.Filters.Add<T>()) and middleware (app.UseMiddleware<T>()) are all unmodelled; C# … — `internal/analyze/api/routes_aspnet_mvc.go:20 (mvcAttr regexp accepts only Http*/Route/Api…`, `internal/analyze/api/routes_aspnet_mvc.go:59 (extractAspNetMVC emits Route{method,path,ha…`
  - Compiler path: did not run: resolve printed: 'Compiler: scip-dotnet (csharp): not run: dotnet is not installed: scip-dotnet needs the .NE…
- **c — partial.** Which database tables does POST /articles/{slug}/favorite (FavoritesController.FavoriteAdd) touch?
  - Expected: Add.QueryHandler.Handle -> ConduitContext.ArticleFavorites (DbSet<ArticleFavorite>), also reads Articles and Persons (src/Conduit/Features/Favorites/Add.cs)
  - Got: context lists FavoritesController, class Add (Favorites/Add.cs, name match 'add') and ConduitContext (medium) but states no table for the handler; callees(FavoriteAdd): 'calls 0 symbol(s) the index could bind'; tables: 'table art…
  - Root cause: EF Core reading is per-file: the DbSet properties live in ConduitContext.cs, the queries live in Features/*/*.cs as `context.ArticleFavorites.AddAsync(...)`. With no DbSet declared in Add.cs the receiver list is empty and no access is recorded, so every table shows 0 reads / 0 writes. Second gap: controller -> handler goes thro… — `internal/analyze/db/orm_efcore.go:49-61 (DbSet receivers are collected from the SAME file…`, `internal/analyze/db/orm_lines.go:71 (ormSites: byRecv is built from the file-local entity…`, `internal/analyze/db/orm_efcore.go:14 (efDbSet regexp `DbSet<(\w+)>\s+(\w+)` also matches …`
  - Compiler path: did not run: scip-dotnet not run: dotnet is not installed (resolve.log)
- **e — miss.** Who dispatches to the Favorites Add handler (Conduit.Features.Favorites.Add.QueryHandler.Handle, the handler of Add.Command)?
  - Expected: FavoritesController.FavoriteAdd (src/Conduit/Features/Favorites/FavoritesController.cs)
  - Got: callers(Handle @ Favorites/Add.cs): 'INCOMPLETE - 17 of the 19 references spelled "Handle" are not among the rows below. 0 caller(s) of Handle'. references(Add.Command): AMBIGUOUS between Favorites/Add.cs:16 and Followers/Add.cs:…
  - Root cause: Mediator / MediatR indirection (mediator.Send(new X.Command(..)) -> class implementing IRequestHandler<X.Command, R>.Handle) is not modelled, so every controller action in this app is a leaf with no path to its business logic. — `no code handles mediator dispatch: `grep -rnE 'IRequestHandler|MediatR|mediator' internal…`
  - Compiler path: did not run: scip-dotnet not run: dotnet is not installed (resolve.log). A compiler index would in any case only bind Send…
- **f — partial.** Where is the configuration key Jwt:SigningKey read?
  - Expected: ServicesExtensions.AddJwt (src/Conduit/ServicesExtensions.cs)
  - Got: config(Jwt:SigningKey): 'Found no configuration key named "Jwt:SigningKey" in the index.'; config(query=Jwt): only 'Jwt__SigningKey docker-compose.yml:5 (... read by docker rather than by code)'. context listed class ServicesExte…
  - Root cause: No C# configuration read is recognised: configuration["Jwt:SigningKey"], builder.Configuration["ApiPrefix"], Configuration.GetValue("Database:ApplyMigrations", ..), GetSection/GetConnectionString, Environment.GetEnvironmentVariable. Also the env spelling Jwt__SigningKey (double underscore) is not unified with the Jwt:SigningKey… — `internal/analyze/config/config.go:515-534 (usagePatterns: Go os.Getenv/viper, Java @Value…`
  - Compiler path: did not run: scip-dotnet not run: dotnet is not installed (resolve.log)

### ASP.NET Core minimal APIs — `minimalapi` (Todo.Api)

- **a1 — miss.** In Todo.Api, what handles requests to the root path / ?
  - Expected: inline lambda at Program.cs:62 (top-level statements; redirects to /scalar/v1) (Todo.Api/Program.cs)
  - Got: endpoints lists 11 routes for the repo (6 in Todo.Api); app.Map("/", ...) at Todo.Api/Program.cs:62 is not among them. context listed TodoApi classes by word match; Program.cs appears only in the excluded-candidates note.
  - Root cause: The minimal-API reader recognises five verb-specific Map calls only. The any-method `app.Map(pattern, handler)` form is not read, so the route does not exist in the index. — `internal/analyze/api/routes.go:1727 (csharpMapVerb accepts only .Map(Get|Post|Put|Patch|D…`
  - Compiler path: did not run: resolve printed: 'Compiler: scip-dotnet (csharp): not run: dotnet is not installed: scip-dotnet needs the .NE…
- **a2 — partial.** In Todo.Api, which handler serves GET /todos/{id}?
  - Expected: inline lambda at TodoApi.cs:29 inside TodoApi.MapTodos (Todo.Api/Todos/TodoApi.cs)
  - Got: endpoints: 'endpoint GET /todos/{id} Todo.Api/Todos/TodoApi.cs:29 (no handler recorded: the route hands async to the framework (a wrapper or a mounted handler) and the index did not follow it to a function)'. Full MapGroup-compos…
  - Root cause: Inline-lambda handlers (the normal minimal-API style) are not recognised: the keyword `async` is stored as the handler name, nothing binds, and the route is not attributed to the function that registers it (MapTodos), so nothing downstream (tables, callees, guards) can be reached from the route. — `internal/analyze/api/routes.go:1727 (csharpMapVerb's optional handler group `(?:,\s*([\w.…`, `internal/analyze/api/routes.go:1754 (handler := lastIdent(m[4]) - no lambda detection, no…`, `internal/mcp/discovery.go:222-229 (unboundWhy renders any non-empty unbound handler text …`
  - Compiler path: did not run: scip-dotnet not run: dotnet is not installed (resolve.log)
- **b — partial.** Which authorization, rate limiting and filters apply to POST /todos in Todo.Api?
  - Expected: group.RequireAuthorization(pb => pb.RequireCurrentUser()) -> AuthorizationHandlerExtensions.RequireCurrentUser / CheckCurrentUserAuthHandler; group.RequirePerUserRateLimit(); group.WithParameterValidation(typeof(TodoItem)) (Todo.…
  - Got: No tool ties the guards to POST /todos. endpoints: route with 'no handler recorded'. explore/callees of MapTodos (the registering function, which context names as a relevant member) list callee AuthorizationHandlerExtensions.Requ…
  - Root cause: No code handles minimal-API group/endpoint conventions: `grep -rnE 'Authorize|RequireAuthorization|AddEndpointFilter|UseMiddleware' internal/analyze internal/pipeline` (non-test) finds nothing. — `internal/analyze/api/routes.go:1730-1765 (extractCSharpMinimal tracks only `var g = x.Map…`
  - Compiler path: did not run: scip-dotnet not run: dotnet is not installed (resolve.log)
- **c — partial.** Which database table does the DELETE /todos/{id} handler in Todo.Api touch?
  - Expected: TodoDbContext.Todos (DbSet<Todo>) (Todo.Api/TodoDbContext.cs)
  - Got: tables: 'table todos (0 read(s), 0 write(s); declared in this repository)' - the table is known (from DbSet<Todo> Todos) but no code is recorded as touching it; callees(MapTodos) lists only the three extension calls; context list…
  - Root cause: Same per-file EF Core limitation as in the MVC repo: the DbSet is declared in TodoDbContext.cs, used in Todos/TodoApi.cs through an injected `TodoDbContext db` lambda parameter. Cross-file DbSet names are not shared, and multi-line chains (Where on line 69, ExecuteDeleteAsync on line 70) would additionally need statement-level … — `internal/analyze/db/orm_efcore.go:49-61 (DbSet receivers collected per file; ormSites sea…`, `internal/analyze/db/orm_lines.go:71 (ormSites: receiver map from the file-local entity li…`, `internal/analyze/api/routes.go:1754 (no handler symbol for the lambda, so even a recorded…`
  - Compiler path: did not run: scip-dotnet not run: dotnet is not installed (resolve.log)
- **d — partial.** Which concrete class is registered in DI for IAuthorizationHandler in Todo.Api?
  - Expected: CheckCurrentUserAuthHandler (private nested class of AuthorizationHandlerExtensions) (Todo.Api/Authorization/CheckCurrentUserAuthHandler.cs)
  - Got: implementations(IAuthorizationHandler): 'No symbol named "IAuthorizationHandler" in the index.' (framework interface). search shows the registration line verbatim (CheckCurrentUserAuthHandler.cs:9: builder.Services.AddScoped<IAut…
  - Root cause: services.AddScoped/AddSingleton/AddTransient<TService, TImpl>() registrations are not read, and C# generic type arguments are not recorded as references, so an interface the repo does not declare has no link to its registered implementation. — `internal/analyze/di/di.go:1-12 (the DI reader is Java/Spring only: INJECTS / ADVISED_BY f…`, `no code handles Microsoft.Extensions.DependencyInjection: `grep -rnE 'AddScoped|AddSingle…`
  - Compiler path: did not run: scip-dotnet not run: dotnet is not installed (resolve.log)
- **f — partial.** Where does Todo.Api read the connection string named Todos (config key ConnectionStrings:Todos)?
  - Expected: top-level statement at Program.cs:23 (Todo.Api/Program.cs)
  - Got: config(ConnectionStrings:Todos): 'Found no configuration key named ...'; config(query=Todos): 0 keys. Only search(GetConnectionString) finds Todo.Api/Program.cs:23 as a full-text match. context did not surface Program.cs.
  - Root cause: C# configuration reads are not recognised at all; GetConnectionString("Todos") additionally needs the ConnectionStrings: prefix rule. — `internal/analyze/config/config.go:515-534 (usagePatterns has no C# entry: GetConnectionSt…`
  - Compiler path: did not run: scip-dotnet not run: dotnet is not installed (resolve.log)

### Gin — `gin`

- **b — partial.** Which middleware runs before PUT /api/user (UserUpdate)?
  - Expected: AuthMiddleware (users/middlewares.go)
  - Got: middleware file surfaces only by name match / as a plain call from main; no tool states that AuthMiddleware guards PUT /api/user
  - Root cause: extractGo keeps middleware in routerMiddlewares keyed by the router VARIABLE NAME inside one file (routes.go:720,743) and attaches it only to routes registered on that same variable in that same file (routes.go:774). Here v1.Use(users.AuthMiddleware(true)) is in hello.go on `v1`, while the route is registered in users/routers.g… — `internal/analyze/api/routes.go:720`, `internal/analyze/api/routes.go:737-746`, `internal/analyze/api/routes.go:773-776`, `internal/analyze/api/gomount.go:82-96`, `internal/analyze/api/gomount.go:223`
  - Compiler path: ran, unchanged

### Echo — `echo`

- **a2 — partial.** Which handler serves DELETE /api/articles/:slug/comments/:id ?
  - Expected: Handler.DeleteComment (handler/article.go)
  - Got: right handler, path '/articles/:slug/comments/:id' is missing the '/api' prefix (stated at confidence=high)
  - Root cause: main.go creates its router with the app's own wrapper `r := router.New()` (router/router.go:9 returns *echo.Echo). goNewRouter (gomount.go:96) only recognises gin.Default/gin.New/chi.NewRouter/chi.NewMux/echo.New/fiber.New/mux.NewRouter, so `r` is never a known router in main; `v1 := r.Group("/api")` then fails resolve(m[2]) at… — `internal/analyze/api/gomount.go:96`, `internal/analyze/api/gomount.go:189-197`, `internal/analyze/api/gomount.go:217-233`, `internal/pipeline/gomounts.go:33`
  - Compiler path: ran, unchanged
- **b — partial.** Which middleware runs before PUT /api/user (UpdateUser)?
  - Expected: middleware.JWT (-> JWTWithConfig) (router/middleware/jwt.go)
  - Got: Register (where the group middleware is passed) surfaces by text; nothing states that middleware.JWT guards PUT /api/user
  - Root cause: Echo passes group middleware as trailing arguments of Group: `user := v1.Group("/user", jwtMiddleware)`. goGroupVar (gomount.go:97) reads only the receiver and the path literal and drops the remaining arguments; the only middleware reader is goRouterUse (`x.Use(...)`, routes.go:709/737-746), keyed by variable name within one fi… — `internal/analyze/api/gomount.go:97`, `internal/analyze/api/routes.go:709`, `internal/analyze/api/routes.go:737-746`, `internal/analyze/api/routes.go:773-776`
  - Compiler path: ran, unchanged
- **d — partial.** Which concrete implementation is injected into Handler.userStore (type user.Store)?
  - Expected: store.UserStore (constructed by store.NewUserStore) (store/user.go)
  - Got: UserStore and the wiring site main.go:41 surface, but no tool states UserStore implements user.Store / is what main passes; implementations answers UNKNOWN
  - Root cause: Go interface satisfaction is structural, so the heuristic pass records none and the implementations tool says UNKNOWN by design; the relationship is produced only by the go/types pass (pipeline/gotypes.go). Constructor-argument flow (main passes store.NewUserStore(d) into handler.NewHandler) is not modelled as an injection edge… — `internal/mcp (implementations handler: 'A type relationship is recorded only where the so…`, `internal/pipeline/gotypes.go`
  - Compiler path: ran, changed: hit - implementations {name:Store,path:user/user.go}: '- subtype UserStore store/user.go:8 [confidence=exact source=compiler] (implements or extends Store — go…
- **f — partial.** Where is the JWT signing secret (utils.JWTSecret) defined and read?
  - Expected: var JWTSecret; read in Handler.Register (handler/routes.go:10,32) and GenerateJWT (utils/jwt.go:16) (utils/jwt.go)
  - Got: definition utils/jwt.go:9 stated; the reads are not recorded (references empty), readers only surface as text matches in context
  - Root cause: The heuristic Go extraction records calls, constructions and assignment targets (fieldwrites.go) only; a plain read of a package-level variable (`utils.JWTSecret` as an argument or struct field value) produces no reference row, so references/impact on a variable or constant are empty until the compiler pass adds them. — `internal/parse/fieldwrites.go:11-16`, `internal/parse/fieldwrites.go:25`
  - Compiler path: ran, changed: hit - references {name:JWTSecret}: 'all 21 sites: [confidence=exact source=compiler] ... - references Handler.Register handler/routes.go:10,32 ; - references G…

### net/http + chi — `chi` (_examples/rest)

- **f — partial.** In _examples/rest, where is the `routes` command-line flag declared and read?
  - Expected: var routes (flag.Bool("routes", ...)), read in main (_examples/rest/main.go)
  - Got: declaration main.go:53 found; the read `if *routes {` (main.go:102) is not recorded; flag.Bool is not a config read
  - Root cause: (1) Plain reads of package-level variables are not extracted by the heuristic Go pass (only calls and assignment targets), so references on a variable is empty unless go/types adds them. (2) The config usage table (config.go:519-535) has os.Getenv/LookupEnv and viper for Go; flag.Bool/String/Int("name", ...) and pflag are not r… — `internal/parse/fieldwrites.go:11-16`, `internal/analyze/config/config.go:519-535`
  - Compiler path: ran, unchanged

### Axum — `axum`

- **a2 — partial.** Which handler serves DELETE /api/articles/:slug/comments/:comment_id ?
  - Expected: delete_comment (src/http/articles/comments.rs)
  - Got: handler function found by name match only; the route itself is not in the index
  - Root cause: rustAxumRoute = `\.route\s*\(\s*"([^"]*)"\s*,\s*` is matched against ONE trimmed line (routes.go:1825). rustfmt puts `.route(` on one line and the path literal on the next when the call is long, so the regex never matches; the following-lines join at 1829-1832 only happens after a match and is used only for the handler part. .m… — `internal/analyze/api/routes.go:1777`, `internal/analyze/api/routes.go:1825-1832`
  - Compiler path: did not run: resolve printed: 'Compiler: rust-analyzer (rust): not run: rust-analyzer is not installed (resolve installs n…
- **b — partial.** What authentication code runs before the handler for PUT /api/user (update_user)?
  - Expected: AuthUser (impl FromRequest for AuthUser :: from_request) (src/http/extractor.rs)
  - Got: signature text shows the AuthUser parameter, extractor.rs surfaces by name, but nothing states that AuthUser::from_request runs before update_user
  - Root cause: No code handles axum extractors: grep -rn 'FromRequest' under internal/ (non-test) finds nothing. extractRust (routes.go:1782-1845) never sets Route.Middlewares and never reads the handler's parameter list; the only 'runs before' edge the sink writes is EXPOSES detail 'middleware' from Route.Middlewares (sink.go:535-547). `.lay… — `internal/analyze/api/routes.go:1782-1845`, `internal/pipeline/sink.go:535-547`
  - Compiler path: did not run: resolve printed: 'Compiler: rust-analyzer (rust): not run: rust-analyzer is not installed (resolve installs n…
- **f — partial.** Where is the HMAC_KEY environment variable / config value declared and read?
  - Expected: Config.hmac_key (#[clap(long, env)] -> env HMAC_KEY), read in AuthUser::to_jwt and AuthUser::from_authorization (src/config.rs)
  - Got: Config struct and one reader surface by text match in context; config tool reports 0 readers; field hmac_key is not a symbol
  - Root cause: The usage patterns table (config.go:519-535) has Go os.Getenv/viper, Java, Python and JS forms only: nothing for Rust (std::env::var, env!, dotenv, or clap's `#[clap(long, env)]` / `#[arg(env = "...")]` on a struct field). grep -rn 'clap\|env::var' internal/analyze (non-test) finds nothing. So the env key is declared but its re… — `internal/analyze/config/config.go:519-535`, `internal/analyze/config/config.go:538`
  - Compiler path: did not run: resolve printed: 'Compiler: rust-analyzer (rust): not run: rust-analyzer is not installed (resolve installs n…

### Actix-web — `actix`

- **a1 — miss.** Which handler serves GET /api/tags ?
  - Expected: index (app::features::tag::controllers::index) (src/app/features/tag/controllers.rs)
  - Got: no endpoint; only OpenAPI spec operations and full-text hits
  - Root cause: extractRust knows two shapes only: the attribute macro `#[get("/x")]` (rustActixAttr, routes.go:1774, handled 1796-1819) and axum's `.route("/x", get(handler))` (1777-1778, 1825-1842). Actix's builder API is not handled: `web::scope("/p")` nesting, `.route("/x", get().to(path::to::handler))` / `web::get().to(h)`, `web::resource… — `internal/analyze/api/routes.go:1774`, `internal/analyze/api/routes.go:1777-1778`, `internal/analyze/api/routes.go:1796-1819`, `internal/analyze/api/routes.go:1825-1842`
  - Compiler path: did not run: resolve printed: 'Compiler: rust-analyzer (rust): not run: rust-analyzer is not installed (resolve installs n…
- **a2 — partial.** Which handler serves DELETE /api/articles/{article_title_slug}/comments/{comment_id} ?
  - Expected: delete (app::features::comment::controllers::delete) (src/app/features/comment/controllers.rs)
  - Got: handler function appears by name match among same-named functions; route not indexed, endpoints says the spec operation has no route in the code
  - Root cause: extractRust knows two shapes only: the attribute macro `#[get("/x")]` (rustActixAttr, routes.go:1774, handled 1796-1819) and axum's `.route("/x", get(handler))` (1777-1778, 1825-1842). Actix's builder API is not handled: `web::scope("/p")` nesting, `.route("/x", get().to(path::to::handler))` / `web::get().to(h)`, `web::resource… — `internal/analyze/api/routes.go:1774`, `internal/analyze/api/routes.go:1777-1778`, `internal/analyze/api/routes.go:1796-1819`, `internal/analyze/api/routes.go:1825-1842`
  - Compiler path: did not run: resolve printed: 'Compiler: rust-analyzer (rust): not run: rust-analyzer is not installed (resolve installs n…
- **b — miss.** Which middleware runs before PUT /api/user (user controllers update)?
  - Expected: Authentication (Transform) / AuthenticationMiddleware::call (src/app/drivers/middlewares/auth.rs)
  - Got: nothing about Authentication / .wrap
  - Root cause: No code reads actix `.wrap(...)` / `.wrap_fn(...)` on App, scope or resource: extractRust never fills Route.Middlewares (the only source of the EXPOSES 'middleware' edge, sink.go:535-547), and with zero actix builder routes indexed there is no endpoint to carry it. grep -rn '\.wrap' internal/analyze/api (non-test) finds no Rust… — `internal/analyze/api/routes.go:1782-1845`, `internal/pipeline/sink.go:535-547`
  - Compiler path: did not run: resolve printed: 'Compiler: rust-analyzer (rust): not run: rust-analyzer is not installed (resolve installs n…
- **c — partial.** Which database table does the profile follow handler (POST /api/profiles/{username}/follow) write?
  - Expected: table follows (diesel::insert_into(follows::table) in Follow::create); reads users (src/app/features/follow/entities.rs)
  - Got: table follows and class Follow surface by name; the chain handler -> usecase is broken at the first hop, so no tool states that the follow handler writes follows
  - Root cause: The handler reaches the use case through a struct-field chain (state.di_container.profile_usecase). Rust struct fields are not indexed as symbols (there is a lang_go_fields.go for Go, no Rust equivalent; this index has 0 'field' symbols), so the receiver's type cannot be read from DiContainer.profile_usecase: ProfileUsecase, an… — `internal/resolve/infer/shaped.go:128`, `internal/parse/lang_go_fields.go`, `internal/parse/lang_rust.go`
  - Compiler path: did not run: resolve printed: 'Compiler: rust-analyzer (rust): not run: rust-analyzer is not installed (resolve installs n…

### Laravel — `laravel`

- **a1 — partial.** Which controller method handles GET /api/tags?
  - Expected: App\Http\Controllers\Api\TagController::index (app/Http/Controllers/Api/TagController.php)
  - Got: endpoints binds GET /tags -> TagController.index (high) — handler correct, but only when queried WITHOUT the /api prefix; the real URL /api/tags returns 0 endpoints (prefix gap scored under a2)
  - Root cause: lowered from hit by the coordinator: the handler is right but the path is shown without the application-level prefix it is served under; cause as in this framework's prefix entry and gap B in section 6
  - Compiler path: did not run: see the framework's a2 entry
- **a2 — partial.** Which controller method handles GET /api/articles/{article}/comments?
  - Expected: App\Http\Controllers\Api\CommentController::index (app/Http/Controllers/Api/CommentController.php)
  - Got: route listed as GET /articles/{article}/comments (no /api prefix) with 'no handler recorded'; CommentController.index never linked
  - Root cause: Two independent gaps. (1) The file-level prefix: Laravel mounts routes/api.php under 'api' in RouteServiceProvider::mapApiRoutes (or bootstrap/app.php in 11+); the reader never joins a provider's Route::prefix(..)->group(base_path('routes/X.php')) onto the routes of X.php. (2) Route::resource('path','CommentController',[opts]) … — `internal/analyze/api/routes_laravel.go:133-139 (extractLaravel: api.php only lowers confi…`, `internal/analyze/api/routes_laravel.go:31 (isLaravelRoutesFile: only routes/*.php is read…`, `internal/analyze/api/routes_laravel.go:272 (resource: `recv, _ := laravelHandler(args[len…`, `internal/analyze/api/routes_laravel.go:104-119 (laravelHandler: a bare controller string …`, `internal/registry/handlers.go:105-128 (with recv empty, the action name alone is matched …`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0 but started no PHP compiler; the only compiler line printed: "Co…
- **b — miss.** Which middleware guards POST /api/articles/{article}/favorite?
  - Expected: App\Http\Middleware\AuthenticateWithJWT::handle (alias 'auth.api') (app/Http/Middleware/AuthenticateWithJWT.php)
  - Got: no tool states a middleware for the route; AuthenticateWithJWT has 0 references; only a full-text search for the alias string finds the two lines an agent would have to join by hand
  - Root cause: Laravel middleware is three hops: alias string on the controller constructor (with only/except action filters) or on a route/group, alias -> class in Kernel::$routeMiddleware, group name -> list in Kernel::$middlewareGroups applied by RouteServiceProvider. None of the three is read, and `X::class` constants in arrays are not re… — `internal/analyze/api/routes_laravel.go:252-256 (laravelRoutes mk(): Route.Middlewares is …`, `internal/analyze/api/routes.go:114-116 (Route.Middlewares exists but is only filled by th…`, `no code handles controller-constructor `$this->middleware('alias')->only/except(...)` or …`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0 but started no PHP compiler; the only compiler line printed: "Co…
- **c — miss.** Which database table/model does the GET /api/tags handler (TagController::index) read?
  - Expected: App\Tag (Eloquent model) -> table tags (app/Tag.php)
  - Got: table tags is known as declared (from the model class) but reported with 0 reads; TagController.index -> Tag::all() is not recorded anywhere
  - Root cause: Eloquent call sites are only recognised inside the file that declares the model. A static call `Model::all()/create()/firstOrCreate()/where()` in another file whose `use App\Tag;` (or same-namespace reference) resolves to a class the index already knows as an Eloquent entity is not staged as a table access. Relationship calls (… — `internal/analyze/db/orm_eloquent.go:26-29 (eloquentStatements returns nil unless the SAME…`, `internal/analyze/db/orm_eloquent.go:31-45 (entities are collected per file and ormSites o…`, `no code reads Laravel migrations: grep -rn 'Schema::create' internal/analyze internal/pip…`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0 but started no PHP compiler; the only compiler line printed: "Co…
- **d — partial.** Which concrete class is injected as $transformer into ArticleController's constructor?
  - Expected: App\RealWorld\Transformers\ArticleTransformer (app/RealWorld/Transformers/ArticleTransformer.php)
  - Got: the expected class file surfaces by name match and the constructor source shows the type hint, but no tool states ArticleController depends on / is injected with ArticleTransformer; references(ArticleTransformer)=0
  - Root cause: PHP constructor (and controller-method) type hints are the Laravel container's injection points; they are not turned into a reference or an injection edge. (The app defines no bind()/singleton() of its own, so the concrete class IS the type hint; an interface->implementation binding in a ServiceProvider would need `$this->app->… — `internal/analyze/di/di.go:1-17 (the DI analyzer is Java Spring/Lombok only: INJECTS from …`, `internal/parse/lang_php.go:62 (phpUses records imports only as file imports; PHP paramete…`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0 but started no PHP compiler; the only compiler line printed: "Co…
- **f — miss.** Where is the JWT_SECRET environment variable read?
  - Expected: env('JWT_SECRET') -> config key jwt.secret (config/jwt.php)
  - Got: config says JWT_SECRET is neither declared nor read; APP_DEBUG is reported 'unread' although config/app.php reads it via env()
  - Root cause: Config reads are a per-language regex table and PHP is not in it; Laravel's env()/config() helpers are never scanned. Side effect: every .env key reads as 'unread' (false dead-config finding). — `internal/analyze/config/config.go:613-621 (sourceLike: .php is not in the extension list,…`, `internal/analyze/config/config.go:515-535 (usagePatterns: no `env('KEY')`, `config('a.b')…`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0 but started no PHP compiler; the only compiler line printed: "Co…
- **g — INVENTED.** Which controller method handles GET /api/articles/{article}/edit?
  - Expected: None
  - Got: endpoints and context present GET /articles/{article}/edit as a real route at routes/api.php:30 (without a handler); the route is excluded by 'except' => ['create','edit']. Its sibling GET /articles/create is additionally bound t…
  - Root cause: Route::resource's third-argument options array (the only form before Laravel 5.x fluent API, still valid today) is ignored, so excluded actions become endpoints; with no receiver recorded the repo-wide unique-name fallback then attaches a handler from an unrelated controller. — `internal/analyze/api/routes_laravel.go:28 (laravelOnlyOpt matches only the fluent `->only…`, `internal/analyze/api/routes_laravel.go:285-296 (only/except are searched in `after`, the …`, `internal/analyze/api/routes_laravel.go:277-284 (param name = railsSingular(last) where `l…`, `internal/registry/handlers.go:124-128 (a route with no receiver whose action name is uniq…`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0 but started no PHP compiler; the only compiler line printed: "Co…

### Symfony — `symfony`

- **a1 — partial.** Which controller method handles the /login route (security_login)?
  - Expected: App\Controller\SecurityController::login (src/Controller/SecurityController.php)
  - Got: endpoints: ANY /login -> SecurityController.login (high); path shown without the /{_locale} prefix (see a2)
  - Root cause: lowered from hit by the coordinator: the handler is right but the path is shown without the application-level prefix it is served under; cause as in this framework's prefix entry and gap B in section 6
  - Compiler path: did not run: see the framework's a2 entry
- **a2 — partial.** Which controller method handles GET /{_locale}/admin/post/{id}/edit?
  - Expected: App\Controller\Admin\BlogController::edit (src/Controller/Admin/BlogController.php)
  - Got: right handler (Admin BlogController.edit, EXPOSES edge to src/Controller/Admin/BlogController.php:BlogController.edit, high) and the class-level #[Route('/admin/post')] prefix is composed, but the path is 'GET /admin/post/{id:pos…
  - Root cause: Symfony attribute routes are imported by a routing resource (routes.yaml `controllers: resource: routing.controllers, prefix: /{_locale}`), which can add a prefix (and name prefix, host, defaults) to every imported controller. The reader has no model of the import. Separately `{param:entity}` is new 7.1 syntax where the part af… — `internal/analyze/api/routes_laravel.go:362-419 (extractSymfony composes only the class-le…`, `internal/analyze/api/routes_laravel.go:382-387 (the path string is taken verbatim; Symfon…`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0 and printed no 'Compiler:' line (no PHP compiler indexer was sta…
- **b — miss.** Which security guard protects the admin 'new post' route /admin/post/new?
  - Expected: #[IsGranted(User::ROLE_ADMIN)] on class App\Controller\Admin\BlogController (ROLE_ADMIN) (src/Controller/Admin/BlogController.php)
  - Got: no tool states #[IsGranted(User::ROLE_ADMIN)] for the route; User::ROLE_ADMIN has 0 references although the attribute at Admin/BlogController.php:42 uses it
  - Root cause: Symfony guards are attributes on the class or method (#[IsGranted]), or path rules in security.yaml (access_control / firewalls). Neither is read; PHP attribute arguments are not parsed for references. — `internal/analyze/api/routes_laravel.go:353-360, 378 (only `#[Route(` attributes are match…`, `src/Controller/UserController.php:34 form `#[Route('/profile'), IsGranted(User::ROLE_USER…`, `no code handles IsGranted / security.yaml access_control: grep -rn 'IsGranted|access_cont…`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0 and printed no 'Compiler:' line (no PHP compiler indexer was sta…
- **c — partial.** Which database table/entity does the blog index handler (BlogController::index) read?
  - Expected: App\Entity\Post -> table symfony_demo_post (src/Entity/Post.php)
  - Got: call chain BlogController.index -> PostRepository.findLatest is bound at high and the table symfony_demo_post is declared, but no read is recorded: tables says 0 reads for every table
  - Root cause: Modern Symfony/Doctrine code never writes getRepository(X::class)->find(): it injects XRepository (a ServiceEntityRepository bound to X::class in its constructor) and calls $this->createQueryBuilder(...) inside it or findBy/findOneBy on it, and writes through EntityManagerInterface::persist/remove with an entity instance. — `internal/analyze/db/orm_doctrine.go:21 (the only query site read is the literal chain `ge…`, `internal/analyze/db/orm_doctrine.go:57-73 (and only for an entity declared in the same fi…`, `no code links a repository class to its entity: neither `parent::__construct($registry, P…`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0 and printed no 'Compiler:' line (no PHP compiler indexer was sta…
- **f — partial.** Where is the DATABASE_URL environment variable read?
  - Expected: doctrine.dbal.url: '%env(resolve:DATABASE_URL)%' (config/packages/doctrine.yaml)
  - Got: context surfaces doctrine.yaml:4 by text match; the config tool says DATABASE_URL has 0 readers and names only .env.test:4 as its declaration (the .env:27 declaration, which is in the index, is not shown)
  - Root cause: In Symfony the reader of an env var is a YAML value (`%env(...)%`) and the reader of a parameter is another YAML value (`%app.locale%`) or a PHP attribute; a scanner that treats config files as declaration-only and has no PHP patterns sees no reads, so every key is reported unread. — `internal/analyze/config/config.go:544-548 (Usages returns nil for any file that is itself…`, `internal/analyze/config/config.go:515-535 (no pattern for Symfony `%env(PROCESSOR:NAME)%`…`, `internal/analyze/config/config.go:613-621 (sourceLike excludes .php)`, `internal/mcp/discovery.go:444-466 (config key lookup takes the first row matching the nam…`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0 and printed no 'Compiler:' line (no PHP compiler indexer was sta…

### Phoenix — `phoenix`

- **b — miss.** Which plugs run for POST /profiles/:username/follow (authentication guard)?
  - Expected: Guardian.Plug.EnsureAuthenticated (controller plug, when action in [:follow, :unfollow]) + router pipeline :api (lib/real_world_web/controllers/profile_controller.ex)
  - Got: no tool states any plug or pipeline for the route; the controller plug line is reachable only by full-text search for the plug's own name
  - Root cause: Phoenix guards live in two places the reader skips on purpose or never opens: router pipelines (declared once, attached to a scope by pipe_through) and module-level `plug` calls in the controller with an optional `when action in [...]` filter. — `internal/analyze/api/routes_phoenix.go:73-74 (`pipeline` blocks are entered with skip=tru…`, `internal/analyze/api/routes_phoenix.go:84-114 (no case for `pipe_through`; phxFrame at :3…`, `no code reads a controller's `plug X when action in [...]`: grep -rn 'pipe_through|action…`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0 and printed no 'Compiler:' line at all for this Elixir repo (no …
- **c — partial.** Which database table does the GET /articles/:article_id/comments handler (CommentController.index) read?
  - Expected: RealWorld.Blog.Comment -> table comments (also articles via Blog.get_article_by_slug!) (lib/real_world/blog/comment.ex)
  - Got: table comments and its schema file surface by name and the call chain CommentController.index -> Blog.list_comments is exact, but the read itself is not recorded: tables says comments has 0 reads
  - Root cause: Ecto schemas are almost always in their own file and queried from a context module; the reader resolves a schema module to its table only within one file and reads only `from` and the *_all bulk calls with literal tables. — `internal/analyze/db/orm_ecto.go:28-44 (schemas map is built from `schema "..."` declarati…`, `internal/analyze/db/orm_ecto.go:54-58 (`from(c in Comment)` is dropped when Comment is no…`, `internal/analyze/db/orm_ecto.go:15-21 (no pattern for Repo.get/get!/get_by/get_by!/all/on…`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0 and printed no 'Compiler:' line at all for this Elixir repo (no …
- **d — partial.** Which module handles the error results returned by CommentController actions (its action_fallback)?
  - Expected: RealWorldWeb.FallbackController.call (lib/real_world_web/controllers/fallback_controller.ex)
  - Got: FallbackController and its call/2 surface in context by text match; no tool records that CommentController wires it (references=0, callers=0); explore refuses a module name
  - Root cause: Elixir module aliases used as arguments (action_fallback(M), plug(M, opts), error_handler: M, module: M) are not references in the index, so framework wiring by module name is invisible. — `no code handles action_fallback: grep -rn 'action_fallback' internal --include='*.go' fin…`, `internal/analyze/di/di.go:1-17 (wiring analyzer is Java Spring only)`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0 and printed no 'Compiler:' line at all for this Elixir repo (no …
- **f — partial.** Where is the DATABASE_URL environment variable read?
  - Expected: RealWorld.Repo.init (System.get_env) ; also config/prod.exs (lib/real_world/repo.ex)
  - Got: context's first item is RealWorld.Repo.init (repo.ex:8-10) by full-text match; the config tool says DATABASE_URL is neither declared nor read; the second read site config/prod.exs:14 is not reported
  - Root cause: Elixir is not in the config-read scanner at all. — `internal/analyze/config/config.go:613-621 (sourceLike: .ex/.exs are not in the extension …`, `internal/analyze/config/config.go:515-535 (usagePatterns: no System.get_env("K") / System…`
  - Compiler path: did not run: `graphlume resolve --foreground -q` ran rc=0 and printed no 'Compiler:' line at all for this Elixir repo (no …

### FastAPI (3 harder patterns) — `fastapi` (docs_src)

- **h1 — partial.** Which function serves GET /subapi/sub in docs_src/sub_applications/tutorial001.py?
  - Expected: read_sub (docs_src/sub_applications/tutorial001.py)
  - Got: Right handler read_sub, path reported as /sub; the /subapi mount prefix is missing and a search for /subapi finds nothing.
  - Root cause: Starlette/FastAPI sub-application mounts `app.mount("/subapi", subapi)` (positional path, child app variable) are not read as a prefix mount, so routes declared on the sub-app keep their local path. — `internal/analyze/api/pymount.go:74 (pyMountStart = `\b(\w+)\.(?:include_router|register_b…`, `internal/analyze/api/pymount.go:77 (pyMountChild likewise only include_router/register_bl…`, `internal/pipeline/routemounts.go:205 (binder consumes only the PyMount records produced a…`, `grep -rn '\.mount' --include='*.go' internal/analyze/api internal/pipeline finds no Pytho…`
  - Compiler path: ran, unchanged

### gRPC Go service registration — `grpcgo` (examples/route_guide (r1,r2,r4); examples/features/interceptor (r3))

- **r1 — partial.** Which Go type/method implements the RPC RouteGuide/ListFeatures (examples/route_guide)?
  - Expected: (*routeGuideServer).ListFeatures (examples/route_guide/server/server.go)
  - Got: the right method appears among three same-named methods; the RPC endpoint is linked only to the .proto declaration, not to (*routeGuideServer).ListFeatures
  - Root cause: extractProto emits Route{Path:/Service/Method, Handler: method name} (grpc.go:49). At write time the in-file binder (sink.go:518 inFileHandler) finds a symbol with that name in the route's own file - the proto `rpc ListFeatures` declaration itself - and writes the EXPOSES edge to it. The cross-file binder BindEndpointHandlers, … — `internal/analyze/api/grpc.go:33-49`, `internal/pipeline/sink.go:518`, `internal/registry/handlers.go:57-63`
  - Compiler path: ran, changed: hit via implementations (type level): '- subtype routeGuideServer examples/route_guide/server/server.go:54 [confidence=exact source=compiler] (implements or ex…
- **r3 — partial.** Which interceptor runs for the unary RPC Echo/UnaryEcho in examples/features/interceptor/server?
  - Expected: unaryInterceptor (examples/features/interceptor/server/main.go)
  - Got: the interceptor function surfaces by text match next to other examples' interceptors; nothing states it runs for Echo/UnaryEcho; explore says it has no callers
  - Root cause: No code handles gRPC interceptors: grep -rn 'Interceptor' internal/analyze internal/pipeline (non-test) finds nothing. extractProto never sets Route.Middlewares, and the server construction site (grpc.NewServer(grpc.UnaryInterceptor(f), grpc.ChainUnaryInterceptor(...), grpc.StreamInterceptor(g))) plus pb.Register<Svc>Server(s, … — `internal/analyze/api/grpc.go:33-49`, `internal/pipeline/sink.go:535-547`
  - Compiler path: ran, changed: still partial: references {unaryInterceptor} now gives '- references main examples/features/interceptor/server/main.go:158 [confidence=exact source=compiler]' …

## 5. Other observations backed by logged calls

- **rails:** `tables` reports tags as 'used but not declared in this repository' although db/schema.rb:77 has create_table "tags"; taggings (schema.rb:64) is not listed
- **rails:** compiler path: resolve rc=0, 'scip-ruby (ruby): not run: scip-ruby is not installed'; no answer changed
- **sinatra:** All 5 classic routes are found with exact paths and lines (GET /, /p/:topic, /p/:topic/:article, /activity, /style.css), each 'no handler recorded: the route is real, but the framework's syntax did not name the function' (label probe, endpoints {limit:200}).
- **sinatra:** NOT MEASURED on this repo: `namespace` prefixes, modular `class X < Sinatra::Base` apps, config.ru `map '/x' { run X }` / `use X` mounts, ActiveRecord/Sequel models. sinatra-recipes has a real app (so the authorisation to clone a replacement did not apply) bu…
- **sinatra:** The index holds the outbound GitHub calls in client_calls (GET /repos/sinatra/sinatra-recipes/commits at app.rb:73, high, unbound) but callees/explore on `commits` do not show them (call c).
- **sinatra:** search returns one line per file: search {query:'before'} reports app.rb:31 only, although app.rb has three `before` filters (:31, :47, :52) (call b).
- **django:** endpoints {limit:200} lists 6 routes in total; the app has 9 url() routes + 4 real router routes. 0 of the 9 url(r'^...') routes are discovered (django.conf.urls.url spelling).
- **django:** endpoints invents 'PATCH /articles/{pk}' and 'DELETE /articles/{pk}' (shown with 'no handler recorded: the route hands ArticleViewSet.partial_update to the framework'); ArticleViewSet (Create/List/Retrieve mixins + own update) has neither action, DRF does not…
- **django:** tables lists 'authentication_registrationserializer' and 'authentication_userserializer' as tables 'declared in this repository': DRF ModelSerializer classes are read as Django models (orm_django.go:42).
- **django:** Every table shows '0 read(s), 0 write(s)' although views/serializers/signals query all of them.
- **django:** callees CommentsDestroyAPIView.destroy binds comment.delete() (model instance) to ArticlesFavoriteAPIView.delete at low confidence (same-file name match); unchanged after the compiler pass.
- **django:** context for the nonexistent /api/users/logout returns 'verdict: strong (high=14)'.
- **flask:** endpoints {limit:200}: '18 endpoint(s)', every one GET. Truth: 19 routes (7 GET, 5 POST, 2 PUT, 5 DELETE). 12 routes carry the wrong method (tuple methods=('POST',) not parsed).
- **flask:** GET /api/articles -> get_articles is missing as a handler: endpoints shows '- endpoint GET /api/articles conduit/articles/views.py:23 (handler: make_article)' (make_article is the POST handler at line 39). The real GET handler get_articles sits under a multi-…
- **flask:** Because methods collapse to GET, different routes merge into one endpoint symbol: e.g. 'GET /api/articles/<slug>' at views.py:57 is listed three times with handlers update_article, delete_article, get_article, all attributed to line 57.
- **flask:** tables lists a single pseudo-table '@entity:.models:user' ('used but not declared in this repository — most likely owned by another service'); the real tables users, userprofile, article, comment, tags, favoritor_assoc, tag_assoc, followers_assoc are all abse…
- **flask:** During some calls the server prefixed answers with 'INCOMPLETE — the index is behind the working tree ...' / 'epistemic_cause: the index state is stale or unverified against the working tree' although no repo file was changed after indexing (logged in d/e/f c…
- **express:** All 20 Express routes are indexed at the right file:line, but 19 of 20 lack the '/api' mount prefix (endpoints query '/api' returns nothing) and none of the 20 has a handler: every handler in this app is an inline async arrow.
- **express:** The 'no handler recorded' explanation names the wrong thing: 'the route hands optional/required to the framework (a wrapper or a mounted handler)' for routes whose 2nd argument is the auth middleware, and 'hands slug to the framework' for POST /articles/:slug…
- **express:** Calls made inside inline route handlers are owned by '(top level of <file>)' (e.g. callers(addComment) -> '(top level) src/app/routes/article/article.controller.ts:175'), so explore on an endpoint shows 0 callees and impact/trace from a route stops at the rou…
- **express:** config(JWT_SECRET) prints a non-existent location token.utils.ts:21 (independent MAX(path), MAX(line)).
- **express:** All 67 Prisma client accesses are stored as low-confidence 'dynamically assembled SQL' although model and operation are literal identifiers.
- **express:** context for g showed '- column name src/prisma/migrations/20210924225358_initial/migration.sql:36 (...; writes Article, writes ArticleTags, writes CASCADE, writes Comment, writes Tag, writes User, ...)': a column symbol described as writing tables, including …
- **nestjs:** All 21 NestJS routes are indexed with the global prefix composed (/api/...) and the right handler (edges EXPOSES, detail 'nest route', confidence high).
- **nestjs:** The repository commits its compiled dist/ directory; it is indexed as first-class source. Every class/method then has two definitions, so symbol/callers/callees/implementations/references by name answer AMBIGUOUS (logged: b callers AuthMiddleware, c callees T…
- **nestjs:** False table write: edge AuthMiddleware.use WRITES table user (medium, src/user/auth.middleware.ts:24, `req.user = user.user;`) - a property assignment on the request object is read as a write to TypeORM table 'user' (seen with sqlite3 in the edges table; the …
- **nestjs:** tables reports 0 reads / 0 writes for all five TypeORM tables although the services read and write them at about 45 sites (see root cause of c).
- **nestjs:** Heuristic index: references(AuthMiddleware) = 0 although the class is imported and passed to consumer.apply() in three modules; after `graphlume resolve` (scip-typescript) the three configure() sites appear as exact references.
- **nestjs:** context for the negative question g ends 'verdict: strong ... no gap is known' while the asked route does not exist; nothing in the pack says that no endpoint matches DELETE /tags/:id.
- **nextjs:** All 8 app-router API handlers are indexed with the right composed path and handler; app/api/auth/[...nextauth]/_route.ts (underscore-disabled) is correctly not a route; pages/api/auth/[...nextauth].ts is listed as 'ANY /api/auth/{nextauth*}' with 'no handler …
- **nextjs:** Page endpoints lose their handler: 'endpoint GET /dashboard/billing app/(dashboard)/dashboard/billing/page.tsx:25 (no handler recorded: the route hands default to the framework ...)' although the default export is the named function BillingPage on that very l…
- **nextjs:** tables lists 10 tables for 5 Prisma models (post/posts, user/users, account/accounts, session/sessions, verification_token/verification_tokens): `@@map(name: "...")` is not parsed, so the model and the migration table are separate.
- **nextjs:** Only 1 of the app's Prisma client call sites is recorded (grep finds 14 `db.<model>.` uses): files that import the client as `db` from '@/lib/db' are skipped.
- **nextjs:** Heuristic index: references(db @ lib/db.ts) = 0 ('No reference spelled "db" was recorded anywhere'); after resolve the same call returns 15 exact compiler references (DELETE :28, PATCH :63, ...).
- **nextjs:** After resolve, references(env @ env.mjs:4) answers 'UNRELIABLE — none of the 49 JavaScript references matched a definition in this index': a .mjs module imported from .ts files gets no cross-language references even on the compiler path.
- **koa:** 15 of the app's 19 routes are indexed; the 4 `router.del(...)` routes (DELETE /api/articles/:slug, /api/articles/:slug/favorite, /api/articles/:slug/comments/:comment, /api/profiles/:username/follow) are absent: endpoints method=DELETE returns '0 endpoint(s).…
- **koa:** All 15 indexed routes lack the '/api' prefix; 13 of 15 have no handler ('the route hands get/post/put to the framework'); the 2 that have one (getOne, login) are bound only because their names are unique in the repository.
- **koa:** tables: '0 table(s).' although the app has 7 knex tables and db("...") queries in every controller.
- **koa:** config(secret) reports a key that is read three times as 'Declared and never read ... dead configuration'.
- **koa:** definition(db) resolves to YAML configuration keys; the knex instance module src/lib/db.js has no symbols.
- **koa:** context for a2 is led by seven 'configuration item.item.request.url*' rows from Conduit.postman_collection.json (a Postman export indexed as configuration), the first annotated 'writes Article, writes User'.
- **fastify:** Only 2 of the app's 9 fastify.route() declarations are indexed (both in routes/frontend.js, the one route file that imports an @fastify/* package); routes/admin.js (5), routes/status.js (1) and routes/redirect/index.js (1) are missing, and plugins/authorizati…
- **fastify:** The 2 indexed routes are stored without the autoPrefix: 'GET /login/github/callback' and 'GET /' instead of /_app/login/github/callback and /_app/.
- **fastify:** Handlers declared as nested functions are bound when the route is seen: '(handler: frontend.<locals>.onLoginCallback)'.
- **fastify:** config reports COOKIE_SECRET (and by the same mechanism every @fastify/env key) as 'Declared and never read'.
- **fastify:** resolve on this plain-JS ESM repository covered 6 files only ('6 Svelte components read as their <script> blocks only'); none of the questions changed.
- **fastify:** context packs for route questions are led by ui/*.svelte component classes (Redirect, Dashboard, App) ahead of the server handlers.
- **spring:** All 17 Spring MVC routes are listed by endpoints with the composed class-level prefix; 16 have a handler at confidence=high. GET /vets (VetController.java:72, written @GetMapping({ "/vets" }) with the array form) is listed with no handler recorded: the route …
- **spring:** tables reports a phantom table `owner` ('used but not declared in this repository - most likely owned by another service', 3 reads/1 write) while the real table `owners` shows 0 reads/0 writes; same pattern for pet_type vs types, and the JPQL entity name in @…
- **spring:** context for every Spring question answered with 'verdict: strong (high=N)' while listing only class-level items chosen by word match (messages_*.properties keys such as findOwners rank next to the controller); the handler method itself was never named by cont…
- **spring:** callees(OwnerController.processCreationForm) shows 1 bound call (BaseEntity.getId) and silently omits this.owners.save(owner) from the list (it is in unresolved_members as save|OwnerRepository|unresolved).
- **ktor:** Audited sample: mvc-web (nested route("wish") { get/post }, install(StatusPages)/install(FreeMarker), Exposed table). No sample in ktor-samples combines nested route(), authenticate { } and Exposed; mvc-web has no authenticate block.
- **ktor:** All 4 mvc-web routes are found with the composed /wish prefix; all four say 'no handler recorded' and carry no confidence tag.
- **ktor:** jwt-auth-tests (authenticate scope, logged as x-auth): endpoints lists POST /login and GET /hello (Main.kt:91, inside authenticate("auth-jwt") { }) with no handler and no mention of the authenticate scope.
- **ktor:** explore(configureRouting) reports 0 callers although Application.module() calls configureRouting() at mvc-web/src/main/kotlin/com/example/MVCApplication.kt:18 (the name is defined in several samples of the repo).
- **ktor:** context for mvc-web questions put an unrelated sample first (class MessageBoard, h2/src/main/kotlin/io/ktor/samples/plugins/MessageBoard.kt, matched on the word 'post') ahead of the mvc-web endpoint row, despite 'In the mvc-web sample' in the task.
- **aspnet:** All 19 controller actions are listed by endpoints with the right handler and [Route]+[Http*] composition (high). None carries the run-time prefix: the app adds `opt.Conventions.Add(new ApiRoutePrefixConvention(builder.Configuration["ApiPrefix"] ?? "api"))` (s…
- **aspnet:** tables: every EF Core table shows '0 read(s), 0 write(s)' (table_accesses holds only efcore.DbSet declarations); ArticleExtensions.cs:9 (`this DbSet<Article> articles` parameter) is recorded as a second declaration of table articles.
- **aspnet:** references(ICurrentUserAccessor) returns only the 2 implementers; the constructor-parameter uses (UserController.cs:13, Favorites/Add.cs:23 and others, primary-constructor syntax) are not recorded as references.
- **aspnet:** context answered e with 'verdict: strong (high=10)' while naming QueryHandler classes of unrelated features (Articles/List.cs, Users/Details.cs) first: many nested classes share the names Add / Command / QueryHandler / Handle and the qualified name Conduit.Fe…
- **minimalapi:** endpoints lists 11 routes, every one with 'no handler recorded' and no confidence tag (0 EXPOSES edges in the index): 10 say 'the route hands async to the framework (a wrapper or a mounted handler)' because the lambda keyword `async` was stored as the handler…
- **minimalapi:** MapGroup prefix composition works inside one method: /todos + /{id}, /users + /token/{provider}, /auth + login/{provider} are all composed correctly.
- **minimalapi:** Routes not in the index: app.Map("/", ...) (Todo.Api/Program.cs:62); group.MapForwarder("{*path}", "http://todoapi", ...) under MapGroup("/todos") in Todo.Web/Server/TodoApi.cs:18 (YARP proxy route /todos/{*path}); group.MapIdentityApi<TodoUser>() (Todo.Api/U…
- **minimalapi:** context ranks Todo.Web/Server/TodoApi.cs (the BFF proxy class of the same name) above or beside Todo.Api/Todos/TodoApi.cs for questions that say 'In Todo.Api', and emits 'package TodoApi' rows for unrelated files (RateLimitExtensions.cs, TodoDbContext.cs) bec…
- **minimalapi:** After `graphlume resolve` the next endpoints answer carried 'freshness: behind ... 1 changed file is still being re-indexed in the background' although no repository file was edited (a2-compiler call).
- **gin:** endpoints lists 'GET /api/tags/ [TagsAnonymousRegister]' with a router-name suffix and trailing slash while every other route is rendered without (calls.jsonl label a2, endpoints limit 200).
- **gin:** context for the negative route (g) returns verdict 'strong (high=15)' with neighbouring routes and never says the asked route does not exist; only endpoints says so.
- **gin:** config {key:DB_PATH} reports '1 reader(s)' but does not name the reading function/file although config_usages row has src_symbol_id (GetDBPath) and line 22.
- **gin:** tables reports read/write counts per table but not which symbol accesses it, although table_accesses has src_symbol_id (e.g. follow_models READ_WRITE gorm.FirstOrCreate line 105).
- **gin:** TEST_DB_PATH read (common/database.go:32) is 'unbound' in config_usages (not declared in .env.example) - correct.
- **gin:** compiler path (go/types builtin, deps stubbed): 810 edges raised to exact, 215 new; no change to any audited answer.
- **echo:** All 19 application routes are reported without the '/api' prefix at confidence=high (label a2, endpoints limit 200).
- **echo:** Consequence: OpenAPI drift is reported as '38 operation(s) in the OpenAPI spec have no route in the code' and every swagger operation is listed as 'spec_operation ... no route in the code serves it' although each has a route; the listed spec paths and code pa…
- **echo:** tables lists tables that are not real: 'ids' ('used but not declared ... most likely owned by another service'; table_accesses rows gorm.Find/First at store/article.go:70,106,258, e.g. tx.Where(a.ID)...Find(&a)) and 'dbs' (table_accesses rows gorm.AutoMigrate…
- **echo:** implementations on a Go interface answers UNKNOWN in the heuristic index; only the go/types pass adds the subtype (label d vs d-compiler).
- **echo:** After the compiler pass, callers of the concrete UserStore.AddFollower becomes 0 with a note pointing at the interface method; the heuristic index had bound the call directly at medium (labels e, e-compiler).
- **echo:** Compiler pass on echo: 316 edges raised to exact, 334 new, 31 heuristic call edges withdrawn as proven false, 2 implements pairs; dependencies stubbed (13 imports not found).
- **chi:** Routes registered through an inline middleware chain are missing: `r.With(paginate).Get("/", ListArticles)` (main.go:80 -> GET /articles) and `r.With(ArticleCtx).Get("/{articleSlug:[a-z-]+}", GetArticle)` (main.go:92). endpoints {query:articles, method:GET, w…
- **chi:** Middleware on routes whose handler is inline is dropped: AdminOnly (r.Use(AdminOnly) in adminRouter, main.go:221) is not reported for GET /admin/, /admin/accounts, /admin/users/{userId}; index has middleware EXPOSES edges only for the three /articles/{article…
- **chi:** Root-level r.Use middleware defined in another package (middleware.RequestID etc.) is not attached to any route: sink binds middleware names through the per-file fqnToID map (sink.go:535-538).
- **chi:** Endpoint row rendered as 'GET /admin/ [adminRouter]' (router-name suffix + trailing slash) unlike its siblings (label a2/d).
- **chi:** Element assignment `articles[i] = article` is not a recorded write of `articles` (internal/parse/fieldwrites.go:98-101: an index target 'names nothing a symbol could be') (label c).
- **chi:** Compiler path did not touch the audited app: resolve reports '108 file(s) in 2 package(s) checked' and the index has 0 exact edges with evidence under _examples/ (2162 exact overall). The tool prints no reason; _examples is a '_'-prefixed directory (ignored b…
- **axum:** Route coverage: 7 of 19 method+path pairs indexed. Every `.route(` whose path literal is on the following line is missing (12 pairs: GET/POST /api/articles; GET/PUT/DELETE /api/articles/:slug; POST/DELETE /api/articles/:slug/favorite; GET/POST /api/articles/:…
- **axum:** GET /api/articles/feed -> 'no handler recorded: the route hands listing to the framework': rustAxumVerb `(get|post|put|patch|delete)\s*\(\s*(\w+)` (routes.go:1778) captures the module qualifier `listing` of `get(listing::feed_articles)` instead of the functio…
- **axum:** Consequence of the missing routes: explore follow_user says '0 caller(s) ... No callers found in index', i.e. a live handler looks like dead code (label c).
- **axum:** context rows attach table notes that do not belong to the symbol: 'endpoint GET /api/profiles/:username ... writes follow' (get_user_profile only reads), and 'reads C', 'writes that' appear as table names on GET /api/articles/feed and on migration columns (la…
- **axum:** sqlx selects from the quoted table "user" in profiles.rs (lines 62,104,147) are not in table_accesses for those functions; only the follow INSERT/DELETE are.
- **axum:** config {key:HMAC_KEY} says '0 reader(s) ... dead configuration or a lookup this scan cannot see' for a key the app requires at start-up.
- **actix:** Route coverage 0 of 19: endpoints {limit:200} -> '0 endpoint(s) ... No HTTP endpoints found' while the discovery list in the same answer names rust-actix as covered; the 19 OpenAPI operations from e2e/openapi.yml are each reported as 'declared in the OpenAPI …
- **actix:** config {key:SECRET_KEY} -> '0 reader(s)': config_usages has 0 rows for this repo; std::env::var(...) is not a recognised read (config.go:519-535 has no Rust pattern) and here the key is additionally passed as a constant (env::var(env_key::SECRET_KEY)), so a l…
- **actix:** callers of a Rust trait-impl method returns 0 callers without the 'Interface dispatch' pointer that the Go compiler path gives; the caller is only found by asking for the trait's method declaration (label e).
- **actix:** Diesel table accesses are recorded per entity function (follows WRITE diesel.insert_into at follow/entities.rs:36 etc.), tables tool shows counts only.
- **actix:** Compiler path for Rust did not run: rust-analyzer not installed.
- **laravel:** Every routes/api.php endpoint is stored without the 'api' prefix (RouteServiceProvider.php:68 Route::prefix('api')); endpoints {query:'/api/tags'} and {query:'/api/articles/{article}/comments'} both return '0 endpoint(s)' (calls a1, a2).
- **laravel:** Route::resource with an options array emits excluded actions: 16 endpoints for the two resource lines where the app has 8 (articles: 6 real actions via 7 verb rows; comments: 3). 13 of them have 'no handler recorded'; GET /articles/create and GET /articles/{a…
- **laravel:** Nested resource parameter is rendered as a path inside braces: 'DELETE /articles/{article}/comments/{articles/{article}/comment}' (real: /articles/{article}/comments/{comment}) (call a1 endpoints {limit:200}).
- **laravel:** The 11 plain Route::get/post/delete/match lines with 'Controller@method' strings inside Route::group(['namespace'=>'Api']) all bind to the right controller method at high (Route::match(['put','patch']) yields both verbs).
- **laravel:** tables lists only the 4 model-backed tables; favorites, follows and article_tag (Schema::create in database/migrations) are absent: tables {query:'favorites'} and {query:'follows'} -> '0 table(s)' (label extra).
- **laravel:** Every context answer on this repo opens with 'UNRELIABLE — only 52% of the references that name something this index defines are bound' and tells the agent not to present the rows as an answer; public/js/app.js (minified bundle) contributes most of the ambigu…
- **symfony:** All 18 attribute routes are found with class-prefix composition and bound to the right class even though two controllers share the short name BlogController (EXPOSES edges go to src/Controller/Admin/BlogController.php:BlogController.* vs src/Controller/BlogCo…
- **symfony:** No route carries the /{_locale} prefix from config/routes.yaml:20-25; the YAML-only route `homepage: path: /{_locale}` (config/routes.yaml:14-18, template route) is not an endpoint at all (18 endpoints listed, none for '/{_locale}').
- **symfony:** Mapped route parameters are kept verbatim: 'GET /admin/post/{id:post}', 'GET /blog/posts/{slug:post}' (call a1 endpoints {limit:200}).
- **symfony:** A route without `methods:` is listed as 'ANY /login' (correct: Symfony matches all methods).
- **symfony:** callees {name:'BlogController.index'} answers 'AMBIGUOUS — names 2 definitions and callees answered for none of them. Pass the path and line' — honest, and the path+line retry works (call c).
- **symfony:** callees PostRepository.findLatest opened with 'INCOMPLETE — the index is behind the working tree, so recent changes are not in it' on an untouched clone (git status clean) (call c).
- **phoenix:** All 29 router entries are listed with correct composed paths; 27 bind to the right controller function at high. The 2 without a handler (GET /comments/:id and GET /articles/:article_id/comments/:id -> CommentController.show) are routes the router really gener…
- **phoenix:** The app's scope is "/" (not "/api"), so scope-prefix composition was exercised only through nested `resources ... do`, which composes /articles/:article_id/comments correctly (routes_phoenix.go:111-112).
- **phoenix:** context annotates functions with 'reads unnest' (e.g. '- function get_article_by_slug! lib/real_world/blog/blog.ex:80 (... reads unnest ...)' in calls a2 and c, and get_article! in a1). The only `unnest` in the file is inside the raw SQL of list_tags (blog.ex…
- **phoenix:** tables lists the 5 Ecto schema tables with 0 reads / 0 writes each although lib/real_world/blog/blog.ex and accounts/users.ex query all of them (call c tables {}).
- **phoenix:** explore on a module name answers 'UNKNOWN — no function or method named "RealWorldWeb.CommentController" is indexed ... The only definition(s) of that name: a package' — Elixir modules are kind package and explore does not open them (call d).
- **fastapi:** endpoints {query:'/items/{item_id}/ws'} also lists '- endpoint WS /items/{item_id}/ws fastapi/exceptions.py:111 (no handler recorded: the route hands websocket_endpoint to the framework ...)': that line is example code inside a docstring of fastapi/exceptions…
- **fastapi:** Before the compiler pass every context/explore/callers answer on this repo opens with 'UNRELIABLE — only 43% (44% for Python) of the references that name something this index defines are bound'.
- **fastapi:** docs_src holds many same-named tutorial variants (tutorial011.py / tutorial011_non_an.py), so symbol-name tools answer 'AMBIGUOUS — ... names 2 definitions' and need path+line; the answer does give both candidates.
- **fastapi:** After the compiler pass, callees of a handler also list 'calls FastAPI.get' and 'calls Depends' at exact confidence (decorator and default-argument expressions attributed to the handler).
- **grpcgo:** RPC endpoints are named without the proto package: 'RPC /RouteGuide/ListFeatures' for /routeguide.RouteGuide/ListFeatures (by design per internal/analyze/api/grpc.go:20-21), so one 'RPC /Echo/UnaryEcho' endpoint stands for every example server implementing Ec…
- **grpcgo:** The whole repo has 15 endpoint symbols (sqlite count on the heuristic index); each RPC endpoint's handler is its own .proto rpc declaration.
- **grpcgo:** The endpoints tool description says gRPC service definitions are NOT covered, yet method=RPC returns proto-derived rows (tool describe endpoints vs label r1).
- **grpcgo:** Heuristic implementations on a Go interface: 'INCOMPLETE — Go types can satisfy this interface without declaring it'; the hint says to run 'graphlume scip import', while the built-in `graphlume resolve` go/types pass is what actually filled it (label r1 vs r1…
- **grpcgo:** Compiler pass on grpc-go: 61s, 42107 edges raised to exact, 51060 new, 664 heuristic call edges withdrawn as proven false, 1624 implements pairs; 141 packages with stubbed imports (99 imports not found, GOPROXY=off).

## 6. DESIGN: custom logic per gap pattern

Ranking = frameworks affected × question types affected, both counted from the non-hits in section 4 [MEASURED LOCALLY]. Confidence rule for everything below: never `exact` (no compiler states these facts); `high` only when every hop is a literal in the source; `medium` when a naming convention, an alias table or a pattern match is involved; `low` is not emitted for routes.

| Rank | Gap | Frameworks affected | Question types | Product | Size |
|---|---|---|---|---|---|
| 1 | R. Answers do not state what the index knows (negatives in `context`; `tables`/`config` name no accessor; `config` location bugs) | 21 | c, f, g (3) | 63 | small |
| 2 | E. Route readers match one line with a regex and miss common spellings | 11 (django, flask, actix, axum, minimalapi, koa, fastify, laravel, rails, spring, chi) | a1, a2 (+g for Laravel) (2) | 22 | medium, many small parts |
| 3 | A. Middleware, guards, filters and hooks are not linked to routes | 20 (all but chi) + gRPC interceptors | b (1) | 20 | large (medium per framework) |
| 4 | D. Config reads exist for 4 languages only | 19 | f (1) | 19 | small per language |
| 5 | B. Application-level prefixes and mounts are not composed | 9 (rails, laravel, symfony, aspnet, django, express, koa, fastify, echo) + FastAPI `mount` | a1, a2 (2) | 18 | medium |
| 6 | C. ORM/table access readers are gated per file | 14 (rails, django, flask, nestjs, nextjs, koa, express, spring, ktor, aspnet, minimalapi, laravel, symfony, phoenix) | c (1) | 14 | medium |
| 7 | F. Inline lambda/block handlers have no symbol | 4 (express, minimalapi, ktor, sinatra) + chi inline handlers | a1, a2, c (3) | 12 | medium |
| 8 | G. DI and wiring outside Spring | 11 (rails, sinatra, django, flask, express, koa, fastify, minimalapi, echo, laravel, phoenix) | d (1) | 11 | medium |
| 9 | H. Handlers bound by bare name instead of by receiver path | 4 (koa, laravel, axum, gRPC) | a1, a2 (2) | 8 | medium |
| 10 | I. Framework dispatch that is not a call (mediator, DSL blocks, decorators) | 3 (aspnet, sinatra, fastify) | e (1) | 3 | medium |

### R. Answers that do not state what the index knows (small)
- **Negative route in `context`.** When the task text contains METHOD + path (or a path alone) and no endpoint symbol matches it exactly after parameter normalisation, the first line says "no endpoint METHOD /path is indexed; nearest: …" and the verdict is not "strong". Read: the task string only. Fixture: any g question above; expect that first line. No confidence involved.
- **`tables` and `config` name the accessor.** `table_accesses` and `config_usages` already carry `src_symbol_id`; render `reader: Symbol file:line [confidence]` rows when one table or key is asked (`internal/mcp/discovery.go:321-325`, `:533-536`). Low-confidence Prisma reads stay listed, labelled low.
- **`config` location bugs.** `internal/registry/configdeps.go:286,360` select `MAX(path)` and `MAX(start_line)` independently (Express printed a line that does not exist); `:268-279,311-316` keep one declaration per key and drop reads bound to the other (Koa printed "never read" for 3 indexed reads). Aggregate readers per key name and list each (path, line) pair.
- **Fixtures:** Express `JWT_SECRET` (3 readers in 2 files), Koa `secret` (2 declaring files).

### E. Route readers: from line regex to a call-expression walk (medium overall)
The readers in `internal/analyze/api` match one trimmed line. Each miss below is a spelling the regex does not admit. The durable fix is to read the route call from the syntax tree (call expression → callee chain → argument list), which removes the multi-line and comma-splitting failures together; the per-framework items are then small.
- **Django:** accept `url(` beside `path(`/`re_path(` (`routes.go:1202`, `pymount.go:76`, `routes_drf.go:22`); normalise regex paths (`^`, `$`, `(?P<name>…)` → `{name}`). `X.as_view()` binds one endpoint per verb method the class defines. DRF: resolve the registered viewset through the imports of `urls.py`, emit only the actions its bases/methods provide, read `lookup_field` (`routes_drf.go:166-185`). Confidence medium (regex paths), high for literal `path()`.
- **Flask:** `methods=` as list, tuple or set (`routes.go:857`); track bracket depth across decorator lines before the `def` (`routes.go:1166-1190`). High.
- **Actix:** read the builder tree: `web::scope("/p")` → `.service(...)`, `.route("/x", web::get().to(h))`, `web::resource("/x").route(...)`, `.configure(f)` joined across functions; resolve `h` through `use` paths. High for literal paths.
- **Axum:** match `.route(` on the call expression, not the line (`routes.go:1777-1778`); take the last path segment of `get(a::b::h)`; read `.nest("/p", f())` and `.merge(f())`.
- **Minimal APIs:** add `Map(`, `MapMethods`, `MapFallback`; mark `MapForwarder`, `MapIdentityApi`, `MapHealthChecks` as framework-provided routes (`routes.go:1727`).
- **Koa / Express:** add `del` to the verb list (`routes.go:1270-1271`).
- **Fastify:** drop the import-literal gate (`routes_fastify.go:13,23-25`) when `.route({…})` is called on the first parameter of an exported plugin function.
- **Laravel:** `Route::resource('x', 'XController', ['only'|'except' => […]])`: controller is argument 2, options array is argument 3 (`routes_laravel.go:272,285-296`); parameter name = singular of the last segment. When options cannot be parsed, emit nothing rather than all seven actions. This removes the one invented route.
- **Rails:** evaluate the routes DSL as a small interpreter over the block tree: `scope`/`namespace` with a symbol or string first argument (`routes_rails.go:178-182`); singular `resource :x` → controller `XsController` (pluralised) and no `:id` (`:242`); `param:` renames the member and nested parameter (`:244-246`); `devise_for :users, controllers: {…}, path_names: {…}` emits the Devise route set at medium confidence bound to the overriding controller when one is named. Fixture: this repository's `config/routes.rb`, expecting `POST /api/articles/:article_slug/favorite → FavoritesController#create`.
- **Spring:** allow annotations between modifiers and the return type in `javaMethodDecl` (`routes.go:526`).
- **chi:** allow `r.With(mw…).Get(` (`routes.go:705`), carrying the `With` arguments as middleware.

### A. Middleware, guards, filters, hooks → routes (large; medium per framework)
One model for all frameworks: a `Route.Guards` list (name, scope: route / controller / group / global, order) and an edge endpoint → guard symbol with detail `middleware`, written even when the handler is inline (`internal/pipeline/sink.go:512-551` drops it today), rendered by `endpoints` and `explore`. Scope decides confidence: same-file literal = high; resolved through an alias table, a path pattern, or across functions = medium; global defaults carry the note "a narrower declaration may override".
- **Rails:** `before_action :m, only:/except:/if:` in the controller and its superclasses (walk `<` to `ApplicationController`), minus `skip_before_action`. Bind `:m` to the method of that name in the class chain. Fixture: `ArticlesController#destroy` → `authenticate_user!`, `underscore_params!`, `authenticate_user`.
- **Laravel:** `->middleware()`, the `'middleware'` group key, `$this->middleware('a')->only/except` in `__construct`; alias → class via `Kernel::$routeMiddleware` / `$middlewareGroups`.
- **Symfony:** `#[IsGranted]` on class and method (also inside grouped attributes); `security.yaml` `access_control` regexes at medium.
- **Phoenix:** `pipeline :x do plug … end` bodies, `pipe_through` per scope frame (`routes_phoenix.go:73-114`), controller `plug M when action in […]`.
- **Sinatra:** `before`/`after ['pattern'] do`, matched against route paths.
- **Django/DRF:** `permission_classes` / `authentication_classes` class attributes (high); `REST_FRAMEWORK['DEFAULT_*_CLASSES']` and `MIDDLEWARE` dotted strings as global (medium).
- **Flask:** decorators stacked between `@x.route` and `def`; `@bp.before_request`.
- **Express/Koa:** resolve import aliases of middleware arguments; carry `app.use(mw)` along the mount chain across files; keep unresolved package middleware as labelled text.
- **NestJS:** `consumer.apply(A).forRoutes(…)` in `configure()`, `@UseGuards`/`@UseInterceptors` on class and method.
- **Fastify:** `addHook('<lifecycle>', fn)` scoped to the enclosing plugin; route options `onRequest`/`preHandler`.
- **Next.js:** root `middleware.ts` default export × `config.matcher` against file-system endpoints (medium for wildcard matchers).
- **Spring:** `@ModelAttribute`/`@InitBinder` methods of the controller and `@ControllerAdvice`; `registry.addInterceptor(new X())` and filter beans as global (medium).
- **ASP.NET:** `[Authorize]`/`[AllowAnonymous]`/`[ServiceFilter]` on class and action; `Filters.Add<T>()`, `app.UseMiddleware<T>()` global in order. Minimal APIs: calls on the group variable (`RequireAuthorization`, `AddEndpointFilter<T>`) apply to its routes and child groups.
- **Ktor:** `authenticate("name") { }` frames (high); `install(X)` application-wide (medium).
- **Go:** carry `Use(...)`, `Group("/p", mw…)` trailing arguments and `With(...)` in `GoRouterCall` (`gomount.go:82-97`) and let `MountGoRouters` (`internal/pipeline/gomounts.go:33`) write the edges across functions.
- **Axum:** handler parameter types with an in-repo `impl FromRequest for T` → `T::from_request` (detail `extractor`, high); `.layer(X)` medium. **Actix:** `.wrap(X)` on App/scope/resource.
- **gRPC Go:** `grpc.UnaryInterceptor(f)` / `ChainUnaryInterceptor` on the server a service is registered on.
- **Fixtures:** the b question of each repository in this audit.

### D. Config reads for the missing languages (small per language)
Add patterns to `internal/analyze/config/config.go:519-535`, add `.php`, `.ex`, `.exs` to `sourceLike` (`:613-616`), and allow reads inside config-file values. All literal-key matches are high.
- Ruby: `ENV['K']`, `ENV.fetch('K')`, `Rails.application.secrets.k` / `credentials.k` (key = last segment, medium), ERB `<%= ENV["K"] %>` inside YAML.
- PHP: `env('K')`, `config('a.b')`, `getenv`, `$_ENV['K']`, Symfony `%env(K)%`, `%param%`, `#[Autowire(env: 'K')]`, `getParameter('p')`.
- Elixir: `System.get_env("K")`, `System.fetch_env!`, `Application.get_env(:app, :k)`.
- C#: `Configuration["a:b"]`, `GetValue<T>("a:b")`, `GetSection`, `GetConnectionString("x")` → `ConnectionStrings:x`, `Environment.GetEnvironmentVariable`; treat `A__B` and `A:B` as one key.
- Rust: `env::var("K")`, `env!("K")`, clap `#[clap(env)]` / `#[arg(env = "K")]` (key = upper-cased field name, medium).
- Kotlin/Ktor: `config.property("a.b")`, `propertyOrNull`. Spring: `${key}` placeholders inside `.properties`/`.yml` values, `@ConfigurationProperties(prefix)`.
- Python: `settings.NAME` after `from django.conf import settings` with upper-case constants of `settings*.py` as declarations; `app.config["K"]`, `current_app.config.get("K")`.
- JS: `fastify.config.K` with the `@fastify/env` schema as declarations; t3-env `createEnv` keys with `env.K` reads (medium).
- Go: `flag.String/Bool/Int("name", …)`.
- **Fixture:** one file per language with a declared key and a read; expect `config(key)` to list the reader.

### B. Application-level prefixes and mounts (medium)
A second binder in `internal/pipeline` modelled on `routemounts.go`: a mount record (prefix, target file/router/controller set) rewrites the endpoint path and keeps the unprefixed spelling as an alias so both queries match.
- Rails `scope :api` (covered in E, same reader).
- Laravel: `Route::prefix('api')->…->group(base_path('routes/api.php'))` in `app/Providers/*.php`, and `bootstrap/app.php` `apiPrefix:` (high when one mount names the file; medium for the default `/api`).
- Symfony: `config/routes*.yaml` `resource:` + `prefix:`; normalise `{id:post}` to `{id}`.
- ASP.NET: a class implementing `IApplicationModelConvention` added with `Conventions.Add(new X("api"))` (medium, with a note).
- Django: `url(r'^api/', include(...))` (with E).
- Express/Koa (`internal/analyze/api/jsmount.go:64,119-142`): receivers that are call expressions and chained `.use()`; one-argument `use(child)` as an empty-prefix mount; `child.routes()`; `export default <expr>` and `module.exports = router.routes()`.
- Fastify: `export const autoPrefix`, `register(plugin, {prefix})`, autoload directory names (medium).
- Go: a router returned by an application function (`r := router.New()`) is a router root when that function's result type is a known router type (`gomount.go:94`). High.
- FastAPI/Starlette: `app.mount("/p", child_app)`; skip `StaticFiles`.
- **Fixtures:** the a2 question of each of the nine repositories.

### C. ORM access across files (medium)
Today each reader builds its entity map from one file (`orm_activerecord.go:28`, `orm_django.go:30-66`, `orm_sqlalchemy.go:111-125`, `orm_typeorm.go:28-68`, `orm_prisma.go:171-236`, `orm_knex.go:16-48`, `orm_jpa.go:88-173`, `orm_efcore.go:49-61`, `orm_exposed.go:27-41`, `orm_eloquent.go:26-45`, `orm_ecto.go:28-58`, `orm_doctrine.go:21-73`). Split every reader into two passes: (1) collect a repository-wide entity registry (class → table, with the naming rule: ActiveRecord pluralised snake_case, Django `app_model`, JPA `@Table` else default, Eloquent pluralised, Ecto `schema "t"`, Prisma `@@map`, EF `DbSet<T> Name`); (2) scan use sites in every file of the language and bind a receiver to the registry through the file's imports/aliases. High when the table name is declared and the import resolves uniquely; medium when the table name comes from a convention.
- Extra rules found here: ActiveRecord dynamic finders `find_by_*`; associations (`@article.comments.new`) at medium; Spring Data inherited `save`/`findAll`/`deleteById` synthesised on repository interfaces; Doctrine `XRepository` → entity; Prisma client instances exported from another module; knex instances and `createTable` on a continuation line; Django model base must be a model, not any name containing "Model"; do not read JPQL entity names or `ON DELETE CASCADE` as tables; do not bind `req.user = …` to table `user`.
- **Fixture:** per ORM, model in one file and the call in a controller; expect `tables(<t>)` to name the controller method.

### F. Inline lambda/block handlers (medium)
Emit a synthetic handler symbol for the function-literal argument of a route call (range = the literal's extent), with an EXPOSES edge from the endpoint (high), and attribute calls and table accesses inside the range to it instead of the enclosing function or "(top level)".
- Express/Koa arrow or function expression as the last argument (replaces comma-splitting in `routes.go:1358-1381`, which printed "hands slug to the framework"); minimal API lambdas (`routes.go:1727,1754` captured the keyword `async` as the handler); Ktor `get { }` blocks (`routes_ktor.go:62-65`); Sinatra `get '/x' do … end` (`routes_sinatra.go:48-69`), with bare identifiers in the block treated as calls to `helpers` methods.
- **Fixture:** `router.get('/x', auth, async (req, res) => { await svc(req.params.id) })`; expect handler = the literal, `callers(svc)` = that handler, `auth` listed as middleware.

### G. DI and wiring outside Spring (medium)
`internal/analyze/di/di.go` is Java-only. Add a registration map service → implementation with an INJECTS edge at the registration line.
- .NET: `Add(Scoped|Singleton|Transient)<TService, TImpl>()`, `AddHostedService<T>`, `AddDbContext<T>` (high); generic type arguments recorded as references.
- PHP: constructor parameter type hints and `X::class` as references; `$this->app->bind/singleton(A::class, B::class)`; Symfony `services.yaml` aliases.
- Python: dotted-path strings in `settings*.py` that resolve to an indexed symbol (medium); `SQLAlchemy(model_class=X)` with `Model = db.Model`.
- JS/TS: index a module-level `const x = <call|new …>` as a symbol when exported, so `definition` does not fall through to a manifest key (the two wrong answers); `fastify.decorate('name', value)` creates a member bound to the value (high when one `decorate` of that name exists).
- Elixir: module aliases in argument position of `plug`, `action_fallback`, `use` as references. Rails: `devise_for … controllers:` (with E). Go: interface satisfaction stays with the type checker, which already answers it (echo d).
- **Fixture:** `services.AddScoped<IFoo, Foo>()` + a constructor taking `IFoo`; expect `implementations(IFoo)` to show `Foo, registered at file:line`.

### H. Bind handlers by receiver path (medium)
- Koa `ctrl.comments.post`: follow local name → `require`/import → exported object literal → property → method (high when every hop is literal); the unique-bare-name fallback (`internal/registry/handlers.go:95-135`) bound 2 of 15 routes.
- Do not apply the bare-name fallback to routes produced by a resource expansion (`handlers.go:124-128` bound `GET /articles/create` to `RegisterController.create`).
- gRPC: stop binding a proto endpoint to its own rpc declaration (`internal/analyze/api/grpc.go:49`, `internal/pipeline/sink.go:518`) so `BindEndpointHandlers` runs; read `pb.Register<Svc>Server(s, impl)` and bind `/Svc/Method` → `T.Method` (high; exact only when go/types confirms the type); include the proto package in the endpoint path.
- Rust: resolve handlers by `use`/module path, not by name (several functions are named `index`, `delete`).

### I. Framework dispatch that is not a call (medium)
- Mediator: `IRequestHandler<TReq, …>` classes + `Send(new X(...))` → CALLS edge caller → `Handle` (high when `TReq` resolves uniquely by nested-qualified name, else medium). Fixture: two features each with a nested `Command`.
- Sinatra blocks and Fastify decorators are covered by F and G.

### Order to build
1. R (small, changes every negative and every table/config answer).
2. E + B together per framework, starting with Rails, Laravel, Django, Express/Koa, Actix (route coverage is the base every other link hangs from).
3. C (one registry design, twelve readers).
4. D (patterns only).
5. F, then A (guards attach to handlers and routes that F and E make exist).
6. G, H, I.

## 7. Not covered

- Sinatra beyond a classic single-file app: namespaces, modular `Sinatra::Base` apps mounted in `config.ru`, a database and ENV reads were not measured (the audited repository has none).
- Phoenix `scope "/api"` prefix composition (the app's scope is `/`), Flask `url_prefix` (the app has none), Ktor `authenticate {}` with a database in one app.
- Fiber, gorilla/mux, Hapi, Micronaut, JAX-RS, Rocket: not audited.
- Compiler path for Ruby, Rust, Java/Kotlin, C#, PHP and Elixir: could not run here (reasons in section 3).

## 8. Data

Everything is under `/tmp/graphlume-competitive-bench/frameworks-be/`:
- `repos/<name>/` clones and their indexes; `bin/graphlume` the binary; `home/` the isolated HOME.
- `results/<name>/truth.json`, `audit.json` (scores, decisive answer lines, root causes), `calls.jsonl` (every MCP call with its full answer), `resolve.log`, `graphlume-heuristic/` (index before the compiler pass).
- `BRIEF.md` the procedure, `ask.py` the MCP harness, `gen.py` the script that produced the tables in sections 2 to 5.
