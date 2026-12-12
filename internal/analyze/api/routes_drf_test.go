package api

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func TestDRFRouterRoutes(t *testing.T) {
	src := `from rest_framework import routers, viewsets
from rest_framework.decorators import action

class UserViewSet(viewsets.ModelViewSet):
    queryset = User.objects.all()

    @action(detail=True, methods=["post"], url_path="reset-password")
    def reset(self, request, pk=None):
        pass

    @action(detail=False)
    def recent(self, request):
        pass

class AuditViewSet(viewsets.ReadOnlyModelViewSet):
    pass

class PingViewSet(viewsets.ViewSet):
    def list(self, request):
        pass

router = routers.DefaultRouter()
router.register(r"users", UserViewSet, basename="user")
router.register("audit", AuditViewSet)
router.register("ping", PingViewSet)
router.register("ghost", ElsewhereViewSet)

urlpatterns = [
    path("api/", include(router.urls)),
]
`
	routes := Extract("shop/urls.py", []byte(src))
	for _, w := range []struct{ sig, handler string }{
		{"GET /api/users/", "UserViewSet.list"},
		{"POST /api/users/", "UserViewSet.create"},
		{"GET /api/users/{pk}/", "UserViewSet.retrieve"},
		{"PUT /api/users/{pk}/", "UserViewSet.update"},
		{"PATCH /api/users/{pk}/", "UserViewSet.partial_update"},
		{"DELETE /api/users/{pk}/", "UserViewSet.destroy"},
		{"POST /api/users/{pk}/reset-password/", "UserViewSet.reset"},
		{"GET /api/users/recent/", "UserViewSet.recent"},
		{"GET /api/audit/", "AuditViewSet.list"},
		{"GET /api/audit/{pk}/", "AuditViewSet.retrieve"},
		{"GET /api/ping/", "PingViewSet.list"},
	} {
		assertRoute(t, routes, w.sig, w.handler)
	}
	for _, r := range routes {
		switch r.Signature() {
		case "POST /api/audit/", "DELETE /api/audit/{pk}/", "POST /api/ping/", "GET /api/ping/{pk}/":
			t.Errorf("route %s should not exist", r.Signature())
		}
	}
	// A viewset declared elsewhere: list and detail are what any viewset
	// offers, reported at low confidence.
	assertRoute(t, routes, "GET /api/ghost/", "ElsewhereViewSet.list")
	for _, r := range routes {
		if r.Signature() == "GET /api/ghost/" && r.Confidence != model.ConfidenceLow {
			t.Errorf("unresolved viewset confidence = %v, want low", r.Confidence)
		}
	}
}
