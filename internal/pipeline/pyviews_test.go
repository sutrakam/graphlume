package pipeline

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// A DRF viewset imported into the urlconf from views.py serves the actions its
// mixins and methods give it, named by its lookup_field and bound to the
// methods it defines; one whose class cannot be read serves no route. A
// class-based view's route binds to the verb methods the view defines, and a
// generic view's to the action methods its verbs dispatch to.
func TestDjangoViewsAcrossFiles(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"conduit/urls.py": `from django.conf.urls import include, url

urlpatterns = [
    url(r'^api/', include('conduit.apps.articles.urls')),
]
`,
		"conduit/apps/articles/urls.py": `from django.conf.urls import include, url
from rest_framework.routers import DefaultRouter

from .views import (
    ArticleViewSet, LoginAPIView, UserView
)
from .gone import GhostViewSet

router = DefaultRouter(trailing_slash=False)
router.register(r'articles', ArticleViewSet)
router.register(r'ghosts', GhostViewSet)

urlpatterns = [
    url(r'^', include(router.urls)),
    url(r'^users/login/?$', LoginAPIView.as_view()),
    url(r'^user/?$', UserView.as_view()),
]
`,
		"conduit/apps/articles/base.py": `from rest_framework import mixins, viewsets


class BaseViewSet(mixins.RetrieveModelMixin,
                  viewsets.GenericViewSet):
    lookup_field = 'slug'
`,
		"conduit/apps/articles/views.py": `from rest_framework import mixins
from rest_framework.views import APIView
from rest_framework.generics import RetrieveUpdateAPIView

from .base import BaseViewSet


class ArticleViewSet(mixins.CreateModelMixin,
                     mixins.ListModelMixin,
                     BaseViewSet):

    def update(self, request, slug):
        pass


class LoginAPIView(APIView):
    def post(self, request):
        pass


class UserView(RetrieveUpdateAPIView):
    def retrieve(self, request):
        pass

    def update(self, request):
        pass
`,
	})
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	eps, err := reg.EndpointReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	// The report has a row per handler: an endpoint is one symbol.
	var sigs []string
	sigOf := map[int64]string{}
	for _, e := range eps {
		if _, dup := sigOf[e.SymbolID]; !dup {
			sigs = append(sigs, e.Signature)
		}
		sigOf[e.SymbolID] = e.Signature
	}
	sort.Strings(sigs)
	want := []string{
		"ANY /api/user", "ANY /api/users/login",
		"GET /api/articles", "GET /api/articles/{slug}", "POST /api/articles", "PUT /api/articles/{slug}",
	}
	sort.Strings(want)
	if strings.Join(sigs, ",") != strings.Join(want, ",") {
		t.Errorf("endpoints = %v\nwant %v", sigs, want)
	}

	edges, err := reg.Edges(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	idx, err := reg.LoadSymbolIndex(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	fqn := map[int64]string{}
	for _, entries := range idx {
		for _, e := range entries {
			fqn[e.ID] = e.FQN
		}
	}
	bound := map[string][]string{}
	for _, e := range edges {
		if e.Kind != model.EdgeExposes {
			continue
		}
		if sig, ok := sigOf[e.SrcID]; ok {
			_, name, _ := strings.Cut(fqn[e.DstID], ":")
			bound[sig] = append(bound[sig], name)
		}
	}
	for sig, w := range map[string]string{
		"ANY /api/users/login":     "LoginAPIView.post",
		"ANY /api/user":            "UserView.retrieve,UserView.update",
		"PUT /api/articles/{slug}": "ArticleViewSet.update",
	} {
		got := bound[sig]
		sort.Strings(got)
		if strings.Join(got, ",") != w {
			t.Errorf("%s bound to %v, want %s", sig, got, w)
		}
	}
}

// An edit of views.py alone changes the routes its viewset serves at the
// next pass, and running the pass twice changes nothing.
func TestDRFViewSetFollowsAnEditOfItsClass(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t, map[string]string{
		"app/urls.py": `from rest_framework.routers import DefaultRouter
from app.views import TagViewSet

router = DefaultRouter()
router.register("tags", TagViewSet)
urlpatterns = router.urls
`,
		"app/views.py": "from rest_framework import viewsets\n\n\nclass TagViewSet(viewsets.GenericViewSet):\n    def list(self, request):\n        pass\n",
	})
	sigs := func() string {
		if _, err := MountPythonRouters(ctx, h.reg, h.runID); err != nil {
			t.Fatal(err)
		}
		eps, err := h.reg.EndpointReport(ctx, h.runID)
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		var out []string
		for _, e := range eps {
			if !seen[e.Signature] {
				seen[e.Signature] = true
				out = append(out, e.Signature)
			}
		}
		sort.Strings(out)
		return strings.Join(out, ",")
	}
	if got := sigs(); got != "GET /tags/" {
		t.Fatalf("first pass = %s", got)
	}
	if got := sigs(); got != "GET /tags/" {
		t.Fatalf("second pass = %s", got)
	}
	h.write("app/views.py", "from rest_framework import viewsets\n\n\nclass TagViewSet(viewsets.GenericViewSet):\n    def list(self, request):\n        pass\n\n    def destroy(self, request, pk):\n        pass\n")
	h.sync()
	if got := sigs(); got != "DELETE /tags/{pk}/,GET /tags/" {
		t.Errorf("after the edit = %s", got)
	}
}
