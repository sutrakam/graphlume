package api

import (
	"strings"
	"testing"
)

const grapeSrc = `module Shop
  class API < Grape::API
    prefix :api
    version 'v1', using: :path
    format :json

    resource :orders do
      desc 'List orders'
      get do
        Order.all
      end

      route_param :id do
        get do
          Order.find(params[:id])
        end
        delete do
          Order.find(params[:id]).destroy
        end
      end

      params do
        requires :sku, type: String
      end
      post do
        Order.create!(declared(params))
      end
    end

    namespace 'status' do
      get 'ping' do
        'pong'
      end
    end
  end
end
`

func TestGrapeRoutes(t *testing.T) {
	wantFacts(t, Extract("app/api/shop/api.rb", []byte(grapeSrc)),
		"9 GET /api/v1/orders grape medium",
		"14 GET /api/v1/orders/:id grape medium",
		"17 DELETE /api/v1/orders/:id grape medium",
		"25 POST /api/v1/orders grape medium",
		"31 GET /api/v1/status/ping grape medium",
	)
	plain := strings.Replace(grapeSrc, "< Grape::API", "< Base", 1)
	wantFacts(t, Extract("app/api/shop/api.rb", []byte(plain)))
}
