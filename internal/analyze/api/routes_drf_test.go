package api

import (
	"strings"
	"testing"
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
	// A viewset declared in another file is left to the whole-run pass:
	// reporting the six standard actions would invent the ones it lacks.
	for _, r := range routes {
		if strings.Contains(r.Path, "ghost") {
			t.Errorf("unresolved viewset route %s reported", r.Signature())
		}
	}
}

// A GenericViewSet serves the actions its mixins and its own methods give it,
// with bases written over several lines, and names the detail parameter by
// lookup_url_kwarg, else lookup_field.
func TestDRFViewSetMixinsAndLookup(t *testing.T) {
	src := `from rest_framework import mixins, viewsets
from rest_framework.routers import DefaultRouter


class BaseArticleViewSet(mixins.RetrieveModelMixin,
                         viewsets.GenericViewSet):
    lookup_field = 'slug'


class ArticleViewSet(mixins.CreateModelMixin,
                     mixins.ListModelMixin,
                     BaseArticleViewSet):

    def update(self, request, slug):
        def destroy():
            pass
        return destroy()


class TagViewSet(viewsets.ReadOnlyModelViewSet):
    lookup_field = 'name'
    lookup_url_kwarg = 'tag'

    @action(detail=True,
            methods=['post'])
    def follow(self, request, tag=None):
        pass


class ImportedBaseViewSet(SomewhereViewSet):
    pass


router = DefaultRouter(trailing_slash=False)
router.register(r'articles', ArticleViewSet)
router.register(r'tags', TagViewSet)
router.register(r'other', ImportedBaseViewSet)

urlpatterns = [
    url(r'^', include(router.urls)),
]
`
	routes := Extract("conduit/urls.py", []byte(src))
	var got []string
	for _, r := range routes {
		got = append(got, r.Signature()+" -> "+r.Handler)
	}
	want := []string{
		"GET /articles -> ArticleViewSet.list",
		"POST /articles -> ArticleViewSet.create",
		"GET /articles/{slug} -> ArticleViewSet.retrieve",
		"PUT /articles/{slug} -> ArticleViewSet.update",
		"GET /tags -> TagViewSet.list",
		"GET /tags/{tag} -> TagViewSet.retrieve",
		"POST /tags/{tag}/follow -> TagViewSet.follow",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("routes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A base a finder reads from another file completes the viewset; one no
// finder reads leaves it unresolved.
func TestResolveDRFViewSetAcrossFiles(t *testing.T) {
	views := PyClasses([]byte(`class ArticleViewSet(mixins.ListModelMixin, Base):
    pass
`))
	base := PyClasses([]byte(`class Base(viewsets.GenericViewSet):
    lookup_field = "slug"

    def retrieve(self, request, slug):
        pass
`))["Base"]
	var find PyClassFinder
	find = func(name string) (PyClass, PyClassFinder, bool) {
		if name == "Base" {
			return base, find, true
		}
		return PyClass{}, nil, false
	}
	spec, ok := ResolveDRFViewSet(views["ArticleViewSet"], find)
	if !ok || strings.Join(spec.Standard, ",") != "list,retrieve" || spec.Lookup != "slug" {
		t.Errorf("spec = %+v, %v", spec, ok)
	}
	if _, ok := ResolveDRFViewSet(views["ArticleViewSet"], nil); ok {
		t.Error("a base nobody reads resolved")
	}
}

// A class-based view runs its verb methods, and a rest_framework generic
// view the action methods its verbs dispatch to.
func TestPyViewHandlers(t *testing.T) {
	classes := PyClasses([]byte(`class LoginAPIView(APIView):
    def post(self, request):
        def get():
            pass


class UserView(RetrieveUpdateAPIView):
    def retrieve(self, request):
        pass

    def update(self, request):
        pass

    def helper(self):
        pass
`))
	str := func(ms []PyViewMethod) string {
		var s []string
		for _, m := range ms {
			s = append(s, m.Class+"."+m.Method)
		}
		return strings.Join(s, ",")
	}
	if got := str(PyViewHandlers(classes["LoginAPIView"], nil)); got != "LoginAPIView.post" {
		t.Errorf("login = %s", got)
	}
	if got := str(PyViewHandlers(classes["UserView"], nil)); got != "UserView.retrieve,UserView.update" {
		t.Errorf("user = %s", got)
	}
}
