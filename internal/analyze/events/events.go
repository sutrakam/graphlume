// Package events extracts event bus bindings from source: the topics and
// queues a service publishes to (EdgePublishes) or consumes from (EdgeConsumes).
//
// # Why this is broker-specific
//
// Event-driven architectures connect decoupled microservices through message
// buses without direct HTTP connections. A service that emits a `user.created`
// event to Kafka, and five services that consume it, form a real dependency
// that static call graphs cannot see unless event bus bindings are extracted.
//
// GraphLume recognizes the patterns across the major event platforms:
//   - Apache Kafka (Sarama, librdkafka, Spring-Kafka, KafkaJS, Confluent)
//   - RabbitMQ / AMQP (streadway/amqp, pika, Spring-AMQP)
//   - AWS SQS & SNS (boto3, aws-sdk-go, Spring Cloud AWS)
//   - Google Cloud Pub/Sub (cloud.google.com/go/pubsub, google-cloud-pubsub)
//   - ActiveMQ over STOMP or JMS (go-stomp, stomp.py, @stomp/stompjs, Spring JMS)
//   - Redis pub/sub and streams, NATS, MQTT, Socket.IO, and the task queues
//     Celery, BullMQ and Temporal
//
// SupportedBrokers is the full list; the events command prints it.
package events

import (
	"path/filepath"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
	"github.com/sutrakam/graphlume/pkg/model"
)

// Broker names the message broker technology.
type Broker string

const (
	BrokerKafka    Broker = "kafka"
	BrokerRabbitMQ Broker = "rabbitmq"
	BrokerSQS      Broker = "sqs"
	BrokerSNS      Broker = "sns"
	BrokerPubSub   Broker = "pubsub"
	BrokerActiveMQ Broker = "activemq"
	BrokerCelery   Broker = "celery"
	BrokerBullMQ   Broker = "bullmq"
	BrokerTemporal Broker = "temporal"
	BrokerRedis    Broker = "redis" // pub/sub channels and streams
	BrokerNATS     Broker = "nats"
	BrokerMQTT     Broker = "mqtt"
	BrokerSocketIO Broker = "socketio" // socket.io and NestJS gateway messages
)

// Direction distinguishes publishing from consuming.
type Direction string

const (
	DirectionPublish Direction = "publish"
	DirectionConsume Direction = "consume"
)

// EventBinding represents one discovered event bus interaction.
type EventBinding struct {
	Broker       Broker           `json:"broker"`
	Direction    Direction        `json:"direction"` // publish | consume
	Topic        string           `json:"topic"`     // topic, queue, or exchange name
	Function     string           `json:"function,omitempty"`
	SrcSymbolFQN string           `json:"src_symbol_fqn,omitempty"`
	Line         int              `json:"line"`
	Confidence   model.Confidence `json:"confidence"`
	EdgeKind     model.EdgeKind   `json:"edge_kind"` // PUBLISHES | CONSUMES
}

// DisplayName is how a report names the broker.
func (b Broker) DisplayName() string {
	switch b {
	case BrokerKafka:
		return "Kafka"
	case BrokerRabbitMQ:
		return "RabbitMQ"
	case BrokerSQS:
		return "AWS SQS"
	case BrokerSNS:
		return "AWS SNS"
	case BrokerPubSub:
		return "GCP Pub/Sub"
	case BrokerActiveMQ:
		return "ActiveMQ (STOMP/JMS)"
	case BrokerCelery:
		return "Celery"
	case BrokerBullMQ:
		return "BullMQ"
	case BrokerTemporal:
		return "Temporal"
	case BrokerRedis:
		return "Redis pub/sub and streams"
	case BrokerNATS:
		return "NATS"
	case BrokerMQTT:
		return "MQTT"
	case BrokerSocketIO:
		return "Socket.IO"
	}
	return string(b)
}

// SupportedBrokers lists the event brokers GraphLume inspects.
func SupportedBrokers() []Broker {
	return []Broker{
		BrokerKafka,
		BrokerRabbitMQ,
		BrokerSQS,
		BrokerSNS,
		BrokerPubSub,
		BrokerActiveMQ,
		BrokerCelery,
		BrokerBullMQ,
		BrokerTemporal,
		BrokerRedis,
		BrokerNATS,
		BrokerMQTT,
		BrokerSocketIO,
	}
}

var (
	// Kafka patterns
	reSpringKafkaListener = relazy.New(`@KafkaListener\s*\(\s*topics\s*=\s*["']([^"']+)["']`)
	reSpringKafkaSend     = relazy.New(`kafkaTemplate\.send\s*\(\s*["']([^"']+)["']`)
	// A KafkaTemplate held in a field or variable of any name: `t.send("x", v)`.
	reKafkaTemplateVar = relazy.New(`\bKafkaTemplate\s*(?:<[^>]*>)?\s+(\w+)\s*[;=)]`)
	reTemplateSend     = relazy.New(`\b(\w+)\.send\s*\(\s*["']([^"']+)["']`)
	// kafka-python / confluent: KafkaConsumer("topic", ...), at any scope.
	rePyKafkaConsumer  = relazy.New(`\bKafkaConsumer\s*\(\s*["']([^"']+)["']`)
	reSaramaProducer   = relazy.New(`(?:ProducerMessage\s*\{[^}]*Topic:|Producer[^{]*\{[^}]*Topic:)\s*["']([^"']+)["']`)
	reKafkaGoWriter    = relazy.New(`(?:kafka\.Writer\s*\{[^}]*Topic:|kafka\.WriterConfig\s*\{[^}]*Topic:)\s*["']([^"']+)["']`)
	reKafkaGoReader    = relazy.New(`(?:kafka\.ReaderConfig\s*\{[^}]*Topic:|kafka\.NewReader\s*\([^)]*Topic:|Consumer[^{]*\{[^}]*Topic:)\s*["']([^"']+)["']`)
	reKafkaJSSend      = relazy.New(`(?:producer|producer\(\))\.send\s*\(\s*\{[^}]*topic:\s*["']([^"']+)["']`)
	reKafkaJSSubscribe = relazy.New(`consumer\.subscribe\s*\(\s*\{[^}]*topic:\s*["']([^"']+)["']`)
	rePythonKafkaSend  = relazy.New(`(?:producer|client)\.send\s*\(\s*["']([^"']+)["']`)
	reProducerCtx      = relazy.New(`(?i)(?:ProducerMessage|kafka\.Writer|Producer)`)
	reConsumerCtx      = relazy.New(`(?i)(?:Consumer|ReaderConfig|kafka\.Reader)`)
	reTopicField       = relazy.New(`(?i)\b(?:Topic)\s*:\s*["']([^"']+)["']`)

	// RabbitMQ / AMQP patterns
	reSpringRabbitListener = relazy.New(`@RabbitListener\s*\(\s*queues\s*=\s*["']([^"']+)["']`)
	reRabbitTemplateSend   = relazy.New(`rabbitTemplate\.convertAndSend\s*\(\s*["']([^"']+)["']`)
	reAmqpPublish          = relazy.New(`(?:\.Publish|\.PublishWithContext)\s*\(\s*["']([^"']*)["']\s*,\s*["']([^"']+)["']`)
	reAmqpConsume          = relazy.New(`\.Consume\s*\(\s*["']([^"']+)["']`)
	rePikaPublish          = relazy.New(`basic_publish\s*\([^)]*exchange\s*=\s*["']([^"']*)["']`)
	// The default exchange ("") delivers to the queue the routing key names.
	rePikaRoutingKey = relazy.New(`routing_key\s*=\s*["']([^"']+)["']`)
	rePikaConsume    = relazy.New(`basic_consume\s*\([^)]*queue\s*=\s*["']([^"']+)["']`)

	// AWS SQS / SNS patterns
	reSpringSqsListener = relazy.New(`@SqsListener\s*\(\s*["']([^"']+)["']`)
	reSnsPublish        = relazy.New(`(?:snsClient\.publish|sns\.publish)\s*\([^)]*TopicArn\s*[:=]\s*["']([^"']+)["']`)
	// AWS SDK for JavaScript v3: client.send(new SendMessageCommand({ QueueUrl: "..." })).
	reSqsV3Send    = relazy.New(`new\s+(?:SendMessage|SendMessageBatch)Command\s*\(\s*\{[^}]*QueueUrl\s*:\s*["'\x60]([^"'\x60]+)["'\x60]`)
	reSqsV3Receive = relazy.New(`new\s+ReceiveMessageCommand\s*\(\s*\{[^}]*QueueUrl\s*:\s*["'\x60]([^"'\x60]+)["'\x60]`)
	reSnsV3Publish = relazy.New(`new\s+PublishCommand\s*\(\s*\{[^}]*TopicArn\s*:\s*["'\x60]([^"'\x60]+)["'\x60]`)
	reSqsSend      = relazy.New(`(?:sqsClient\.sendMessage|sqs\.send_message|sqs\.SendMessage)\s*\([^)]*(?:QueueUrl|QueueName)\s*[:=]\s*["']([^"']+)["']`)

	// Google Cloud Pub/Sub patterns
	rePubSubPublish = relazy.New(`(?:\.Topic\s*\(\s*["']([^"']+)["']\s*\)\.Publish|publisher\.publish\s*\(\s*["']([^"']+)["'])`)
	rePubSubConsume = relazy.New(`(?:\.Subscription\s*\(\s*["']([^"']+)["']\s*\)\.Receive|subscriber\.subscribe\s*\(\s*["']([^"']+)["'])`)

	// Enclosing function helper
	// ActiveMQ over STOMP (go-stomp, stomp.py, stompjs) and JMS (Spring).
	// STOMP call sites are recognised only with a literal /queue/ or /topic/
	// destination, or a destination= keyword: Send and Subscribe are names too
	// common to claim on their own.
	reStompGoSend      = relazy.New(`\.Send\s*\(\s*"(/(?:queue|topic)/[^"]+)"`)
	reStompGoSubscribe = relazy.New(`\.Subscribe\s*\(\s*"(/(?:queue|topic)/[^"]+)"`)
	reStompPySend      = relazy.New(`\.send\s*\([^)]*destination\s*=\s*["']([^"']+)["']`)
	reStompPySubscribe = relazy.New(`\.subscribe\s*\([^)]*destination\s*=\s*["']([^"']+)["']`)
	reStompJSPublish   = relazy.New(`\.publish\s*\(\s*\{[^}]*destination\s*:\s*["']([^"']+)["']`)
	reStompSubscribe   = relazy.New(`\.subscribe\s*\(\s*["'](/(?:queue|topic)/[^"']+)["']`)
	reJmsListener      = relazy.New(`@JmsListener\s*\(\s*destination\s*=\s*"([^"]+)"`)
	reJmsTemplateSend  = relazy.New(`jmsTemplate\.(?:convertAndSend|send)\s*\(\s*"([^"]+)"`)

	// Celery patterns (Python async task queue)
	// @shared_task, and @<app>.task on any Celery app variable: app,
	// celery, celery_app.
	reCeleryTaskDec  = relazy.New(`^@((?:[A-Za-z_]\w*\.)+task|shared_task)\b(?:\((.*)\))?`)
	reCeleryTaskName = relazy.New(`\bname\s*=\s*["']([^"']+)["']`)
	reCeleryDelay    = relazy.New(`\b([A-Za-z0-9_]+)\.(?:delay|apply_async)\s*\(`)
	reCelerySendTask = relazy.New(`\b(?:app|celery)\.send_task\s*\(\s*["']([^"']+)["']`)

	// BullMQ patterns (Node / TS redis task queue)
	reBullProcess = relazy.New(`\b([a-zA-Z_$][\w$]*)\.process\s*\(\s*['"]([^'"]+)['"]`)
	// A file uses Bull when it imports it; the word "bull" alone is in
	// "bullet" and "bulletin".
	reBullImport = relazy.New(`(?:from\s+|require\s*\(\s*)['"](?:bullmq|bull|@nestjs/bull|@nestjs/bullmq)['"]`)
	// The variables a file holds queues in: `const emails = new Queue(...)`,
	// `this.emails = new Queue(...)`, `@InjectQueue('x') private emails`.
	reBullQueueVar    = relazy.New(`\b([a-zA-Z_$][\w$]*)\s*(?::\s*[\w$<>, ]+)?=\s*new\s+Queue\b`)
	reBullInjectQueue = relazy.New(`@InjectQueue\s*\([^)]*\)\s*(?:(?:private|public|protected|readonly)\s+)*([a-zA-Z_$][\w$]*)`)
	reBullAdd         = relazy.New(`\b([a-zA-Z_$][\w$]*)\.add(?:Bulk)?\s*\(\s*['"]([^'"]+)['"]`)

	// Temporal patterns (Go / TS / Python workflow engine)
	reTemporalGoRegister = relazy.New(`\b(?:w|worker)\.Register(?:Workflow|Activity)(?:WithOptions)?\s*\(\s*([A-Za-z0-9_]+)`)
	reTemporalGoExecute  = relazy.New(`\bworkflow\.(?:ExecuteActivity|ExecuteChildWorkflow)\s*\([^,]+,\s*([A-Za-z0-9_]+)`)
	reTemporalPyDefn     = relazy.New(`^@(workflow|activity)\.defn\b(?:\((.*)\))?`)
	reTemporalPyName     = relazy.New(`\bname\s*=\s*["']([^"']+)["']`)
	rePyClass            = relazy.New(`^class\s+([A-Za-z_]\w*)`)
	// client.execute_workflow(GreetingWorkflow.run, ...) and start_workflow,
	// by the class or by its registered name.
	// Redis pub/sub and streams, and NATS. The method names are generic
	// (publish, subscribe), so these are tried only in a file that names the
	// client library, and only with a literal channel.
	reChanPublish   = relazy.New(`\.(?:publish|Publish)\s*\(\s*(?:ctx\s*,\s*)?["']([^"'\s/]+)["']`)
	reChanSubscribe = relazy.New(`\.(?:p?subscribe|P?Subscribe|QueueSubscribe|queue_subscribe)\s*\(\s*(?:ctx\s*,\s*)?["']([^"'\s/]+)["']`)
	reRedisConvert  = relazy.New(`[Rr]edisTemplate\s*\.\s*convertAndSend\s*\(\s*"([^"]+)"`)
	reRedisTopicObj = relazy.New(`new\s+(?:ChannelTopic|PatternTopic)\s*\(\s*"([^"]+)"`)
	reRedisXAdd     = relazy.New(`\.(?:xadd|XAdd)\s*\(\s*(?:ctx\s*,\s*)?(?:&redis\.XAddArgs\s*\{[^}]*?Stream\s*:\s*)?["']([^"']+)["']`)
	reRedisXRead    = relazy.New(`\.(?:xreadgroup|xread|XReadGroup|XRead)\s*\(.*?(?:Streams\s*:\s*\[\]string\s*\{\s*|streams\s*=\s*\{\s*|\{\s*)["']([^"']+)["']`)

	// A Redis list used as a queue: one side pushes, the other pops. The key
	// is the queue's name. redis-py, go-redis, ioredis, Jedis/Lettuce and
	// StackExchange.Redis spellings.
	reRedisListPush = relazy.New(`\.(?:[rl]push|[RL]Push|[rl]pushx|[RL]PushX|List(?:Right|Left)Push(?:Async)?)\s*\(\s*(?:ctx\s*,\s*)?["']([^"'\s]+)["']`)
	reRedisListPop  = relazy.New(`\.(?:b?[rl]pop|B?[RL]Pop|brpoplpush|BRPopLPush|List(?:Right|Left)Pop(?:Async)?)\s*\(\s*(?:ctx\s*,\s*)?(?:\d+\s*(?:\*\s*[\w.]+)?\s*,\s*)?\[?\s*["']([^"'\s]+)["']`)

	// MQTT (paho in Go/Python/Java, mqtt.js): topics keep their / and the
	// + and # wildcards.
	reMQTTPublish   = relazy.New(`\.(?:publish|Publish)\s*\(\s*["']([^"'\s]+)["']`)
	reMQTTSubscribe = relazy.New(`\.(?:subscribe|Subscribe|message_callback_add)\s*\(\s*["']([^"'\s]+)["']`)
	// socket.io / python-socketio / NestJS gateways.
	reSIOEmit    = relazy.New(`\.(?:emit|to\s*\([^)]*\)\s*\.emit)\s*\(\s*['"]([^'"]+)['"]`)
	reSIOOn      = relazy.New(`(?:\.on|@\w+\.on)\s*\(\s*['"]([^'"]+)['"]`)
	reNestSubMsg = relazy.New(`@SubscribeMessage\s*\(\s*['"]([^'"]+)['"]`)

	reTemporalPyClient  = relazy.New(`\.(?:execute|start)_workflow\s*\(\s*(?:["']([^"']+)["']|([A-Za-z0-9_]+))`)
	reTemporalPyExecute = relazy.New(`\bworkflow\.execute_(?:activity|child_workflow)\s*\(\s*([A-Za-z0-9_]+)`)
	reTemporalTSExecute = relazy.New(`(?:workflowClient\.start|client\.workflow\.start)\s*\(\s*([A-Za-z0-9_]+)`)

	reEnclosingFunc = relazy.New(`(?:func\s+(?:\([^)]+\)\s+)?([A-Za-z0-9_]+)|def\s+([A-Za-z0-9_]+)|public\s+[^\(]+\s+([A-Za-z0-9_]+)\s*\()`)
)

// bullQueueVars is every variable the file holds a Bull queue in.
func bullQueueVars(src string) map[string]bool {
	out := map[string]bool{}
	for _, re := range []*relazy.Regexp{reBullQueueVar, reBullInjectQueue} {
		for _, m := range re.FindAllStringSubmatch(src, -1) {
			out[m[1]] = true
		}
	}
	return out
}

// isBullQueue reports whether a receiver is a queue: one the file assigns a
// Queue to, or one named as a queue. A set, a form or URLSearchParams also
// has add("x"), and none of them is a job.
func isBullQueue(receiver string, vars map[string]bool) bool {
	return vars[receiver] || strings.Contains(strings.ToLower(receiver), "queue")
}

// Extract finds all event bus publications and subscriptions in a source file.
func Extract(filePath string, src []byte) []EventBinding {
	if len(src) == 0 {
		return nil
	}

	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".go", ".java", ".py", ".ts", ".js", ".tsx", ".jsx", ".mjs", ".kt", ".cs", ".rb", ".php":
		// Process supported languages
	default:
		return nil
	}

	lines := strings.Split(string(src), "\n")
	names := &constLookup{lines: lines}
	var bindings []EventBinding
	currentFunc := ""

	// Which broker a generic producer.send("X") call talks to is a property
	// of the file, not of the call: a file that imports a STOMP or ActiveMQ
	// client and no Kafka one is sending to ActiveMQ. Without this every such
	// call was filed under Kafka, and on a real repository all three "Kafka
	// topics" were ActiveMQ queue keys with no consumers.
	lowerSrc := strings.ToLower(string(src))
	// Line i of lowerSrc is line i of src lowered; it gates the
	// case-insensitive context patterns without lowering each line again.
	lowerLines := strings.Split(lowerSrc, "\n")
	usesKafka := strings.Contains(lowerSrc, "kafka")
	usesActiveMQ := strings.Contains(lowerSrc, "activemq") || strings.Contains(lowerSrc, "stomp")
	usesCelery := strings.Contains(lowerSrc, "celery") || strings.Contains(lowerSrc, "shared_task")
	usesBull := reBullImport.MatchString(string(src))
	var queueVars map[string]bool
	var queueNames map[string]string
	if usesBull {
		queueVars = bullQueueVars(string(src))
		queueNames = bullQueueNames(string(src), names)
	}
	// Kafka clients that do not say so in their name.
	namesKafka := usesKafka || strings.Contains(lowerSrc, "sarama") || strings.Contains(lowerSrc, "franz-go") ||
		strings.Contains(lowerSrc, "confluent")
	usesAMQP := strings.Contains(lowerSrc, "amqp") || strings.Contains(lowerSrc, "rabbit")
	usesPubSub := strings.Contains(lowerSrc, "pubsub") && (strings.Contains(lowerSrc, "google") || strings.Contains(lowerSrc, "gcp"))
	usesTemporal := strings.Contains(lowerSrc, "temporal") || strings.Contains(lowerSrc, "cadence")
	usesMQTT := strings.Contains(lowerSrc, "mqtt") || strings.Contains(lowerSrc, "paho")
	usesSIO := strings.Contains(lowerSrc, "socket.io") || strings.Contains(lowerSrc, "socketio") ||
		strings.Contains(lowerSrc, "socket_io") || strings.Contains(lowerSrc, "@websocketgateway")
	var sockets map[string]bool
	if usesSIO {
		sockets = socketVars(string(src))
	}
	usesRedis := mentionsRedis(lowerSrc)
	usesNATS := strings.Contains(lowerSrc, "nats")
	kafkaTemplates := map[string]bool{}
	if usesKafka {
		for _, m := range reKafkaTemplateVar.FindAllStringSubmatch(string(src), -1) {
			kafkaTemplates[m[1]] = true
		}
	}
	genericBroker := BrokerKafka
	if usesActiveMQ && !usesKafka {
		genericBroker = BrokerActiveMQ
	}
	currentCtx := ""
	// A task or workflow decorator names the definition that follows it, so
	// the binding waits for that definition's line and name.
	pendingCelery, pendingCeleryName, pendingCeleryLine := false, "", 0
	pendingTemporal, pendingTemporalName := false, ""

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		lineNum := i + 1
		if commentLine(ext, trimmed) {
			continue
		}
		// on is the object the pattern's method is called on, in this line.
		on := func(re *relazy.Regexp) []string {
			m := re.FindStringIndex(line)
			if m == nil {
				return nil
			}
			if line[m[0]] == '@' {
				// @sio.on("x"): the pattern starts at the decorator's object.
				name, _, _ := strings.Cut(line[m[0]+1:], ".")
				return []string{name}
			}
			return callChain(lines, i, m[0])
		}
		// Every broker pattern below matches a quoted topic, queue or
		// destination, and most lines of code contain no quote at all. The
		// patterns are tried only on lines that have one: the same answer,
		// at a fraction of the cost (they were 15% of indexing CPU).
		quoted := strings.ContainsAny(trimmed, "\"'")
		lowerTrimmed := ""
		if i < len(lowerLines) {
			lowerTrimmed = strings.TrimSpace(lowerLines[i])
		}

		// Track current function scope
		if m := enclosingFunc(trimmed); len(m) > 0 {
			for j := 1; j < len(m); j++ {
				if m[j] != "" {
					currentFunc = m[j]
					break
				}
			}
			if pendingCelery && currentFunc != "" {
				// task.delay() names the function and send_task("x") the
				// registered name; the task consumes both.
				// The topic node sits on the decorator's line, not the
				// function's: a task and its function share a name, and two
				// definitions of one name on one line cannot be told apart
				// by path and line.
				bindings = append(bindings, celeryConsume(currentFunc, currentFunc, pendingCeleryLine))
				if pendingCeleryName != "" && pendingCeleryName != currentFunc {
					bindings = append(bindings, celeryConsume(pendingCeleryName, currentFunc, pendingCeleryLine))
				}
				pendingCelery, pendingCeleryName = false, ""
			}
			if pendingTemporal && currentFunc != "" {
				bindings = append(bindings, temporalConsume(pendingTemporalName, currentFunc, lineNum))
				pendingTemporal, pendingTemporalName = false, ""
			}
		} else if pendingTemporal && ext == ".py" {
			// @workflow.defn decorates a class; the workflow is the class.
			if m := rePyClass.FindStringSubmatch(trimmed); m != nil {
				currentFunc = m[1]
				bindings = append(bindings, temporalConsume(pendingTemporalName, m[1], lineNum))
				pendingTemporal, pendingTemporalName = false, ""
			}
		}

		if (strings.Contains(lowerTrimmed, "producer") || strings.Contains(lowerTrimmed, "kafka.writer")) &&
			reProducerCtx.MatchString(trimmed) {
			currentCtx = "producer"
		}
		if (strings.Contains(lowerTrimmed, "consumer") || strings.Contains(lowerTrimmed, "readerconfig") ||
			strings.Contains(lowerTrimmed, "kafka.reader")) && reConsumerCtx.MatchString(trimmed) {
			currentCtx = "consumer"
		}

		// 1. Kafka Checks
		if m := quotedFind(reSpringKafkaListener, trimmed, quoted); len(m) > 1 {
			bindings = append(bindings, EventBinding{
				Broker:     BrokerKafka,
				Direction:  DirectionConsume,
				Topic:      m[1],
				Function:   currentFunc,
				Line:       lineNum,
				Confidence: model.ConfidenceHigh,
				EdgeKind:   model.EdgeConsumes,
			})
		}
		if m := quotedFind(reTemplateSend, trimmed, quoted); len(m) > 2 && kafkaTemplates[m[1]] && m[1] != "kafkaTemplate" {
			bindings = append(bindings, EventBinding{
				Broker: BrokerKafka, Direction: DirectionPublish, Topic: m[2], Function: currentFunc,
				Line: lineNum, Confidence: model.ConfidenceHigh, EdgeKind: model.EdgePublishes,
			})
		}
		if m := quotedFind(rePyKafkaConsumer, trimmed, quoted); len(m) > 1 {
			bindings = append(bindings, EventBinding{
				Broker: BrokerKafka, Direction: DirectionConsume, Topic: m[1], Function: currentFunc,
				Line: lineNum, Confidence: model.ConfidenceHigh, EdgeKind: model.EdgeConsumes,
			})
		}
		if m := quotedFind(reSqsV3Send, trimmed, quoted); len(m) > 1 {
			bindings = append(bindings, EventBinding{
				Broker: BrokerSQS, Direction: DirectionPublish, Topic: cleanQueueName(m[1]), Function: currentFunc,
				Line: lineNum, Confidence: model.ConfidenceHigh, EdgeKind: model.EdgePublishes,
			})
		}
		if m := quotedFind(reSqsV3Receive, trimmed, quoted); len(m) > 1 {
			bindings = append(bindings, EventBinding{
				Broker: BrokerSQS, Direction: DirectionConsume, Topic: cleanQueueName(m[1]), Function: currentFunc,
				Line: lineNum, Confidence: model.ConfidenceHigh, EdgeKind: model.EdgeConsumes,
			})
		}
		if m := quotedFind(reSnsV3Publish, trimmed, quoted); len(m) > 1 {
			bindings = append(bindings, EventBinding{
				Broker: BrokerSNS, Direction: DirectionPublish, Topic: cleanTopicArn(m[1]), Function: currentFunc,
				Line: lineNum, Confidence: model.ConfidenceHigh, EdgeKind: model.EdgePublishes,
			})
		}
		if m := quotedFind(reSpringKafkaSend, trimmed, quoted); len(m) > 1 {
			bindings = append(bindings, EventBinding{
				Broker:     BrokerKafka,
				Direction:  DirectionPublish,
				Topic:      m[1],
				Function:   currentFunc,
				Line:       lineNum,
				Confidence: model.ConfidenceHigh,
				EdgeKind:   model.EdgePublishes,
			})
		}
		if m := quotedFind(reSaramaProducer, trimmed, quoted); len(m) > 1 {
			bindings = append(bindings, EventBinding{
				Broker:     BrokerKafka,
				Direction:  DirectionPublish,
				Topic:      m[1],
				Function:   currentFunc,
				Line:       lineNum,
				Confidence: model.ConfidenceHigh,
				EdgeKind:   model.EdgePublishes,
			})
		}
		if m := quotedFind(reKafkaGoWriter, trimmed, quoted); len(m) > 1 {
			bindings = append(bindings, EventBinding{
				Broker:     BrokerKafka,
				Direction:  DirectionPublish,
				Topic:      m[1],
				Function:   currentFunc,
				Line:       lineNum,
				Confidence: model.ConfidenceHigh,
				EdgeKind:   model.EdgePublishes,
			})
		}
		if m := quotedFind(reKafkaGoReader, trimmed, quoted); len(m) > 1 {
			bindings = append(bindings, EventBinding{
				Broker:     BrokerKafka,
				Direction:  DirectionConsume,
				Topic:      m[1],
				Function:   currentFunc,
				Line:       lineNum,
				Confidence: model.ConfidenceHigh,
				EdgeKind:   model.EdgeConsumes,
			})
		}
		if currentCtx != "" {
			if m := quotedFind(reTopicField, trimmed, quoted); len(m) > 1 {
				dir := DirectionPublish
				edge := model.EdgePublishes
				if currentCtx == "consumer" {
					dir = DirectionConsume
					edge = model.EdgeConsumes
				}
				conf := model.ConfidenceHigh
				if !namesKafka {
					// Another broker's producer has a topic too.
					conf = model.ConfidenceMedium
				}
				bindings = append(bindings, EventBinding{
					Broker:     BrokerKafka,
					Direction:  dir,
					Topic:      m[1],
					Function:   currentFunc,
					Line:       lineNum,
					Confidence: conf,
					EdgeKind:   edge,
				})
			}
		}
		if strings.Contains(trimmed, "}") {
			currentCtx = ""
		}
		if m := quotedFind(reKafkaJSSend, trimmed, quoted); len(m) > 1 {
			bindings = append(bindings, EventBinding{
				Broker:     BrokerKafka,
				Direction:  DirectionPublish,
				Topic:      m[1],
				Function:   currentFunc,
				Line:       lineNum,
				Confidence: model.ConfidenceHigh,
				EdgeKind:   model.EdgePublishes,
			})
		}
		if m := quotedFind(reKafkaJSSubscribe, trimmed, quoted); len(m) > 1 {
			bindings = append(bindings, EventBinding{
				Broker:     BrokerKafka,
				Direction:  DirectionConsume,
				Topic:      m[1],
				Function:   currentFunc,
				Line:       lineNum,
				Confidence: model.ConfidenceHigh,
				EdgeKind:   model.EdgeConsumes,
			})
		}
		if m := quotedFind(rePythonKafkaSend, trimmed, quoted); len(m) > 1 && !reStompPySend.MatchString(trimmed) &&
			// client.send("x") is any client's; it is a topic only beside the
			// broker's name.
			(namesKafka || usesActiveMQ || !strings.HasPrefix(m[0], "client")) {
			bindings = append(bindings, EventBinding{
				Broker:     genericBroker,
				Direction:  DirectionPublish,
				Topic:      m[1],
				Function:   currentFunc,
				Line:       lineNum,
				Confidence: model.ConfidenceMedium,
				EdgeKind:   model.EdgePublishes,
			})
		}

		// 2. RabbitMQ / AMQP Checks
		if m := quotedFind(reSpringRabbitListener, trimmed, quoted); len(m) > 1 {
			bindings = append(bindings, EventBinding{
				Broker:     BrokerRabbitMQ,
				Direction:  DirectionConsume,
				Topic:      m[1],
				Function:   currentFunc,
				Line:       lineNum,
				Confidence: model.ConfidenceHigh,
				EdgeKind:   model.EdgeConsumes,
			})
		}
		if m := quotedFind(reRabbitTemplateSend, trimmed, quoted); len(m) > 1 {
			bindings = append(bindings, EventBinding{
				Broker:     BrokerRabbitMQ,
				Direction:  DirectionPublish,
				Topic:      m[1],
				Function:   currentFunc,
				Line:       lineNum,
				Confidence: model.ConfidenceHigh,
				EdgeKind:   model.EdgePublishes,
			})
		}
		amqpNode := false
		if ext == ".js" || ext == ".ts" || ext == ".mjs" || ext == ".tsx" || ext == ".jsx" {
			found := amqplibBindings(lines, i, currentFunc, usesAMQP, names)
			amqpNode = len(found) > 0
			bindings = append(bindings, found...)
		}
		if usesKafka && ext == ".py" {
			bindings = append(bindings, pyKafkaBindings(lines, i, currentFunc, names)...)
		}
		// Publish and Consume are other buses' words too: the file names the
		// protocol, or the object is a channel.
		if m := quotedFind(reAmqpConsume, trimmed, quoted); len(m) > 1 && (usesAMQP || onChannel(on(reAmqpConsume))) {
			bindings = append(bindings, EventBinding{
				Broker:     BrokerRabbitMQ,
				Direction:  DirectionConsume,
				Topic:      m[1],
				Function:   currentFunc,
				Line:       lineNum,
				Confidence: model.ConfidenceHigh,
				EdgeKind:   model.EdgeConsumes,
			})
		}
		if m := quotedFind(reAmqpPublish, trimmed, quoted); len(m) > 2 && (usesAMQP && !inProcess(on(reAmqpPublish)) || onChannel(on(reAmqpPublish))) {
			topic := m[1]
			if topic == "" {
				topic = m[2]
			}
			bindings = append(bindings, EventBinding{
				Broker:     BrokerRabbitMQ,
				Direction:  DirectionPublish,
				Topic:      topic,
				Function:   currentFunc,
				Line:       lineNum,
				Confidence: model.ConfidenceHigh,
				EdgeKind:   model.EdgePublishes,
			})
		}
		if m := quotedFind(rePikaPublish, trimmed, quoted); len(m) > 1 && (m[1] != "" || rePikaRoutingKey.MatchString(trimmed)) {
			topic := m[1]
			if topic == "" {
				topic = rePikaRoutingKey.FindStringSubmatch(trimmed)[1]
			}
			bindings = append(bindings, EventBinding{
				Broker:     BrokerRabbitMQ,
				Direction:  DirectionPublish,
				Topic:      topic,
				Function:   currentFunc,
				Line:       lineNum,
				Confidence: model.ConfidenceHigh,
				EdgeKind:   model.EdgePublishes,
			})
		}
		if m := quotedFind(rePikaConsume, trimmed, quoted); len(m) > 1 {
			bindings = append(bindings, EventBinding{
				Broker:     BrokerRabbitMQ,
				Direction:  DirectionConsume,
				Topic:      m[1],
				Function:   currentFunc,
				Line:       lineNum,
				Confidence: model.ConfidenceHigh,
				EdgeKind:   model.EdgeConsumes,
			})
		}

		// 3. AWS SQS / SNS Checks
		if m := quotedFind(reSpringSqsListener, trimmed, quoted); len(m) > 1 {
			bindings = append(bindings, EventBinding{
				Broker:     BrokerSQS,
				Direction:  DirectionConsume,
				Topic:      m[1],
				Function:   currentFunc,
				Line:       lineNum,
				Confidence: model.ConfidenceHigh,
				EdgeKind:   model.EdgeConsumes,
			})
		}
		if m := quotedFind(reSqsSend, trimmed, quoted); len(m) > 1 {
			bindings = append(bindings, EventBinding{
				Broker:     BrokerSQS,
				Direction:  DirectionPublish,
				Topic:      cleanQueueName(m[1]),
				Function:   currentFunc,
				Line:       lineNum,
				Confidence: model.ConfidenceHigh,
				EdgeKind:   model.EdgePublishes,
			})
		}
		if m := quotedFind(reSnsPublish, trimmed, quoted); len(m) > 1 {
			bindings = append(bindings, EventBinding{
				Broker:     BrokerSNS,
				Direction:  DirectionPublish,
				Topic:      cleanTopicArn(m[1]),
				Function:   currentFunc,
				Line:       lineNum,
				Confidence: model.ConfidenceHigh,
				EdgeKind:   model.EdgePublishes,
			})
		}

		// 4. GCP Pub/Sub Checks
		// publisher.publish("x") is a Redis or an in-process publisher as often.
		if m := quotedFind(rePubSubPublish, trimmed, quoted); len(m) > 1 && (m[1] != "" || usesPubSub) {
			topic := m[1]
			if topic == "" && len(m) > 2 {
				topic = m[2]
			}
			bindings = append(bindings, EventBinding{
				Broker:     BrokerPubSub,
				Direction:  DirectionPublish,
				Topic:      topic,
				Function:   currentFunc,
				Line:       lineNum,
				Confidence: model.ConfidenceHigh,
				EdgeKind:   model.EdgePublishes,
			})
		}
		if m := quotedFind(rePubSubConsume, trimmed, quoted); len(m) > 1 && (m[1] != "" || usesPubSub) {
			sub := m[1]
			if sub == "" && len(m) > 2 {
				sub = m[2]
			}
			bindings = append(bindings, EventBinding{
				Broker:     BrokerPubSub,
				Direction:  DirectionConsume,
				Topic:      sub,
				Function:   currentFunc,
				Line:       lineNum,
				Confidence: model.ConfidenceHigh,
				EdgeKind:   model.EdgeConsumes,
			})
		}

		// 5. ActiveMQ: STOMP and JMS
		amq := func(re *relazy.Regexp, dir Direction, kind model.EdgeKind) {
			if m := re.FindStringSubmatch(trimmed); len(m) > 1 {
				bindings = append(bindings, EventBinding{
					Broker: BrokerActiveMQ, Direction: dir, Topic: m[1], Function: currentFunc,
					Line: lineNum, Confidence: model.ConfidenceHigh, EdgeKind: kind,
				})
			}
		}
		amq(reStompGoSend, DirectionPublish, model.EdgePublishes)
		amq(reStompGoSubscribe, DirectionConsume, model.EdgeConsumes)
		amq(reStompPySend, DirectionPublish, model.EdgePublishes)
		amq(reStompPySubscribe, DirectionConsume, model.EdgeConsumes)
		amq(reStompJSPublish, DirectionPublish, model.EdgePublishes)
		if !quoted || !reStompPySubscribe.MatchString(trimmed) {
			amq(reStompSubscribe, DirectionConsume, model.EdgeConsumes)
		}
		amq(reJmsListener, DirectionConsume, model.EdgeConsumes)
		amq(reJmsTemplateSend, DirectionPublish, model.EdgePublishes)

		// 6a. MQTT topics, and socket.io / gateway messages.
		if quoted && usesMQTT && !usesRedis && !usesNATS {
			for _, x := range []struct {
				re   *relazy.Regexp
				dir  Direction
				kind model.EdgeKind
			}{{reMQTTPublish, DirectionPublish, model.EdgePublishes}, {reMQTTSubscribe, DirectionConsume, model.EdgeConsumes}} {
				if m := x.re.FindStringSubmatch(trimmed); len(m) > 1 && !inProcess(on(x.re)) {
					bindings = append(bindings, EventBinding{Broker: BrokerMQTT, Direction: x.dir, Topic: m[1], Function: currentFunc,
						Line: lineNum, Confidence: model.ConfidenceHigh, EdgeKind: x.kind})
				}
			}
		}
		if quoted && usesSIO {
			if m := reSIOEmit.FindStringSubmatch(trimmed); len(m) > 1 && !sioReserved[m[1]] && onSocket(on(reSIOEmit), sockets) {
				bindings = append(bindings, EventBinding{Broker: BrokerSocketIO, Direction: DirectionPublish, Topic: m[1], Function: currentFunc,
					Line: lineNum, Confidence: model.ConfidenceHigh, EdgeKind: model.EdgePublishes})
			}
			for _, re := range []*relazy.Regexp{reSIOOn, reNestSubMsg} {
				if m := re.FindStringSubmatch(trimmed); len(m) > 1 && !sioReserved[m[1]] && (re == reNestSubMsg || onSocket(on(re), sockets)) {
					bindings = append(bindings, EventBinding{Broker: BrokerSocketIO, Direction: DirectionConsume, Topic: m[1], Function: currentFunc,
						Line: lineNum, Confidence: model.ConfidenceHigh, EdgeKind: model.EdgeConsumes})
				}
			}
		}

		// 6b. Redis pub/sub and streams, NATS subjects.
		if quoted && !amqpNode && (usesRedis || usesNATS) && !strings.Contains(trimmed, "/queue/") && !strings.Contains(trimmed, "/topic/") {
			broker := BrokerRedis
			if usesNATS && (!usesRedis || strings.Contains(lowerTrimmed, "nats") || strings.Contains(lowerTrimmed, "nc.") || strings.Contains(lowerTrimmed, "js.")) {
				broker = BrokerNATS
			}
			ch := func(re *relazy.Regexp, b Broker, dir Direction, kind model.EdgeKind) {
				if m := re.FindStringSubmatch(trimmed); len(m) > 1 {
					bindings = append(bindings, EventBinding{
						Broker: b, Direction: dir, Topic: m[1], Function: currentFunc,
						Line: lineNum, Confidence: model.ConfidenceHigh, EdgeKind: kind,
					})
				}
			}
			pubsub := usesPubSub && (rePubSubPublish.MatchString(trimmed) || rePubSubConsume.MatchString(trimmed))
			if !pubsub && !inProcess(on(reChanPublish)) && !reStompJSPublish.MatchString(trimmed) {
				ch(reChanPublish, broker, DirectionPublish, model.EdgePublishes)
			}
			if !pubsub && !inProcess(on(reChanSubscribe)) && !reStompPySubscribe.MatchString(trimmed) {
				ch(reChanSubscribe, broker, DirectionConsume, model.EdgeConsumes)
			}
			if usesRedis {
				ch(reRedisConvert, BrokerRedis, DirectionPublish, model.EdgePublishes)
				ch(reRedisTopicObj, BrokerRedis, DirectionConsume, model.EdgeConsumes)
				ch(reRedisXAdd, BrokerRedis, DirectionPublish, model.EdgePublishes)
				ch(reRedisXRead, BrokerRedis, DirectionConsume, model.EdgeConsumes)
				ch(reRedisListPush, BrokerRedis, DirectionPublish, model.EdgePublishes)
				ch(reRedisListPop, BrokerRedis, DirectionConsume, model.EdgeConsumes)
			}
		}

		// 7. Celery task queues (Python)
		if usesCelery && ext == ".py" {
			if m := reCeleryTaskDec.FindStringSubmatch(trimmed); len(m) > 0 {
				pendingCelery, pendingCeleryName, pendingCeleryLine = true, "", lineNum
				if len(m) > 2 && m[2] != "" {
					if nm := reCeleryTaskName.FindStringSubmatch(m[2]); len(nm) > 1 {
						pendingCeleryName = nm[1]
					}
				}
			}
			if m := reCeleryDelay.FindStringSubmatch(trimmed); len(m) > 1 {
				task := m[1]
				if task != "time" && task != "asyncio" && task != "sleep" {
					bindings = append(bindings, EventBinding{
						Broker:     BrokerCelery,
						Direction:  DirectionPublish,
						Topic:      task,
						Function:   currentFunc,
						Line:       lineNum,
						Confidence: model.ConfidenceHigh,
						EdgeKind:   model.EdgePublishes,
					})
				}
			}
			if m := reCelerySendTask.FindStringSubmatch(trimmed); len(m) > 1 {
				bindings = append(bindings, EventBinding{
					Broker:     BrokerCelery,
					Direction:  DirectionPublish,
					Topic:      m[1],
					Function:   currentFunc,
					Line:       lineNum,
					Confidence: model.ConfidenceHigh,
					EdgeKind:   model.EdgePublishes,
				})
			}
		}

		// 7. BullMQ task queues (JS/TS)
		if usesBull && (ext == ".ts" || ext == ".js") {
			for _, re := range []*relazy.Regexp{reBullWorkerNamed, reBullProcessor} {
				if !strings.Contains(line, "Worker") && !strings.Contains(line, "@Processor") {
					break
				}
				// A worker_threads Worker takes a file.
				if q, sure, ok := names.at(re.FindStringSubmatch(callText(lines, i)), 1); ok && q != "" && !strings.Contains(q, "/") {
					bindings = append(bindings, clientBinding(BrokerBullMQ, DirectionConsume, q, currentFunc, lineNum, sure))
				}
			}
			if m := reBullProcess.FindStringSubmatch(trimmed); len(m) > 2 && isBullQueue(m[1], queueVars) {
				topic, conf := bullTopic(m[1], queueNames)
				bindings = append(bindings, EventBinding{
					Broker:     BrokerBullMQ,
					Direction:  DirectionConsume,
					Topic:      topic,
					Function:   currentFunc,
					Line:       lineNum,
					Confidence: conf,
					EdgeKind:   model.EdgeConsumes,
				})
			}
			if m := reBullAdd.FindStringSubmatch(trimmed); len(m) > 2 {
				receiver := m[1]
				if isBullQueue(receiver, queueVars) {
					topic, conf := bullTopic(receiver, queueNames)
					bindings = append(bindings, EventBinding{
						Broker:     BrokerBullMQ,
						Direction:  DirectionPublish,
						Topic:      topic,
						Function:   currentFunc,
						Line:       lineNum,
						Confidence: conf,
						EdgeKind:   model.EdgePublishes,
					})
				}
			}
		}

		// 8. Temporal workflows and activities
		if usesTemporal {
			if m := reTemporalGoRegister.FindStringSubmatch(trimmed); len(m) > 1 {
				bindings = append(bindings, EventBinding{
					Broker:     BrokerTemporal,
					Direction:  DirectionConsume,
					Topic:      m[1],
					Function:   currentFunc,
					Line:       lineNum,
					Confidence: model.ConfidenceHigh,
					EdgeKind:   model.EdgeConsumes,
				})
			}
			if m := reTemporalGoExecute.FindStringSubmatch(trimmed); len(m) > 1 {
				bindings = append(bindings, EventBinding{
					Broker:     BrokerTemporal,
					Direction:  DirectionPublish,
					Topic:      m[1],
					Function:   currentFunc,
					Line:       lineNum,
					Confidence: model.ConfidenceHigh,
					EdgeKind:   model.EdgePublishes,
				})
			}
			if m := reTemporalPyDefn.FindStringSubmatch(trimmed); m != nil && ext == ".py" {
				pendingTemporal, pendingTemporalName = true, ""
				if nm := reTemporalPyName.FindStringSubmatch(m[2]); nm != nil {
					pendingTemporalName = nm[1]
				}
			}
			if m := reTemporalPyClient.FindStringSubmatch(trimmed); m != nil && ext == ".py" {
				bindings = append(bindings, EventBinding{
					Broker:     BrokerTemporal,
					Direction:  DirectionPublish,
					Topic:      m[1] + m[2],
					Function:   currentFunc,
					Line:       lineNum,
					Confidence: model.ConfidenceHigh,
					EdgeKind:   model.EdgePublishes,
				})
			}
			if m := reTemporalPyExecute.FindStringSubmatch(trimmed); len(m) > 1 {
				bindings = append(bindings, EventBinding{
					Broker:     BrokerTemporal,
					Direction:  DirectionPublish,
					Topic:      m[1],
					Function:   currentFunc,
					Line:       lineNum,
					Confidence: model.ConfidenceHigh,
					EdgeKind:   model.EdgePublishes,
				})
			}
			if m := reTemporalTSExecute.FindStringSubmatch(trimmed); len(m) > 1 {
				bindings = append(bindings, EventBinding{
					Broker:     BrokerTemporal,
					Direction:  DirectionPublish,
					Topic:      m[1],
					Function:   currentFunc,
					Line:       lineNum,
					Confidence: model.ConfidenceHigh,
					EdgeKind:   model.EdgePublishes,
				})
			}
		}
	}

	if usesKafka {
		bindings = append(bindings, kafkaConstantTopics(lines, lowerLines)...)
	}
	bindings = append(bindings, dispatchBindings(ext, string(src), lines)...)
	return dedupeBindings(bindings)
}

// dedupeBindings drops a binding that repeats an earlier one: the same
// broker, direction, topic, function and line. Two patterns can recognise one
// call site (`&kafka.Writer{Topic: "orders"}` is both a kafka-go writer and a
// Topic field in a producer's context), and the repeat became a second,
// identical edge that the store refused, failing the whole file. The first is
// kept, at the higher of the two confidences.
func dedupeBindings(in []EventBinding) []EventBinding {
	if len(in) < 2 {
		return in
	}
	type key struct {
		broker    Broker
		direction Direction
		topic     string
		function  string
		srcFQN    string
		line      int
		edge      model.EdgeKind
	}
	at := make(map[key]int, len(in))
	out := in[:0:0]
	for _, b := range in {
		k := key{b.Broker, b.Direction, b.Topic, b.Function, b.SrcSymbolFQN, b.Line, b.EdgeKind}
		if i, dup := at[k]; dup {
			if b.Confidence.Rank() > out[i].Confidence.Rank() {
				out[i].Confidence = b.Confidence
			}
			continue
		}
		at[k] = len(out)
		out = append(out, b)
	}
	return out
}

func cleanQueueName(urlOrName string) string {
	parts := strings.Split(urlOrName, "/")
	return parts[len(parts)-1]
}

func cleanTopicArn(arn string) string {
	parts := strings.Split(arn, ":")
	return parts[len(parts)-1]
}

func celeryConsume(topic, fn string, line int) EventBinding {
	return EventBinding{
		Broker: BrokerCelery, Direction: DirectionConsume, Topic: topic, Function: fn,
		Line: line, Confidence: model.ConfidenceHigh, EdgeKind: model.EdgeConsumes,
	}
}

// temporalConsume is a workflow or activity definition, under its registered
// name when the decorator gives one.
func temporalConsume(name, fn string, line int) EventBinding {
	topic := fn
	if name != "" {
		topic = name
	}
	return EventBinding{
		Broker: BrokerTemporal, Direction: DirectionConsume, Topic: topic, Function: fn,
		Line: line, Confidence: model.ConfidenceHigh, EdgeKind: model.EdgeConsumes,
	}
}

// quotedFind is re.FindStringSubmatch for a pattern that cannot match a line
// without a quote character: quoted says whether the line has one.
func quotedFind(re *relazy.Regexp, line string, quoted bool) []string {
	if !quoted {
		return nil
	}
	return re.FindStringSubmatch(line)
}

// enclosingFunc is reEnclosingFunc.FindStringSubmatch, tried only on a line
// containing one of the keywords every alternative of the pattern requires.
func enclosingFunc(line string) []string {
	if !strings.Contains(line, "func") && !strings.Contains(line, "def") && !strings.Contains(line, "public") {
		return nil
	}
	return reEnclosingFunc.FindStringSubmatch(line)
}

// sioReserved are socket.io's own lifecycle events, not messages between
// services.
var sioReserved = map[string]bool{
	"connection": true, "connect": true, "disconnect": true, "disconnecting": true,
	"error": true, "connect_error": true, "reconnect": true, "message": true,
	"close": true, "open": true, "ping": true, "pong": true, "data": true, "end": true,
}
