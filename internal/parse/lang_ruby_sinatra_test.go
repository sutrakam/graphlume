package parse

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

// A Sinatra route block is the route's handler: it gets a function symbol
// named by the route, spanning the call, and a bare helper name inside it is a
// call. A block-less verb call (a Rack::Test request in a spec) and a verb
// call inside a method are not routes.
func TestSinatraRouteBlockIsAFunction(t *testing.T) {
	res := parse(t, "app.rb", `require 'sinatra'
require 'sinatra/namespace'

helpers do
  def get_authors; end
end

get '/activity' do
  @authors = get_authors
  slim :activity
end

namespace '/api' do
  post "/items/:id" do |id|
    id
  end
end

get "/dyn/#{x}" do
  hidden_helper
end

def not_a_route
  get '/inside' do
  end
end
`)
	var syms []string
	for _, s := range res.Symbols {
		if strings.HasSuffix(s.Name, SinatraHandlerSuffix) {
			syms = append(syms, fmt.Sprintf("%s %d-%d", s.Name, s.Range.Start.Line, s.Range.End.Line))
		}
	}
	sort.Strings(syms)
	wantList(t, "route block symbols", syms, []string{
		"GET /activity block 8-11",
		"POST /api/items/:id block 14-16",
	})
	var bare []string
	for _, r := range res.References {
		if r.ReceiverKind == "bare" && (r.Name == "get_authors" || r.Name == "slim" || r.Name == "id" || r.Name == "hidden_helper") {
			bare = append(bare, fmt.Sprintf("%s@%d", r.Name, r.Range.Start.Line))
		}
	}
	sort.Strings(bare)
	// `id` is the block's parameter, not a call; the interpolated route is
	// not read, so its body's bare name is not claimed by a route block.
	wantList(t, "bare calls", bare, []string{"get_authors@9", "slim@10"})
}

// The same text in a file that does not name Sinatra declares nothing.
func TestSinatraRouteBlockNeedsSinatra(t *testing.T) {
	res := parse(t, "app.rb", "get '/activity' do\n  x\nend\n")
	for _, s := range res.Symbols {
		if strings.HasSuffix(s.Name, SinatraHandlerSuffix) {
			t.Errorf("unexpected symbol %s", s.Name)
		}
	}
}
