package events

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// Broker clients whose calls carry the queue or topic as an argument, a
// literal or a name the file gives a string (fileConstants): amqplib in
// Node, confluent-kafka and kafka-python in Python.

// strOrName is a quoted string (first group) or a name (second group).
const strOrName = `(?:["'\x60]([^"'\x60\s]*)["'\x60]|([A-Za-z_][\w.]*))`

var (
	// amqplib: channel.sendToQueue(queue, ...), channel.consume(queue, ...),
	// channel.publish(exchange, routingKey, ...).
	reAmqpSendToQueue = relazy.New(`\.sendToQueue\s*\(\s*` + strOrName + `\s*,`)
	reAmqpNodeConsume = relazy.New(`\.consume\s*\(\s*` + strOrName + `\s*,`)
	reAmqpNodePublish = relazy.New(`\.publish\s*\(\s*` + strOrName + `\s*,\s*` + strOrName + `\s*,`)

	// confluent-kafka: producer.produce("t", ...), produce(topic="t", ...),
	// consumer.subscribe(["a", "b"]).
	rePyProduce       = relazy.New(`\.produce\s*\(\s*` + strOrName + `\s*[,)]`)
	rePyProduceTopic  = relazy.New(`\.produce\s*\([^)]*?\btopic\s*=\s*` + strOrName + `\s*[,)]`)
	rePySubscribeList = relazy.New(`\.subscribe\s*\(\s*(?:topics\s*=\s*)?[\[(]([^\])]*)[\])]`)
	reListItem        = relazy.New(`^\s*` + strOrName + `\s*$`)
)

// constLookup reads a strOrName match at group g: the string, or the value
// the file gives the name. sure is false for a name, whose declaration may
// only be a default.
type constLookup struct {
	lines  []string
	consts map[string]string
}

func (c *constLookup) at(m []string, g int) (value string, sure, ok bool) {
	if len(m) <= g+1 {
		return "", false, false
	}
	if m[g+1] == "" {
		return m[g], true, true
	}
	if c.consts == nil {
		c.consts = fileConstants(c.lines)
	}
	v, ok := c.consts[m[g+1]]
	return v, false, ok
}

func clientBinding(b Broker, dir Direction, topic, fn string, line int, sure bool) EventBinding {
	out := EventBinding{Broker: b, Direction: dir, Topic: topic, Function: fn, Line: line,
		Confidence: model.ConfidenceHigh, EdgeKind: model.EdgePublishes}
	if dir == DirectionConsume {
		out.EdgeKind = model.EdgeConsumes
	}
	if !sure {
		out.Confidence = model.ConfidenceMedium
	}
	return out
}

// amqplibBindings reads the amqplib calls of line i. usesAMQP says the file
// names the protocol: consume and publish are other clients' words too, and
// sendToQueue is not.
func amqplibBindings(lines []string, i int, fn string, usesAMQP bool, names *constLookup) []EventBinding {
	l := lines[i]
	shared := usesAMQP && (strings.Contains(l, ".consume") || strings.Contains(l, ".publish"))
	if !shared && !strings.Contains(l, ".sendToQueue") {
		return nil
	}
	text := callText(lines, i)
	var out []EventBinding
	if m := reAmqpSendToQueue.FindStringSubmatch(text); m != nil {
		if q, sure, ok := names.at(m, 1); ok && q != "" {
			out = append(out, clientBinding(BrokerRabbitMQ, DirectionPublish, q, fn, i+1, sure))
		}
	}
	if !usesAMQP {
		return out
	}
	if m := reAmqpNodeConsume.FindStringSubmatch(text); m != nil {
		if q, sure, ok := names.at(m, 1); ok && q != "" {
			out = append(out, clientBinding(BrokerRabbitMQ, DirectionConsume, q, fn, i+1, sure))
		}
	}
	if m := reAmqpNodePublish.FindStringSubmatchIndex(text); m != nil {
		g := reAmqpNodePublish.FindStringSubmatch(text)
		if chain := callChain([]string{text}, 0, m[0]); inProcess(chain) {
			return out
		}
		// The exchange is what the message goes to; the default exchange
		// ("") delivers to the queue the routing key names.
		exchange, sure, ok := names.at(g, 1)
		if ok && exchange == "" {
			exchange, sure, ok = names.at(g, 3)
		}
		if ok && exchange != "" {
			out = append(out, clientBinding(BrokerRabbitMQ, DirectionPublish, exchange, fn, i+1, sure))
		}
	}
	return out
}

// pyKafkaBindings reads the confluent-kafka and kafka-python calls of line i
// of a Python file that names Kafka.
func pyKafkaBindings(lines []string, i int, fn string, names *constLookup) []EventBinding {
	l := lines[i]
	var out []EventBinding
	add := func(dir Direction, topic string, sure bool) {
		if !sure {
			// Attributed by its line, as kafkaConstantTopics does, so the
			// site both read is one binding.
			fn = ""
		}
		out = append(out, clientBinding(BrokerKafka, dir, topic, fn, i+1, sure))
	}
	if strings.Contains(l, ".produce") {
		text := callText(lines, i)
		m := rePyProduceTopic.FindStringSubmatch(text)
		if m == nil {
			m = rePyProduce.FindStringSubmatch(text)
		}
		if t, sure, ok := names.at(m, 1); ok && t != "" {
			add(DirectionPublish, t, sure)
		}
	}
	if strings.Contains(l, ".subscribe") {
		if m := rePySubscribeList.FindStringSubmatch(callText(lines, i)); m != nil {
			for _, item := range strings.Split(m[1], ",") {
				if t, sure, ok := names.at(reListItem.FindStringSubmatch(item), 1); ok && t != "" {
					add(DirectionConsume, t, sure)
				}
			}
		}
	}
	return out
}

// ---- BullMQ ----

var (
	// const emails = new Queue('emails'), this.emails = new Queue(NAME)
	reBullQueueNamed = relazy.New(`\b([a-zA-Z_$][\w$]*)\s*(?::\s*[\w$<>, ]+)?=\s*new\s+Queue\s*(?:<[^>]*>)?\s*\(\s*` + strOrName)
	// @InjectQueue('emails') private readonly mail: Queue
	reBullInjectNamed = relazy.New(`@InjectQueue\s*\(\s*` + strOrName + `\s*\)\s*(?:(?:private|public|protected|readonly)\s+)*([a-zA-Z_$][\w$]*)`)
	// @Processor('emails'), @Processor({ name: 'emails' })
	reBullProcessor = relazy.New(`@Processor\s*\(\s*(?:\{[^}]*?\bname\s*:\s*)?` + strOrName)
	// new Worker(NAME, ...)
	reBullWorkerNamed = relazy.New(`new\s+Worker\s*(?:<[^>]+>)?\s*\(\s*` + strOrName + `\s*,`)
)

// bullQueueNames maps each variable the file holds a queue in to the queue's
// name, where the file states it. A variable given two names is left out.
func bullQueueNames(src string, names *constLookup) map[string]string {
	out := map[string]string{}
	set := func(v, name string) {
		if prev, ok := out[v]; ok && prev != name {
			name = ""
		}
		out[v] = name
	}
	for _, m := range reBullQueueNamed.FindAllStringSubmatch(src, -1) {
		if q, _, ok := names.at(m, 2); ok {
			set(m[1], q)
		}
	}
	for _, m := range reBullInjectNamed.FindAllStringSubmatch(src, -1) {
		if q, _, ok := names.at(m, 1); ok {
			set(m[3], q)
		}
	}
	return out
}

// bullTopic is the queue a job put on variable v goes to. The job's own name
// is no topic: every worker of the queue takes it. Where the file does not
// say what the queue is called, the topic says so and is low.
func bullTopic(v string, queues map[string]string) (string, model.Confidence) {
	if q := queues[v]; q != "" {
		return q, model.ConfidenceHigh
	}
	return v + " (queue name not read)", model.ConfidenceLow
}
