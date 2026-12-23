package pipeline

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// A Kafka topic literal on the same line as kafka.Writer{...} is matched by
// two patterns: the kafka-go writer pattern and the producer context's Topic
// field. The extractor reported it twice, the second PUBLISHES edge collided
// with the first on the edges table's unique key, and the whole file was
// recorded as failed: its functions, calls and imports gone from the index.
func TestKafkaWriterTopicOnOneLineIndexesTheFileOnce(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"producer.go": `package producer

import "github.com/segmentio/kafka-go"

func NewOrderWriter() *kafka.Writer {
	return &kafka.Writer{Addr: kafka.TCP("localhost:9092"), Topic: "orders.created"}
}

func Helper() int { return 1 }
`,
	})
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))

	files, err := reg.Files(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("want 1 file, got %d", len(files))
	}
	if f := files[0]; f.ParseStatus == model.ParseStatusFailed {
		t.Fatalf("the file was marked failed: %s", f.ParseError)
	}

	edges, err := reg.Edges(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	pub := 0
	for _, e := range edges {
		if e.Kind == model.EdgePublishes {
			pub++
		}
	}
	if pub != 1 {
		t.Errorf("want exactly 1 PUBLISHES edge, got %d", pub)
	}

	report, err := reg.EventTopologyReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(report) != 1 || len(report[0].Producers) != 1 || report[0].Producers[0].SymbolName != "NewOrderWriter" {
		t.Errorf("want one topic produced once by NewOrderWriter, got %+v", report)
	}
}

// One consuming call site is one consumer. The opentelemetry-demo shape: a
// Go producer through another package's constant, a C# consumer and a Kotlin
// consumer whose topic is a same-file const. No pass is known to write a
// second edge at one site (the demo's two Kotlin rows are two calls, see
// TestKotlinResubscribeIsTwoSites), so the test adds one by hand: the report
// keeps one row per site, the most confident one, whatever recorded it.
func TestEventReportListsOneRowPerSite(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"accounting/Consumer.cs": `using Confluent.Kafka;
namespace Accounting;
internal class Consumer
{
    private const string TopicName = "orders";
    private IConsumer<string, byte[]> _consumer;
    public void StartListening()
    {
        _consumer.Subscribe(TopicName);
    }
}
`,
		"fraud/src/main/kotlin/main.kt": `package frauddetection

import org.apache.kafka.clients.consumer.KafkaConsumer

const val topic = "orders"

fun main() {
    val consumer = KafkaConsumer<String, ByteArray>(props).apply {
        subscribe(listOf(topic))
    }
}
`,
	})
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	report, err := reg.EventTopologyReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(report) != 1 || len(report[0].Consumers) != 2 {
		t.Fatalf("want orders consumed at two sites, got %+v", report)
	}
	var site registry.EventEndpoint
	for _, c := range report[0].Consumers {
		if c.FilePath == "fraud/src/main/kotlin/main.kt" {
			site = c
		}
	}
	syms, err := reg.Symbols(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	var other int64
	for _, s := range syms {
		if s.FQN == "fraud/src/main/kotlin/main.kt:topic" {
			other = s.ID
		}
	}
	if site.SymbolID == 0 || other == 0 {
		t.Fatalf("Kotlin site %+v, other symbol %d", site, other)
	}
	if _, err := reg.AddResolvedEdges(ctx, runID, []model.Edge{{
		SrcID: other, DstID: report[0].SymbolID, Kind: model.EdgeConsumes, Confidence: model.ConfidenceHigh,
		Evidence: model.Evidence{FilePath: site.FilePath, Range: model.Range{Start: model.Position{Line: site.Line}},
			Source: model.SourceSourceCode, Detail: "kafka consume, read again"},
	}}); err != nil {
		t.Fatal(err)
	}
	report, err = reg.EventTopologyReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(report) != 1 || len(report[0].Consumers) != 2 {
		t.Fatalf("want the Kotlin site listed once, got %+v", report[0].Consumers)
	}
	for _, c := range report[0].Consumers {
		if c.FilePath == site.FilePath && c.Confidence != model.ConfidenceHigh {
			t.Errorf("the site keeps its most confident edge, got %+v", c)
		}
	}
}

// opentelemetry-demo's fraud-detection consumer subscribes at start and again
// after a feature flag took it out of the group. Those are two calls in one
// function, so two edges and two consuming sites: one edge each, neither
// dropped, and neither `unsubscribe` nor the client's construction adds one.
func TestKotlinResubscribeIsTwoSites(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	const path = "fraud/src/main/kotlin/main.kt"
	writeTree(t, root, map[string]string{
		path: `package frauddetection

import org.apache.kafka.clients.consumer.KafkaConsumer

val topic: String = System.getenv("KAFKA_TOPIC") ?: "orders"

fun main() {
    val consumer = KafkaConsumer<String, ByteArray>(props).apply {
        subscribe(listOf(topic))
    }
    var subscribed = true
    consumer.use {
        while (true) {
            if (dead()) {
                consumer.unsubscribe()
                subscribed = false
            } else if (!subscribed) {
                consumer.subscribe(listOf(topic))
                subscribed = true
            }
        }
    }
}
`,
	})
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	edges, err := reg.Edges(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	var lines []int
	for _, e := range edges {
		if e.Kind == model.EdgeConsumes {
			lines = append(lines, e.Evidence.Range.Start.Line)
		}
	}
	slices.Sort(lines)
	if !slices.Equal(lines, []int{9, 18}) {
		t.Errorf("CONSUMES edges at lines %v, want one at each subscribe call, 9 and 18", lines)
	}
	report, err := reg.EventTopologyReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(report) != 1 || len(report[0].Consumers) != 2 {
		t.Fatalf("want orders consumed at two sites, got %+v", report)
	}
	for _, c := range report[0].Consumers {
		if c.SymbolName != "main" {
			t.Errorf("both sites are in main, got %+v", c)
		}
	}
}
