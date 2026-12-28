package pipeline

import "testing"

// The route mount pass is skipped for an edit only when neither side of the
// file declares, creates or mounts a route.
func TestRouteDeclarationPatterns(t *testing.T) {
	for _, c := range []struct {
		src  string
		py   bool
		want bool
	}{
		{"@router.get('/x')\ndef f(): ...", true, true},
		{"@app.route('/x')\ndef f(): ...", true, true},
		{"app.include_router(users.router, prefix='/u')", true, true},
		{"bp = Blueprint('b', __name__)", true, true},
		{"def total(d):\n    return d.get('x', 0)\n", true, false},
		{"class SessionService:\n    def load(self): return self.cache.get(k)\n", true, false},
		{"app.get('/health', h)", false, true},
		{"router.use('/api', sub)", false, true},
		{"const r = express.Router()", false, true},
		{"app.use(BASE, users)", false, true},
		{"fastify.register(users, { prefix })", false, true},
		{"export const API = '/api/v1';", false, true},
		{"const v = map.get(key); obj.post = 1", false, false},
	} {
		re := routeDeclJS
		if c.py {
			re = routeDeclPy
		}
		if got := re.MatchString(c.src); got != c.want {
			t.Errorf("%q: route-bearing = %v, want %v", c.src, got, c.want)
		}
	}
}
