package api

import (
	"fmt"
	"strings"
	"testing"
)

func mountRows(ms []PHPRouteMount) string {
	var out []string
	for _, m := range ms {
		out = append(out, fmt.Sprintf("%s dir=%v prefix=%s line=%d", m.Target, m.Dir, m.Prefix, m.Line))
	}
	return strings.Join(out, "\n")
}

func TestLaravelProviderMountsARoutesFile(t *testing.T) {
	src := `<?php
class RouteServiceProvider extends ServiceProvider
{
    protected function mapWebRoutes()
    {
        Route::middleware('web')
             ->namespace($this->namespace)
             ->group(base_path('routes/web.php'));
    }

    protected function mapApiRoutes()
    {
        Route::prefix('api')
             ->middleware('api')
             ->namespace($this->namespace)
             ->group(base_path('routes/api.php'));
    }

    protected function mapAdmin()
    {
        Route::prefix($this->adminPrefix)->group(base_path('routes/admin.php'));
    }
}
`
	got := mountRows(PHPRouteMounts("backend/app/Providers/RouteServiceProvider.php", []byte(src)))
	want := "backend/routes/web.php dir=false prefix= line=6\nbackend/routes/api.php dir=false prefix=/api line=13"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestLaravelBootstrapWithRouting(t *testing.T) {
	src := `<?php
return Application::configure(basePath: dirname(__DIR__))
    ->withRouting(
        web: __DIR__.'/../routes/web.php',
        api: __DIR__.'/../routes/api.php',
        apiPrefix: 'v1',
    )->create();
`
	if got := mountRows(PHPRouteMounts("bootstrap/app.php", []byte(src))); got != "routes/api.php dir=false prefix=v1 line=2" {
		t.Errorf("got %q", got)
	}
	plain := strings.Replace(src, "        apiPrefix: 'v1',\n", "", 1)
	if got := mountRows(PHPRouteMounts("bootstrap/app.php", []byte(plain))); got != "routes/api.php dir=false prefix=api line=2" {
		t.Errorf("default prefix: got %q", got)
	}
}

func TestSymfonyRoutesYAMLPrefixesAControllerDirectory(t *testing.T) {
	src := `homepage:
    path: /{_locale}
    template: default/homepage.html.twig

controllers:
    resource: routing.controllers
    prefix: /{_locale}

admin:
    resource: ../src/Admin/Controller/
    type: attribute
    prefix: /backoffice

localized:
    resource: ../src/Shop/
    type: attribute
    prefix:
        en: /shop
        fr: /boutique
`
	got := mountRows(PHPRouteMounts("config/routes.yaml", []byte(src)))
	want := "src/Controller dir=true prefix=/{_locale} line=6\nsrc/Admin/Controller dir=true prefix=/backoffice line=10"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if !IsPHPMountFile("config/routes.yaml") || !IsPHPMountFile("config/routes/admin.yaml") || IsPHPMountFile("config/services.yaml") || !IsPHPMountFile("routes/api.php") {
		t.Error("IsPHPMountFile")
	}
}
