package api

import (
	"fmt"
	"strings"
	"testing"
)

// routeFacts renders each route as "line METHOD path framework confidence
// handler", so a test pins the label and the confidence along with the path.
func routeFacts(routes []Route) []string {
	var out []string
	for _, r := range routes {
		m := r.Method
		if m == "" {
			m = "ANY"
		}
		out = append(out, strings.TrimSpace(fmt.Sprintf("%d %s %s %s %s %s", r.Line, m, r.Path, r.Framework, r.Confidence, r.Handler)))
	}
	return out
}

func wantFacts(t *testing.T, routes []Route, want ...string) {
	t.Helper()
	got := routeFacts(routes)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("routes:\n got:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

const sinatraClassicSrc = `require 'sinatra'
require 'sinatra/namespace'

get '/health' do
  'ok'
end

post "/orders" do
  if params[:id]
    halt 400
  end
  'created'
end

namespace '/api/v1' do
  get '/users/:id' do
    "user"
  end
  delete('/users/:id') { 'gone' }
end

def helper
  get '/not-a-route'
end
`

func TestSinatraRoutes(t *testing.T) {
	wantFacts(t, Extract("app.rb", []byte(sinatraClassicSrc)),
		"4 GET /health sinatra high GET /health block",
		"8 POST /orders sinatra high POST /orders block",
		"16 GET /api/v1/users/:id sinatra high GET /api/v1/users/:id block",
		"19 DELETE /api/v1/users/:id sinatra high DELETE /api/v1/users/:id block",
	)
	modular := `require 'sinatra/base'

class Api < Sinatra::Base
  get '/ping' do
    'pong'
  end
end
`
	wantFacts(t, Extract("lib/api.rb", []byte(modular)), "4 GET /ping sinatra medium GET /ping block")
	// The same text with no Sinatra require is somebody's DSL, not a route table.
	plain := strings.Replace(strings.Replace(sinatraClassicSrc, "require 'sinatra'\n", "require 'json'\n", 1),
		"require 'sinatra/namespace'\n", "require 'set'\n", 1)
	wantFacts(t, Extract("app.rb", []byte(plain)))
}
