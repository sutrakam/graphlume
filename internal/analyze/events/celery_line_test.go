package events

import "testing"

// A Celery task and the function it decorates share a name. With the topic
// node on the function's own line, `references name=send_async_email
// path=app.py line=35` named two definitions and could choose neither; the
// topic node sits on the decorator's line instead.
func TestCeleryTopicSitsOnTheDecoratorLine(t *testing.T) {
	src := "from celery import Celery\n" + // 1
		"celery = Celery('app')\n" + // 2
		"\n" + // 3
		"@celery.task\n" + // 4
		"def send_async_email(data):\n" + // 5
		"    pass\n" + // 6
		"\n" + // 7
		"@celery.task(bind=True, name='jobs.long')\n" + // 8
		"def long_task(self):\n" + // 9
		"    pass\n" // 10
	want := map[string]int{"send_async_email": 4, "long_task": 8, "jobs.long": 8}
	seen := 0
	for _, b := range Extract("app.py", []byte(src)) {
		if b.Broker != BrokerCelery || b.Direction != DirectionConsume {
			continue
		}
		line, ok := want[b.Topic]
		if !ok {
			t.Errorf("unexpected celery consume %q", b.Topic)
			continue
		}
		seen++
		if b.Line != line {
			t.Errorf("consume %q is on line %d, want the decorator's line %d", b.Topic, b.Line, line)
		}
		if b.Topic != "jobs.long" && b.Function != b.Topic {
			t.Errorf("consume %q is attributed to %q, want the decorated function", b.Topic, b.Function)
		}
	}
	if seen != len(want) {
		t.Errorf("found %d celery consume bindings, want %d", seen, len(want))
	}
}
