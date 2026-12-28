package analyze

import (
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestTestCodeDeclaresNoTopic: a topic only a test publishes is not one the
// service has, as a route only a test serves is not. An in-process job is a
// call, and a test that runs one is a caller of it.
func TestTestCodeDeclaresNoTopic(t *testing.T) {
	src := []byte("import { Kafka } from 'kafkajs';\nawait producer.send({ topic: 'orders', messages });\n")
	job := []byte("class T\n  def test_it\n    MailJob.perform_later(1)\n  end\nend\n")
	events := func(path string, src []byte) int {
		n := 0
		for _, s := range File(path, src, nil).Symbols {
			if s.Kind == model.KindEvent {
				n++
			}
		}
		return n
	}
	if n := events("src/orders.ts", src); n != 1 {
		t.Errorf("a producer in the service gave %d topics, want 1", n)
	}
	if n := events("src/orders.test.ts", src); n != 0 {
		t.Errorf("a producer in a test gave %d topics, want none", n)
	}
	if n := events("test/jobs/mail_test.rb", job); n != 1 {
		t.Errorf("a job run by a test gave %d topics, want 1: the test calls the job", n)
	}
}
