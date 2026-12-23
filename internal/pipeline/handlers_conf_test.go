package pipeline

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// A route whose controller only a naming rule gives (a Rails singular
// resource is served by the plural controller) binds its handler at the
// route's medium confidence, not at high; a route that writes its controller
// out binds at high. The Sinatra route block binds to its own symbol.
func TestHandlerBindsNoSurerThanItsRoute(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"config/routes.rb": `Rails.application.routes.draw do
  scope :api do
    resources :articles, param: :slug, only: [:show] do
      resource :favorite, only: [:create]
    end
  end
end
`,
		"app/controllers/articles_controller.rb":  "class ArticlesController < ApplicationController\n  def show\n  end\nend\n",
		"app/controllers/favorites_controller.rb": "class FavoritesController < ApplicationController\n  def create\n  end\nend\n",
		"app.rb": `require 'sinatra'

helpers do
  def get_authors
    []
  end
end

get '/activity' do
  @authors = get_authors
end
`,
	})
	ctx := context.Background()
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	edges, err := reg.Edges(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	eps, err := reg.EndpointReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]model.Confidence{}
	for _, e := range edges {
		if e.Kind != model.EdgeExposes {
			continue
		}
		for _, ep := range eps {
			if ep.SymbolID == e.SrcID {
				got[ep.Signature] = e.Confidence
			}
		}
	}
	want := map[string]model.Confidence{
		"GET /api/articles/:slug":                   model.ConfidenceHigh,
		"POST /api/articles/:article_slug/favorite": model.ConfidenceMedium,
		"GET /activity":                             model.ConfidenceHigh,
	}
	for sig, c := range want {
		if got[sig] != c {
			t.Errorf("%s bound at %q, want %q (all: %v)", sig, got[sig], c, got)
		}
	}
	callers := exposesByEndpoint(t, reg, runID)
	if callers["GET /activity"] != "app.rb:GET /activity block" {
		t.Errorf("sinatra handler = %q", callers["GET /activity"])
	}
}
