package pipeline

import "testing"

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
