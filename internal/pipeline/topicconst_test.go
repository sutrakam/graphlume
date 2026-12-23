package pipeline

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// kafkaConstantTree is the OpenTelemetry demo's shape: checkout/main.go
// produces with `Topic: kafka.Topic`, and package kafka gives Topic the
// default "orders" through getTopic. A kafka-go reader names "orders" as a
// literal, so the topic has a node. withImport false drops the import that
// says which package kafka is.
func kafkaConstantTree(withImport bool) map[string]string {
	imp := "\t\"example.com/demo/checkout/kafka\"\n"
	if !withImport {
		imp = ""
	}
	return map[string]string{
		"go.mod": "module example.com/demo\n\ngo 1.22\n",
		"checkout/kafka/producer.go": `package kafka

import "os"

var (
	Topic = getTopic()
)

func getTopic() string {
	if topic := os.Getenv("KAFKA_TOPIC"); topic != "" {
		return topic
	}
	return "orders"
}
`,
		"checkout/main.go": `package main

import (
	"github.com/IBM/sarama"
` + imp + `)

func sendToPostProcessor(p sarama.AsyncProducer, message []byte) {
	msg := sarama.ProducerMessage{
		Topic: kafka.Topic,
		Value: sarama.ByteEncoder(message),
	}
	p.Input() <- &msg
}
`,
		"accounting/reader.go": `package accounting

func consume() {
	r := kafka.NewReader(kafka.ReaderConfig{Topic: "orders"})
	_ = r
}
`,
	}
}

func kafkaEdges(t *testing.T, files map[string]string) []string {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, files)
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	for i := 0; i < 2; i++ { // the pass is idempotent
		if _, err := BindConstantTopics(ctx, reg, runID); err != nil {
			t.Fatal(err)
		}
	}
	topo, err := reg.EventTopologyReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, tp := range topo {
		for _, p := range tp.Producers {
			out = append(out, "produce "+tp.Topic+" "+p.FilePath+":"+itoa(p.Line)+" "+p.SymbolName)
		}
		for _, c := range tp.Consumers {
			out = append(out, "consume "+tp.Topic+" "+c.FilePath+":"+itoa(c.Line))
		}
	}
	return out
}

// A producer whose topic is a name another package gives is a producer of the
// topic that package's default names: "orders" has one producer, not zero.
func TestKafkaTopicThroughAnotherPackagesConstant(t *testing.T) {
	got := strings.Join(kafkaEdges(t, kafkaConstantTree(true)), "\n")
	want := "produce orders checkout/main.go:10 sendToPostProcessor\nconsume orders accounting/reader.go:4"
	if got != want {
		t.Fatalf("event sites:\n%s\nwant:\n%s", got, want)
	}
}

// Without the import that says which package the qualifier is, nothing is
// guessed: the topic keeps only its consumer.
func TestKafkaTopicThroughAnUnimportedQualifierIsNotGuessed(t *testing.T) {
	got := strings.Join(kafkaEdges(t, kafkaConstantTree(false)), "\n")
	if want := "consume orders accounting/reader.go:4"; got != want {
		t.Fatalf("event sites:\n%s\nwant:\n%s", got, want)
	}
}
