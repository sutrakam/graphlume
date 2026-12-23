package config

import (
	"strings"
	"testing"
)

type wantUsage struct {
	name      string
	line      int
	mechanism string
	derived   bool
}

// usageCases is one fixture per read pattern: the file, its source, and every
// read expected from it, in order.
var usageCases = []struct {
	label, path, src string
	want             []wantUsage
}{
	// ---- Ruby
	{"ruby ENV index", "app/models/user.rb", `key = ENV['SECRET_KEY_BASE']` + "\n" + `k2 = ENV["OTHER"]`,
		[]wantUsage{{"SECRET_KEY_BASE", 1, "env", false}, {"OTHER", 2, "env", false}}},
	{"ruby ENV.fetch", "config/puma.rb", `port ENV.fetch("PORT") { 3000 }` + "\n" + `x = ENV.fetch('RAILS_ENV')`,
		[]wantUsage{{"PORT", 1, "env", false}, {"RAILS_ENV", 2, "env", false}}},
	{"rails secrets", "app/controllers/application_controller.rb",
		"\n    JWT.decode(token, Rails.application.secrets.secret_key_base)",
		[]wantUsage{{"secret_key_base", 2, "rails-secrets", true}}},
	{"rails credentials", "config/initializers/stripe.rb",
		"a = Rails.application.credentials.stripe_key\nb = Rails.application.credentials.dig(:aws, :access_key_id)\nc = Rails.application.credentials[:mail_key]",
		[]wantUsage{{"stripe_key", 1, "rails-credentials", true}, {"access_key_id", 2, "rails-credentials", true},
			{"mail_key", 3, "rails-credentials", true}}},

	// ---- PHP
	{"php env and config", "config/jwt.php", "<?php\nreturn [\n    'secret' => env('JWT_SECRET'),\n    'name' => config('app.name'),\n];",
		[]wantUsage{{"JWT_SECRET", 3, "env", false}, {"app.name", 4, "config", false}}},
	{"php getenv and superglobals", "public/index.php",
		"<?php\n$a = getenv('APP_DEBUG');\n$b = $_ENV['APP_SECRET'];\n$c = $_SERVER['APP_ENV'];\n$d = $_SERVER['REQUEST_URI'];\n$e = Config::get('mail.host');",
		[]wantUsage{{"APP_DEBUG", 2, "env", false}, {"APP_SECRET", 3, "env", false}, {"APP_ENV", 4, "env", false},
			{"mail.host", 6, "config", false}}},
	{"symfony attributes", "src/Mailer.php",
		"<?php\nclass Mailer {\n  public function __construct(\n    #[Autowire(env: 'MAILER_DSN')] private string $dsn,\n    #[Autowire(env: 'bool:APP_DEBUG')] private bool $debug,\n    #[Autowire('%app.notifications.email_sender%')] private string $sender,\n    #[Autowire(param: 'kernel.project_dir')] private string $dir,\n    #[Autowire('%env(resolve:DATABASE_URL)%')] private string $db,\n  ) {}\n  function f() { return $this->getParameter('app.locales'); }\n}",
		[]wantUsage{{"MAILER_DSN", 4, "env", false}, {"APP_DEBUG", 5, "env", false},
			{"app.notifications.email_sender", 6, "symfony-parameter", false},
			{"kernel.project_dir", 7, "symfony-parameter", false},
			{"DATABASE_URL", 8, "env", false}, {"app.locales", 10, "symfony-parameter", false}}},

	// ---- Elixir
	{"elixir System env", "lib/real_world/repo.ex",
		"def init(_, opts) do\n  {:ok, Keyword.put(opts, :url, System.get_env(\"DATABASE_URL\"))}\n  System.fetch_env!(\"PORT\")\n  System.fetch_env(\"HOST\")\nend",
		[]wantUsage{{"DATABASE_URL", 2, "env", false}, {"PORT", 3, "env", false}, {"HOST", 4, "env", false}}},
	{"elixir Application env", "config/runtime.exs",
		"a = Application.get_env(:real_world, :secret)\nb = Application.fetch_env!(:real_world, RealWorld.Repo)\n@c Application.compile_env(:real_world, :ttl)\n@d Application.compile_env!(:real_world, :pool)",
		[]wantUsage{{"secret", 1, "app-env", true}, {"RealWorld.Repo", 2, "app-env", true},
			{"ttl", 3, "app-env", true}, {"pool", 4, "app-env", true}}},

	// ---- C#
	{"csharp indexer", "src/Conduit/ServicesExtensions.cs",
		"var key = Convert.FromBase64String(configuration[\"Jwt:SigningKey\"] ?? \"\");\nvar p = builder.Configuration[\"ApiPrefix\"];\nvar q = _config[\"A:B:C\"];",
		[]wantUsage{{"Jwt:SigningKey", 1, "dotnet-config", false}, {"ApiPrefix", 2, "dotnet-config", false},
			{"A:B:C", 3, "dotnet-config", false}}},
	{"csharp accessors", "Todo.Api/Program.cs",
		"var cs = builder.Configuration.GetConnectionString(\"Todos\") ?? \"x\";\nvar n = cfg.GetValue<int>(\"Limits:Max\");\nservices.Configure<JwtOptions>(cfg.GetSection(\"Jwt\"));\nvar e = Environment.GetEnvironmentVariable(\"ASPNETCORE_ENVIRONMENT\");\ncfg.GetRequiredSection(\"Mail\").Bind(o);\nb.Bind(\"Smtp\", o);\nopts.BindConfiguration(\"Cache:Redis\");",
		[]wantUsage{{"ConnectionStrings:Todos", 1, "dotnet-config", false}, {"Limits:Max", 2, "dotnet-config", false},
			{"Jwt", 3, "dotnet-config", false}, {"ASPNETCORE_ENVIRONMENT", 4, "env", false},
			{"Mail", 5, "dotnet-config", false}, {"Smtp", 6, "dotnet-config", false},
			{"Cache:Redis", 7, "dotnet-config", false}}},

	// ---- Rust
	{"rust env::var", "src/main.rs",
		"let a = env::var(\"DATABASE_URL\")?;\nlet b = std::env::var(\"PORT\");\nlet c = env::var_os(\"HOME_DIR\");\nlet d = env!(\"CARGO_PKG_VERSION\");\nlet e = option_env!(\"BUILD_ID\");\nlet f = dotenvy::var(\"TOKEN_TTL\");",
		[]wantUsage{{"DATABASE_URL", 1, "env", false}, {"PORT", 2, "env", false}, {"HOME_DIR", 3, "env", false},
			{"CARGO_PKG_VERSION", 4, "env", false}, {"BUILD_ID", 5, "env", false}, {"TOKEN_TTL", 6, "env", false}}},
	{"rust clap env", "src/config.rs",
		"#[derive(clap::Parser)]\npub struct Config {\n    /// The connection URL.\n    #[clap(long, env)]\n    pub database_url: String,\n\n    #[clap(long, env)]\n    /// doc after the attribute\n    pub hmac_key: String,\n\n    #[arg(long, env = \"LISTEN_ADDR\")]\n    pub addr: String,\n\n    #[arg(long)]\n    pub verbose: bool,\n}",
		[]wantUsage{{"DATABASE_URL", 4, "env", true}, {"HMAC_KEY", 7, "env", true}, {"LISTEN_ADDR", 11, "env", false}}},
	{"rust constant key", "src/utils/token.rs",
		"const LOCAL: &str = \"LOCAL_VALUE\";\nfn k() -> String {\n    env::var(env_key::SECRET_KEY).expect(\"SECRET_KEY must be set\")\n}\nfn l() { env::var(LOCAL); }",
		[]wantUsage{{"SECRET_KEY", 3, "env", true}, {"LOCAL_VALUE", 5, "env", true}}},

	// ---- Kotlin / Spring
	{"ktor config", "src/main/kotlin/com/example/MVCApplication.kt",
		"fun Application.module() {\n    val url = environment.config.property(\"ktor.application.datasource.url\").getString()\n    val u = config.propertyOrNull(\"ktor.deployment.user\")\n    val e = System.getenv(\"JDBC_URL\")\n}",
		[]wantUsage{{"ktor.application.datasource.url", 2, "ktor-config", false},
			{"ktor.deployment.user", 3, "ktor-config", false}, {"JDBC_URL", 4, "env", false}}},
	{"kotlin spring value", "src/main/kotlin/App.kt",
		"class A(@Value(\"\\${payment.api.key}\") val k: String, @Value(\"\\${a.b:dflt}\") val d: String)",
		[]wantUsage{{"payment.api.key", 1, "spring-value", false}, {"a.b", 1, "spring-value", false}}},
	{"spring annotations", "src/main/java/C.java",
		"@ConfigurationProperties(prefix = \"app.mail\")\nclass M {}\n@ConfigurationProperties(\"app.cache\")\nclass N {}\n@ConditionalOnProperty(\"feature.x.enabled\")\nclass O { @Value(\"${server.port:8080}\") int p; }",
		[]wantUsage{{"app.mail", 1, "spring-configuration-properties", false},
			{"app.cache", 3, "spring-configuration-properties", false},
			{"feature.x.enabled", 5, "spring-property", false}, {"server.port", 6, "spring-value", false}}},

	// ---- Placeholders in configuration values
	{"spring placeholder in properties", "src/main/resources/application.properties",
		"# database=${commented}\ndatabase=h2\nspring.sql.init.schema-locations=classpath*:db/${database}/schema.sql\nself=${self}\nurl=${DB_URL:jdbc:h2:mem}",
		[]wantUsage{{"database", 3, "placeholder", false}, {"DB_URL", 5, "placeholder", false}}},
	{"placeholders in yaml", "config/packages/doctrine.yaml",
		"doctrine:\n    dbal:\n        url: '%env(resolve:DATABASE_URL)%'\n        dir: '%kernel.project_dir%/data'\n        locale: '%app.locale%'\n        port: ${SERVER_PORT:8080} # ${NOT_THIS}\n        image: repo/${TAG-latest}",
		[]wantUsage{{"DATABASE_URL", 3, "placeholder", false}, {"app.locale", 5, "placeholder", false},
			{"SERVER_PORT", 6, "placeholder", false}, {"TAG", 7, "placeholder", false}}},
	{"erb in yaml", "config/secrets.yml",
		"production:\n  secret_key_base: <%= ENV[\"SECRET_KEY_BASE\"] %>\n  other: <%= ENV.fetch(\"OTHER_KEY\") %>\n  plain: ENV[\"NOT_ERB\"]",
		[]wantUsage{{"SECRET_KEY_BASE", 2, "placeholder", false}, {"OTHER_KEY", 3, "placeholder", false}}},
	{"dotenv expansion", ".env.example", "BASE=http://x\nFULL=${BASE}/api",
		[]wantUsage{{"BASE", 2, "placeholder", false}}},

	// ---- Python
	{"django settings", "conduit/apps/authentication/backends.py",
		"from django.conf import settings\n\ndef f(token):\n    payload = jwt.decode(token, settings.SECRET_KEY)\n    x = getattr(settings, 'PAGE_SIZE', 10)\n    y = settings.configure()",
		[]wantUsage{{"SECRET_KEY", 4, "django-settings", false}, {"PAGE_SIZE", 5, "django-settings", false}}},
	{"flask config", "conduit/app.py",
		"from flask import Flask, current_app\n\ndef register(app):\n    origins = app.config.get('CORS_ORIGIN_WHITELIST', '*')\n    k = current_app.config[\"SECRET_KEY\"]\n    app.config.from_envvar('APP_SETTINGS')",
		[]wantUsage{{"CORS_ORIGIN_WHITELIST", 4, "flask-config", false}, {"SECRET_KEY", 5, "flask-config", false},
			{"APP_SETTINGS", 6, "env", false}}},
	{"python os imports", "a.py",
		"from os import environ, getenv\na = environ['A_KEY']\nb = environ.get(\"B_KEY\")\nc = getenv('C_KEY')\nd = os.environ.get('D_KEY')",
		[]wantUsage{{"A_KEY", 2, "env", false}, {"B_KEY", 3, "env", false}, {"C_KEY", 4, "env", false},
			{"D_KEY", 5, "env", false}}},
	{"django-environ", "conf/settings.py",
		"import environ\nenv = environ.Env()\nDEBUG = env.bool('DJANGO_DEBUG', False)\nDB = env('DATABASE_URL')\nS = env.str(\"SECRET\")",
		[]wantUsage{{"DJANGO_DEBUG", 3, "env", false}, {"DATABASE_URL", 4, "env", false}, {"SECRET", 5, "env", false}}},
	{"python-decouple", "conf/base.py", "from decouple import config\nKEY = config('SECRET_KEY')",
		[]wantUsage{{"SECRET_KEY", 2, "env", false}}},
	{"pydantic settings", "app/config.py",
		"from pydantic_settings import BaseSettings, SettingsConfigDict\n\nclass Settings(BaseSettings):\n    database_url: str\n    debug: bool = False\n    token: str = Field(..., env=\"AUTH_TOKEN\")\n    model_config = SettingsConfigDict(env_prefix=\"APP_\")\n\n    def helper(self):\n        x: int = 1\n\nclass Other:\n    not_a_setting: str\n\nclass Legacy(BaseSettings):\n    redis_host: str\n    class Config:\n        env_prefix = \"CACHE_\"",
		[]wantUsage{{"APP_DATABASE_URL", 4, "pydantic-settings", true}, {"APP_DEBUG", 5, "pydantic-settings", true},
			{"AUTH_TOKEN", 6, "pydantic-settings", false}, {"CACHE_REDIS_HOST", 16, "pydantic-settings", true}}},

	// ---- JavaScript / TypeScript
	{"js env variants", "src/a.ts",
		"const a = import.meta.env.VITE_API_URL;\nconst m = import.meta.env.MODE;\nconst b = Deno.env.get(\"DENO_KEY\");\nconst c = Bun.env.BUN_KEY;\nconst { A_ONE, B_TWO: two, ...rest } = process.env;\nconst {\n  C_THREE,\n  D_FOUR = 'x',\n} = process.env;",
		[]wantUsage{{"VITE_API_URL", 1, "env", false}, {"DENO_KEY", 3, "env", false}, {"BUN_KEY", 4, "env", false},
			{"A_ONE", 5, "env", false}, {"B_TWO", 5, "env", false}, {"D_FOUR", 8, "env", false},
			{"C_THREE", 7, "env", false}}},
	{"vue script env", "src/App.vue", "<script>\nconst u = import.meta.env.VITE_BASE\nconst k = process.env.VUE_APP_KEY\n</script>",
		[]wantUsage{{"VITE_BASE", 2, "env", false}, {"VUE_APP_KEY", 3, "env", false}}},
	{"fastify config", "plugins/authorization.js",
		"async function authorization (fastify, opts) {\n  const { httpErrors, config } = fastify\n  fastify.register(cookie, {\n    secret: config.COOKIE_SECRET\n  })\n  const x = fastify.config.GITHUB_APP_ID\n}",
		[]wantUsage{{"COOKIE_SECRET", 4, "fastify-env", true}, {"GITHUB_APP_ID", 6, "fastify-env", true}}},
	{"nest config service", "src/app.service.ts",
		"const a = this.configService.get<string>('database.host');\nconst b = config.get<number>('port');\nconst c = configService.getOrThrow('JWT_SECRET');",
		[]wantUsage{{"database.host", 1, "config", false}, {"port", 2, "config", false}, {"JWT_SECRET", 3, "config", false}}},
	{"t3 env schema", "env.mjs",
		"import { createEnv } from \"@t3-oss/env-nextjs\"\nexport const env = createEnv({\n  server: {\n    STRIPE_WEBHOOK_SECRET: z.string().min(1),\n  },\n  runtimeEnv: {\n    STRIPE_WEBHOOK_SECRET: process.env.STRIPE_WEBHOOK_SECRET,\n  },\n})",
		[]wantUsage{{"STRIPE_WEBHOOK_SECRET", 4, "env-schema", true}, {"STRIPE_WEBHOOK_SECRET", 7, "env", false}}},
	{"zod env schema", "src/env.ts",
		"const schema = z.object({\n  KAFKA_TOPIC: z.string(),\n  lower: z.string(),\n})\nexport const env = schema.parse(process.env)",
		[]wantUsage{{"KAFKA_TOPIC", 2, "env-schema", true}}},
	{"env module read", "app/api/webhooks/stripe/route.ts",
		"import { env } from \"@/env.mjs\"\nexport async function POST(req: Request) {\n  const s = env.STRIPE_WEBHOOK_SECRET\n  const t = other.env.NOT_THIS\n}",
		[]wantUsage{{"STRIPE_WEBHOOK_SECRET", 3, "env-module", true}}},
	{"prisma env", "prisma/schema.prisma", "datasource db {\n  provider = \"postgresql\"\n  url      = env(\"DATABASE_URL\")\n  // url = env(\"OLD_URL\")\n}",
		[]wantUsage{{"DATABASE_URL", 3, "env", false}}},

	// ---- Go
	// A flag.T("name") call declares the key (CodeDeclarations); the read is
	// where the value is used: *addr, a use of the BoolVar target.
	{"go flags", "cmd/main.go",
		"var addr = flag.String(\"listen-addr\", \":8080\", \"\")\nfunc init() {\n\tflag.StringVar(&dsn, \"dsn\", \"\", \"\")\n\tflag.BoolVar(&v, \"verbose\", false, \"\")\n\tn := flag.Int(\"workers\", 4, \"\")\n\tp := pflag.StringP(\"port\", \"p\", \"\", \"\")\n\td := flag.Duration(\"timeout\", 0, \"\")\n\tviper.BindEnv(\"db.host\")\n}\nfunc main() {\n\tflag.Parse()\n\tif *n > 0 && v {\n\t\tserve(*addr, dsn) // not *p\n\t}\n}",
		[]wantUsage{{"db.host", 8, "viper", false}, {"listen-addr", 13, "flag", false}, {"dsn", 13, "flag", false},
			{"verbose", 12, "flag", false}, {"workers", 12, "flag", false}}},
	{"go env tags", "internal/config/config.go",
		"type Config struct {\n\tPort string `env:\"PORT,required\"`\n\tDSN  string `envconfig:\"DATABASE_DSN\" json:\"dsn\"`\n\tName string `mapstructure:\"name\"`\n}",
		[]wantUsage{{"PORT", 2, "env-tag", false}, {"DATABASE_DSN", 3, "env-tag", false}}},

	// ---- Wrappers, one hop in the same file
	{"go wrapper", "src/checkout/main.go",
		"func main() {\n\tmustMapEnv(&svc.productCatalogSvcAddr, \"PRODUCT_CATALOG_SERVICE_ADDR\")\n\tmustMapEnv(&svc.cartSvcAddr,\n\t\t\"CART_SERVICE_ADDR\")\n\tmustMapEnv(&x, name)\n}\n\nfunc mustMapEnv(target *string, envKey string) {\n\tv := os.Getenv(envKey)\n\tif v == \"\" {\n\t\tpanic(fmt.Sprintf(\"environment variable %q not set\", envKey))\n\t}\n\t*target = v\n}",
		[]wantUsage{{"PRODUCT_CATALOG_SERVICE_ADDR", 2, "env-wrapper", true}, {"CART_SERVICE_ADDR", 3, "env-wrapper", true}}},
	{"python wrapper", "app/settings_util.py",
		"import os\n\ndef must_env(name, default=None):\n    return os.environ.get(name, default)\n\nclass C:\n    def req(self, key):\n        return os.environ[key]\n\nTOPIC = must_env(\"KAFKA_TOPIC\")\nU = c.req('DB_USER')",
		[]wantUsage{{"KAFKA_TOPIC", 10, "env-wrapper", true}, {"DB_USER", 11, "env-wrapper", true}}},
	{"js wrapper", "src/env.ts",
		"function required(name: string): string {\n  const v = process.env[name]\n  if (!v) throw new Error(name)\n  return v\n}\nconst opt = (fallback: string, key: string) => process.env[key] ?? fallback\nexport const url = required('DATABASE_URL')\nexport const mode = opt('dev', \"APP_MODE\")",
		[]wantUsage{{"DATABASE_URL", 7, "env-wrapper", true}, {"APP_MODE", 8, "env-wrapper", true}}},
	{"csharp wrapper", "src/Program.cs",
		"static class Env {\n    private static string Must(string key, string fallback = \"\")\n    {\n        return Environment.GetEnvironmentVariable(key) ?? fallback;\n    }\n    public static string Topic = Must(\"KAFKA_TOPIC\");\n}",
		[]wantUsage{{"KAFKA_TOPIC", 6, "env-wrapper", true}}},
	{"ruby wrapper", "lib/env.rb", "def env!(name)\n  ENV.fetch(name)\nend\nA = env!(\"A_URL\")\nB = other(\"B_URL\")",
		[]wantUsage{{"A_URL", 4, "env-wrapper", true}}},
	{"java wrapper", "src/main/java/E.java",
		"class E {\n  private static String must(String key) {\n    return System.getenv(key);\n  }\n  static final String A = must(\"AD_PORT\");\n}",
		[]wantUsage{{"AD_PORT", 5, "env-wrapper", true}}},
	{"kotlin wrapper", "src/main/kotlin/E.kt",
		"fun must(key: String): String = System.getenv(key) ?: error(key)\nval a = must(\"FRAUD_TOPIC\")",
		[]wantUsage{{"FRAUD_TOPIC", 2, "env-wrapper", true}}},
}

func TestUsagePatternsPerLanguage(t *testing.T) {
	for _, c := range usageCases {
		t.Run(c.label, func(t *testing.T) {
			got := Usages(c.path, []byte(c.src))
			if len(got) != len(c.want) {
				t.Fatalf("got %d usages, want %d:\n got %+v\nwant %+v", len(got), len(c.want), got, c.want)
			}
			for i, w := range c.want {
				g := got[i]
				if g.Name != w.name || g.Line != w.line || g.Mechanism != w.mechanism || g.Derived != w.derived {
					t.Errorf("usage %d: got %+v, want %+v", i, g, w)
				}
			}
		})
	}
}

// TestUsagePatternsStayInTheirLanguage: a spelling that reads configuration
// in one language is an ordinary call in another, and a read in a comment is
// not a read.
func TestUsagePatternsStayInTheirLanguage(t *testing.T) {
	cases := []struct{ label, path, src string }{
		{"php env() in python", "a.py", "x = env('JWT_SECRET')\ny = config('app.name')"},
		{"php env() in javascript", "a.js", "const x = env('JWT_SECRET')"},
		{"ruby ENV in python", "a.py", `x = ENV["K"]`},
		{"csharp indexer in go", "a.go", `x := configuration["Jwt:SigningKey"]`},
		{"rust env in go", "a.go", `x := env::var("K")`},
		{"elixir in ruby", "a.rb", `System.get_env("K")`},
		{"go getenv in python", "a.py", `os.Getenv("K")`},
		{"process.env in go", "a.go", "x := process.env.K"},
		{"django settings without the import", "a.py", "x = settings.SECRET_KEY"},
		{"flask config without flask", "a.py", "x = self.config['K']"},
		{"fastify config without fastify", "a.js", "const x = config.COOKIE_SECRET"},
		{"env.K without the env module", "a.ts", "const x = env.STRIPE_KEY"},
		{"zod object not parsed from env", "a.ts", "const s = z.object({\n  NAME: z.string(),\n})"},
		{"ruby comment", "a.rb", `# ENV["K"]`},
		{"php comment", "a.php", "<?php\n// env('K')\n# getenv('K2')"},
		{"elixir comment", "a.ex", `# System.get_env("K")`},
		{"csharp comment", "a.cs", `// Configuration["A:B"]`},
		{"rust comment", "a.rs", "// env::var(\"K\")\n// #[clap(long, env)]"},
		{"yaml comment", "a.yml", "# url: ${K}"},
		{"placeholder syntax in json", "data.json", `{"a": "${K}"}`},
		{"ci shell variables", ".github/workflows/ci.yml", "run: echo ${GITHUB_REF}"},
		{"github expression", "deploy/values.yaml", "a: ${{ secrets.TOKEN }}"},
		{"request variables", "a.php", "<?php $m = $_SERVER['REQUEST_METHOD']; $h = $_SERVER['HTTP_HOST'];"},
		{"wrapper called with a variable", "a.go", "func get(k string) string { return os.Getenv(k) }\nvar x = get(name)"},
		{"not a wrapper: key is not a parameter", "a.go", "func get(a string) string {\n\tk := a + \"_X\"\n\treturn os.Getenv(k)\n}\nvar x = get(\"A\")"},
		{"plain class is not pydantic settings", "a.py", "class A:\n    name: str"},
	}
	for _, c := range cases {
		if got := Usages(c.path, []byte(c.src)); len(got) != 0 {
			t.Errorf("%s: %s reported %+v", c.label, c.path, got)
		}
	}
}

// TestPlaceholderScanReturnsOnlyTheName: the one place this package matches
// text after a delimiter must hand back the placeholder's name and no other
// byte of the value.
func TestPlaceholderScanReturnsOnlyTheName(t *testing.T) {
	src := "spring.datasource.url=jdbc:postgresql://admin:hunter2-super-secret@db/${DB_NAME}?sslkey=sk_live_51H8xQpKj3nMvB2wZ\n" +
		"token=${AKIAIOSFODNN7EXAMPLE}\n" +
		"weird=${hunter2 secret}\n"
	got := Usages("application.properties", []byte(src))
	if len(got) != 1 || got[0].Name != "DB_NAME" || got[0].Mechanism != "placeholder" {
		t.Fatalf("got %+v, want the one read of DB_NAME", got)
	}
	for _, u := range got {
		for _, secret := range []string{"hunter2", "sk_live", "admin", "AKIA", "postgresql"} {
			if strings.Contains(u.Name, secret) {
				t.Errorf("a configuration value reached a usage: %q", u.Name)
			}
		}
	}
}

func TestUsageKeyWithColonIsDotNetOnly(t *testing.T) {
	if !PlausibleUsageKey("Jwt:SigningKey") || PlausibleUsageKey(":x") || PlausibleUsageKey("a b") {
		t.Error("PlausibleUsageKey: want Jwt:SigningKey accepted, ':x' and 'a b' refused")
	}
	if got := Usages("a.py", []byte(`x = os.environ["A:B"]`)); len(got) != 0 {
		t.Errorf("a key with ':' outside .NET was reported: %+v", got)
	}
}

func TestCodeDeclarationsReadsSettingNames(t *testing.T) {
	src := "import os\nSECRET_KEY = 'hunter2-super-secret'\nDEBUG = True\nlower = 1\nclass Config(object):\n    CORS_ORIGIN_WHITELIST = [\n        'http://x',\n    ]\n    TYPED: int = 3\nif DEBUG == True:\n    pass\n"
	got := CodeDeclarations("conduit/settings.py", []byte(src))
	want := []Key{{"SECRET_KEY", 2, true}, {"DEBUG", 3, false}, {"CORS_ORIGIN_WHITELIST", 6, false}, {"TYPED", 9, false}}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("key %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
	for _, k := range got {
		if strings.Contains(k.Name, "hunter2") {
			t.Errorf("a value reached a key name: %q", k.Name)
		}
	}
	if k := CodeDeclarations("conduit/views.py", []byte(src)); k != nil {
		t.Errorf("a module that is not a settings module declared keys: %+v", k)
	}
	if !DeclaredInCode("django-settings") || !DeclaredInCode("flag") || DeclaredInCode("env") {
		t.Error("DeclaredInCode: want django-settings and flag declared in code, env not")
	}
}

// TestUsagesAreLinearOnLongLines guards the scan against the quadratic shapes
// this package has met before: one very long line of near-matches.
func TestUsagesAreLinearOnLongLines(t *testing.T) {
	long := strings.Repeat(`get("A", os.Getenv(k), ${x `, 40000)
	for _, path := range []string{"a.go", "a.py", "a.ts", "a.cs", "a.rb", "a.rs", "a.php", "a.ex", "a.kt", "a.yml"} {
		_ = Usages(path, []byte("func get(k string) string { return os.Getenv(k) }\n"+long))
	}
}

// A Go flag is declared where flag.Bool("routes", ...) defines it, and read
// where its value is used (`if *routes {`), not on the defining line (chi's
// _examples/rest cited the declaration as the read and the key as declared
// nowhere).
func TestGoFlagDeclaredAtDefinitionReadAtUse(t *testing.T) {
	src := "package main\n\nvar routes = flag.Bool(\"routes\", false, \"Generate router documentation\")\n\n// flag.Bool(\"commented\", false, \"\")\nfunc main() {\n\tflag.Parse()\n\tr := chi.NewRouter()\n\tif *routes {\n\t\tfmt.Println(r)\n\t}\n}\n"
	got := CodeDeclarations("_examples/rest/main.go", []byte(src))
	if len(got) != 1 || got[0] != (Key{Name: "routes", Line: 3}) {
		t.Errorf("declarations = %+v, want routes at line 3 only", got)
	}
	uses := Usages("_examples/rest/main.go", []byte(src))
	if len(uses) != 1 || uses[0].Name != "routes" || uses[0].Line != 9 || uses[0].Mechanism != "flag" {
		t.Errorf("reads = %+v, want routes read at line 9 only", uses)
	}
	// A flag whose value nothing uses is declared and read nowhere.
	unused := "package main\n\nvar routes = flag.Bool(\"routes\", false, \"\")\n\nfunc main() { flag.Parse() }\n"
	if uses := Usages("main.go", []byte(unused)); len(uses) != 0 {
		t.Errorf("an unused flag was reported read: %+v", uses)
	}
	if k := CodeDeclarations("main.py", []byte(src)); k != nil {
		t.Errorf("a Python file declared Go flags: %+v", k)
	}
}

// `app.config['K'] = v` sets K: a declaration where it is written, and no read
// (celery's app.py had the assignment listed as a reader and the key as
// declared nowhere). A comparison is still a read.
func TestFlaskConfigAssignmentDeclaresTheKey(t *testing.T) {
	src := "from flask import Flask\nfrom celery import Celery\napp = Flask(__name__)\napp.config['CELERY_BROKER_URL'] = 'redis://localhost:6379/0'\ncelery = Celery(app.name, broker=app.config['CELERY_BROKER_URL'])\nif app.config[\"MODE\"] == 'x':\n    pass\n"
	got := CodeDeclarations("app.py", []byte(src))
	if len(got) != 1 || got[0] != (Key{Name: "CELERY_BROKER_URL", Line: 4}) {
		t.Errorf("declarations = %+v, want CELERY_BROKER_URL at line 4 only", got)
	}
	var reads []string
	for _, u := range Usages("app.py", []byte(src)) {
		reads = append(reads, u.Name+":"+itoa(u.Line))
	}
	if strings.Join(reads, ",") != "CELERY_BROKER_URL:5,MODE:6" {
		t.Errorf("reads = %v, want CELERY_BROKER_URL:5 and MODE:6", reads)
	}
	// Without Flask, `.config['K'] = v` is some other object's.
	if k := CodeDeclarations("tool.py", []byte("cfg.config['K_ONE'] = 1\n")); k != nil {
		t.Errorf("a non-Flask module declared keys: %+v", k)
	}
}
