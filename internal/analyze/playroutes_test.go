package analyze

import "testing"

// TestPlayRoutesFileIsRead: conf/routes has no extension and no grammar, so
// the pipeline reads it only if Wants says so, and File then reports its
// routes as endpoints.
func TestPlayRoutesFileIsRead(t *testing.T) {
	for path, want := range map[string]bool{
		"conf/routes":                 true,
		"modules/api/conf/api.routes": true,
		"docs/routes":                 false,
		"conf/application.conf.bak":   false,
	} {
		if got := Wants(path); got != want {
			t.Errorf("Wants(%q) = %v, want %v", path, got, want)
		}
	}
	res := File("conf/routes", []byte("GET     /health     controllers.Health.check()\n"), nil)
	for _, s := range res.Symbols {
		if s.FQN == "conf/routes#GET /health" {
			return
		}
	}
	t.Errorf("no endpoint for GET /health in %+v", res.Symbols)
}
