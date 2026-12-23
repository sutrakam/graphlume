package events

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// A Kafka topic is rarely a literal at the call that uses it: it is a
// constant, or an environment variable with a default, declared once and
// passed by name. Every other Kafka pattern needs the quoted name at the
// call, so such a producer or consumer was not found at all.
//
// One hop is followed, inside the file: the name at the call to the string
// its declaration gives it. The result is medium, not high: a default is
// what the topic is called unless the environment says otherwise.

var (
	// NAME = "x", const NAME = "x", val name: String = "x",
	// static readonly string Name = "x";
	reConstLiteral = relazy.New(`^\s*(?:(?:export|public|private|protected|internal|static|final|readonly|const|val|var|let)\s+)*(?:[A-Za-z_][\w.<>\[\]?]*\s+)?([A-Za-z_]\w*)\s*(?::\s*[\w.?]+\s*)?:?=\s*["']([^"'\s]+)["']\s*;?\s*$`)
	// NAME = <environment read> with a string default:
	// os.getenv("T", "x"), os.environ.get("T", "x"), process.env.T || "x",
	// System.getenv("T") ?: "x", Environment.GetEnvironmentVariable("T") ?? "x".
	reConstEnvDefault = relazy.New(`^\s*(?:(?:export|public|private|protected|internal|static|final|readonly|const|val|var|let)\s+)*(?:[A-Za-z_][\w.<>\[\]?]*\s+)?([A-Za-z_]\w*)\s*(?::\s*[\w.?]+\s*)?:?=\s*[^=].*?(?:getenv|Getenv|environ|process\.env|GetEnvironmentVariable|LookupEnv)\b.*?(?:,|\|\||\?\?|\?:|\bor\b)\s*["']([^"'\s]+)["']\s*\)?\s*;?\s*$`)
	// NAME = fn() where fn, in this file, returns a string literal: the
	// "read the environment, else this default" helper.
	reConstCall   = relazy.New(`^\s*(?:(?:const|var|val|let|final|static|private|public)\s+)*([A-Za-z_]\w*)\s*(?::\s*[\w.?]+\s*)?:?=\s*([A-Za-z_]\w*)\s*\(\s*\)\s*;?\s*$`)
	reFuncStart   = relazy.New(`^\s*(?:func|def|fun|function|(?:private|public|static|internal)\s+(?:static\s+)?\w+)\s+([A-Za-z_]\w*)\s*\(`)
	reReturnConst = relazy.New(`^\s*return\s+["']([^"'\s]+)["']\s*;?\s*$`)

	// Topic positions that take a name. Group 1 is the name.
	reTopicFieldIdent = relazy.New(`\b[Tt]opic\s*:\s*([A-Za-z_]\w*)\s*[,})]?\s*$|\b[Tt]opic\s*:\s*([A-Za-z_]\w*)\s*[,}]`)
	// The receiver may be implicit: Kotlin's `consumer.apply { subscribe(listOf(topic)) }`.
	reSubscribeIdent   = relazy.New(`(?:\.|^\s*)(?:[Ss]ubscribe)\s*\(\s*(?:(?:listOf|List\.of|Arrays\.asList|Collections\.singletonList|setOf|Set\.of)\s*\(\s*|\[\s*|new\s*\[\]\s*\{\s*)?([A-Za-z_]\w*)\s*[\]})]*\s*\)`)
	reConsumerIdent    = relazy.New(`\bKafkaConsumer\s*\(\s*([A-Za-z_]\w*)\s*[,)]`)
	reListenerIdent    = relazy.New(`@KafkaListener\s*\([^)]*\btopics\s*=\s*\{?\s*([A-Za-z_]\w*)\s*[,})]`)
	reSendIdent        = relazy.New(`\.(?:send|Produce|ProduceAsync|produce)\s*\(\s*([A-Za-z_]\w*)\s*,`)
	reProducerRecIdent = relazy.New(`\bProducerRecord\s*(?:<[^>]*>)?\s*\(\s*([A-Za-z_]\w*)\s*,`)
)

// fileConstants maps each name the file gives one string value to it, by a
// literal, an environment default, or a same-file helper returning a literal.
// A name given two different values is left out.
func fileConstants(lines []string) map[string]string {
	out := map[string]string{}
	bad := map[string]bool{}
	set := func(name, val string) {
		if prev, ok := out[name]; ok && prev != val {
			bad[name] = true
		}
		out[name] = val
	}
	// What each function returns, when its body returns one literal.
	returns := map[string]string{}
	fn := ""
	calls := map[string]string{}
	for _, l := range lines {
		if m := reFuncStart.FindStringSubmatch(l); m != nil {
			fn = m[1]
		}
		if !strings.ContainsAny(l, "\"'") {
			if strings.Contains(l, "()") {
				if m := reConstCall.FindStringSubmatch(l); m != nil {
					calls[m[1]] = m[2]
				}
			}
			continue
		}
		if fn != "" {
			if m := reReturnConst.FindStringSubmatch(l); m != nil {
				if prev, ok := returns[fn]; ok && prev != m[1] {
					returns[fn] = ""
				} else if !ok {
					returns[fn] = m[1]
				}
				continue
			}
		}
		if m := reConstLiteral.FindStringSubmatch(l); m != nil {
			set(m[1], m[2])
			continue
		}
		if strings.Contains(l, "env") || strings.Contains(l, "Env") {
			if m := reConstEnvDefault.FindStringSubmatch(l); m != nil {
				set(m[1], m[2])
			}
		}
	}
	for name, f := range calls {
		if v := returns[f]; v != "" {
			set(name, v)
		}
	}
	for name := range bad {
		delete(out, name)
	}
	return out
}

// kafkaConstantTopics finds Kafka producers and consumers whose topic is a
// name the file itself gives a string. currentFunc is not tracked here: the
// binding is attributed by its line.
func kafkaConstantTopics(lines []string, lowerLines []string) []EventBinding {
	var consts map[string]string
	lookup := func(name string) string {
		if name == "" {
			return ""
		}
		if consts == nil {
			consts = fileConstants(lines)
		}
		return consts[name]
	}
	first := func(m []string) string {
		if len(m) == 0 {
			return ""
		}
		for _, g := range m[1:] {
			if g != "" {
				return g
			}
		}
		return ""
	}
	var out []EventBinding
	add := func(dir Direction, topic string, line int) {
		kind := model.EdgePublishes
		if dir == DirectionConsume {
			kind = model.EdgeConsumes
		}
		out = append(out, EventBinding{Broker: BrokerKafka, Direction: dir, Topic: topic, Line: line,
			Confidence: model.ConfidenceMedium, EdgeKind: kind})
	}
	ctx := ""
	for i, l := range lines {
		low := lowerLines[i]
		if strings.Contains(low, "producer") || strings.Contains(low, "writer") {
			ctx = "producer"
		} else if strings.Contains(low, "consumer") || strings.Contains(low, "reader") {
			ctx = "consumer"
		}
		if strings.ContainsAny(l, "\"'") && !strings.Contains(l, "@KafkaListener") {
			// A quoted topic is the other patterns' business.
			if strings.Contains(low, "topic") && reTopicField.MatchString(l) {
				continue
			}
		}
		switch {
		case strings.Contains(low, "subscribe"):
			if t := lookup(first(reSubscribeIdent.FindStringSubmatch(l))); t != "" {
				add(DirectionConsume, t, i+1)
			}
		case strings.Contains(l, "KafkaConsumer"):
			if t := lookup(first(reConsumerIdent.FindStringSubmatch(l))); t != "" {
				add(DirectionConsume, t, i+1)
			}
		case strings.Contains(l, "@KafkaListener"):
			if t := lookup(first(reListenerIdent.FindStringSubmatch(l))); t != "" {
				add(DirectionConsume, t, i+1)
			}
		case strings.Contains(l, "ProducerRecord"):
			if t := lookup(first(reProducerRecIdent.FindStringSubmatch(l))); t != "" {
				add(DirectionPublish, t, i+1)
			}
		case strings.Contains(low, "topic:"), strings.Contains(low, "topic :"):
			if t := lookup(first(reTopicFieldIdent.FindStringSubmatch(l))); t != "" && ctx != "" {
				dir := DirectionPublish
				if ctx == "consumer" {
					dir = DirectionConsume
				}
				add(dir, t, i+1)
			}
		case strings.Contains(l, ".send(") || strings.Contains(low, ".produce"):
			if t := lookup(first(reSendIdent.FindStringSubmatch(l))); t != "" {
				add(DirectionPublish, t, i+1)
			}
		}
	}
	return out
}

// FileConstants is fileConstants for a caller outside the package: each name
// the file gives one string value, by a literal, an environment default or a
// same-file helper returning a literal.
func FileConstants(src string) map[string]string {
	return fileConstants(strings.Split(src, "\n"))
}

// QualifiedTopicSite is a Kafka producer or consumer whose topic is a name
// another Go package gives (`Topic: kafka.Topic`): the file cannot say which
// topic that is, so the run-wide pass (pipeline.BindConstantTopics) follows
// the qualifier to the package and reads the name's value there.
type QualifiedTopicSite struct {
	Line      int
	Qualifier string // the package's local name, kafka
	Name      string // the name the package gives the topic, Topic
	Direction Direction
}

var reTopicFieldQualified = relazy.New(`\bTopic\s*:\s*([A-Za-z_]\w*)\.([A-Z]\w*)\s*[,})]`)

// GoQualifiedTopicSites lists the Kafka sites of one Go file whose topic is
// a qualified name, in a producer or consumer context read as
// kafkaConstantTopics reads it (the nearest line above naming a producer,
// writer, consumer or reader).
func GoQualifiedTopicSites(src string) []QualifiedTopicSite {
	if !strings.Contains(src, "Topic") {
		return nil
	}
	var out []QualifiedTopicSite
	ctx := ""
	for i, l := range strings.Split(src, "\n") {
		low := strings.ToLower(l)
		if strings.Contains(low, "producer") || strings.Contains(low, "writer") {
			ctx = "producer"
		} else if strings.Contains(low, "consumer") || strings.Contains(low, "reader") {
			ctx = "consumer"
		}
		if ctx == "" || !strings.Contains(l, "Topic") {
			continue
		}
		m := reTopicFieldQualified.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		dir := DirectionPublish
		if ctx == "consumer" {
			dir = DirectionConsume
		}
		out = append(out, QualifiedTopicSite{Line: i + 1, Qualifier: m[1], Name: m[2], Direction: dir})
	}
	return out
}
