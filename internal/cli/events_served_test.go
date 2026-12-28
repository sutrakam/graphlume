package cli

import (
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
)

func TestServedTopicsLeaveOutTestOnlyOnes(t *testing.T) {
	at := func(paths ...string) (out []registry.EventEndpoint) {
		for _, p := range paths {
			out = append(out, registry.EventEndpoint{FilePath: p})
		}
		return out
	}
	got := servedTopics([]registry.EventTopology{
		{Topic: "test only", Producers: at("app/mail_test.go"), Consumers: at("testdata/w.go")},
		{Topic: "served", Producers: at("app/mail_test.go"), Consumers: at("app/mail.go")},
		{Topic: "no ends"},
	})
	if len(got) != 2 || got[0].Topic != "served" || got[1].Topic != "no ends" {
		t.Errorf("got %+v, want served and no ends", got)
	}
}
