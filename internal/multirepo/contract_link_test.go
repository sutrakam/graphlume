package multirepo

import (
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func linkMembers(callTypes, routeTypes []string, method string) []Member {
	c := call(7, method, "/api/orders")
	ep := route(3, "POST /api/orders")
	web := &payloadSource{
		fakeSource: &fakeSource{
			run: readyRun(1, "8f3c1ab9de", at(2*time.Hour)), calls: []registry.ClientCallUsage{c},
			languages: map[string]int{"typescript": 12},
		},
		callTypes: map[int64][]string{7: callTypes},
	}
	api := &payloadSource{
		fakeSource: &fakeSource{
			run: readyRun(1, "a19d7e04bc", at(3*time.Hour)), endpoints: []registry.Endpoint{ep},
			languages: map[string]int{"go": 30},
		},
		endpointTypes: map[int64][]string{3: routeTypes},
	}
	return []Member{
		{Name: "web", IndexPath: "/idx/web.db", RunID: 1, Source: web},
		{Name: "api", IndexPath: "/idx/api.db", RunID: 1, Source: api},
	}
}

func TestCrossLanguageLinkHighWhenTypesMatch(t *testing.T) {
	rep := contracts(t, linkMembers([]string{"CreateOrderRequest"}, []string{"orders.CreateOrderRequest"}, "POST"))
	if len(rep.Links) != 1 {
		t.Fatalf("links = %+v, want one", rep.Links)
	}
	l := rep.Links[0]
	if l.Confidence != model.ConfidenceHigh || !l.Heuristic {
		t.Errorf("confidence = %s heuristic = %v, want high heuristic", l.Confidence, l.Heuristic)
	}
	if l.CallLanguage != "typescript" || l.RouteLanguage != "go" {
		t.Errorf("languages = %s/%s", l.CallLanguage, l.RouteLanguage)
	}
	if len(l.Evidence) != 3 {
		t.Errorf("evidence = %v, want route, method and payload type", l.Evidence)
	}
}

func TestCrossLanguageLinkStaysHeuristicWithoutFullEvidence(t *testing.T) {
	cases := []struct {
		name        string
		callT, rteT []string
		method      string
		want        model.Confidence
	}{
		{"types differ", []string{"CreateOrderRequest"}, []string{"UpdateOrderRequest"}, "POST", model.ConfidenceMedium},
		{"no types known", nil, nil, "POST", model.ConfidenceMedium},
		{"verb unread", []string{"CreateOrderRequest"}, []string{"CreateOrderRequest"}, "", model.ConfidenceLow},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := contracts(t, linkMembers(tc.callT, tc.rteT, tc.method))
			if len(rep.Links) != 1 || rep.Links[0].Confidence != tc.want {
				t.Fatalf("links = %+v, want one at %s", rep.Links, tc.want)
			}
		})
	}
}

func TestSameLanguageCallIsNotACrossLanguageLink(t *testing.T) {
	m := linkMembers([]string{"A"}, []string{"A"}, "POST")
	m[0].Source.(*payloadSource).calls[0].FilePath = "src/client.go"
	if rep := contracts(t, m); len(rep.Links) != 0 {
		t.Errorf("links = %+v, want none", rep.Links)
	}
}
