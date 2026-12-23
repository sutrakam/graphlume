package events

import "testing"

func kafkaSites(t *testing.T, path, src string) map[string]EventBinding {
	t.Helper()
	out := map[string]EventBinding{}
	for _, b := range Extract(path, []byte(src)) {
		if b.Broker == BrokerKafka {
			out[string(b.Direction)+" "+b.Topic] = b
		}
	}
	return out
}

// The three spellings the OpenTelemetry demo uses for one topic, each a name
// declared in the same file with "orders" as its value or its default.
func TestKafkaTopicThroughASameFileConstant(t *testing.T) {
	cases := []struct {
		name, path, src, want string
		line                  int
	}{
		{"C# static field with an environment default", "Consumer.cs",
			"using Confluent.Kafka;\nclass Consumer {\n" +
				"    private static readonly string TopicName = Environment.GetEnvironmentVariable(\"KAFKA_TOPIC\") ?? \"orders\";\n" +
				"    void Start() {\n        _consumer.Subscribe(TopicName);\n    }\n}\n",
			"consume orders", 5},
		{"Kotlin top-level val with an environment default", "main.kt",
			"import org.apache.kafka.clients.consumer.KafkaConsumer\n" +
				"val topic: String = System.getenv(\"KAFKA_TOPIC\") ?: \"orders\"\n" +
				"fun main() {\n    KafkaConsumer<String, ByteArray>(props).use { consumer ->\n        consumer.subscribe(listOf(topic))\n    }\n}\n",
			"consume orders", 5},
		{"Kotlin subscribe on an implicit receiver", "apply.kt",
			"import org.apache.kafka.clients.consumer.KafkaConsumer\n" +
				"val topic: String = System.getenv(\"KAFKA_TOPIC\") ?: \"orders\"\n" +
				"fun make() = KafkaConsumer<String, ByteArray>(props).apply {\n        subscribe(listOf(topic))\n}\n",
			"consume orders", 4},
		{"Go package variable set by a helper that returns the default", "producer.go",
			"package kafka\n\nimport \"github.com/IBM/sarama\"\n\nvar (\n\tTopic = getTopic()\n)\n\n" +
				"func getTopic() string {\n\tif topic := os.Getenv(\"KAFKA_TOPIC\"); topic != \"\" {\n\t\treturn topic\n\t}\n\treturn \"orders\"\n}\n\n" +
				"func send(p sarama.AsyncProducer) {\n\tp.Input() <- &sarama.ProducerMessage{\n\t\tTopic: Topic,\n\t}\n}\n",
			"publish orders", 18},
		{"Python constant", "worker.py",
			"from kafka import KafkaConsumer, KafkaProducer\nTOPIC = 'orders'\n\ndef run():\n    consumer = KafkaConsumer(TOPIC, group_id='g')\n",
			"consume orders", 5},
		{"Python environment default", "pub.py",
			"import os\nfrom kafka import KafkaProducer\nTOPIC = os.getenv('KAFKA_TOPIC', 'orders')\n\ndef pub(producer, v):\n    producer.send(TOPIC, v)\n",
			"publish orders", 6},
		{"JavaScript environment default", "pub.js",
			"const { Kafka } = require('kafkajs')\nconst topic = process.env.KAFKA_TOPIC || 'orders'\nasync function pub() {\n  await producer.send({\n    topic: topic,\n    messages: [],\n  })\n}\n",
			"publish orders", 5},
		{"Java constant in a ProducerRecord", "Pub.java",
			"import org.apache.kafka.clients.producer.ProducerRecord;\nclass Pub {\n    private static final String TOPIC = \"orders\";\n    void pub() {\n        producer.send(new ProducerRecord<>(TOPIC, key, value));\n    }\n}\n",
			"publish orders", 5},
	}
	for _, c := range cases {
		got := kafkaSites(t, c.path, c.src)
		b, ok := got[c.want]
		if !ok {
			t.Errorf("%s: want %q, got %v", c.name, c.want, got)
			continue
		}
		if b.Line != c.line {
			t.Errorf("%s: line %d, want %d", c.name, b.Line, c.line)
		}
		if b.Confidence != "medium" {
			t.Errorf("%s: a topic read through a name is medium, got %s", c.name, b.Confidence)
		}
	}
}

// A name the file does not give a string, a name given two, and a file that
// never mentions Kafka produce nothing: no topic is made up from a variable's
// spelling.
func TestKafkaTopicConstantIsNotGuessed(t *testing.T) {
	for name, src := range map[string]string{
		"parameter":  "from kafka import KafkaConsumer\ndef run(topic):\n    c = KafkaConsumer(topic)\n",
		"two values": "from kafka import KafkaConsumer\nTOPIC = 'a'\nTOPIC = 'b'\ndef run():\n    c = KafkaConsumer(TOPIC)\n",
		"imported":   "from kafka import KafkaConsumer\nfrom settings import TOPIC\ndef run():\n    c = KafkaConsumer(TOPIC)\n",
		"not kafka":  "TOPIC = 'orders'\ndef run(bus):\n    bus.subscribe(TOPIC)\n",
	} {
		if got := kafkaSites(t, "a.py", src); len(got) != 0 {
			t.Errorf("%s: unexpected %v", name, got)
		}
	}
}

// A literal topic keeps its high confidence and is not reported twice.
func TestKafkaLiteralTopicUnchangedByConstants(t *testing.T) {
	src := "from kafka import KafkaConsumer\nTOPIC = 'orders'\ndef run():\n    c = KafkaConsumer('orders')\n"
	got := kafkaSites(t, "a.py", src)
	if len(got) != 1 || got["consume orders"].Confidence != "high" {
		t.Errorf("got %v", got)
	}
}
