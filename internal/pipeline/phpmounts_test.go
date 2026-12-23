package pipeline

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// Laravel's provider loads routes/api.php under /api, and Symfony's
// config/routes.yaml imports the controllers under /{_locale}: the indexed
// routes carry the URL the application serves.
func TestPHPRoutesTakeTheirLoadersPrefix(t *testing.T) {
	got := goSignatures(t, map[string]string{
		"app/Providers/RouteServiceProvider.php": `<?php
class RouteServiceProvider extends ServiceProvider
{
    protected function mapApiRoutes()
    {
        Route::prefix('api')
             ->middleware('api')
             ->group(base_path('routes/api.php'));
    }
}
`,
		"routes/api.php": `<?php
Route::get('tags', 'TagController@index');
`,
		"routes/web.php": `<?php
Route::get('home', 'HomeController@index');
`,
		"shop/config/routes.yaml": "controllers:\n    resource: routing.controllers\n    prefix: /{_locale}\n",
		"shop/src/Controller/SecurityController.php": `<?php
namespace App\Controller;

use Symfony\Component\Routing\Attribute\Route;

class SecurityController
{
    #[Route('/login', name: 'security_login')]
    public function login() {}
}
`,
	})
	hasAll(t, got, "GET /api/tags", "GET /home", "ANY /{_locale}/login")
	for _, g := range got {
		if g == "GET /tags" || g == "ANY /login" {
			t.Errorf("route kept its unprefixed name: %v", got)
		}
	}
}

// routes/api.php is medium while nothing names it, and high once a provider
// or bootstrap/app.php mounts it by its path.
func TestLaravelAPIRoutesHighWhenMountedByName(t *testing.T) {
	conf := func(files map[string]string) model.Confidence {
		t.Helper()
		root := t.TempDir()
		writeTree(t, root, files)
		reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
		eps, err := reg.PHPEndpoints(context.Background(), runID)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range eps {
			if strings.HasSuffix(e.Name, "/tags") {
				return e.Confidence
			}
		}
		t.Fatalf("no tags route: %+v", eps)
		return ""
	}
	api := "<?php\nRoute::get('tags', 'TagController@index');\n"
	if c := conf(map[string]string{"routes/api.php": api}); c != model.ConfidenceMedium {
		t.Errorf("unmounted api.php = %s, want medium", c)
	}
	if c := conf(map[string]string{"routes/api.php": api,
		"bootstrap/app.php": "<?php\nreturn Application::configure(basePath: dirname(__DIR__))\n    ->withRouting(\n        api: __DIR__.'/../routes/api.php',\n    )->create();\n",
	}); c != model.ConfidenceHigh {
		t.Errorf("api.php mounted by bootstrap/app.php = %s, want high", c)
	}
}
