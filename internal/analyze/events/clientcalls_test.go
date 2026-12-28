package events

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

func bindingsOf(path, src string) string {
	var out []string
	for _, b := range Extract(path, []byte(src)) {
		out = append(out, fmt.Sprintf("%d %s %s %s %s", b.Line, b.Broker, b.Direction, b.Topic, b.Confidence))
	}
	sort.Strings(out)
	return strings.Join(out, "\n")
}

func lines(l ...string) string { sort.Strings(l); return strings.Join(l, "\n") }

func TestAmqplibCalls(t *testing.T) {
	got := bindingsOf("src/mq.js", `const amqp = require('amqplib');
const JOBS = 'jobs';
async function run(channel, name) {
  channel.sendToQueue('mail', Buffer.from('x'));
  channel.sendToQueue(JOBS, Buffer.from('x'));
  channel.sendToQueue(name, Buffer.from('x'));
  channel.publish('orders', 'order.created', Buffer.from('x'));
  channel.publish('', 'direct', Buffer.from('x'));
  channel.publish(
    'audit',
    'k',
    Buffer.from('x'));
  await channel.consume('mail', onMail, { noAck: true });
  await channel.consume(JOBS, onJob);
  // channel.sendToQueue('old', Buffer.from('x'));
  eventBus.publish('saved', 'x', {});
}
`)
	want := lines("4 rabbitmq publish mail high", "5 rabbitmq publish jobs medium",
		"7 rabbitmq publish orders high", "8 rabbitmq publish direct high", "9 rabbitmq publish audit high",
		"13 rabbitmq consume mail high", "14 rabbitmq consume jobs medium")
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	// The same words where nothing names AMQP.
	if got := bindingsOf("src/ui.js", "iterator.consume('a', next);\nhub.publish('a', 'b', c);\n"); got != "" {
		t.Errorf("without AMQP in the file read %s", got)
	}
}

func TestConfluentKafkaInPython(t *testing.T) {
	got := bindingsOf("app/bus.py", `from confluent_kafka import Consumer, Producer
AUDIT = "audit"
p = Producer(conf)
def send(v, t):
    p.produce("orders", value=v)
    p.produce(topic="refunds", value=v)
    p.produce(AUDIT, value=v)
    p.produce(t, value=v)
    p.produce(
        "invoices",
        value=v)
def listen(c):
    c.subscribe(["orders", AUDIT], on_assign=cb)
`)
	want := lines("5 kafka publish orders high", "6 kafka publish refunds high", "7 kafka publish audit medium",
		"9 kafka publish invoices high", "13 kafka consume orders high", "13 kafka consume audit medium")
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	if got := bindingsOf("app/film.py", "studio.produce(\"a film\", 1)\nnews.subscribe([\"daily\"])\n"); got != "" {
		t.Errorf("without Kafka in the file read %s", got)
	}
}

// TestGenericMethodsNeedTheBrokersObject: on, emit, publish and subscribe on
// an object that is not the broker's give no topic, in a file that does use
// the broker.
func TestGenericMethodsNeedTheBrokersObject(t *testing.T) {
	for _, c := range []struct{ name, path, src, want string }{
		{"socket.io", "server.ts", `import { Server } from "socket.io";
import connect from "socket.io-client";
const hub = new Server(http);
const upstream = connect(url);
class G {
  handle(client: Socket) { client.emit("hello"); }
}
bus.on("saved", f);
process.on("SIGTERM", stop);
emitter.emit("changed");
hub.on("connection", (s) => {
  s.on("chat", f);
});
hub
  .to(room)
  .emit("joined", 1);
upstream.on("news", f);
this.io.of("/x").emit("tick");
`, lines("6 socketio publish hello high", "12 socketio consume chat high", "16 socketio publish joined high",
			"17 socketio consume news high", "18 socketio publish tick high")},
		{"python decorator", "app.py", `from flask_socketio import SocketIO
sock = SocketIO(app)
@sock.on("chat")
def chat(m): pass
@bus.on("saved")
def saved(m): pass
`, "3 socketio consume chat high"},
		{"redis", "a.ts", `import { createClient } from "redis";
publisher.publish("orders", x);
this.eventBus.publish("saved", x);
store.subscribe("state", f);
`, "2 redis publish orders high"},
		{"not redis", "a.ts", "// redistribute the load\nqueue.publish(\"orders\", x);\n", ""},
		{"another client", "bot.py", "client.send(\"hello\")\n", ""},
		{"another publisher", "a.cs", "bus.Publish(\"saved\", \"x\");\nit.Consume(\"x\");\npublisher.publish(\"y\");\n", ""},
		{"example in a comment", "k.go", "// &kafka.Writer{Topic: \"orders\"}\n", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := bindingsOf(c.path, c.src); got != c.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, c.want)
			}
		})
	}
}

func TestBullTopicIsTheQueue(t *testing.T) {
	got := bindingsOf("mail.ts", `import { Queue, Worker } from "bullmq";
import { InjectQueue, Processor } from "@nestjs/bullmq";
const REPORTS = "reports";
class Mail {
  constructor(@InjectQueue("emails") private readonly mail: Queue) {}
  send() { return this.mail.add("welcome", {}); }
}
const reports = new Queue(REPORTS);
reports.add("daily", {});
importedQueue.add("later", {});
@Processor("emails")
class MailWorker {}
new Worker(REPORTS, run);
new Worker("./cpu.js", {});
`)
	want := lines("6 bullmq publish emails high", "9 bullmq publish reports high",
		"10 bullmq publish importedQueue (queue name not read) low",
		"11 bullmq consume emails high", "13 bullmq consume reports medium")
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}
