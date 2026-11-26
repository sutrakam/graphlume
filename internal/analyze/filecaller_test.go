package analyze

import "testing"

// The spelling registry.FileCallerFQN uses; registry's own
// TestFileCallerSpelling pins the same string.
func TestFileCallerSpelling(t *testing.T) {
	if got := fileCallerFQN("svc/a.js"); got != "svc/a.js:(top level of svc/a.js)" {
		t.Fatalf("fileCallerFQN = %q", got)
	}
}

// An event published or subscribed at the top level of a file gets the file's
// top-level caller as its source, so the topic has a producer and a consumer.
func TestTopLevelEventsHaveASource(t *testing.T) {
	src := "const mqtt = require('mqtt')\nconst client = mqtt.connect('mqtt://broker')\nclient.subscribe('sensors/temp')\nclient.publish('sensors/cmd', 'on')\n"
	res := File("script.js", []byte(src), nil)
	if len(res.EventBindings) != 2 {
		t.Fatalf("bindings = %+v", res.EventBindings)
	}
	for _, b := range res.EventBindings {
		if b.SrcSymbolFQN != fileCallerFQN("script.js") {
			t.Errorf("%s %s: source %q, want the file's top-level caller", b.Direction, b.Topic, b.SrcSymbolFQN)
		}
	}
	n := 0
	for _, s := range res.Symbols {
		if s.FQN == fileCallerFQN("script.js") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d top-level caller symbols, want 1", n)
	}
}
