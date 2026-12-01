# WS3 Event-bus topic edges (E8): correct, honest, federated

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make every `PUBLISHES`/`CONSUMES` edge GraphLume writes true to the code. That means:
- Comments are never producers.
- Annotations bind to the method they decorate.
- Topic names keep their case.
- Constants resolve.
- Placeholders are never shown as topic names.
- Generic method names need proof.
- Test code is marked.
- Wildcard subscribers meet their publishers.
- Topics federate across repositories through `workspace sync`.

**Architecture:**
- The extractor `internal/analyze/events` changes in four ways:
  - It reads a comment-masked copy of the source, same length with newlines kept.
  - It marks bindings read on annotation lines.
  - It resolves identifier arguments against same-file constants.
  - It records placeholders and unreadable constants as *unresolved* bindings, under a reserved FQN segment (`event:<broker>:?<kind>:<name>`).
- `internal/analyze` attributes annotated bindings to the declaration below them.
- `internal/pipeline` prefers the parsed definition over the extractor's line-scan guess.
- A new resolve pass binds same-package constants from the indexed file text, at `medium`.
- Wildcard matching and test scope are computed on demand, in the `events` command and in the federation. Nothing new is stored.
- `workspace sync` exports `queue_topic` contracts from the registry's topology report, and the federation matches their keys case-sensitively and through broker wildcards.
- No migration.

**Tech Stack:** Go 1.26, pure Go (`CGO_ENABLED=0`), SQLite through `internal/store`, cobra CLI, `testing` fuzz targets.

---

## Scope

The catalog's E8 entry assumes several things the code does not do:
- a new `topic_edges` table;
- a `SUBSCRIBES` edge;
- "literal = medium, constant = high".

What the code actually does:
- Topics are already `KindEvent` symbols with `PUBLISHES`/`CONSUMES` edges (`pkg/model/model.go:126-127`). This plan keeps that and adds no table.
- The tier decision is below, under Decisions.

| ID | defect/gap | task |
|---|---|---|
| E8 | Event-bus and message-queue topic edges, correct and federated | 1-15 |
| D6 | Commented-out producers (Java `//`, `/* */`, Go `//`) emit edges at high | 1 |
| D5 | `@KafkaListener` binds to the previous method (`events.go:360-365`, `sink.go:473-475`) | 2 |
| D7 | `EventFQN` lowercases (`analyze.go:397`), merging `Orders-Case` and `orders-case` | 3, 12 |
| D-placeholder | `${app.topic}` reported as topic `event:kafka:${app.topic}` | 4, 5 |
| Constants | `TOPIC_CONST`, Go `goTopic`, `@KafkaListener(topics = CONST)` emit nothing | 6, 7 |
| Tiers | literals at high regardless of how generic the call is | 6, 7, 8, 10 |
| Python `.send` | `requests.Session().send("x")` read as a Kafka publish (`rePythonKafkaSend`, no gate) | 8 |
| FP corpus | non-broker code must yield zero topics | 8 |
| Fuzz | fuzz targets for the extractor, the comment masker and the wildcard matcher | 1, 8, 10 |
| SQS Go | `aws.String(".../orders-queue")` inside `SendMessageInput{QueueUrl: ...}` missed | 9 |
| NATS wildcards | `orders.*`/`>` subscribers do not reach `orders.created`; "Consumers: none" | 10, 12 |
| Test files | producer under `src/test` emitted at high, not flagged | 11 |
| D8 | topics never federate: `exportContracts` (`workspace_sync.go:336-389`) emits no `queue_topic` | 12 |
| Minor | `workspace links pub` prints "pub depends on another member" when nothing was recorded (`workspace_links.go:196`) | 13 |
| Docs | `events` help, MCP tool text, CLI reference, workspace docs | 14 |
| Changelog | `[Unreleased]` entry | 15 |

## Decisions needed from owner

1. **Confidence tiers.** The catalog proposes literal = `medium` and constant = `high`. That ranks the weaker evidence higher: a literal at a named API states the topic outright, and a constant adds one indirection.
   - **Recommended default:**

     | Site | Tier |
     |---|---|
     | Literal at a recognised broker API (a named template, annotation, SDK type or constructor) | `high` |
     | Constant declared in the same file | `high` |
     | Constant declared in another file of the same package (resolve pass) | `medium` |
     | Generic method name (`publish`, `subscribe`, `send`, `emit`, `Publish`, `Consume`) recognised only because the file imports the library | `medium` |
     | Wildcard subscription match | `medium` |
     | Edge to an unresolved topic node | `medium` |
   - Nothing is ever `exact`: no compiler proved it.

2. **Placeholders and configuration values.**
   - **Recommended default:** never read a value.
     - `${app.topic}` becomes the unresolved node `event:kafka:?placeholder:app.topic`, named by its key.
     - The config analyzer records the listener's read of `app.topic`, so `resolve` links the consumer to the declared key with `CONFIGURED_BY`.
     - Resolving through `application.yml` values would put configuration values into the graph, against the rule that only keys are stored.
   - **Alternative:** a value pass for non-secret keys only. Not recommended.

3. **Edge tier to an unresolved node.**
   - **Recommended default:** `medium`. The call site is certain and the destination is not.
   - **Alternative:** `low`, which hides these edges from agents that act only on high and medium.

4. **Test-scoped sites.**
   - **Recommended default:** keep the tier and flag the site `test_scope`. The scope is computed from the path, the same way `capability.IsTestPath` does for impact.
   - Test-scoped sites are left out of `workspace sync` exports: a test producer is not a contract.
   - **Alternative:** drop test bindings at extraction time. That loses "which test exercises this topic".

5. **AMQP generic gate.**
   - `.Publish("a","b")` and `.Consume("q")` currently match any receiver in any Go file.
   - **Recommended default:** require `amqp` or `rabbitmq` in the file, and emit at `medium`.
   - This needs one existing fixture (`TestExtractPositiveGoSaramaAndAMQP`, `events_test.go:80-119`) to gain the import line it would have in real code. Its assertions do not change.
   - **Alternative:** keep it ungated, and remove the Go `bus.Publish` case from the false-positive corpus.

6. **RabbitMQ wildcards.**
   - The extractor records exchanges and queues, not binding keys.
   - **Recommended default:** apply RabbitMQ `*`/`#` matching when a consumed name contains those tokens, at `medium`.
   - **Alternative:** implement and unit-test the matcher, but apply it to NATS and MQTT only.

7. **Case.** Every broker GraphLume reads compares names byte for byte (Kafka, RabbitMQ, SQS, SNS, Pub/Sub, ActiveMQ, Redis, NATS, MQTT, Socket.IO, Celery, BullMQ, Temporal).
   - **Recommended default:** no folding for any of them.
   - Existing indexes show case-distinct topics after the next `index`.
   - Existing workspace rows refresh as each member re-syncs.

## Rebase risk

- `internal/pipeline/sink.go`, `internal/pipeline/incremental.go`: Lane C (schema columns) writes analysis facts here.
- `internal/pipeline/resolve.go`: Lane C (generated-to-source redirects, stack-trace resolver) and Lane E (`verify`) may add passes near `UnifyEventSymbols`.
- `internal/analyze/analyze.go`: Lane C (generated-to-source redirects, schema columns).
- `internal/analyze/config/config.go`: Lane E (verify check C, new config keys) reads config usages.
- `internal/cli/workspace_sync.go`, `internal/cli/workspace_links.go`, `internal/multirepo/federation.go`: Lane C (`monorepo --workspace`).
- `internal/mcp/reports.go`, `internal/mcp/tools.go`: Lane A (`max_bytes` caps).
- `CHANGELOG.md`, `docs/CLI.md`, `docs/reference/cli.md`, `docs/reference/mcp-tools.md`: every lane.

No dependency on another lane. No migration, so no migration number is claimed.

## File Structure

| Path | Change | Responsibility |
|---|---|---|
| `internal/analyze/events/mask.go` | Create | `maskComments`: same-length comment and docstring blanking per language |
| `internal/analyze/events/constants.go` | Create | same-file constant tables, identifier argument forms, `ConstantValue` |
| `internal/analyze/events/wildcard.go` | Create | `IsWildcard`, `MatchesSubscription` (NATS, RabbitMQ, MQTT) |
| `internal/analyze/events/events.go` | Modify | masked input, annotation binding, `RefKind`, placeholder handling, gates, tiers, SQS Go |
| `internal/analyze/events/{mask,constants,wildcard,falsepositive,bench}_test.go` | Create | unit, corpus, fuzz and benchmark tests |
| `internal/analyze/events/testdata/ev/...` | Create | the verified ev fixture (Java Spring, Go, Python) |
| `internal/analyze/analyze.go` | Modify | `declaredFrom`, `BindingFQN`, `UnresolvedEventFQN`, case-preserving `EventFQN` |
| `internal/analyze/config/config.go` | Modify | `spring-listener` placeholder read |
| `internal/pipeline/eventedges.go` | Create | `eventSourceID` shared by both write paths |
| `internal/pipeline/eventconstants.go` | Create | `bindEventConstants` resolve pass |
| `internal/pipeline/{sink,incremental,resolve}.go` | Modify | use the above |
| `internal/registry/events.go` | Modify | `Unresolved`/`Ref` on topics, `TestScope`/`MatchedBy` on endpoints |
| `internal/registry/events_refs.go` | Create | `UnresolvedEventRefs`, `ConstantDeclaringFiles`, `RebindEventSymbol` |
| `internal/cli/events.go`, `internal/cli/events_topology.go` | Modify, Create | exact lookup, unresolved labels, wildcard and test annotation |
| `internal/cli/workspace_sync.go`, `internal/cli/workspace_links.go` | Modify | `queue_topic` export, wording |
| `internal/multirepo/ports.go`, `internal/multirepo/federation.go` | Modify | `EventSource`, case-preserving keys, wildcard links |
| `internal/mcp/reports.go`, `internal/mcp/tools.go` | Modify | unresolved label, tool text |
| `docs/CLI.md`, `docs/reference/cli.md`, `docs/reference/mcp-tools.md`, `CHANGELOG.md` | Modify | docs |

Commands below run from the repository root. `GT` stands for:

```
GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -p 2 -count=1
```

---

### Task 1: Comments are not code (D6)

**Files:**
- Create: `internal/analyze/events/mask.go`, `internal/analyze/events/mask_test.go`, `internal/analyze/events/bench_test.go`
- Modify: `internal/analyze/events/events.go:264-296` (the `lines`/`lowerSrc`/`usesBull`/`kafkaTemplates` setup in `Extract`)

- [ ] **Step 1: Add the benchmark and record the 90d7c8f baseline**

```go
// internal/analyze/events/bench_test.go
package events

import (
	"fmt"
	"strings"
	"testing"
)

// benchFile is a service file of 2,000 producers with a comment above each,
// in the shapes Extract reads: about 260 KB per language.
func benchFile(ext string) []byte {
	var b strings.Builder
	switch ext {
	case ".java":
		b.WriteString("package com.x;\n\nimport org.springframework.kafka.core.KafkaTemplate;\n\npublic class Orders {\n")
	case ".go":
		b.WriteString("package orders\n\nimport \"github.com/segmentio/kafka-go\"\n\n")
	}
	for i := range 2000 {
		switch ext {
		case ".java":
			fmt.Fprintf(&b, "    // publishes order %d\n    public void publish%d(Order o) {\n        kafkaTemplate.send(\"orders.%d\", o);\n        log.info(\"sent {}\", o.getId());\n    }\n\n", i, i, i)
		case ".go":
			fmt.Fprintf(&b, "// Produce%d writes one order.\nfunc Produce%d() *kafka.Writer {\n\treturn &kafka.Writer{Topic: \"orders.%d\"}\n}\n\n", i, i, i)
		}
	}
	if ext == ".java" {
		b.WriteString("}\n")
	}
	return []byte(b.String())
}

func BenchmarkExtract(b *testing.B) {
	for _, ext := range []string{".java", ".go"} {
		src := benchFile(ext)
		b.Run(ext, func(b *testing.B) {
			b.SetBytes(int64(len(src)))
			b.ReportAllocs()
			for b.Loop() {
				_ = Extract("svc"+ext, src)
			}
		})
	}
}
```

Run before any other change. Keep the file: the verification task compares against it.

```
GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -run '^$' -bench '^BenchmarkExtract$' -benchmem -count 6 ./internal/analyze/events | tee /tmp/ws3-bench-base.txt
```

- [ ] **Step 2: Write the failing test**

```go
// internal/analyze/events/mask_test.go
package events

import (
	"strings"
	"testing"
)

// Commented-out producers emitted edges at high (verified on the ev fixture:
// OrderService.java:20-21, gosvc/producer.go:19). A comment is not code.
func TestCommentedOutProducersAreNotBindings(t *testing.T) {
	cases := []struct{ path, src, topic string }{
		{"OrderService.java", "class OrderService {\n  void publish() {\n    // kafkaTemplate.send(\"commented-topic\", \"v\");\n  }\n}\n", "commented-topic"},
		{"OrderService.java", "class OrderService {\n  void publish() {\n    /* kafkaTemplate.send(\"block-commented-topic\", \"v\"); */\n  }\n}\n", "block-commented-topic"},
		{"OrderService.java", "class OrderService {\n  /*\n   * kafkaTemplate.send(\"javadoc-topic\", v);\n   */\n  void publish() {}\n}\n", "javadoc-topic"},
		{"producer.go", "package p\n\nimport \"github.com/segmentio/kafka-go\"\n\nfunc Produce() {\n\t// w3 := &kafka.Writer{Topic: \"go-commented-topic\"}\n}\n", "go-commented-topic"},
		{"worker.py", "from kafka import KafkaConsumer\n\ndef consume():\n    # c = KafkaConsumer(\"py-commented-topic\")\n    pass\n", "py-commented-topic"},
		{"worker.py", "from kafka import KafkaConsumer\n\ndef consume():\n    \"\"\"Example:\n    c = KafkaConsumer(\"py-docstring-topic\")\n    \"\"\"\n", "py-docstring-topic"},
	}
	for _, c := range cases {
		for _, b := range Extract(c.path, []byte(c.src)) {
			if b.Topic == c.topic {
				t.Errorf("%s: a commented-out call became a binding: %+v", c.path, b)
			}
		}
	}
}

// Masking keeps the code around a comment where it was: a URL inside a string
// is not a comment, and line numbers do not move.
func TestMaskingKeepsStringsAndLines(t *testing.T) {
	src := "package q\n\nfunc Send() {\n\t/* one\n\t two */ sqs.SendMessage(&sqs.SendMessageInput{QueueUrl: \"https://sqs.us-east-1.amazonaws.com/1/orders-queue\"}) // trailing\n}\n"
	got := Extract("q.go", []byte(src))
	if len(got) != 1 || got[0].Topic != "orders-queue" || got[0].Line != 5 {
		t.Fatalf("want sqs publish orders-queue on line 5, got %+v", got)
	}
}

func TestMaskCommentsKeepsLengthNewlinesAndStrings(t *testing.T) {
	for _, c := range []struct{ ext, src, kept string }{
		{".go", "a := \"//x\" // c\n/* b\n c */ d\n", `"//x"`},
		{".py", "s = '#x'  # c\n'''doc\n'''\nt = 1\n", `'#x'`},
		{".java", "String s = \"/*\"; // */\nint x = 1;\n", `"/*"`},
		{".go", "r := `raw // not a comment`\n", "`raw // not a comment`"},
	} {
		out := string(maskComments(c.ext, []byte(c.src)))
		if len(out) != len(c.src) {
			t.Fatalf("%s: length %d, want %d", c.ext, len(out), len(c.src))
		}
		for i := range out {
			if (c.src[i] == '\n') != (out[i] == '\n') {
				t.Fatalf("%s: newline moved at %d: %q", c.ext, i, out)
			}
		}
		if !strings.Contains(out, c.kept) {
			t.Errorf("%s: string %s was masked: %q", c.ext, c.kept, out)
		}
	}
}

func FuzzMaskComments(f *testing.F) {
	for _, s := range []string{"a // b\n", "/* x", "\"unterminated\n", "'''\n#", "`raw\n// not\n`", "x = '#' # c", "\"\\\"//\" // c"} {
		for _, ext := range []string{".go", ".py", ".java", ".php", ".rb"} {
			f.Add(ext, s)
		}
	}
	f.Fuzz(func(t *testing.T, ext, src string) {
		out := maskComments(ext, []byte(src))
		if len(out) != len(src) {
			t.Fatalf("length %d, want %d", len(out), len(src))
		}
		for i := range out {
			if (src[i] == '\n') != (out[i] == '\n') {
				t.Fatalf("newline moved at %d", i)
			}
			if out[i] != src[i] && out[i] != ' ' {
				t.Fatalf("byte %d became %q; only a space may replace comment text", i, out[i])
			}
		}
	})
}
```

- [ ] **Step 3: Run it and see it fail**

```
GT -run 'TestCommentedOut|TestMasking|TestMaskComments' ./internal/analyze/events
```

Expected: build failure `undefined: maskComments`. With the masker stubbed, `TestCommentedOutProducersAreNotBindings` reports `a commented-out call became a binding` for all six cases.

- [ ] **Step 4: Implement**

```go
// internal/analyze/events/mask.go
package events

import "bytes"

// maskComments returns src with the text of every comment replaced by spaces,
// newlines kept, so a commented-out producer is not a producer and every line
// and column of the remaining code is where it was. Strings are skipped, not
// masked: a URL's "//" is part of the queue name. A Python docstring (a
// triple-quoted string that opens its line) is documentation and is masked
// too; its usage examples are not calls.
//
// It is a lexer for comments and string boundaries only. A JavaScript regular
// expression literal containing "//" is read as a comment start, which can
// only remove text after it on that line, never add a binding.
func maskComments(ext string, src []byte) []byte {
	hash, slash := false, true
	switch ext {
	case ".py", ".rb":
		hash, slash = true, false
	case ".php":
		hash = true
	}
	out := bytes.Clone(src)
	blank := func(from, to int) {
		for k := from; k < to && k < len(out); k++ {
			if out[k] != '\n' && out[k] != '\r' {
				out[k] = ' '
			}
		}
	}
	lineEnd := func(i int) int {
		if j := bytes.IndexByte(src[i:], '\n'); j >= 0 {
			return i + j
		}
		return len(src)
	}
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case slash && c == '/' && i+1 < len(src) && src[i+1] == '/':
			end := lineEnd(i)
			blank(i, end)
			i = end
		case slash && c == '/' && i+1 < len(src) && src[i+1] == '*':
			end := len(src)
			if j := bytes.Index(src[i+2:], []byte("*/")); j >= 0 {
				end = i + 2 + j + 2
			}
			blank(i, end)
			i = end
		case hash && c == '#':
			end := lineEnd(i)
			blank(i, end)
			i = end
		case c == '"' || c == '\'' || c == '`':
			end := skipQuoted(ext, src, i)
			if ext == ".py" && isTriple(src, i) && opensLine(src, i) {
				blank(i, end)
			}
			i = end
		default:
			i++
		}
	}
	return out
}

func isTriple(src []byte, i int) bool {
	q := src[i]
	return (q == '"' || q == '\'') && i+2 < len(src) && src[i+1] == q && src[i+2] == q
}

// opensLine reports whether only spaces and tabs precede src[i] on its line.
func opensLine(src []byte, i int) bool {
	for k := i - 1; k >= 0 && src[k] != '\n'; k-- {
		if src[k] != ' ' && src[k] != '\t' {
			return false
		}
	}
	return true
}

// skipQuoted returns the index just past the string that opens at src[i]. A
// one-line string stops at the end of its line even when unterminated, so an
// apostrophe in prose cannot swallow the rest of the file.
func skipQuoted(ext string, src []byte, i int) int {
	q := src[i]
	if isTriple(src, i) && (ext == ".py" || ext == ".java" || ext == ".kt") {
		if j := bytes.Index(src[i+3:], []byte{q, q, q}); j >= 0 {
			return i + 3 + j + 3
		}
		return len(src)
	}
	raw := q == '`' && ext == ".go"
	for j := i + 1; j < len(src); j++ {
		switch src[j] {
		case '\\':
			if !raw {
				j++
			}
		case q:
			return j + 1
		case '\n':
			if q != '`' {
				return j
			}
		}
	}
	return len(src)
}
```

In `events.go`, replace lines 264-296 so that everything reads the masked text:

```go
	masked := maskComments(ext, src)
	text := string(masked)
	lines := strings.Split(text, "\n")
	var bindings []EventBinding
	currentFunc := ""

	// Which broker a generic producer.send("X") call talks to is a property
	// of the file, not of the call: a file that imports a STOMP or ActiveMQ
	// client and no Kafka one is sending to ActiveMQ. Without this every such
	// call was filed under Kafka, and on a real repository all three "Kafka
	// topics" were ActiveMQ queue keys with no consumers. The text is the
	// masked one, so a comment saying "kafka" decides nothing.
	lowerSrc := strings.ToLower(text)
	lowerLines := strings.Split(lowerSrc, "\n")
	usesKafka := strings.Contains(lowerSrc, "kafka")
	usesActiveMQ := strings.Contains(lowerSrc, "activemq") || strings.Contains(lowerSrc, "stomp")
	usesCelery := strings.Contains(lowerSrc, "celery") || strings.Contains(lowerSrc, "shared_task")
	usesBull := reBullImport.MatchString(text)
	var queueVars map[string]bool
	if usesBull {
		queueVars = bullQueueVars(text)
	}
	usesTemporal := strings.Contains(lowerSrc, "temporal") || strings.Contains(lowerSrc, "cadence")
	usesMQTT := strings.Contains(lowerSrc, "mqtt") || strings.Contains(lowerSrc, "paho")
	usesSIO := strings.Contains(lowerSrc, "socket.io") || strings.Contains(lowerSrc, "socketio") ||
		strings.Contains(lowerSrc, "socket_io") || strings.Contains(lowerSrc, "@websocketgateway")
	usesRedis := strings.Contains(lowerSrc, "redis")
	usesNATS := strings.Contains(lowerSrc, "nats")
	kafkaTemplates := map[string]bool{}
	if usesKafka {
		for _, m := range reKafkaTemplateVar.FindAllStringSubmatch(text, -1) {
			kafkaTemplates[m[1]] = true
		}
	}
```

- [ ] **Step 5: Run it and see it pass**

```
GT -run 'TestCommentedOut|TestMasking|TestMaskComments|TestExtract|TestPython|TestRedis|TestMQTT|TestEvent|TestBull|TestCelery|TestTemporal' ./internal/analyze/events
GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -run '^$' -fuzz '^FuzzMaskComments$' -fuzztime 20s ./internal/analyze/events
```

Expected: `ok`. The fuzz run reports no failure.

- [ ] **Step 6: Commit**

```
git add internal/analyze/events/mask.go internal/analyze/events/mask_test.go internal/analyze/events/bench_test.go internal/analyze/events/events.go
git commit -m "events: read a comment-masked copy of the source so commented-out producers are not edges"
```

---

### Task 2: An annotation binds to the declaration it decorates (D5)

**Files:**
- Create: `internal/analyze/events/testdata/ev/src/main/java/com/x/OrderService.java`, `.../src/test/java/com/x/OrderServiceTest.java`, `.../gosvc/producer.go`, `.../py/worker.py` (verbatim from the verified fixture)
- Create: `internal/pipeline/eventedges.go`, `internal/pipeline/events_fixture_test.go`
- Modify: `internal/analyze/events/events.go:58-68` (struct), `:307-361` (loop head), `:860` (loop tail)
- Modify: `internal/analyze/analyze.go:344-347`, `:456-490` (`span`, `newEnclosureIndex`), and add `declaredFrom` after `at` (`:500-514`)
- Modify: `internal/pipeline/sink.go:467-480`, `internal/pipeline/incremental.go:782-795`
- Test: `internal/pipeline/events_fixture_test.go`, `internal/analyze/analyze_test.go`, `internal/analyze/events/events_test.go`

- [ ] **Step 1: Write the failing test**

First create the fixture files, byte for byte as verified.

`internal/analyze/events/testdata/ev/src/main/java/com/x/OrderService.java`:

```java
package com.x;

import org.springframework.kafka.core.KafkaTemplate;
import org.springframework.kafka.annotation.KafkaListener;
import org.springframework.amqp.rabbit.core.RabbitTemplate;
import java.net.http.HttpClient;

public class OrderService {
    private static final String TOPIC_CONST = "const-topic";
    private final KafkaTemplate<String, String> kafkaTemplate;
    private final RabbitTemplate rabbitTemplate;
    private final HttpClient httpClient;

    public void publish() {
        kafkaTemplate.send("orders-literal", "v");
        kafkaTemplate.send(TOPIC_CONST, "v");
        kafkaTemplate.send("Orders-Case", "v");
        kafkaTemplate.send("orders-case", "v");
        rabbitTemplate.convertAndSend("rabbit-exchange", "rk", "msg");
        // kafkaTemplate.send("commented-topic", "v");
        /* kafkaTemplate.send("block-commented-topic", "v"); */
        httpClient.send("http-not-a-topic");
    }

    @KafkaListener(topics = "orders-literal")
    public void consume(String m) {}

    @KafkaListener(topics = "${app.topic}")
    public void consumePlaceholder(String m) {}

    @KafkaListener(topics = TOPIC_CONST)
    public void consumeConst(String m) {}
}
```

`internal/analyze/events/testdata/ev/src/test/java/com/x/OrderServiceTest.java`:

```java
package com.x;

import org.springframework.kafka.core.KafkaTemplate;

public class OrderServiceTest {
    private KafkaTemplate<String, String> kafkaTemplate;

    public void testPublish() {
        kafkaTemplate.send("test-only-topic", "v");
    }
}
```

`internal/analyze/events/testdata/ev/gosvc/producer.go`:

```go
package gosvc

import (
	"context"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/sqs"
	"github.com/nats-io/nats.go"
	"github.com/segmentio/kafka-go"
)

const goTopic = "go-const-topic"

func Produce(ctx context.Context) {
	w := &kafka.Writer{Topic: "go-literal-topic"}
	_ = w
	w2 := &kafka.Writer{Topic: goTopic}
	_ = w2
	// w3 := &kafka.Writer{Topic: "go-commented-topic"}
}

func SendSQS(svc *sqs.SQS) {
	svc.SendMessage(&sqs.SendMessageInput{QueueUrl: aws.String("https://sqs.us-east-1.amazonaws.com/123456789012/orders-queue")})
	sqs.SendMessage(&sqs.SendMessageInput{QueueUrl: "https://sqs.us-east-1.amazonaws.com/123456789012/orders-queue-literal"})
}

func Nats(nc *nats.Conn) {
	nc.Subscribe("orders.*", func(m *nats.Msg) {})
	nc.Publish("orders.created", []byte("x"))
}
```

`internal/analyze/events/testdata/ev/py/worker.py`:

```python
import boto3
import requests
from kafka import KafkaConsumer


def consume():
    c = KafkaConsumer("orders-literal")
    return c


def sqs_send():
    sqs = boto3.client("sqs")
    sqs.send_message(QueueUrl="https://sqs.us-east-1.amazonaws.com/123456789012/py-queue", MessageBody="x")


def http_call():
    client = requests.Session()
    client.send("py-http-not-a-topic")
```

Then the pipeline test and its fixture helper:

```go
// internal/pipeline/events_fixture_test.go
package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// evFixture copies files of the verified event fixture
// (internal/analyze/events/testdata/ev) into root, keeping their paths.
func evFixture(t *testing.T, root string, rels ...string) {
	t.Helper()
	for _, rel := range rels {
		b, err := os.ReadFile(filepath.Join("..", "analyze", "events", "testdata", "ev", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// topicByFQN returns the report row for one event FQN, or nil.
func topicByFQN(report []registry.EventTopology, fqn string) *registry.EventTopology {
	for i := range report {
		if report[i].FQN == fqn {
			return &report[i]
		}
	}
	return nil
}

func evReport(t *testing.T, rels ...string) ([]registry.EventTopology, *registry.Registry, int64) {
	t.Helper()
	root := t.TempDir()
	evFixture(t, root, rels...)
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	report, err := reg.EventTopologyReport(context.Background(), runID)
	if err != nil {
		t.Fatalf("EventTopologyReport: %v", err)
	}
	return report, reg, runID
}

// @KafkaListener on line 25 was filed under OrderService.publish, the method
// above it: the line scan still held "publish", and the sink preferred that
// guess over the parsed definition the annotation belongs to.
func TestAnnotatedConsumerBindsToTheMethodItAnnotates(t *testing.T) {
	report, _, _ := evReport(t, "src/main/java/com/x/OrderService.java")
	top := topicByFQN(report, "event:kafka:orders-literal")
	if top == nil {
		t.Fatalf("no orders-literal topic in %+v", report)
	}
	if len(top.Consumers) != 1 || top.Consumers[0].SymbolName != "consume" {
		t.Errorf("consumers of orders-literal = %+v, want only OrderService.consume", top.Consumers)
	}
	if len(top.Producers) != 1 || top.Producers[0].SymbolName != "publish" {
		t.Errorf("producers of orders-literal = %+v, want only OrderService.publish", top.Producers)
	}
}
```

Add to `internal/analyze/analyze_test.go`. This covers TypeScript, whose method range does not include its decorator:

```go
func TestAnnotatedEventAttributedToTheDeclarationBelowIt(t *testing.T) {
	src := []byte("import { Server } from 'socket.io';\n\n@WebSocketGateway()\nexport class Chat {\n  send() { this.server.emit('x'); }\n\n  @SubscribeMessage('chat:message')\n  onMessage(m: string) {}\n}\n")
	symbols := []model.Symbol{
		{Kind: model.KindClass, Name: "Chat", FQN: "chat:Chat", Range: rng(4, 9)},
		{Kind: model.KindMethod, Name: "send", FQN: "chat:send", Range: rng(5, 5)},
		{Kind: model.KindMethod, Name: "onMessage", FQN: "chat:onMessage", Range: rng(8, 8)},
	}
	res := File("chat.ts", src, symbols)
	for _, b := range res.EventBindings {
		if b.Topic == "chat:message" && b.Direction == events.DirectionConsume {
			if b.SrcSymbolFQN != "chat:onMessage" {
				t.Errorf("@SubscribeMessage attributed to %q, want chat:onMessage", b.SrcSymbolFQN)
			}
			return
		}
	}
	t.Fatalf("no consume binding for chat:message in %+v", res.EventBindings)
}
```

That test needs `"github.com/satyendrakumarsingh/graphlume/internal/analyze/events"` in the test file's imports.

Add to `internal/analyze/events/events_test.go`. This covers a package-private method, which `reEnclosingFunc` never sees:

```go
func TestAnnotationBindingNamesTheNextDeclaration(t *testing.T) {
	src := "class S {\n  public void publish() {\n    kafkaTemplate.send(\"a\", v);\n  }\n\n  @KafkaListener(topics = \"a\")\n  @Transactional\n  void consume(String m) {}\n}\n"
	b := find(Extract("S.java", []byte(src)), "a", DirectionConsume)
	if b == nil || b.Function != "consume" || !b.Annotated || b.Line != 6 {
		t.Fatalf("listener binding = %+v, want Function consume, Annotated, line 6", b)
	}
	// In Ruby a line starting with "@" is an instance variable, not an
	// annotation: the publish stays in the method it is written in.
	rb := "require 'redis'\nclass N\n  def notify(x)\n    @redis.publish(\"alerts\", x)\n  end\n\n  def other(y)\n  end\nend\n"
	if b := find(Extract("n.rb", []byte(rb)), "alerts", DirectionPublish); b == nil || b.Annotated || b.Function != "notify" {
		t.Errorf("ruby @ivar publish = %+v, want Function notify, not annotated", b)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

```
GT -run 'TestAnnotatedConsumerBindsToTheMethodItAnnotates' ./internal/pipeline
GT -run 'TestAnnotatedEventAttributed' ./internal/analyze
```

Expected:
- `consumers of orders-literal = [{... SymbolName:publish ...}], want only OrderService.consume`
- `@SubscribeMessage attributed to "chat:Chat", want chat:onMessage`

The events test fails to build: `b.Annotated undefined`.

- [ ] **Step 3: Implement**

In `events.go`, add the field to `EventBinding` (after `EdgeKind`):

```go
	// Annotated is set for a binding read from an annotation or decorator
	// line (@KafkaListener, @SubscribeMessage, @sio.on). It belongs to the
	// declaration that follows, which is where Function points.
	Annotated bool `json:"annotated,omitempty"`
```

Add a constant, and a pattern to the `var (...)` block:

```go
// AnnotationWindow is how many lines below an annotation its declaration may
// start: stacked annotations and a wrapped signature fit, a method two
// screens down does not.
const AnnotationWindow = 8
```

```go
	// reDeclName names the declaration on a line: the first identifier
	// followed by a parameter list (`void consume(`, `def handle(`,
	// `fun on(`, `ResponseEntity<String> handle(`).
	reDeclName = regexp.MustCompile(`([A-Za-z_$][\w$]*)\s*(?:<[^>()]*>)?\s*\(`)
```

Add a helper:

```go
// decorates reports whether a line starting with "@" is an annotation or
// decorator in this language. In Ruby it is an instance variable
// (`@redis.publish("x")`), in Go and PHP it does not occur, and C# writes
// attributes in brackets.
func decorates(ext string) bool {
	switch ext {
	case ".java", ".kt", ".py", ".ts", ".tsx", ".js", ".jsx", ".mjs":
		return true
	}
	return false
}
```

Declare beside `currentCtx` (line 301):

```go
	// Bindings read on an annotation line wait for the declaration below it.
	var pendingAnno []int
	pendingAnnoLines := 0
	annotated := decorates(ext)
```

Insert right after the `lowerTrimmed` block (after line 318):

```go
		if len(pendingAnno) > 0 && trimmed != "" && !strings.HasPrefix(trimmed, "@") {
			if m := reDeclName.FindStringSubmatch(trimmed); m != nil {
				for _, k := range pendingAnno {
					bindings[k].Function = m[1]
				}
				pendingAnno = nil
			} else if pendingAnnoLines--; pendingAnnoLines <= 0 {
				pendingAnno = nil
			}
		}
		lineStart := len(bindings)
		declaredHere := false
```

As the first statement inside `if m := enclosingFunc(trimmed); len(m) > 0 {` (line 321), add `declaredHere = true`.

As the last statement of the loop body (before the `}` at line 860), add:

```go
		// `@KafkaListener(topics = "x")` alone on its line names the method
		// below it, not the method the scan last entered.
		if annotated && !declaredHere && strings.HasPrefix(trimmed, "@") && len(bindings) > lineStart {
			for k := lineStart; k < len(bindings); k++ {
				bindings[k].Annotated = true
				bindings[k].Function = ""
				pendingAnno = append(pendingAnno, k)
			}
			pendingAnnoLines = AnnotationWindow
		}
```

In `analyze.go`, give spans their kind:

```go
type span struct {
	fqn        string
	start, end int
	// callable is a method or function: what an annotation can decorate.
	callable bool
}
```

In `newEnclosureIndex`, append:

```go
		idx.spans = append(idx.spans, span{fqn: fqn, start: s.Range.Start.Line, end: end,
			callable: s.Kind == model.KindMethod || s.Kind == model.KindFunction})
```

Add after `at`:

```go
// declaredFrom returns the first method or function whose definition starts
// on line or within window lines below it: the declaration an annotation on
// line decorates. Java's parse puts the annotation inside the method's range
// (the method starts on the annotation's line); TypeScript's does not (the
// method starts below it). Both are found here. Empty when neither is.
func (e *enclosureIndex) declaredFrom(line, window int) string {
	for _, s := range e.spans {
		if s.start < line {
			continue
		}
		if s.start > line+window {
			break
		}
		if s.callable {
			return s.fqn
		}
	}
	return ""
}
```

Replace `analyze.go:345-347`:

```go
		if b.Annotated && b.SrcSymbolFQN == "" {
			b.SrcSymbolFQN = enclosing.declaredFrom(b.Line, events.AnnotationWindow)
		}
		if b.SrcSymbolFQN == "" {
			b.SrcSymbolFQN = enclosing.at(b.Line)
		}
```

Create `internal/pipeline/eventedges.go`:

```go
package pipeline

import "github.com/satyendrakumarsingh/graphlume/internal/analyze/events"

// eventSourceID is the symbol an event binding's edge starts at.
//
// The definition the analyzer placed the binding in comes first, because it
// is read from the parsed symbol table. Function is the extractor's own line
// scan, kept as the fallback for a file the parser produced no definitions
// for. Preferring Function filed @KafkaListener under the method above the
// one it decorates. Both write paths (RegistrySink and the incremental
// writer) call this, so they cannot disagree.
func eventSourceID(b events.EventBinding, byFQN, byName func(string) int64) int64 {
	if b.SrcSymbolFQN != "" {
		if id := byFQN(b.SrcSymbolFQN); id != 0 {
			return id
		}
	}
	if b.Function != "" {
		return byName(b.Function)
	}
	return 0
}
```

Replace `sink.go:473-479` with:

```go
		srcID := eventSourceID(b,
			func(fqn string) int64 { return fqnToID[fqn] },
			func(name string) int64 { return fqnToID[nameKey(name)] })
```

Replace `incremental.go:788-794` with:

```go
		srcID := eventSourceID(b,
			func(fqn string) int64 { return byFQN[fqn] },
			func(name string) int64 { return byFQN["\x00"+name] })
```

The `if srcID == 0 { continue }` that follows stays in both files.

- [ ] **Step 4: Run it and see it pass**

```
GT ./internal/analyze/events ./internal/analyze ./internal/pipeline
```

Expected: `ok` for all three packages.

- [ ] **Step 5: Commit**

```
git add internal/analyze/events internal/analyze/analyze.go internal/analyze/analyze_test.go internal/pipeline/eventedges.go internal/pipeline/sink.go internal/pipeline/incremental.go internal/pipeline/events_fixture_test.go
git commit -m "events: attribute an annotation's binding to the declaration it decorates"
```

---

### Task 3: Topic names keep their case (D7)

**Files:**
- Modify: `internal/analyze/analyze.go:395-398`, `internal/cli/events.go:85-109`
- Test: `internal/pipeline/events_fixture_test.go`, `internal/analyze/analyze_test.go`, `internal/cli/events_test.go`

- [ ] **Step 1: Write the failing test**

```go
// internal/pipeline/events_fixture_test.go (append)

// Kafka, like every broker GraphLume reads, compares topic names byte for
// byte. EventFQN lowercased them and merged two topics into one.
func TestTopicsThatDifferOnlyInCaseStayApart(t *testing.T) {
	report, _, _ := evReport(t, "src/main/java/com/x/OrderService.java")
	for _, fqn := range []string{"event:kafka:Orders-Case", "event:kafka:orders-case"} {
		top := topicByFQN(report, fqn)
		if top == nil {
			t.Errorf("no topic %s", fqn)
			continue
		}
		if len(top.Producers) != 1 {
			t.Errorf("%s has %d producers, want 1: %+v", fqn, len(top.Producers), top.Producers)
		}
	}
}
```

```go
// internal/analyze/analyze_test.go (append)
func TestEventFQNKeepsCaseForEveryBroker(t *testing.T) {
	for _, b := range events.SupportedBrokers() {
		if EventFQN(b, "Orders-Case") == EventFQN(b, "orders-case") {
			t.Errorf("%s folds case; its names are case-sensitive", b)
		}
	}
}
```

```go
// internal/cli/events_test.go (append)

// evProject indexes files of the verified event fixture into a fresh project.
func evProject(t *testing.T, rels ...string) string {
	t.Helper()
	root := isolate(t)
	for _, rel := range rels {
		b, err := os.ReadFile(filepath.Join("..", "analyze", "events", "testdata", "ev", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init"}, {"index"}, {"resolve"}} {
		if out, err := run(t, root, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	return root
}

func TestEventsTopicMatchesTheExactName(t *testing.T) {
	root := evProject(t, "src/main/java/com/x/OrderService.java")
	out, err := run(t, root, "events", "topic", "orders-case", "--json")
	if err != nil {
		t.Fatalf("events topic: %v\n%s", err, out)
	}
	var top map[string]any
	if err := json.Unmarshal([]byte(out), &top); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if top["topic"] != "orders-case" {
		t.Errorf("topic = %v, want orders-case", top["topic"])
	}
	if prods, _ := top["producers"].([]any); len(prods) != 1 {
		t.Errorf("orders-case has %d producers, want 1 (Orders-Case is another topic)", len(prods))
	}
	// Two topics answer a case-insensitive query; neither is guessed.
	if out, err := run(t, root, "events", "topic", "ORDERS-CASE"); err == nil ||
		!strings.Contains(err.Error(), "Orders-Case") || !strings.Contains(err.Error(), "orders-case") {
		t.Errorf("an ambiguous query must name both topics: %v\n%s", err, out)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

```
GT -run TestTopicsThatDifferOnlyInCase ./internal/pipeline
GT -run TestEventFQNKeepsCase ./internal/analyze
GT -run TestEventsTopicMatchesTheExactName ./internal/cli
```

Expected:
- `no topic event:kafka:Orders-Case`, then `event:kafka:orders-case has 2 producers, want 1`
- `kafka folds case` (and one line per broker)
- `orders-case has 2 producers, want 1`

- [ ] **Step 3: Implement**

Replace `analyze.go:395-398`:

```go
// EventFQN produces a namespaced FQN for an event bus topic.
//
// The topic is kept exactly as written. Every broker GraphLume reads compares
// names byte for byte: Kafka topics, RabbitMQ exchanges and queues, SQS queues
// and SNS topics, Pub/Sub ids, ActiveMQ destinations, Redis channels and
// streams, NATS subjects, MQTT topics, Socket.IO events, and Celery, BullMQ and
// Temporal names. Folding case merged `Orders-Case` and `orders-case`, two
// topics with different producers, into one node.
func EventFQN(broker events.Broker, topic string) string {
	return "event:" + string(broker) + ":" + topic
}
```

In `internal/cli/events.go`, replace lines 85-109 (from `query := ...` through the `if target == nil` block):

```go
			query := strings.TrimSpace(args[0])
			if query == "" {
				return errors.New("topic name must not be empty")
			}

			s, err := openQuery(ctx, g)
			if err != nil {
				return err
			}
			defer s.close()

			report, err := s.reg.EventTopologyReport(ctx, s.runID)
			if err != nil {
				return err
			}
			target, err := findTopic(report, query)
			if err != nil {
				return err
			}
```

Add to `internal/cli/events.go`:

```go
// findTopic finds the one topic a query names: by FQN or exact name first,
// then case-insensitively when that matches exactly one topic. Topic names are
// case-sensitive, so a query that matches several topics differing only in
// case, or one name on several brokers, is refused with the candidates rather
// than answered with whichever sorted first.
func findTopic(report []registry.EventTopology, query string) (*registry.EventTopology, error) {
	var exact, folded []int
	for i := range report {
		switch {
		case report[i].FQN == query:
			return &report[i], nil
		case report[i].Topic == query:
			exact = append(exact, i)
		case strings.EqualFold(report[i].Topic, query):
			folded = append(folded, i)
		}
	}
	pick := exact
	if len(pick) == 0 {
		pick = folded
	}
	switch len(pick) {
	case 0:
		return nil, fmt.Errorf("no event topic %q found; run 'graphlume events' to see discovered topics", query)
	case 1:
		return &report[pick[0]], nil
	}
	names := make([]string, 0, len(pick))
	for _, i := range pick {
		names = append(names, report[i].FQN)
	}
	return nil, fmt.Errorf("event topic %q matches %d topics (%s); topic names are case-sensitive, so give the exact name or the FQN",
		query, len(pick), strings.Join(names, ", "))
}
```

The ambiguity error lists FQNs (`event:kafka:Orders-Case, event:kafka:orders-case`), so the test's substring checks hold.

- [ ] **Step 4: Run it and see it pass**

```
GT ./internal/analyze ./internal/pipeline ./internal/cli -run 'Event|Topic|Consumes|Kafka'
```

Expected: `ok`.

- [ ] **Step 5: Commit**

```
git add internal/analyze/analyze.go internal/analyze/analyze_test.go internal/cli/events.go internal/cli/events_test.go internal/pipeline/events_fixture_test.go
git commit -m "events: keep topic names case-sensitive and match 'events topic' exactly"
```

---

### Task 4: A placeholder is an unresolved topic, never a topic name (D-placeholder)

**Files:**
- Modify: `internal/analyze/events/events.go`: struct `:58-68`, `return` at `:862`, `dedupeBindings` `:871-898`, plus `security` import
- Modify: `internal/analyze/analyze.go:368-384` (symbol), add `UnresolvedEventFQN`, `BindingFQN`, `ParseUnresolvedEventFQN`
- Modify: `internal/pipeline/sink.go:468,490`, `internal/pipeline/incremental.go:783,803` (`BindingFQN`, `Detail()`)
- Modify: `internal/registry/events.go:12-19` (fields), `:140-155` (parse)
- Modify: `internal/cli/events.go:60-64,117` (labels), `internal/mcp/reports.go:749-775`
- Test: `internal/pipeline/events_fixture_test.go`, `internal/analyze/events/events_test.go`, `internal/cli/events_test.go`, `internal/mcp/reports_test.go`

- [ ] **Step 1: Write the failing test**

```go
// internal/pipeline/events_fixture_test.go (append)

// `${app.topic}` is whatever app.topic is set to where the service runs. It was
// reported as a topic literally named "${app.topic}".
func TestPlaceholderIsNotReportedAsATopic(t *testing.T) {
	report, _, _ := evReport(t, "src/main/java/com/x/OrderService.java")
	if top := topicByFQN(report, "event:kafka:${app.topic}"); top != nil {
		t.Errorf("a placeholder was reported as a topic: %+v", *top)
	}
	top := topicByFQN(report, "event:kafka:?placeholder:app.topic")
	if top == nil {
		t.Fatalf("no unresolved placeholder topic in %+v", report)
	}
	if len(top.Consumers) != 1 || top.Consumers[0].SymbolName != "consumePlaceholder" {
		t.Errorf("consumers = %+v, want consumePlaceholder", top.Consumers)
	}
}
```

Then the remaining tests (they reference new fields, so they cannot build at 90d7c8f):

```go
// internal/pipeline/events_fixture_test.go (append)
func TestUnresolvedTopicIsReportedWithItsKey(t *testing.T) {
	report, _, _ := evReport(t, "src/main/java/com/x/OrderService.java")
	top := topicByFQN(report, "event:kafka:?placeholder:app.topic")
	if top == nil || top.Unresolved != "placeholder" || top.Ref != "app.topic" || top.Topic != "${app.topic}" {
		t.Fatalf("unresolved topic = %+v, want Unresolved placeholder, Ref app.topic", top)
	}
	if c := top.Consumers[0]; c.Confidence != model.ConfidenceMedium || !strings.Contains(c.Detail, "placeholder app.topic") {
		t.Errorf("consumer = %+v, want medium with the key in its detail", c)
	}
}
```

The test file needs `"strings"` and `"github.com/satyendrakumarsingh/graphlume/pkg/model"` imports.

```go
// internal/analyze/events/events_test.go (append)
func TestPlaceholderTopicIsUnresolved(t *testing.T) {
	src := "class C {\n  @KafkaListener(topics = \"${app.topic:orders}\")\n  public void on(String m) {}\n  public void f() { kafkaTemplate.send(\"orders-${env}\", v); }\n}\n"
	bs := Extract("C.java", []byte(src))
	if len(bs) != 2 {
		t.Fatalf("want 2 bindings, got %+v", bs)
	}
	for _, b := range bs {
		if b.Ref != RefPlaceholder || b.Topic != "" || b.Resolved() || b.Confidence != model.ConfidenceMedium {
			t.Errorf("binding %+v: want an unresolved placeholder at medium", b)
		}
	}
	if bs[0].RefName != "app.topic" || bs[0].DisplayTopic() != "${app.topic}" {
		t.Errorf("listener = %+v, want key app.topic (the default is not a topic)", bs[0])
	}
	if bs[1].RefName != "orders-${env}" || bs[1].DisplayTopic() != "orders-${env}" {
		t.Errorf("assembled name = %+v, want it kept as written", bs[1])
	}
}

// A queue URL that ends in "/" names no queue.
func TestEmptyQueueNameIsNoBinding(t *testing.T) {
	src := "import boto3\nsqs.send_message(QueueUrl='https://sqs.us-east-1.amazonaws.com/1/', MessageBody='x')\n"
	if bs := Extract("w.py", []byte(src)); len(bs) != 0 {
		t.Errorf("want no binding, got %+v", bs)
	}
}
```

```go
// internal/cli/events_test.go (append)
func TestEventsLabelsAnUnresolvedTopic(t *testing.T) {
	root := evProject(t, "src/main/java/com/x/OrderService.java")
	out, err := run(t, root, "events")
	if err != nil {
		t.Fatalf("events: %v\n%s", err, out)
	}
	if !strings.Contains(out, "${app.topic} (unresolved: configuration key app.topic)") {
		t.Errorf("the placeholder is not labelled unresolved:\n%s", out)
	}
}
```

```go
// internal/mcp/reports_test.go (append)
func TestEventsLabelsUnresolvedTopics(t *testing.T) {
	f := &fakeReports{out: map[string]ReportOutput{
		"events|json": {Stdout: []byte(`[{"symbol_id":1,"broker":"kafka","topic":"${app.topic}","fqn":"event:kafka:?placeholder:app.topic","unresolved":"placeholder","ref":"app.topic"}]`)},
	}}
	fs := newFullServer(t, seedChain, withReports(f))
	_, text, isErr := reportResult(t, fs, "events", map[string]any{})
	if isErr || !strings.Contains(text, "(unresolved placeholder: app.topic)") {
		t.Errorf("isErr=%v\n%s", isErr, text)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

```
GT -run TestPlaceholderIsNotReportedAsATopic ./internal/pipeline
```

Expected: `a placeholder was reported as a topic: {... FQN:event:kafka:${app.topic} ...}` and `no unresolved placeholder topic`.

- [ ] **Step 3: Implement**

In `events.go`, import `"github.com/satyendrakumarsingh/graphlume/internal/security"`, then add:

```go
// RefKind says how a binding's topic was written in the code.
type RefKind string

const (
	// RefLiteral is a string literal at the call. The zero value, so every
	// pattern that captures a literal needs no change.
	RefLiteral RefKind = ""
	// RefConstant is a constant the same file declares; Topic is its value.
	RefConstant RefKind = "constant"
	// RefUnresolvedConstant is a constant-shaped name the file does not
	// declare. Topic is empty; the resolve pass looks in the package's other
	// files.
	RefUnresolvedConstant RefKind = "unresolved_constant"
	// RefPlaceholder is a ${key} the configuration fills in where the service
	// runs. Topic is empty and stays empty: a configuration value is never
	// read.
	RefPlaceholder RefKind = "placeholder"
)
```

Add to `EventBinding`:

```go
	// Ref says how Topic was written; RefName is the constant name or
	// configuration key when it was not a literal.
	Ref     RefKind `json:"ref,omitempty"`
	RefName string  `json:"ref_name,omitempty"`
```

Add the methods and helpers:

```go
// Resolved reports whether Topic is a real name.
func (b EventBinding) Resolved() bool { return b.Ref == RefLiteral || b.Ref == RefConstant }

// DisplayTopic is the topic as the code wrote it: the name, or for an
// unresolved topic, the placeholder or constant it waits on.
func (b EventBinding) DisplayTopic() string {
	switch {
	case b.Resolved():
		return b.Topic
	case b.Ref == RefPlaceholder && !strings.ContainsAny(b.RefName, "{}"):
		return "${" + b.RefName + "}"
	}
	return b.RefName
}

// Detail is the evidence text an edge carries: broker, direction, and how the
// topic was written when it was not a literal.
func (b EventBinding) Detail() string {
	d := string(b.Broker) + " " + string(b.Direction)
	switch b.Ref {
	case RefConstant:
		d += " via " + b.RefName
	case RefUnresolvedConstant:
		d += " unresolved constant " + b.RefName
	case RefPlaceholder:
		d += " placeholder " + b.RefName
	}
	return d
}

func atMost(c, ceiling model.Confidence) model.Confidence {
	if c.Rank() > ceiling.Rank() {
		return ceiling
	}
	return c
}

func isPlaceholder(topic string) bool {
	return strings.Contains(topic, "${") || strings.Contains(topic, "#{")
}

// placeholderKey is the key a placeholder names: app.topic for ${app.topic}
// and for ${app.topic:orders}, whose default is a fallback, not the topic.
// Anything else (a name assembled around a placeholder, a SpEL expression) is
// kept as written. Either way it is redacted, like every configuration key the
// index stores.
func placeholderKey(topic string) string {
	ref := topic
	if strings.HasPrefix(topic, "${") && strings.HasSuffix(topic, "}") && strings.Count(topic, "${") == 1 {
		key := topic[2 : len(topic)-1]
		if i := strings.IndexByte(key, ':'); i >= 0 {
			key = key[:i]
		}
		if key = strings.TrimSpace(key); key != "" {
			ref = key
		}
	}
	red, _ := security.Redact(ref)
	return red
}

// finishBindings settles what every pattern shares. A placeholder topic
// becomes unresolved and names its key, at medium: the call is certain, and
// the topic it reaches is not. A resolved topic left empty (a queue URL ending
// in "/") names nothing and is dropped.
func finishBindings(in []EventBinding) []EventBinding {
	out := in[:0]
	for _, b := range in {
		if b.Resolved() && isPlaceholder(b.Topic) {
			b.Ref, b.RefName, b.Topic = RefPlaceholder, placeholderKey(b.Topic), ""
			b.Confidence = atMost(b.Confidence, model.ConfidenceMedium)
		}
		if b.Resolved() && b.Topic == "" {
			continue
		}
		out = append(out, b)
	}
	return out
}
```

Change `events.go:862` to `return dedupeBindings(finishBindings(bindings))`.

In `dedupeBindings`, add `ref RefKind` and `refName string` as the last two fields of `key`, and build it as:

```go
		k := key{b.Broker, b.Direction, b.Topic, b.Function, b.SrcSymbolFQN, b.Line, b.EdgeKind, b.Ref, b.RefName}
```

In `analyze.go`, add after `EventFQN`:

```go
// UnresolvedEventFQN names a topic the code gives only by reference:
// "event:kafka:?placeholder:app.topic", "event:go:?unresolved_constant:ordersTopic".
// The "?" marks the segment as a reference, never a name; the registry reads
// it back (registry.splitEventFQN), and
// TestUnresolvedTopicIsReportedWithItsKey pins the two spellings together.
func UnresolvedEventFQN(broker events.Broker, ref events.RefKind, name string) string {
	return "event:" + string(broker) + ":?" + string(ref) + ":" + name
}

// BindingFQN is the event symbol a binding publishes to or consumes from.
func BindingFQN(b events.EventBinding) string {
	if b.Resolved() {
		return EventFQN(b.Broker, b.Topic)
	}
	return UnresolvedEventFQN(b.Broker, b.Ref, b.RefName)
}

// ParseUnresolvedEventFQN is the inverse of UnresolvedEventFQN.
func ParseUnresolvedEventFQN(fqn string) (events.Broker, events.RefKind, string, bool) {
	rest, ok := strings.CutPrefix(fqn, "event:")
	if !ok {
		return "", "", "", false
	}
	broker, rest, ok := strings.Cut(rest, ":")
	if !ok {
		return "", "", "", false
	}
	marked, ok := strings.CutPrefix(rest, "?")
	if !ok {
		return "", "", "", false
	}
	ref, name, ok := strings.Cut(marked, ":")
	if !ok || name == "" {
		return "", "", "", false
	}
	return events.Broker(broker), events.RefKind(ref), name, true
}
```

In `analyze.go`, replace the event symbol's `Name`, `FQN` and `Doc` (lines 372-381):

```go
			Name: b.DisplayTopic(),
			FQN:  BindingFQN(b),
			...
			Doc:        string(b.Broker) + " " + string(b.Direction) + " " + b.DisplayTopic(),
```

In `sink.go:468` and `incremental.go:783`, use `eventFQN := analyze.BindingFQN(b)`. In both evidence blocks, use `Detail: b.Detail(),`.

In `internal/registry/events.go`, add to `EventTopology`:

```go
	// Unresolved is set when Topic is how the code refers to a topic rather
	// than its name: "placeholder" (a ${key} the configuration fills in where
	// the service runs) or "unresolved_constant" (a constant the index could
	// not read). Ref is that key or constant name.
	Unresolved string `json:"unresolved,omitempty"`
	Ref        string `json:"ref,omitempty"`
```

Replace the broker parse (lines 140-149) with:

```go
		broker, unresolved, ref := splitEventFQN(fqn)
		et := &EventTopology{
			SymbolID:   id,
			Broker:     broker,
			Topic:      name,
			FQN:        fqn,
			Unresolved: unresolved,
			Ref:        ref,
		}
```

Add:

```go
// splitEventFQN reads an event FQN as analyze.EventFQN and
// analyze.UnresolvedEventFQN write it. The registry cannot import analyze, so
// the pipeline's TestUnresolvedTopicIsReportedWithItsKey pins the spelling.
func splitEventFQN(fqn string) (broker, unresolved, ref string) {
	rest, ok := strings.CutPrefix(fqn, "event:")
	if !ok {
		return "", "", ""
	}
	broker, rest, _ = strings.Cut(rest, ":")
	if marked, ok := strings.CutPrefix(rest, "?"); ok {
		unresolved, ref, _ = strings.Cut(marked, ":")
	}
	return broker, unresolved, ref
}
```

In `internal/cli/events.go`, add:

```go
// topicLabel is a topic as text output shows it. An unresolved topic says
// what it waits on, so `${app.topic}` is never read as a topic's name.
func topicLabel(t registry.EventTopology) string {
	switch t.Unresolved {
	case "":
		return t.Topic
	case string(events.RefPlaceholder):
		return t.Topic + " (unresolved: configuration key " + t.Ref + ")"
	default:
		return t.Topic + " (unresolved: constant " + t.Ref + ")"
	}
}
```

Use it in the table row, in place of `top.Topic` on line 63, and in the topic header at line 117: `fmt.Fprintf(out, "Topic:  %s\nBroker: %s\nFQN:    %s\n\n", topicLabel(*target), target.Broker, target.FQN)`.

In `internal/mcp/reports.go:749-775`, add `Unresolved string \`json:"unresolved"\`` and `Ref string \`json:"ref"\`` to the `row` struct. Print the name as:

```go
			name := row.Topic
			if row.Unresolved != "" {
				name += " (unresolved " + row.Unresolved + ": " + row.Ref + ")"
			}
			fmt.Fprintf(&b, "- [%s] %s  producers: %d  consumers: %d\n", row.Broker, name, len(row.Producers), len(row.Consumers))
```

- [ ] **Step 4: Run it and see it pass**

```
GT ./internal/analyze/events ./internal/analyze ./internal/pipeline ./internal/registry ./internal/cli ./internal/mcp -run 'Event|Topic|Placeholder|Queue|Kafka|Consumes|Unresolved'
```

Expected: `ok` for every package.

- [ ] **Step 5: Commit**

```
git add internal/analyze internal/pipeline internal/registry/events.go internal/cli/events.go internal/cli/events_test.go internal/mcp/reports.go internal/mcp/reports_test.go
git commit -m "events: record placeholder topics as unresolved, named by their configuration key"
```

---

### Task 5: A placeholder listener reads its configuration key

**Files:**
- Modify: `internal/analyze/config/config.go:513-531` (`usagePatterns`)
- Test: `internal/analyze/config/config_test.go`, `internal/pipeline/events_fixture_test.go`

- [ ] **Step 1: Write the failing test**

```go
// internal/analyze/config/config_test.go (append)
func TestListenerPlaceholderIsAConfigRead(t *testing.T) {
	for _, src := range []string{
		`@KafkaListener(topics = "${app.topic}")`,
		`@RabbitListener(queues = "${app.queue:jobs}")`,
		`@JmsListener(destination = "${app.dest}", containerFactory = "f")`,
		`@SqsListener("${app.sqs}")`,
	} {
		got := Usages("C.java", []byte(src))
		if len(got) != 1 || got[0].Mechanism != "spring-listener" || !strings.HasPrefix(got[0].Name, "app.") {
			t.Errorf("%s: usages %+v, want one spring-listener read of app.*", src, got)
		}
	}
}
```

```go
// internal/pipeline/events_fixture_test.go (append)

// The topic a ${key} names is whatever the key is set to. The honest link is
// to the key, CONFIGURED_BY, and the value never enters the graph.
func TestPlaceholderListenerIsConfiguredByItsKey(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	evFixture(t, root, "src/main/java/com/x/OrderService.java")
	writeTree(t, root, map[string]string{"src/main/resources/application.yml": "app:\n  topic: orders-from-config\n"})
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	if _, err := reg.BindConfigUsages(ctx, runID); err != nil {
		t.Fatal(err)
	}
	edges, err := reg.Edges(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	linked := false
	for _, e := range edges {
		if e.Kind != model.EdgeConfigures {
			continue
		}
		src, _, err := reg.SymbolByID(ctx, runID, e.SrcID)
		if err != nil {
			t.Fatal(err)
		}
		dst, _, err := reg.SymbolByID(ctx, runID, e.DstID)
		if err != nil {
			t.Fatal(err)
		}
		linked = linked || (src.Name == "consumePlaceholder" && dst.Name == "app.topic")
	}
	if !linked {
		t.Error("consumePlaceholder is not CONFIGURED_BY app.topic")
	}
	report, err := reg.EventTopologyReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, top := range report {
		if strings.Contains(top.FQN, "orders-from-config") {
			t.Errorf("a configuration value became a topic: %+v", top)
		}
	}
}
```

- [ ] **Step 2: Run it and see it fail**

```
GT -run TestListenerPlaceholderIsAConfigRead ./internal/analyze/config
GT -run TestPlaceholderListenerIsConfiguredByItsKey ./internal/pipeline
```

Expected:
- `usages [], want one spring-listener read of app.*` (four lines)
- `consumePlaceholder is not CONFIGURED_BY app.topic`

- [ ] **Step 3: Implement**

In `usagePatterns`, after the `spring-value` entry:

```go
	// A messaging listener's destination given as a placeholder:
	// @KafkaListener(topics = "${app.topic}"). The topic is whatever the key
	// is set to; the events extractor records it as unresolved, and this read
	// is what links the listener to the key.
	{"spring-listener", regexp.MustCompile(`@(?:KafkaListener|RabbitListener|JmsListener|SqsListener)\s*\([^)]*?"\$\{([^:}]+)`)},
```

- [ ] **Step 4: Run it and see it pass**

```
GT ./internal/analyze/config
GT -run TestPlaceholderListener ./internal/pipeline
```

Expected: `ok`.

- [ ] **Step 5: Commit**

```
git add internal/analyze/config/config.go internal/analyze/config/config_test.go internal/pipeline/events_fixture_test.go
git commit -m "config: record a messaging listener's placeholder destination as a key read"
```

---

### Task 6: Topics named by a same-file constant

**Files:**
- Create: `internal/analyze/events/constants.go`, `internal/analyze/events/constants_test.go`
- Modify: `internal/analyze/events/events.go`: the `scan` set-up after `lines`, and the identifier block after the `reTopicField` block (`:445-463`, before the `}` reset at `:464`)
- Test: `internal/pipeline/events_fixture_test.go`

- [ ] **Step 1: Write the failing test**

```go
// internal/pipeline/events_fixture_test.go (append)

// TOPIC_CONST, Go's goTopic and @KafkaListener(topics = TOPIC_CONST) emitted
// nothing: every pattern wanted a quoted literal.
func TestTopicsNamedByASameFileConstant(t *testing.T) {
	report, _, _ := evReport(t, "src/main/java/com/x/OrderService.java", "gosvc/producer.go")
	top := topicByFQN(report, "event:kafka:const-topic")
	if top == nil {
		t.Fatalf("no const-topic in %+v", report)
	}
	if len(top.Producers) != 1 || top.Producers[0].SymbolName != "publish" || len(top.Consumers) != 1 || top.Consumers[0].SymbolName != "consumeConst" {
		t.Errorf("const-topic = %+v, want publish -> consumeConst", *top)
	}
	if goTop := topicByFQN(report, "event:kafka:go-const-topic"); goTop == nil || len(goTop.Producers) != 1 || goTop.Producers[0].SymbolName != "Produce" {
		t.Errorf("go-const-topic = %+v, want produced by Produce", goTop)
	}
}
```

```go
// internal/analyze/events/constants_test.go
package events

import (
	"fmt"
	"testing"
)

func describe(b EventBinding) string {
	ref := string(b.Ref)
	if ref == "" {
		ref = "literal"
	}
	return fmt.Sprintf("%s %s %s %s %s", b.Broker, b.Direction, b.DisplayTopic(), ref, b.Confidence)
}

func TestTopicNamedByAConstant(t *testing.T) {
	cases := []struct{ name, path, src, want string }{
		{"java static final", "S.java", "class S {\n  private static final String T = \"orders\";\n  void f() { kafkaTemplate.send(T, v); }\n}\n", "kafka publish orders constant high"},
		{"java qualified by its own class", "S.java", "class S {\n  static final String T = \"orders\";\n  @KafkaListener(topics = S.T)\n  public void on(String m) {}\n}\n", "kafka consume orders constant high"},
		{"go const block", "p.go", "package p\n\nimport \"github.com/segmentio/kafka-go\"\n\nconst (\n\tordersTopic = \"orders\"\n)\n\nfunc W() *kafka.Writer { return &kafka.Writer{Topic: ordersTopic} }\n", "kafka publish orders constant high"},
		{"go multi-line writer", "p.go", "package p\n\nimport \"github.com/segmentio/kafka-go\"\n\nconst ordersTopic = \"orders\"\n\nfunc W() *kafka.Writer {\n\treturn &kafka.Writer{\n\t\tTopic: ordersTopic,\n\t}\n}\n", "kafka publish orders constant high"},
		{"python module constant", "c.py", "from kafka import KafkaConsumer\n\nORDERS = \"orders\"\n\ndef f():\n    return KafkaConsumer(ORDERS)\n", "kafka consume orders constant high"},
		{"ts export const", "p.ts", "export const ORDERS = 'orders';\nexport async function f() { await producer.send({ topic: ORDERS, messages: [] }); }\n", "kafka publish orders constant high"},
		{"java constant of another class", "S.java", "class S {\n  void f() { kafkaTemplate.send(OrderTopics.ORDERS, v); }\n}\n", "kafka publish OrderTopics.ORDERS unresolved_constant medium"},
		{"go constant of another file", "p.go", "package p\n\nimport \"github.com/segmentio/kafka-go\"\n\nfunc W() *kafka.Writer { return &kafka.Writer{Topic: ordersTopic} }\n", "kafka publish ordersTopic unresolved_constant medium"},
		{"two values for one name", "S.java", "class A { static final String T = \"a\"; }\nclass B { static final String T = \"b\"; }\nclass S { void f() { kafkaTemplate.send(T, v); } }\n", "kafka publish T unresolved_constant medium"},
	}
	for _, c := range cases {
		bs := Extract(c.path, []byte(c.src))
		if len(bs) != 1 || describe(bs[0]) != c.want {
			got := make([]string, len(bs))
			for i, b := range bs {
				got[i] = describe(b)
			}
			t.Errorf("%s: got %q, want [%q]", c.name, got, c.want)
		}
	}
}

// A parameter, a local or a field is not a constant: no binding, rather than a
// guess.
func TestTopicHeldInAVariableIsNotFollowed(t *testing.T) {
	for _, c := range []struct{ path, src string }{
		{"p.go", "package p\n\nimport \"github.com/segmentio/kafka-go\"\n\nconst x = 1\n\nfunc W(ordersTopic string) *kafka.Writer { return &kafka.Writer{Topic: ordersTopic} }\n"},
		{"p.go", "package p\n\nimport \"github.com/segmentio/kafka-go\"\n\nfunc W() *kafka.Writer {\n\tt := topicFor()\n\treturn &kafka.Writer{Topic: t}\n}\n"},
		{"S.java", "class S {\n  void f(String topic) { kafkaTemplate.send(topic, v); }\n}\n"},
		{"S.java", "class S {\n  void f() { kafkaTemplate.send(this.topic, v); }\n}\n"},
		{"p.go", "package p\n\nimport \"github.com/segmentio/kafka-go\"\n\nfunc W(cfg Config) *kafka.Writer { return &kafka.Writer{Topic: cfg.Topic} }\n"},
	} {
		if bs := Extract(c.path, []byte(c.src)); len(bs) != 0 {
			t.Errorf("%s: a variable topic became a binding: %+v", c.path, bs)
		}
	}
}
```

- [ ] **Step 2: Run it and see it fail**

```
GT -run TestTopicsNamedByASameFileConstant ./internal/pipeline
```

Expected: `no const-topic in [...]`. The events tests fail with `got [], want ["kafka publish orders constant high"]` for each resolving case.

- [ ] **Step 3: Implement**

```go
// internal/analyze/events/constants.go
package events

import (
	"regexp"
	"slices"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// A topic is usually named once, as a constant, and used by name. These read
// the file's own string constants and the broker calls whose topic argument is
// a name. A constant this file declares resolves at high: the value is in the
// same text as the call. A constant-shaped name it does not declare is
// recorded as unresolved, for the resolve pass to find in the package's other
// files. Anything else (a parameter, a local, a field) yields no binding.

type constEntry struct {
	value     string
	ambiguous bool // the file gives the name two different values
}

type constTable map[string]constEntry

func (t constTable) add(name, value string) {
	if e, ok := t[name]; ok && (e.ambiguous || e.value != value) {
		t[name] = constEntry{ambiguous: true}
		return
	}
	t[name] = constEntry{value: value}
}

var (
	reGoConstDecl = regexp.MustCompile(`^const\s+([A-Za-z_]\w*)\s*(?:string\s*)?=\s*"([^"\\]*)"\s*$`)
	reGoConstSpec = regexp.MustCompile(`^([A-Za-z_]\w*)\s*(?:string\s*)?=\s*"([^"\\]*)"\s*$`)
	reJavaConst   = regexp.MustCompile(`\b(?:static\s+final|final\s+static)\s+String\s+([A-Za-z_]\w*)\s*=\s*"([^"\\]*)"\s*;`)
	reKotlinConst = regexp.MustCompile(`\bconst\s+val\s+([A-Za-z_]\w*)\s*(?::\s*String\s*)?=\s*"([^"\\$]*)"`)
	reCSharpConst = regexp.MustCompile(`\bconst\s+string\s+([A-Za-z_]\w*)\s*=\s*"([^"\\]*)"\s*;`)
	// Module level only: anchored at column 0.
	rePyConst = regexp.MustCompile(`^([A-Z][A-Z0-9_]*)\s*(?::\s*(?:str|Final|Final\[str\])\s*)?=\s*(?:"([^"\\]*)"|'([^'\\]*)')\s*$`)
	reJSConst = regexp.MustCompile(`^(?:export\s+)?const\s+([A-Za-z_$][\w$]*)\s*(?::\s*string\s*)?=\s*(?:"([^"\\]*)"|'([^'\\]*)')\s*;?\s*$`)
	reTypeDecl = regexp.MustCompile(`\b(?:class|interface|object|enum|record|struct)\s+([A-Za-z_]\w*)`)
)

func fileConstants(ext string, lines []string) constTable {
	t := constTable{}
	inGoBlock := false
	for _, line := range lines {
		switch ext {
		case ".go":
			s := strings.TrimSpace(line)
			switch {
			case inGoBlock && strings.HasPrefix(s, ")"):
				inGoBlock = false
			case inGoBlock:
				if m := reGoConstSpec.FindStringSubmatch(s); m != nil {
					t.add(m[1], m[2])
				}
			case strings.HasPrefix(s, "const ("):
				inGoBlock = true
			default:
				if m := reGoConstDecl.FindStringSubmatch(s); m != nil {
					t.add(m[1], m[2])
				}
			}
		case ".java", ".kt", ".cs":
			re := reJavaConst
			switch ext {
			case ".kt":
				re = reKotlinConst
			case ".cs":
				re = reCSharpConst
			}
			for _, m := range re.FindAllStringSubmatch(line, -1) {
				t.add(m[1], m[2])
			}
		case ".py":
			if m := rePyConst.FindStringSubmatch(line); m != nil {
				t.add(m[1], m[2]+m[3])
			}
		case ".ts", ".tsx", ".js", ".jsx", ".mjs":
			if m := reJSConst.FindStringSubmatch(line); m != nil {
				t.add(m[1], m[2]+m[3])
			}
		}
	}
	return t
}

// fileScan is what the identifier forms need to know about one file,
// computed the first time one matches, so a file with none pays nothing.
type fileScan struct {
	ext    string
	src    string
	lines  []string
	consts constTable
	types  map[string]bool
}

func (s *fileScan) load() {
	if s.consts != nil {
		return
	}
	s.consts = fileConstants(s.ext, s.lines)
	s.types = map[string]bool{}
	for _, m := range reTypeDecl.FindAllStringSubmatch(s.src, -1) {
		s.types[m[1]] = true
	}
}

var nonTopicIdents = map[string]bool{"null": true, "nil": true, "None": true, "true": true,
	"false": true, "this": true, "self": true, "undefined": true}

func splitQualified(ident string) (qual, name string) {
	if i := strings.LastIndexByte(ident, '.'); i >= 0 {
		return ident[:i], ident[i+1:]
	}
	return "", ident
}

// resolveIdent reads a topic argument written as a name.
func (s *fileScan) resolveIdent(ident string) (string, RefKind, bool) {
	if nonTopicIdents[ident] {
		return "", "", false
	}
	s.load()
	qual, name := splitQualified(ident)
	local := qual == "" || qual == "this" || qual == "self" || s.types[qual]
	if e, ok := s.consts[name]; ok && local {
		switch {
		case e.ambiguous:
			return "", RefUnresolvedConstant, true
		case e.value == "":
			return "", "", false
		}
		return e.value, RefConstant, true
	}
	if s.ext == ".go" {
		// pkg.Name is another package's constant and cfg.Topic a field:
		// neither is followed. A bare name the file neither declares nor
		// binds locally is a constant of the package's other files.
		if qual == "" && !goDeclaresLocally(s.src, name) {
			return "", RefUnresolvedConstant, true
		}
		return "", "", false
	}
	if constantShaped(name) && qual != "this" && qual != "self" {
		return "", RefUnresolvedConstant, true
	}
	return "", "", false
}

// constantShaped is a name written the way constants are: ORDERS_TOPIC. In
// Java, Kotlin, C#, Python and TypeScript a camelCase name is a field,
// parameter or local far more often than a constant, and following it would
// be a guess.
func constantShaped(name string) bool {
	letter := false
	for _, r := range name {
		switch {
		case r >= 'A' && r <= 'Z':
			letter = true
		case r >= '0' && r <= '9', r == '_':
		default:
			return false
		}
	}
	return letter && len(name) >= 2
}

// goDeclaresLocally reports whether a Go file binds name as a parameter, a
// short variable declaration or a var anywhere: then the name in a topic
// argument is that variable, not a package constant.
func goDeclaresLocally(src, name string) bool {
	q := regexp.QuoteMeta(name)
	re := regexp.MustCompile(`(?:^|[^\w.])` + q + `\s*(?:,\s*[A-Za-z_]\w*\s*)*:=` +
		`|,\s*` + q + `\s*(?:,\s*[A-Za-z_]\w*\s*)*:=` +
		`|\bvar\s+` + q + `\b` +
		`|[(,]\s*` + q + `(?:\s*,\s*[A-Za-z_]\w*)*\s+[\[\]*.\w]+\s*[,)]`)
	return re.MatchString(src)
}

// identForm is a broker call whose topic argument is a name, not a literal.
type identForm struct {
	key    string // a substring every match contains; the regex runs only on lines that have it
	re     *regexp.Regexp
	broker Broker
	dir    Direction
	exts   []string
}

const identArg = `([A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)*)`

var (
	jvmExts = []string{".java", ".kt"}
	jsExts  = []string{".ts", ".tsx", ".js", ".jsx", ".mjs"}

	identForms = []identForm{
		{"@KafkaListener", regexp.MustCompile(`@KafkaListener\s*\(\s*topics\s*=\s*\{?\s*` + identArg + `\s*[,})]`), BrokerKafka, DirectionConsume, jvmExts},
		{"@RabbitListener", regexp.MustCompile(`@RabbitListener\s*\(\s*queues\s*=\s*\{?\s*` + identArg + `\s*[,})]`), BrokerRabbitMQ, DirectionConsume, jvmExts},
		{"convertAndSend", regexp.MustCompile(`\brabbitTemplate\.convertAndSend\s*\(\s*` + identArg + `\s*,`), BrokerRabbitMQ, DirectionPublish, jvmExts},
		{"@SqsListener", regexp.MustCompile(`@SqsListener\s*\(\s*(?:value\s*=\s*)?\{?\s*` + identArg + `\s*[,})]`), BrokerSQS, DirectionConsume, jvmExts},
		{"@JmsListener", regexp.MustCompile(`@JmsListener\s*\(\s*destination\s*=\s*` + identArg + `\s*[,)]`), BrokerActiveMQ, DirectionConsume, jvmExts},
		{"jmsTemplate", regexp.MustCompile(`\bjmsTemplate\.(?:convertAndSend|send)\s*\(\s*` + identArg + `\s*,`), BrokerActiveMQ, DirectionPublish, jvmExts},
		{"Topic", regexp.MustCompile(`(?:kafka\.Writer|kafka\.WriterConfig|ProducerMessage)\s*\{[^}]*\bTopic\s*:\s*` + identArg + `\s*[,}]`), BrokerKafka, DirectionPublish, []string{".go"}},
		{"ReaderConfig", regexp.MustCompile(`kafka\.ReaderConfig\s*\{[^}]*\bTopic\s*:\s*` + identArg + `\s*[,}]`), BrokerKafka, DirectionConsume, []string{".go"}},
		{"KafkaConsumer", regexp.MustCompile(`\bKafkaConsumer\s*\(\s*` + identArg + `\s*[,)]`), BrokerKafka, DirectionConsume, []string{".py"}},
		{"topic", regexp.MustCompile(`\bproducer\.send\s*\(\s*\{[^}]*\btopic\s*:\s*` + identArg + `\s*[,}]`), BrokerKafka, DirectionPublish, jsExts},
		{"topic", regexp.MustCompile(`\bconsumer\.subscribe\s*\(\s*\{[^}]*\btopic\s*:\s*` + identArg + `\s*[,}]`), BrokerKafka, DirectionConsume, jsExts},
	}

	// A KafkaTemplate of any name sending to a name: t.send(TOPIC, v).
	reTemplateSendIdent = regexp.MustCompile(`\b(\w+)\.send\s*\(\s*` + identArg + `\s*,`)
	// One Topic field on its own line inside a producer or consumer literal.
	reTopicFieldIdent = regexp.MustCompile(`^Topic\s*:\s*` + identArg + `\s*,?\s*$`)
)

func (f identForm) readsIn(ext string) bool { return slices.Contains(f.exts, ext) }

func edgeFor(d Direction) model.EdgeKind {
	if d == DirectionConsume {
		return model.EdgeConsumes
	}
	return model.EdgePublishes
}

// identBinding is the binding for a topic argument written as a name, or
// false when the name is not one a topic can be read from.
func (s *fileScan) identBinding(ident string, broker Broker, dir Direction, fn string, line int) (EventBinding, bool) {
	topic, ref, ok := s.resolveIdent(ident)
	if !ok {
		return EventBinding{}, false
	}
	conf := model.ConfidenceHigh
	if ref == RefUnresolvedConstant {
		conf = model.ConfidenceMedium
	}
	return EventBinding{Broker: broker, Direction: dir, Topic: topic, Function: fn, Line: line,
		Confidence: conf, EdgeKind: edgeFor(dir), Ref: ref, RefName: ident}, true
}
```

In `Extract`, right after `lines := strings.Split(text, "\n")`:

```go
	scan := &fileScan{ext: ext, src: text, lines: lines}
```

Insert after the `reTopicField` block (after line 463, before `if strings.Contains(trimmed, "}") {`):

```go
		// Topics written as a name rather than a literal.
		for _, f := range identForms {
			if !f.readsIn(ext) || !strings.Contains(trimmed, f.key) {
				continue
			}
			if m := f.re.FindStringSubmatch(trimmed); m != nil {
				if nb, ok := scan.identBinding(m[1], f.broker, f.dir, currentFunc, lineNum); ok {
					bindings = append(bindings, nb)
				}
			}
		}
		if (ext == ".java" || ext == ".kt") && strings.Contains(trimmed, ".send") {
			if m := reTemplateSendIdent.FindStringSubmatch(trimmed); m != nil && (m[1] == "kafkaTemplate" || kafkaTemplates[m[1]]) {
				if nb, ok := scan.identBinding(m[2], BrokerKafka, DirectionPublish, currentFunc, lineNum); ok {
					bindings = append(bindings, nb)
				}
			}
		}
		if currentCtx != "" && ext == ".go" {
			if m := reTopicFieldIdent.FindStringSubmatch(trimmed); m != nil {
				dir := DirectionPublish
				if currentCtx == "consumer" {
					dir = DirectionConsume
				}
				if nb, ok := scan.identBinding(m[1], BrokerKafka, dir, currentFunc, lineNum); ok {
					bindings = append(bindings, nb)
				}
			}
		}
```

`finishBindings` (Task 4) already treats a constant whose value is `${...}` as a placeholder, because `Resolved()` covers `RefConstant`.

- [ ] **Step 4: Run it and see it pass**

```
GT ./internal/analyze/events
GT -run 'Event|Topic|Placeholder|Kafka' ./internal/pipeline
```

Expected: `ok`.

- [ ] **Step 5: Commit**

```
git add internal/analyze/events/constants.go internal/analyze/events/constants_test.go internal/analyze/events/events.go internal/pipeline/events_fixture_test.go
git commit -m "events: resolve topic arguments written as a constant the same file declares"
```

---

### Task 7: Constants from another file of the same package (resolve pass, medium)

**Files:**
- Create: `internal/registry/events_refs.go`, `internal/pipeline/eventconstants.go`
- Modify: `internal/analyze/events/constants.go` (add `ConstantValue`), `internal/pipeline/resolve.go:369` (call before `UnifyEventSymbols`)
- Test: `internal/pipeline/events_fixture_test.go`, `internal/analyze/events/constants_test.go`

- [ ] **Step 1: Write the failing test**

```go
// internal/pipeline/events_fixture_test.go (append)

// A Go constant declared in another file of the package: the producer was
// invisible.
func TestTopicConstantFromAnotherFileOfThePackage(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"orders/topics.go":   "package orders\n\nconst ordersTopic = \"orders.created\"\n",
		"orders/producer.go": "package orders\n\nimport \"github.com/segmentio/kafka-go\"\n\nfunc Produce() *kafka.Writer {\n\treturn &kafka.Writer{Topic: ordersTopic}\n}\n",
		"billing/consumer.go": "package billing\n\nimport \"github.com/segmentio/kafka-go\"\n\nfunc Consume() *kafka.Reader {\n\treturn kafka.NewReader(kafka.ReaderConfig{Topic: \"orders.created\"})\n}\n",
	})
	reg, runID, _ := indexTree(t, root, filepath.Join(t.TempDir(), "index.db"))
	report, err := reg.EventTopologyReport(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	top := topicByFQN(report, "event:kafka:orders.created")
	if top == nil || len(top.Producers) != 1 || top.Producers[0].SymbolName != "Produce" {
		t.Fatalf("orders.created = %+v, want produced by Produce", top)
	}
	if p := top.Producers[0]; p.Confidence != "medium" || p.Detail != "kafka publish via ordersTopic (same package)" {
		t.Errorf("producer = %+v, want medium via ordersTopic (same package)", p)
	}
	for _, r := range report {
		if strings.Contains(r.FQN, ":?") {
			t.Errorf("an unresolved topic is left after the pass: %+v", r)
		}
	}
}
```

```go
// internal/analyze/events/constants_test.go (append)
func TestConstantValue(t *testing.T) {
	java := []byte("class OrderTopics {\n  public static final String ORDERS = \"orders\";\n}\n")
	if v, ok := ConstantValue("OrderTopics.java", java, "OrderTopics.ORDERS"); !ok || v != "orders" {
		t.Errorf("OrderTopics.ORDERS = %q %v", v, ok)
	}
	if _, ok := ConstantValue("OrderTopics.java", java, "Other.ORDERS"); ok {
		t.Error("a constant qualified by a class the file does not declare was read")
	}
	goSrc := []byte("package p\n\n// const commented = \"no\"\nconst ordersTopic = \"orders.created\"\n")
	if v, ok := ConstantValue("topics.go", goSrc, "ordersTopic"); !ok || v != "orders.created" {
		t.Errorf("ordersTopic = %q %v", v, ok)
	}
	if _, ok := ConstantValue("topics.go", goSrc, "commented"); ok {
		t.Error("a commented-out constant was read")
	}
}
```

- [ ] **Step 2: Run it and see it fail**

```
GT -run TestTopicConstantFromAnotherFileOfThePackage ./internal/pipeline
```

Expected: `orders.created = &{... Producers:[] ...}, want produced by Produce`. `TestConstantValue` fails to build: `undefined: ConstantValue`.

- [ ] **Step 3: Implement**

Append to `constants.go` (add `"path/filepath"` to its imports):

```go
// ConstantValue returns the string value src declares for ref, a constant name
// as a topic argument wrote it (ORDERS_TOPIC, OrderTopics.ORDERS). A qualified
// name is read only from a file that declares the qualifying type. False when
// src does not declare it, or declares it twice with different values.
func ConstantValue(path string, src []byte, ref string) (string, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	text := string(maskComments(ext, src))
	s := &fileScan{ext: ext, src: text, lines: strings.Split(text, "\n")}
	s.load()
	qual, name := splitQualified(ref)
	if qual != "" && !s.types[qual] {
		return "", false
	}
	e, ok := s.consts[name]
	if !ok || e.ambiguous || e.value == "" {
		return "", false
	}
	return e.value, true
}
```

```go
// internal/registry/events_refs.go
package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// EventRef is an event symbol whose topic the code gives by reference.
type EventRef struct {
	SymbolID int64
	FilePath string
	FQN      string
}

// UnresolvedEventRefs lists the run's event symbols whose FQN carries the
// unresolved marker for kind (":?<kind>:"), as analyze.UnresolvedEventFQN
// writes it.
func (r *Registry) UnresolvedEventRefs(ctx context.Context, runID int64, kind string) ([]EventRef, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, f.path, s.fqn
		  FROM symbols s
		  JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.kind = ? AND instr(s.fqn, ?) > 0
		 ORDER BY s.id`, runID, string(model.KindEvent), ":?"+kind+":")
	if err != nil {
		return nil, fmt.Errorf("registry: unresolved event refs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []EventRef
	for rows.Next() {
		var e EventRef
		if err := rows.Scan(&e.SymbolID, &e.FilePath, &e.FQN); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ConstantDeclaringFiles returns the indexed text of at most limit files
// directly inside dir, other than exclude, that declare a constant, field or
// variable named name. The text is the FTS copy the index holds, so the
// answer describes the run, never the working tree.
func (r *Registry) ConstantDeclaringFiles(ctx context.Context, runID int64, dir, name, exclude string, limit int) ([]FileText, error) {
	inDir, dirArgs := goDirClause(dir)
	args := append([]any{runID, name, exclude}, dirArgs...)
	args = append(args, limit)
	rows, err := r.db.QueryContext(ctx, `
		SELECT DISTINCT f.path, files_fts.content
		  FROM symbols s
		  JOIN files f ON f.id = s.file_id
		  JOIN files_fts_map m ON m.file_id = f.id
		  JOIN files_fts       ON files_fts.rowid = m.fts_rowid
		 WHERE s.index_run_id = ? AND s.name = ?
		   AND s.kind IN ('constant', 'field', 'variable')
		   AND f.path <> ? AND `+inDir+`
		 ORDER BY f.path LIMIT ?`, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: files declaring %q in %q: %w", name, dir, err)
	}
	defer func() { _ = rows.Close() }()
	var out []FileText
	for rows.Next() {
		var ft FileText
		if err := rows.Scan(&ft.Path, &ft.Content); err != nil {
			return nil, err
		}
		out = append(out, ft)
	}
	return out, rows.Err()
}

// RebindEventSymbol gives an unresolved event symbol the topic a later pass
// found for it.
//
// The edges that reach it are capped at ceiling, and their detail says how the
// topic was found ("kafka publish via ordersTopic (same package)"). When the
// file already holds a symbol for the resolved topic on the same line, the
// edges move to that symbol and the unresolved one is deleted, so the unique
// key on symbols (run, fqn, file, line) is never broken.
func (r *Registry) RebindEventSymbol(ctx context.Context, runID, symbolID int64, topic, fqn string, ceiling model.Confidence, note string) error {
	capped := func(c model.Confidence) string {
		if c.Rank() > ceiling.Rank() {
			return string(ceiling)
		}
		return string(c)
	}
	fail := func(err error) error { return fmt.Errorf("registry: rebind event %d: %w", symbolID, err) }
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = tx.Rollback() }()

	const capCase = `CASE confidence WHEN 'exact' THEN ? WHEN 'high' THEN ? WHEN 'medium' THEN ? ELSE confidence END`
	caps := []any{capped(model.ConfidenceExact), capped(model.ConfidenceHigh), capped(model.ConfidenceMedium)}
	if _, err := tx.ExecContext(ctx, `
		UPDATE edges SET confidence = `+capCase+`,
		       detail = replace(COALESCE(detail, ''), ' unresolved constant ', ' via ') || ?
		 WHERE dst_id = ? AND index_run_id = ?`, append(caps, note, symbolID, runID)...); err != nil {
		return fail(err)
	}

	var fileID int64
	var line int
	if err := tx.QueryRowContext(ctx, `SELECT file_id, start_line FROM symbols WHERE id = ? AND index_run_id = ?`,
		symbolID, runID).Scan(&fileID, &line); err != nil {
		return fail(err)
	}
	var existing int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM symbols WHERE index_run_id = ? AND fqn = ? AND file_id = ? AND start_line = ?`,
		runID, fqn, fileID, line).Scan(&existing)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if _, err := tx.ExecContext(ctx, `
			UPDATE symbols SET doc = replace(COALESCE(doc, ''), name, ?), name = ?, fqn = ?, confidence = `+capCase+`
			 WHERE id = ? AND index_run_id = ?`, append([]any{topic, topic, fqn}, append(caps, symbolID, runID)...)...); err != nil {
			return fail(err)
		}
	case err != nil:
		return fail(err)
	default:
		// Move what the unique edge key allows, drop the rest (an edge the
		// existing symbol already has), then the unresolved symbol itself.
		if _, err := tx.ExecContext(ctx, `UPDATE OR IGNORE edges SET dst_id = ? WHERE dst_id = ? AND index_run_id = ?`,
			existing, symbolID, runID); err != nil {
			return fail(err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM edges WHERE dst_id = ? AND index_run_id = ?`, symbolID, runID); err != nil {
			return fail(err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM symbols WHERE id = ? AND index_run_id = ?`, symbolID, runID); err != nil {
			return fail(err)
		}
	}
	return tx.Commit()
}
```

In SQLite, every right-hand side of one `UPDATE` sees the row's old values. So `replace(doc, name, ?)` uses the old name.

```go
// internal/pipeline/eventconstants.go
package pipeline

import (
	"context"
	"fmt"
	"path"
	"path/filepath"

	"github.com/satyendrakumarsingh/graphlume/internal/analyze"
	"github.com/satyendrakumarsingh/graphlume/internal/analyze/events"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// maxConstantFiles bounds the files of one directory read for one name.
const maxConstantFiles = 8

// bindEventConstants resolves topics written as a constant that another file
// of the same package (the same directory) declares. The extractor sees one
// file at a time; this runs once the whole run is indexed, like every other
// cross-file join in Resolve.
//
// It reads the indexed text, never the working tree. A name declared with one
// value is bound at medium: same-package lookup by name is inference, not
// proof. A name with no declaration, or two files that disagree, stays
// unresolved and says so.
func bindEventConstants(ctx context.Context, reg *registry.Registry, runID int64) (int, error) {
	refs, err := reg.UnresolvedEventRefs(ctx, runID, string(events.RefUnresolvedConstant))
	if err != nil {
		return 0, fmt.Errorf("read unresolved event constants: %w", err)
	}
	bound := 0
	for _, ref := range refs {
		broker, _, name, ok := analyze.ParseUnresolvedEventFQN(ref.FQN)
		if !ok {
			continue
		}
		_, last := splitLast(name)
		dir := path.Dir(ref.FilePath)
		if dir == "." {
			dir = ""
		}
		files, err := reg.ConstantDeclaringFiles(ctx, runID, dir, last, ref.FilePath, maxConstantFiles)
		if err != nil {
			return bound, fmt.Errorf("files declaring %s: %w", name, err)
		}
		value, values := "", 0
		for _, f := range files {
			if filepath.Ext(f.Path) != filepath.Ext(ref.FilePath) {
				continue
			}
			v, ok := events.ConstantValue(f.Path, []byte(f.Content), name)
			if !ok {
				continue
			}
			if values == 0 || v != value {
				values++
			}
			value = v
		}
		if values != 1 {
			continue
		}
		if err := reg.RebindEventSymbol(ctx, runID, ref.SymbolID, value, analyze.EventFQN(broker, value),
			model.ConfidenceMedium, " (same package)"); err != nil {
			return bound, err
		}
		bound++
	}
	return bound, nil
}

func splitLast(ident string) (qual, name string) {
	for i := len(ident) - 1; i >= 0; i-- {
		if ident[i] == '.' {
			return ident[:i], ident[i+1:]
		}
	}
	return "", ident
}
```

In `resolve.go`, insert before line 369 (`merged, err := reg.UnifyEventSymbols(ctx, runID)`):

```go
	// Topics named by a constant another file of the package declares bind
	// before the per-file event symbols are folded, so the folded node has
	// every producer and consumer.
	if _, err := bindEventConstants(ctx, reg, runID); err != nil {
		return stats, fmt.Errorf("bind event constants: %w", err)
	}
```

- [ ] **Step 4: Run it and see it pass**

```
GT ./internal/analyze/events ./internal/registry
GT -run 'Event|Topic|Constant|Kafka|Consumes' ./internal/pipeline
```

Expected: `ok`.

- [ ] **Step 5: Commit**

```
git add internal/analyze/events/constants.go internal/analyze/events/constants_test.go internal/registry/events_refs.go internal/pipeline/eventconstants.go internal/pipeline/resolve.go internal/pipeline/events_fixture_test.go
git commit -m "resolve: bind topics named by a constant from another file of the same package, at medium"
```

---

### Task 8: Generic method names need proof; tiers; false-positive corpus; extractor fuzz

**Files:**
- Create: `internal/analyze/events/falsepositive_test.go`
- Modify: `internal/analyze/events/events.go`:
  - `:136` (`rePythonKafkaSend` replaced)
  - `:489-499` (Python send)
  - `:524-549` (AMQP)
  - `:664-716` (MQTT, Socket.IO, Redis/NATS tiers)
- Modify: `internal/analyze/events/events_test.go:80-96` (one import line in a fixture; see Decision 5)

- [ ] **Step 1: Write the failing test**

```go
// internal/analyze/events/falsepositive_test.go
package events

import (
	"strings"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// fpCorpus is code that talks to no broker. Every entry produced at least one
// topic before the extractor learned to ask for proof, or is a shape it must
// never start reading.
var fpCorpus = []struct{ path, src string }{
	{"py/worker.py", "import requests\nfrom kafka import KafkaConsumer\n\ndef http_call():\n    client = requests.Session()\n    client.send(\"py-http-not-a-topic\")\n"},
	{"net.py", "import socket\ns = socket.socket()\ns.send(b\"x\")\nclient.send(\"hello\")\n"},
	{"dispatch.rb", "class Dispatcher\n  def run(obj)\n    obj.send(\"perform_now\")\n    client.send(\"reload\")\n  end\nend\n"},
	{"bus.go", "package bus\n\nfunc Notify(b *Bus, q *Queue) {\n\tb.Publish(\"user\", \"created\")\n\tq.Consume(\"jobs\")\n}\n"},
	{"Http.java", "import java.net.http.HttpClient;\nclass C {\n  void f() { httpClient.send(\"http-not-a-topic\"); mailSender.send(\"welcome\"); }\n}\n"},
	{"server.js", "const express = require('express');\napp.get('/', (req, res) => { res.send('ok'); ws.send('ping'); process.send('ready'); });\nemitter.emit('data');\nconst s = new Set(); s.add('x');\n"},
	{"doc.go", "package p\n\n// Publish sends to kafka: w.Publish(\"a\", \"b\") and &kafka.Writer{Topic: \"doc-topic\"}\nfunc P() {}\n"},
	{"log.py", "import logging\nlog = logging.getLogger(__name__)\nlog.info(\"publishing to topic orders\")\n"},
	{"t.ts", "export const TOPIC = 'orders';\nexport function f(topic: string) { console.log(topic, TOPIC); }\n"},
	{"k.kt", "fun f() { val publish = true; println(\"topic\") }\n"},
	{"req.py", "import requests\nsession = requests.Session()\nsession.send(prepared)\nsession.send(\"not-a-topic\")\n"},
}

func TestNonBrokerCodeYieldsNoTopics(t *testing.T) {
	for _, c := range fpCorpus {
		if bs := Extract(c.path, []byte(c.src)); len(bs) != 0 {
			t.Errorf("%s: non-broker code gave %d binding(s): %+v", c.path, len(bs), bs)
		}
	}
}

// A literal at a named broker API is high. A generic method name read only
// because the file imports the library is medium.
func TestGenericCallsAreMediumAndNamedAPIsHigh(t *testing.T) {
	cases := []struct{ path, src, topic string; want model.Confidence }{
		{"n.go", "package x\nimport \"github.com/nats-io/nats.go\"\nfunc run(nc *nats.Conn) {\n\tnc.Publish(\"orders.created\", data)\n}\n", "orders.created", model.ConfidenceMedium},
		{"a.go", "package x\nimport amqp \"github.com/rabbitmq/amqp091-go\"\nfunc run(ch *amqp.Channel) {\n\tch.Publish(\"ex\", \"rk\", false, false, msg)\n}\n", "ex", model.ConfidenceMedium},
		{"p.py", "from kafka import KafkaProducer\nproducer = KafkaProducer()\nproducer.send(\"orders\", v)\n", "orders", model.ConfidenceHigh},
		{"q.py", "from kafka import KafkaProducer\nclass S:\n    def f(self):\n        self.producer.send(\"orders\", v)\n", "orders", model.ConfidenceMedium},
		{"S.java", "class S {\n  void f() { kafkaTemplate.send(\"orders\", v); }\n}\n", "orders", model.ConfidenceHigh},
		{"m.py", "import paho.mqtt.client as mqtt\ndef f(c):\n    c.publish(\"devices/1\", p)\n", "devices/1", model.ConfidenceMedium},
	}
	for _, c := range cases {
		bs := Extract(c.path, []byte(c.src))
		if len(bs) != 1 || bs[0].Topic != c.topic || bs[0].Confidence != c.want {
			t.Errorf("%s: got %+v, want %s at %s", c.path, bs, c.topic, c.want)
		}
	}
}

func FuzzExtract(f *testing.F) {
	for _, c := range fpCorpus {
		f.Add(c.path, c.src)
	}
	for _, s := range []struct{ path, src string }{
		{"S.java", "class S {\n  private static final String T = \"t\";\n  @KafkaListener(topics = \"${a.b}\")\n  void on() {}\n  void f() { kafkaTemplate.send(T, v); }\n}\n"},
		{"p.go", "package p\nimport \"github.com/segmentio/kafka-go\"\nconst (\n\tx = \"y\"\n)\nfunc W() { _ = &kafka.Writer{Topic: x} }\n"},
		{"w.py", "from kafka import KafkaConsumer\nORDERS = 'o'\nc = KafkaConsumer(ORDERS)\n\"\"\"doc\n"},
		{"q.go", "package q\nfunc S() { svc.SendMessage(&sqs.SendMessageInput{QueueUrl: aws.String(\"https://h/1/q\")}) }\n"},
	} {
		f.Add(s.path, s.src)
	}
	f.Fuzz(func(t *testing.T, path, src string) {
		lines := strings.Count(src, "\n") + 1
		for _, b := range Extract(path, []byte(src)) {
			switch {
			case b.Line < 1 || b.Line > lines:
				t.Fatalf("line %d outside 1..%d: %+v", b.Line, lines, b)
			case !b.Confidence.Valid() || b.Confidence == model.ConfidenceExact:
				t.Fatalf("confidence %q is not a heuristic tier: %+v", b.Confidence, b)
			case (b.Direction == DirectionPublish) != (b.EdgeKind == model.EdgePublishes):
				t.Fatalf("direction and edge disagree: %+v", b)
			case b.Resolved() == (b.Topic == ""):
				t.Fatalf("resolved=%v with topic %q: %+v", b.Resolved(), b.Topic, b)
			case !b.Resolved() && (b.RefName == "" || b.Confidence.Rank() > model.ConfidenceMedium.Rank()):
				t.Fatalf("unresolved binding without a name or above medium: %+v", b)
			case strings.ContainsAny(b.Topic+b.RefName, "\r\n"):
				t.Fatalf("a topic spans lines: %+v", b)
			}
		}
	})
}
```

In `events_test.go`, `TestExtractPositiveGoSaramaAndAMQP` (line 81): the fixture gains the import a RabbitMQ producer has. Every assertion stays as it is.

```go
	goSrc := []byte(`package queue

import amqp "github.com/rabbitmq/amqp091-go"

func ProduceOrder() {
```

- [ ] **Step 2: Run it and see it fail**

```
GT -run 'TestNonBrokerCodeYieldsNoTopics|TestGenericCalls' ./internal/analyze/events
```

Expected (on top of Tasks 1-7; the masking of Task 1 already clears `doc.go`):
- `py/worker.py: non-broker code gave 1 binding(s)`
- `net.py: ... 1 binding(s)`, `dispatch.rb: ... 1 binding(s)`, `bus.go: ... 2 binding(s)`
- `n.go: got [... Confidence:high ...], want orders.created at medium` (also `a.go` and `m.py`)
- `p.py: got [... Confidence:medium ...], want orders at high`

`req.py`, `server.js` and `Http.java` already pass. They are in the corpus so that the new receiver rule can never start reading them.

- [ ] **Step 3: Implement**

Replace `rePythonKafkaSend` (line 136) with:

```go
	// A generic x.send("name") in Python, and the assignments that say what x is.
	reSendCall     = regexp.MustCompile(`\b([A-Za-z_][\w.]*)\.send\s*\(\s*["']([^"']+)["']`)
	rePyAssign     = regexp.MustCompile(`(?m)^[ \t]*([A-Za-z_][\w.]*)\s*=\s*(?:await\s+)?([A-Za-z_][\w.]*)\s*\(`)
	reProducerName = regexp.MustCompile(`(?:^|\.)_?(?:\w+_)?producer$`)
```

Add:

```go
// pyConstructors maps each receiver a Python file assigns from a call to the
// last segment of what it called: client -> Session, producer -> KafkaProducer.
func pyConstructors(src string) map[string]string {
	out := map[string]string{}
	for _, m := range rePyAssign.FindAllStringSubmatch(src, -1) {
		ctor := m[2]
		if i := strings.LastIndexByte(ctor, '.'); i >= 0 {
			ctor = ctor[i+1:]
		}
		out[m[1]] = ctor
	}
	return out
}

// pySendConfidence decides whether recv.send("topic") is a producer.
//
// send is the most generic method name there is (requests.Session.send,
// socket.send, Ruby's Object#send), so the receiver must be shown to be a
// producer:
//   - It is assigned in this file from KafkaProducer or AIOKafkaProducer: high.
//   - It is assigned from another *Producer constructor in a file that imports
//     a Kafka or ActiveMQ client: medium.
//   - It is not assigned here but is itself named producer (self.producer,
//     _producer, order_producer) in such a file: medium.
// A receiver assigned from anything else is not a producer.
func pySendConfidence(recv string, ctors map[string]string, brokerImported bool) (model.Confidence, bool) {
	if ctor, assigned := ctors[recv]; assigned {
		switch {
		case ctor == "KafkaProducer" || ctor == "AIOKafkaProducer":
			return model.ConfidenceHigh, true
		case brokerImported && strings.HasSuffix(ctor, "Producer"):
			return model.ConfidenceMedium, true
		}
		return "", false
	}
	if brokerImported && reProducerName.MatchString(recv) {
		return model.ConfidenceMedium, true
	}
	return "", false
}
```

Beside the other `uses*` flags in `Extract`:

```go
	usesAMQP := strings.Contains(lowerSrc, "amqp") || strings.Contains(lowerSrc, "rabbitmq")
	var pyCtors map[string]string
	if ext == ".py" && strings.Contains(text, ".send") {
		pyCtors = pyConstructors(text)
	}
```

Replace the Python send block (`:489-499`):

```go
		if ext == ".py" && quoted && !reStompPySend.MatchString(trimmed) {
			if m := reSendCall.FindStringSubmatch(trimmed); m != nil {
				if conf, ok := pySendConfidence(m[1], pyCtors, usesKafka || usesActiveMQ); ok {
					bindings = append(bindings, EventBinding{
						Broker: genericBroker, Direction: DirectionPublish, Topic: m[2], Function: currentFunc,
						Line: lineNum, Confidence: conf, EdgeKind: model.EdgePublishes,
					})
				}
			}
		}
```

Wrap the AMQP consume block (`:524-534`) and publish block (`:535-549`) in `if usesAMQP { ... }`, and set `Confidence: model.ConfidenceMedium` in both. They are `.Consume`/`.Publish` on any receiver, so the library in the file is the only evidence.

In the MQTT block (`:672`), set `Confidence: model.ConfidenceMedium`.

In the Socket.IO block (`:677-688`):
- the `reSIOEmit` and `reSIOOn` bindings take `model.ConfidenceMedium`;
- `reNestSubMsg` keeps `model.ConfidenceHigh`, because `@SubscribeMessage` is a named API.

Replace the loop at `:682-687` with:

```go
				for _, x := range []struct {
					re   *regexp.Regexp
					conf model.Confidence
				}{{reSIOOn, model.ConfidenceMedium}, {reNestSubMsg, model.ConfidenceHigh}} {
					if m := x.re.FindStringSubmatch(trimmed); len(m) > 1 && !sioReserved[m[1]] {
						bindings = append(bindings, EventBinding{Broker: BrokerSocketIO, Direction: DirectionConsume, Topic: m[1], Function: currentFunc,
							Line: lineNum, Confidence: x.conf, EdgeKind: model.EdgeConsumes})
					}
				}
```

In the Redis/NATS block (`:696-715`), give `ch` a confidence parameter:

```go
			ch := func(re *regexp.Regexp, b Broker, dir Direction, kind model.EdgeKind, conf model.Confidence) {
				if m := re.FindStringSubmatch(trimmed); len(m) > 1 {
					bindings = append(bindings, EventBinding{
						Broker: b, Direction: dir, Topic: m[1], Function: currentFunc,
						Line: lineNum, Confidence: conf, EdgeKind: kind,
					})
				}
			}
```

Pass `model.ConfidenceMedium` for `reChanPublish` and `reChanSubscribe`. Pass `model.ConfidenceHigh` for `reRedisConvert`, `reRedisTopicObj`, `reRedisXAdd` and `reRedisXRead`: those names exist only in Redis clients.

- [ ] **Step 4: Run it and see it pass**

```
GT ./internal/analyze/events
GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -run '^$' -fuzz '^FuzzExtract$' -fuzztime 60s ./internal/analyze/events
```

Expected: `ok`, and the fuzz run ends with no failing input. A failure the fuzzer finds is fixed at its root in `events.go`, its input is kept in `testdata/fuzz/FuzzExtract/`, and the run is repeated.

- [ ] **Step 5: Commit**

```
git add internal/analyze/events
git commit -m "events: require proof for generic send/publish/consume calls and grade them medium"
```

---

### Task 9: SQS in Go through aws.String and SendMessageInput

**Files:**
- Modify: `internal/analyze/events/events.go` (two patterns in the SQS group `:151-158`, a context flag, and the SQS checks `:577-610`)
- Test: `internal/analyze/events/events_test.go`

- [ ] **Step 1: Write the failing test**

```go
// internal/analyze/events/events_test.go (append)
func TestSQSGoInputStructWithAwsString(t *testing.T) {
	src, err := os.ReadFile("testdata/ev/gosvc/producer.go")
	if err != nil {
		t.Fatal(err)
	}
	b := find(Extract("gosvc/producer.go", src), "orders-queue", DirectionPublish)
	if b == nil || b.Broker != BrokerSQS || b.Line != 23 || b.Function != "SendSQS" || b.Confidence != model.ConfidenceHigh {
		t.Fatalf("aws.String queue URL = %+v, want sqs publish orders-queue at line 23 in SendSQS, high", b)
	}
	multi := "package q\n\nfunc Poll(svc *sqs.SQS) {\n\tout, _ := svc.ReceiveMessage(&sqs.ReceiveMessageInput{\n\t\tQueueUrl: aws.String(\"https://sqs.eu-west-1.amazonaws.com/1/jobs\"),\n\t})\n\t_ = out\n}\n"
	if b := find(Extract("q.go", []byte(multi)), "jobs", DirectionConsume); b == nil || b.Line != 5 {
		t.Errorf("multi-line ReceiveMessageInput = %+v, want sqs consume jobs at line 5", b)
	}
}
```

Add `"os"` to the test file's imports.

- [ ] **Step 2: Run it and see it fail**

```
GT -run TestSQSGoInputStructWithAwsString ./internal/analyze/events
```

Expected: `aws.String queue URL = <nil>, want sqs publish orders-queue ...`.

- [ ] **Step 3: Implement**

Add to the SQS patterns:

```go
	// aws-sdk-go v1 and v2: &sqs.SendMessageInput{QueueUrl: aws.String("...")},
	// on one line or with the field on its own line.
	reSqsGoInput     = regexp.MustCompile(`sqs\.(SendMessage(?:Batch)?|ReceiveMessage)Input\s*\{[^}]*\bQueueUrl\s*:\s*(?:aws\.String\s*\(\s*)?"([^"]+)"`)
	reSqsGoInputOpen = regexp.MustCompile(`sqs\.(SendMessage(?:Batch)?|ReceiveMessage)Input\s*\{\s*$`)
	reSqsGoQueueURL  = regexp.MustCompile(`^QueueUrl\s*:\s*(?:aws\.String\s*\(\s*)?"([^"]+)"`)
```

Beside `currentCtx`, declare `sqsCtx := ""`. In the SQS section, after the `reSqsSend` block:

```go
		if ext == ".go" && strings.Contains(trimmed, "Input") {
			if m := reSqsGoInput.FindStringSubmatch(trimmed); m != nil {
				bindings = append(bindings, sqsGoBinding(m[1], m[2], currentFunc, lineNum))
			} else if m := reSqsGoInputOpen.FindStringSubmatch(trimmed); m != nil {
				sqsCtx = m[1]
			}
		}
		if sqsCtx != "" {
			if m := reSqsGoQueueURL.FindStringSubmatch(trimmed); m != nil {
				bindings = append(bindings, sqsGoBinding(sqsCtx, m[1], currentFunc, lineNum))
			}
			if strings.Contains(trimmed, "}") {
				sqsCtx = ""
			}
		}
```

Add:

```go
// sqsGoBinding is a queue named by an aws-sdk-go input struct: SendMessage and
// SendMessageBatch publish, ReceiveMessage consumes.
func sqsGoBinding(op, url, fn string, line int) EventBinding {
	dir := DirectionPublish
	if op == "ReceiveMessage" {
		dir = DirectionConsume
	}
	return EventBinding{Broker: BrokerSQS, Direction: dir, Topic: cleanQueueName(url), Function: fn,
		Line: line, Confidence: model.ConfidenceHigh, EdgeKind: edgeFor(dir)}
}
```

Line 24 of the fixture is matched by both `reSqsSend` and `reSqsGoInput`. `dedupeBindings` keeps one copy.

- [ ] **Step 4: Run it and see it pass**

```
GT ./internal/analyze/events
```

Expected: `ok`.

- [ ] **Step 5: Commit**

```
git add internal/analyze/events/events.go internal/analyze/events/events_test.go
git commit -m "events: read SQS queues from aws-sdk-go input structs, aws.String included"
```

---

### Task 10: Wildcard subscriptions reach the topics they receive

**Files:**
- Create: `internal/analyze/events/wildcard.go`, `internal/analyze/events/wildcard_test.go`, `internal/cli/events_topology.go`
- Modify: `internal/registry/events.go:22-30` (`MatchedBy`), `internal/cli/events.go` (annotate both commands; endpoint label; "none" wording)
- Test: `internal/cli/events_test.go`

- [ ] **Step 1: Write the failing test**

```go
// internal/cli/events_test.go (append)

// nc.Subscribe("orders.*") receives nc.Publish("orders.created"), and
// `events topic orders.created` said "Consumers: none".
func TestWildcardSubscriberConsumesTheTopicsItMatches(t *testing.T) {
	root := evProject(t, "gosvc/producer.go")
	out, err := run(t, root, "events", "topic", "orders.created", "--json")
	if err != nil {
		t.Fatalf("events topic: %v\n%s", err, out)
	}
	var top struct {
		Consumers []map[string]any `json:"consumers"`
	}
	if err := json.Unmarshal([]byte(out), &top); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if len(top.Consumers) != 1 || top.Consumers[0]["symbol_name"] != "Nats" ||
		top.Consumers[0]["matched_by"] != "orders.*" || top.Consumers[0]["confidence"] != "medium" {
		t.Fatalf("consumers = %v, want Nats via orders.* at medium", top.Consumers)
	}
	text, err := run(t, root, "events", "topic", "orders.created")
	if err != nil || !strings.Contains(text, "Nats (subscribed to orders.*)") {
		t.Errorf("text view: %v\n%s", err, text)
	}
}
```

```go
// internal/analyze/events/wildcard_test.go
package events

import "testing"

func TestMatchesSubscription(t *testing.T) {
	cases := []struct {
		b              Broker
		pattern, topic string
		want           bool
	}{
		{BrokerNATS, "orders.*", "orders.created", true},
		{BrokerNATS, "orders.*", "orders.created.v2", false},
		{BrokerNATS, "orders.>", "orders.created.v2", true},
		{BrokerNATS, "orders.>", "orders", false},
		{BrokerNATS, ">", "a.b", true},
		{BrokerNATS, "a.>.b", "a.x.b", false},
		{BrokerRabbitMQ, "orders.*", "orders.created", true},
		{BrokerRabbitMQ, "orders.#", "orders", true},
		{BrokerRabbitMQ, "#.created", "a.b.created", true},
		{BrokerRabbitMQ, "*.created", "a.b.created", false},
		{BrokerMQTT, "devices/+/telemetry", "devices/42/telemetry", true},
		{BrokerMQTT, "devices/#", "devices", true},
		{BrokerMQTT, "#", "$SYS/broker", false},
		{BrokerMQTT, "devices/+", "devices/1/2", false},
		{BrokerKafka, "orders.*", "orders.created", false},
		{BrokerKafka, "orders", "orders", true},
	}
	for _, c := range cases {
		if got := MatchesSubscription(c.b, c.pattern, c.topic); got != c.want {
			t.Errorf("%s %q ~ %q = %v, want %v", c.b, c.pattern, c.topic, got, c.want)
		}
	}
}

func FuzzMatchesSubscription(f *testing.F) {
	f.Add(uint8(0), "orders.*", "orders.created")
	f.Add(uint8(1), "#.a.#.b", "a.b")
	f.Add(uint8(2), "+/#", "$SYS/x")
	f.Fuzz(func(t *testing.T, n uint8, pattern, topic string) {
		b := []Broker{BrokerNATS, BrokerRabbitMQ, BrokerMQTT, BrokerKafka}[int(n)%4]
		got := MatchesSubscription(b, pattern, topic)
		if !IsWildcard(b, pattern) && got != (pattern == topic) {
			t.Fatalf("%s: literal %q ~ %q = %v", b, pattern, topic, got)
		}
	})
}
```

- [ ] **Step 2: Run it and see it fail**

```
GT -run TestWildcardSubscriberConsumesTheTopicsItMatches ./internal/cli
```

Expected: `consumers = [], want Nats via orders.* at medium`. `TestMatchesSubscription` fails to build: `undefined: MatchesSubscription`.

- [ ] **Step 3: Implement**

```go
// internal/analyze/events/wildcard.go
package events

import "strings"

// IsWildcard reports whether name, as a subscription, is a pattern under the
// broker's own rules: NATS `*` and `>` tokens, RabbitMQ topic-exchange `*` and
// `#` words, MQTT `+` and `#` levels. Other brokers have no subscription
// wildcards GraphLume reads.
func IsWildcard(b Broker, name string) bool {
	sep, wild := wildcardSyntax(b)
	if sep == "" {
		return false
	}
	for _, tok := range strings.Split(name, sep) {
		if len(tok) == 1 && strings.ContainsRune(wild, rune(tok[0])) {
			return true
		}
	}
	return false
}

func wildcardSyntax(b Broker) (sep, wild string) {
	switch b {
	case BrokerNATS:
		return ".", "*>"
	case BrokerRabbitMQ:
		return ".", "*#"
	case BrokerMQTT:
		return "/", "+#"
	}
	return "", ""
}

// MatchesSubscription reports whether a message published to topic reaches a
// subscriber of pattern. For a broker without wildcards it is equality.
func MatchesSubscription(b Broker, pattern, topic string) bool {
	switch b {
	case BrokerNATS:
		return matchNATS(strings.Split(pattern, "."), strings.Split(topic, "."))
	case BrokerRabbitMQ:
		return matchRabbit(strings.Split(pattern, "."), strings.Split(topic, "."))
	case BrokerMQTT:
		return matchMQTT(strings.Split(pattern, "/"), strings.Split(topic, "/"))
	}
	return pattern == topic
}

// matchNATS: `*` is one token, `>` one or more and only as the last token.
func matchNATS(p, t []string) bool {
	for i, tok := range p {
		if tok == ">" {
			return i == len(p)-1 && len(t) > i
		}
		if i >= len(t) || (tok != "*" && tok != t[i]) {
			return false
		}
	}
	return len(p) == len(t)
}

// matchMQTT: `+` is one level, `#` any number of levels (the parent included)
// and only last. A topic starting with `$` is not matched by a leading
// wildcard, as the MQTT specification requires.
func matchMQTT(p, t []string) bool {
	if len(t) > 0 && strings.HasPrefix(t[0], "$") && len(p) > 0 && (p[0] == "+" || p[0] == "#") {
		return false
	}
	for i, tok := range p {
		if tok == "#" {
			return i == len(p)-1
		}
		if i >= len(t) || (tok != "+" && tok != t[i]) {
			return false
		}
	}
	return len(p) == len(t)
}

// matchRabbit: `*` is exactly one word and `#` zero or more, anywhere. A
// dynamic program over (pattern word, topic word), so a pattern of many `#` is
// linear in its length rather than exponential.
func matchRabbit(p, t []string) bool {
	m := make([]bool, len(t)+1)
	m[0] = true
	for _, tok := range p {
		next := make([]bool, len(t)+1)
		for j := 0; j <= len(t); j++ {
			switch tok {
			case "#":
				next[j] = m[j] || (j > 0 && next[j-1])
			case "*":
				next[j] = j > 0 && m[j-1]
			default:
				next[j] = j > 0 && m[j-1] && t[j-1] == tok
			}
		}
		m = next
	}
	return m[len(t)]
}
```

In `internal/registry/events.go`, add to `EventEndpoint`:

```go
	// MatchedBy is the wildcard subscription this consumer was matched
	// through ("orders.*"), set by the events command, never stored.
	MatchedBy string `json:"matched_by,omitempty"`
```

```go
// internal/cli/events_topology.go
package cli

import (
	"github.com/satyendrakumarsingh/graphlume/internal/analyze/events"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// annotateTopology adds to the registry's report what is computed when asked
// rather than stored: under each concrete topic, the wildcard subscriptions of
// the same broker that receive it. A wildcard match follows from the broker's
// routing rules, not from the code, so it is never above medium.
func annotateTopology(report []registry.EventTopology) []registry.EventTopology {
	for i := range report {
		w := report[i]
		b := events.Broker(w.Broker)
		if w.Unresolved != "" || len(w.Consumers) == 0 || !events.IsWildcard(b, w.Topic) {
			continue
		}
		for k := range report {
			t := &report[k]
			if k == i || t.Broker != w.Broker || t.Unresolved != "" || events.IsWildcard(b, t.Topic) ||
				!events.MatchesSubscription(b, w.Topic, t.Topic) {
				continue
			}
			for _, c := range w.Consumers {
				c.MatchedBy = w.Topic
				if c.Confidence.Rank() > model.ConfidenceMedium.Rank() {
					c.Confidence = model.ConfidenceMedium
				}
				t.Consumers = append(t.Consumers, c)
			}
		}
	}
	return report
}

// endpointLabel is a producer or consumer as the topic view names it.
func endpointLabel(e registry.EventEndpoint) string {
	fn := e.SymbolName
	if fn == "" {
		fn = e.SymbolFQN
	}
	if e.MatchedBy != "" {
		fn += " (subscribed to " + e.MatchedBy + ")"
	}
	return fn
}
```

In `internal/cli/events.go`:
- After each `EventTopologyReport` call (lines 36 and 96), add `report = annotateTopology(report)`.
- In both endpoint loops (`:124-131`, `:140-147`), replace the `fn := ...` lines with `fn := endpointLabel(p)` and `fn := endpointLabel(c)`.
- Replace the two "none" lines. "None" in the index is unresolved, not absent.

```go
				fmt.Fprintln(out, "Producers: none in this index (another service may publish it, or nothing does)")
```

```go
				fmt.Fprintln(out, "Consumers: none in this index (another service may consume it, or nothing does)")
```

- [ ] **Step 4: Run it and see it pass**

```
GT ./internal/analyze/events ./internal/cli -run 'Events|Wildcard|Matches|Topic'
GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -run '^$' -fuzz '^FuzzMatchesSubscription$' -fuzztime 30s ./internal/analyze/events
```

Expected: `ok`, and no fuzz failure.

- [ ] **Step 5: Commit**

```
git add internal/analyze/events/wildcard.go internal/analyze/events/wildcard_test.go internal/registry/events.go internal/cli/events_topology.go internal/cli/events.go internal/cli/events_test.go
git commit -m "events: list NATS, RabbitMQ and MQTT wildcard subscribers under the topics they receive"
```

---

### Task 11: Test-scoped producers and consumers are marked

**Files:**
- Modify: `internal/registry/events.go` (`TestScope` on `EventEndpoint`), `internal/cli/events_topology.go`, `internal/cli/events.go` (table counts)
- Test: `internal/cli/events_test.go`

- [ ] **Step 1: Write the failing test**

```go
// internal/cli/events_test.go (append)

// A producer under src/test was reported at high, indistinguishable from
// production code.
func TestTestScopedProducerIsMarked(t *testing.T) {
	root := evProject(t, "src/main/java/com/x/OrderService.java", "src/test/java/com/x/OrderServiceTest.java")
	out, err := run(t, root, "events", "--json")
	if err != nil {
		t.Fatalf("events: %v\n%s", err, out)
	}
	var report []struct {
		Topic     string           `json:"topic"`
		Producers []map[string]any `json:"producers"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	scope := map[string]any{}
	for _, r := range report {
		for _, p := range r.Producers {
			scope[r.Topic] = p["test_scope"]
		}
	}
	if scope["test-only-topic"] != true {
		t.Errorf("test-only-topic producer test_scope = %v, want true", scope["test-only-topic"])
	}
	if v, ok := scope["orders-literal"]; !ok || v != nil {
		t.Errorf("orders-literal producer test_scope = %v, want absent", v)
	}
	text, err := run(t, root, "events", "topic", "test-only-topic")
	if err != nil || !strings.Contains(text, "testPublish [test]") {
		t.Errorf("text view: %v\n%s", err, text)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

```
GT -run TestTestScopedProducerIsMarked ./internal/cli
```

Expected: `test-only-topic producer test_scope = <nil>, want true`.

- [ ] **Step 3: Implement**

Add to `EventEndpoint`:

```go
	// TestScope marks a site in a test file, by the same path convention
	// impact uses (capability.IsTestPath). Computed when the report is read.
	TestScope bool `json:"test_scope,omitempty"`
```

In `annotateTopology`, before the wildcard loop:

```go
	// Test files are marked first, so a wildcard consumer copied below keeps
	// its scope.
	for i := range report {
		for _, sites := range [][]registry.EventEndpoint{report[i].Producers, report[i].Consumers} {
			for j := range sites {
				sites[j].TestScope = capability.IsTestPath(sites[j].FilePath)
			}
		}
	}
```

Add `"github.com/satyendrakumarsingh/graphlume/internal/capability"` to that file's imports.

In `endpointLabel`, before the `return`:

```go
	if e.TestScope {
		fn += " [test]"
	}
```

In the `events` table (`internal/cli/events.go:59-64`), so counts say how many sites are test code:

```go
			fmt.Fprintln(tw, "BROKER\tTOPIC\tPRODUCERS\tCONSUMERS\tFQN")
			for _, top := range report {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n",
					top.Broker, topicLabel(top), siteCount(top.Producers), siteCount(top.Consumers), top.FQN)
			}
```

```go
// siteCount is a number of sites, with how many are test code: "3 (1 test)".
func siteCount(sites []registry.EventEndpoint) string {
	tests := 0
	for _, s := range sites {
		if s.TestScope {
			tests++
		}
	}
	if tests == 0 {
		return strconv.Itoa(len(sites))
	}
	return fmt.Sprintf("%d (%d test)", len(sites), tests)
}
```

Add `"strconv"` to `events.go`'s imports.

- [ ] **Step 4: Run it and see it pass**

```
GT -run 'Events|Topic|Wildcard|TestScoped' ./internal/cli
```

Expected: `ok`.

- [ ] **Step 5: Commit**

```
git add internal/registry/events.go internal/cli/events_topology.go internal/cli/events.go internal/cli/events_test.go
git commit -m "events: mark producers and consumers in test files as test-scoped"
```

---

### Task 12: Topics federate across repositories (D8)

**Files:**
- Modify: `internal/multirepo/ports.go` (`EventSource`)
- Modify: `internal/multirepo/federation.go`: `matchKeyFor` `:261-271`, candidate query `:429-439`, `matchContractPair` `:523-528`, remove `cleanTopic` `:635-639`
- Modify: `internal/cli/workspace_sync.go`: `exportContracts` `:336-389`, skipped wording `:427`
- Create: `internal/multirepo/federation_topics_test.go`
- Test: `internal/cli/workspace_sync_test.go`

- [ ] **Step 1: Write the failing test**

```go
// internal/cli/workspace_sync_test.go (append)

const pubSource = `package main

import "github.com/segmentio/kafka-go"

func publishOrder() *kafka.Writer {
	return &kafka.Writer{Topic: "orders.created"}
}

func main() { _ = publishOrder() }
`

const subSource = `package main

import "github.com/segmentio/kafka-go"

func consumeOrders() *kafka.Reader {
	return kafka.NewReader(kafka.ReaderConfig{Topic: "orders.created"})
}

func main() { _ = consumeOrders() }
`

// A publisher in one repository and its consumer in another: sync reported
// "synced 0 contract(s)" and recorded no link.
func TestTopicEdgesStitchCrossRepoPublishers(t *testing.T) {
	ws := isolate(t)
	pub := filepath.Join(ws, "pub")
	if err := os.MkdirAll(pub, 0o755); err != nil {
		t.Fatal(err)
	}
	// A test-only producer is not a contract.
	if err := os.WriteFile(filepath.Join(pub, "orders_test.go"), []byte(
		"package main\n\nimport (\n\t\"testing\"\n\n\t\"github.com/segmentio/kafka-go\"\n)\n\nfunc TestPublish(t *testing.T) { _ = &kafka.Writer{Topic: \"test.only\"} }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	indexGoProject(t, pub, pubSource)
	indexGoProject(t, filepath.Join(ws, "sub"), subSource)
	writeEstate(t, ws, "  - name: pub\n    index: pub\n  - name: sub\n    index: sub\n")

	out, err := syncWorkspace(t, ws)
	if err != nil {
		t.Fatalf("workspace sync: %v\n%s", err, out)
	}
	if !strings.Contains(out, "synced 1 contract(s), 1 skipped") {
		t.Errorf("pub should export its one production topic and skip the test one:\n%s", out)
	}

	out, err = run(t, ws, "workspace", "links", "pub", "--json")
	if err != nil {
		t.Fatalf("workspace links: %v\n%s", err, out)
	}
	var res linksResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if len(res.Links) != 1 {
		t.Fatalf("want one event_flow link from pub to sub, got %+v", res.Links)
	}
	l := res.Links[0]
	if l.From != "pub" || l.To != "sub" || l.Kind != "event_flow" || l.Key != "kafka:orders.created" ||
		l.Rule != "topic_literal" || l.Confidence != "medium" {
		t.Errorf("link = %+v", l)
	}
}
```

```go
// internal/multirepo/federation_topics_test.go
package multirepo

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

func topicWorkspace(t *testing.T) *WorkspaceManager {
	t.Helper()
	db, err := store.InitWorkspaceDB(context.Background(), filepath.Join(t.TempDir(), "workspace.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return NewWorkspaceManager(db)
}

func syncTopics(t *testing.T, mgr *WorkspaceManager, id string, contracts ...ExportedContract) {
	t.Helper()
	svc := WorkspaceService{ServiceID: id, RelPath: "services/" + id, Role: "service", DBPath: "/db/" + id + ".db"}
	if err := mgr.SyncService(context.Background(), svc, contracts); err != nil {
		t.Fatalf("sync %s: %v", id, err)
	}
}

func topicContract(dir, key string) ExportedContract {
	return ExportedContract{Direction: dir, ContractKind: "queue_topic", CanonicalKey: key,
		SymbolFQN: "f", FilePath: "f.go", Line: 1, Confidence: "medium", Source: "heuristic"}
}

// Kafka topics Orders and orders are two topics; cleanTopic lowercased both.
func TestQueueTopicKeysKeepTheirCase(t *testing.T) {
	mgr := topicWorkspace(t)
	syncTopics(t, mgr, "pub", topicContract("writes", "kafka:Orders"))
	syncTopics(t, mgr, "sub", topicContract("consumes", "kafka:orders"))
	page, err := mgr.FindDownstreamLinks(context.Background(), "pub", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Links) != 0 {
		t.Errorf("Orders and orders were linked: %+v", page.Links)
	}
}

func TestWildcardSubscriberLinksAtMedium(t *testing.T) {
	for _, order := range [][2]string{{"pub", "sub"}, {"sub", "pub"}} {
		mgr := topicWorkspace(t)
		contracts := map[string][]ExportedContract{
			"pub": {topicContract("writes", "nats:orders.created"), topicContract("writes", "nats:billing.created"),
				topicContract("writes", "kafka:orders.created")},
			"sub": {topicContract("consumes", "nats:orders.*"), topicContract("consumes", "kafka:orders.*")},
		}
		for _, id := range order {
			syncTopics(t, mgr, id, contracts[id]...)
		}
		page, err := mgr.FindDownstreamLinks(context.Background(), "pub", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Links) != 1 {
			t.Fatalf("sync order %v: want one link, got %+v", order, page.Links)
		}
		if l := page.Links[0]; l.DstServiceID != "sub" || l.LinkKind != "event_flow" || l.MatchRule != "topic_wildcard" || l.Confidence != "medium" {
			t.Errorf("sync order %v: link = %+v", order, l)
		}
	}
}
```

- [ ] **Step 2: Run it and see it fail**

```
GT -run TestTopicEdgesStitchCrossRepoPublishers ./internal/cli
GT -run 'TestQueueTopicKeysKeepTheirCase|TestWildcardSubscriberLinksAtMedium' ./internal/multirepo
```

Expected:
- `pub should export its one production topic and skip the test one: ... synced 0 contract(s)`, then `want one event_flow link from pub to sub, got []`
- `Orders and orders were linked`
- `want one link, got []`

- [ ] **Step 3: Implement**

`internal/multirepo/ports.go`, after the `MemberSource` assertion:

```go
// EventSource is the read a member needs to export its event topics. It is
// separate from MemberSource for the reason GoModuleSource is: the federation's
// fakes need not implement a method they never call. A member whose source
// does not satisfy it exports no topics. *registry.Registry satisfies it.
type EventSource interface {
	EventTopologyReport(ctx context.Context, runID int64) ([]registry.EventTopology, error)
}

var _ EventSource = (*registry.Registry)(nil)
```

`federation.go`: import `"github.com/satyendrakumarsingh/graphlume/internal/analyze/events"`. Replace the `queue_topic` case of `matchKeyFor`:

```go
	case "queue_topic":
		// Kept exactly: every broker compares names byte for byte. seg_count
		// marks a wildcard subscription, so a concrete topic can find the
		// patterns of its broker without reading every contract.
		key = strings.TrimSpace(key)
		if b, t, ok := topicKey(key); ok && events.IsWildcard(b, t) {
			return key, 1
		}
		return key, 0
```

Replace the candidate query branch (`:431-439`):

```go
		switch c.kind {
		case "http_route":
			q = `SELECT ` + contractCols + ` FROM exported_contracts
			     WHERE contract_kind = 'http_route' AND seg_count = ? AND service_id <> ? ORDER BY id LIMIT ?`
			args = []any{c.segCount, serviceID, maxCandidatesPerContract + 1}
		case "queue_topic":
			q, args = topicCandidates(c, serviceID)
		default:
			q = `SELECT ` + contractCols + ` FROM exported_contracts
			     WHERE contract_kind = ? AND match_key = ? AND service_id <> ? ORDER BY id LIMIT ?`
			args = []any{c.kind, c.matchKey, serviceID, maxCandidatesPerContract + 1}
		}
```

Replace the queue case of `matchContractPair`:

```go
	// 3. Queue / event topic: a publisher (writes, provides) reaches a
	// consumer (reads, consumes) of the same key, or of a wildcard
	// subscription of the same broker that matches it. A wildcard match is
	// the broker's routing rule applied to two names, so it is at most medium.
	case a.kind == "queue_topic" && b.kind == "queue_topic":
		if (a.direction == "writes" || a.direction == "provides") && (b.direction == "reads" || b.direction == "consumes") {
			if strings.TrimSpace(a.key) == strings.TrimSpace(b.key) {
				return "event_flow", base, "topic_literal", true
			}
			ab, at, okA := topicKey(a.key)
			bb, bt, okB := topicKey(b.key)
			if okA && okB && ab == bb && !events.IsWildcard(ab, at) && events.IsWildcard(bb, bt) &&
				events.MatchesSubscription(bb, bt, at) {
				return "event_flow", capConfidence(base, "medium"), "topic_wildcard", true
			}
		}
```

Delete `cleanTopic`. Its only callers were the two replaced above. Add:

```go
// topicKey splits a queue_topic key, "kafka:orders.created", into broker and
// topic. A broker name has no colon and a topic may ("chat:message"), so the
// split is at the first one.
func topicKey(key string) (events.Broker, string, bool) {
	b, t, ok := strings.Cut(strings.TrimSpace(key), ":")
	if !ok || b == "" || t == "" {
		return "", "", false
	}
	return events.Broker(b), t, true
}

// topicCandidates is the query for one queue_topic contract's counterparts.
// For a concrete topic: the same key, and the wildcard subscriptions of its
// broker. For a wildcard subscription: every concrete topic of its broker,
// which matchContractPair then tests against the pattern. Both are bounded
// by the same candidate cap as every other kind.
func topicCandidates(c contractRow, serviceID string) (string, []any) {
	broker, _, _ := strings.Cut(c.matchKey, ":")
	prefix := likeLiteral(broker) + ":%"
	if c.segCount == 1 {
		return `SELECT ` + contractCols + ` FROM exported_contracts
		     WHERE contract_kind = 'queue_topic' AND seg_count = 0 AND match_key LIKE ? ESCAPE '\'
		       AND service_id <> ? ORDER BY id LIMIT ?`,
			[]any{prefix, serviceID, maxCandidatesPerContract + 1}
	}
	return `SELECT ` + contractCols + ` FROM exported_contracts
	     WHERE contract_kind = 'queue_topic' AND service_id <> ?
	       AND (match_key = ? OR (seg_count = 1 AND match_key LIKE ? ESCAPE '\'))
	     ORDER BY id LIMIT ?`,
		[]any{serviceID, c.matchKey, prefix, maxCandidatesPerContract + 1}
}

// likeLiteral escapes s for use as a literal prefix in a LIKE ... ESCAPE '\'.
func likeLiteral(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
```

Update the `ContractLink.MatchRule` comment (`federation.go:109`, if it lists rules) to include `topic_wildcard`.

Rows synced by older builds hold lowercased `match_key` values. Each one is rewritten when its member next syncs, because `SyncService` deletes and re-inserts that member's contracts.

`internal/cli/workspace_sync.go`: import `"github.com/satyendrakumarsingh/graphlume/internal/capability"`. Before `return out, skipped, nil` in `exportContracts`:

```go
	// Event topics. A placeholder or an unread constant names no topic another
	// member could match: exported, it would link every service that reads the
	// same configuration key. A site in a test file is not a contract.
	if es, ok := src.(multirepo.EventSource); ok {
		topics, err := es.EventTopologyReport(ctx, runID)
		if err != nil {
			return nil, 0, fmt.Errorf("event topics: %w", err)
		}
		for _, tp := range topics {
			if tp.Unresolved != "" {
				skipped += len(tp.Producers) + len(tp.Consumers)
				continue
			}
			key := tp.Broker + ":" + tp.Topic
			for _, side := range []struct {
				dir   string
				sites []registry.EventEndpoint
			}{{"writes", tp.Producers}, {"consumes", tp.Consumers}} {
				for _, s := range side.sites {
					if capability.IsTestPath(s.FilePath) {
						skipped++
						continue
					}
					add(multirepo.ExportedContract{Direction: side.dir, ContractKind: "queue_topic",
						CanonicalKey: key, SymbolFQN: s.SymbolFQN, FilePath: s.FilePath, Line: s.Line})
				}
			}
		}
	}
```

Update the doc comment of `exportContracts` to "endpoints, outbound calls, table usage and event topics". Change `:427` to:

```go
				line += fmt.Sprintf(", %d skipped (dynamic, unresolved, test-only, empty or oversized)", m.Skipped)
```

- [ ] **Step 4: Run it and see it pass**

```
GT ./internal/multirepo
GT -run 'Workspace|Topic' ./internal/cli
```

Expected: `ok`. The existing `TestWorkspaceFederationLifecycleAndMatching` still finds its `kafka:payment.completed` `event_flow` link, because both of its keys are identical.

- [ ] **Step 5: Commit**

```
git add internal/multirepo/ports.go internal/multirepo/federation.go internal/multirepo/federation_topics_test.go internal/cli/workspace_sync.go internal/cli/workspace_sync_test.go
git commit -m "workspace: export event topics as queue_topic contracts and link them exactly or by wildcard"
```

---

### Task 13: `workspace links` says what was not recorded, the right way round

**Files:**
- Modify: `internal/cli/workspace_links.go:43-53` (Long), `:192-197` (`renderLinks`)
- Test: `internal/cli/workspace_sync_test.go`

- [ ] **Step 1: Write the failing test**

```go
// internal/cli/workspace_sync_test.go (append)

// With nothing recorded, links printed "No links recorded: orders depends on
// another member in the last sync": a statement that it does.
func TestWorkspaceLinksWithNoneSaysSoPlainly(t *testing.T) {
	ws := workspaceFixture(t)
	if out, err := syncWorkspace(t, ws); err != nil {
		t.Fatalf("sync: %v\n%s", err, out)
	}
	out, err := run(t, ws, "workspace", "links", "orders")
	if err != nil {
		t.Fatalf("links: %v\n%s", err, out)
	}
	if strings.Contains(out, "depends on another member") || !strings.Contains(out, "No links recorded from orders in the last sync.") {
		t.Errorf("downstream wording:\n%s", out)
	}
	out, err = run(t, ws, "workspace", "links", "web", "--upstream")
	if err != nil || !strings.Contains(out, "No links recorded to web in the last sync.") {
		t.Errorf("upstream wording: %v\n%s", err, out)
	}
}
```

- [ ] **Step 2: Run it and see it fail**

```
GT -run TestWorkspaceLinksWithNoneSaysSoPlainly ./internal/cli
```

Expected: `downstream wording: No links recorded: orders depends on another member in the last sync.`

- [ ] **Step 3: Implement**

Replace `workspace_links.go:192-197`:

```go
	if len(res.Links) == 0 {
		dir := "from"
		if res.Direction == "upstream" {
			dir = "to"
		}
		_, _ = fmt.Fprintf(out, "No links recorded %s %s in the last sync.\n", dir, res.Service)
	} else {
```

Replace the first paragraph of the `Long` help (lines 43-45):

```
Lists the links that start at a service: the routes its outbound calls reach,
the tables it shares and the consumers of the topics it publishes. With
--upstream, the links that end at it: the members that call its routes and the
publishers of the topics it consumes. Read from the workspace database
'graphlume workspace sync' writes.
```

- [ ] **Step 4: Run it and see it pass**

```
GT -run 'Workspace' ./internal/cli
```

Expected: `ok`. `TestWorkspaceSyncLinksARouteCallAcrossMembers` still finds `No links recorded`.

- [ ] **Step 5: Commit**

```
git add internal/cli/workspace_links.go internal/cli/workspace_sync_test.go
git commit -m "workspace links: say which way no link was recorded instead of asserting a dependency"
```

---

### Task 14: Help and reference docs that this work made inaccurate

**Files:**
- Modify: `internal/cli/events.go:18-26` (Short and Long)
- Modify: `internal/mcp/tools.go:344-348` (events description), `internal/mcp/reports.go:716-718` (`eventsNote`)
- Modify: `docs/CLI.md:1953-1962` and `docs/reference/cli.md:1947-1956` (identical events section), `docs/CLI.md:3044-3070` and `docs/reference/cli.md:3038-3064` (workspace section)
- Modify: `docs/reference/mcp-tools.md:697-718`
- Test: `internal/cli/events_test.go`

- [ ] **Step 1: Write the failing test**

```go
// internal/cli/events_test.go (append)

// The help is the contract a user reads: it must state what is now true.
func TestEventsHelpStatesTiersAndUnresolvedTopics(t *testing.T) {
	out, err := run(t, isolate(t), "events", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"NATS", "MQTT", "ActiveMQ", "unresolved", "medium", "case", "wildcard", "test_scope"} {
		if !strings.Contains(out, want) {
			t.Errorf("events --help does not mention %q:\n%s", want, out)
		}
	}
}
```

- [ ] **Step 2: Run it and see it fail**

```
GT -run TestEventsHelpStatesTiersAndUnresolvedTopics ./internal/cli
```

Expected: `events --help does not mention "unresolved"`, and likewise for `medium`, `wildcard` and `test_scope`. Cobra prints `Long` in place of `Short`, and the old `Long` lists four brokers.

- [ ] **Step 3: Implement**

`internal/cli/events.go` `Long`:

```
Reports the event bus topology: the topics, queues and exchanges the code
publishes to or consumes from, and the functions that do it.

Brokers: Kafka, RabbitMQ/AMQP, AWS SQS and SNS, Google Cloud Pub/Sub, ActiveMQ
(STOMP and JMS), Redis pub/sub and streams, NATS, MQTT, Socket.IO, Celery,
BullMQ and Temporal.

Confidence. A topic named by a literal, or by a constant the same file
declares, at a broker API such as kafkaTemplate.send, @KafkaListener,
kafka.Writer or KafkaConsumer is high. It is medium when:
  - the constant is declared in another file of the same package;
  - the method name is generic (publish, subscribe, send, emit, Publish,
    Consume) and only the library in the file says which broker it is;
  - a wildcard subscription receives it (NATS * and >, RabbitMQ * and #,
    MQTT + and #).
Nothing is exact.

A topic written as a configuration placeholder (${app.topic}) or as a constant
the index cannot read is listed as unresolved, with the key or constant name;
configuration values are never read. Topic names are compared exactly, case
included. Comments and docstrings are not read. A producer or consumer in a
test file is marked test_scope ([test] in text). "none in this index" means
none was found here, not that none exists.
```

`internal/mcp/tools.go` events description:

```
List the event bus topics the code publishes to or consumes from (Kafka, RabbitMQ, SQS, SNS, Pub/Sub, ActiveMQ, Redis, NATS, MQTT, Socket.IO, Celery, BullMQ, Temporal), each with its producers and consumers: the function, file, line and confidence of every site. Use it to see who reads what a service emits before changing a message. A topic named by a configuration placeholder or by a constant the index cannot read is listed as unresolved with its key or name; a wildcard subscriber is listed under the topics it receives, at medium, with matched_by; a site in a test file carries test_scope. A topic with no producer here may be published by another service. Filter with topic or broker.
```

`internal/mcp/reports.go` `eventsNote`:

```go
const eventsNote = "Topics are recognised from broker client calls and annotations in the code, never from comments. " +
	"A topic named by a configuration placeholder or by a constant the index cannot read is listed as unresolved, with its key or name; " +
	"a topic held in a variable is not listed. A topic with no producer here is published by another service or by nothing, " +
	"and the index cannot tell which."
```

`docs/CLI.md` and `docs/reference/cli.md`, events section: replace the paragraph after **Answers:** with the same content as the `Long` help above, as Markdown. End it with: "`graphlume events topic <name>` matches the name exactly (or the FQN), then case-insensitively when that matches one topic, and lists its producers and consumers. Event topology is also the MCP `events` tool."

The old sentence "Event topology is not an MCP tool" is wrong: `internal/mcp/reports.go:95` registers it. Remove it.

Workspace section, both files:
- The **Answers** paragraph becomes: "`sync` reads each member's committed index read-only and records its HTTP routes, outbound calls, the tables it reads or writes and the event topics it publishes or consumes in a workspace database; `links` prints the links that start at one service (or, with `--upstream`, end at it)."
- After "Every contract is a heuristic (confidence `medium`, never `exact`).", add: "A topic contract is keyed `broker:topic` and matched exactly, case included (`topic_literal`), or through a NATS, RabbitMQ or MQTT wildcard subscription (`topic_wildcard`, at most `medium`). Unresolved topics and sites in test files are not exported and are counted as skipped."

`docs/reference/mcp-tools.md` events section:
- Replace the broker list in the first sentence with the full list.
- In the JSON sample, add:
  - a consumer carrying `"matched_by": "orders.*"` and `"confidence": "medium"`;
  - a producer carrying `"test_scope": true`;
  - an unresolved row `{"topic": "${app.topic}", "fqn": "event:kafka:?placeholder:app.topic", "unresolved": "placeholder", "ref": "app.topic"}`.
- Add one sentence: "`test_scope` and `matched_by` are omitted when false or empty."
- Replace the closing sentence with: "A topic with no producer here is published by another service or by nothing. A topic named by a placeholder or an unreadable constant is listed as unresolved; one held in a variable is not listed."

- [ ] **Step 4: Run it and see it pass**

```
GT -run 'TestEventsHelp|TestToolReference|TestReadme|TestGate' ./internal/cli ./internal/mcp
```

Expected: `ok`.

- [ ] **Step 5: Commit**

```
git add internal/cli/events.go internal/cli/events_test.go internal/mcp/tools.go internal/mcp/reports.go docs/CLI.md docs/reference/cli.md docs/reference/mcp-tools.md
git commit -m "docs: describe event confidence, unresolved topics, wildcards, test scope and topic federation"
```

---

### Task 15: Changelog

**Files:**
- Modify: `CHANGELOG.md:8-10` (a new subsection under `## [Unreleased]`, after `### Semantic search (opt-in)`)

- [ ] **Step 1: Write the failing test**

```
grep -c '^### Event topics' CHANGELOG.md
```

- [ ] **Step 2: Run it and see it fail**

Expected: `0`.

- [ ] **Step 3: Implement**

```markdown
### Event topics
- Commented-out code no longer produces topics: Java and Go `//` and `/* */`, Python `#` and docstrings are skipped before any pattern is tried.
- A `@KafkaListener` (or any listener annotation or decorator) is attributed to the method it decorates; it was attributed to the method above it.
- Topic names keep their case. `Orders-Case` and `orders-case` are two topics, as every supported broker treats them; `events topic` matches exactly and refuses an ambiguous case-insensitive query, naming the candidates.
- A topic written as a constant resolves: Java `static final String`, Kotlin `const val`, C# `const string`, Go `const`, Python module-level `UPPER = "..."` and TypeScript `export const` in the same file at `high`; a constant from another file of the same package at `medium`, by `resolve`.
- A configuration placeholder (`${app.topic}`) is listed as unresolved with its key, never as a topic named `${app.topic}`, and the listener is linked to the key (`CONFIGURED_BY`); configuration values are never read.
- Generic method names need proof: a Python `x.send("y")` counts only when `x` is a producer, `.Publish`/`.Consume` only in a file using AMQP, and calls recognised only by the library in the file (NATS, Redis `publish`/`subscribe`, MQTT, Socket.IO `emit`/`on`, AMQP) are `medium`. `requests.Session().send(...)` and Ruby's `send` are no longer Kafka publishes.
- SQS queues are read from aws-sdk-go input structs, `aws.String(...)` included.
- NATS (`*`, `>`), RabbitMQ (`*`, `#`) and MQTT (`+`, `#`) wildcard subscribers are listed under the topics they receive, at `medium`, with `matched_by`; "Consumers: none" now reads "none in this index".
- Producers and consumers in test files carry `test_scope`.
- `workspace sync` exports event topics as `queue_topic` contracts and links a publisher in one repository to its consumers in others (`event_flow`, exact key or wildcard); unresolved and test-only sites are skipped. `workspace links` no longer says a service "depends on another member" when nothing was recorded.
```

- [ ] **Step 4: Run it and see it pass**

```
grep -c '^### Event topics' CHANGELOG.md
```

Expected: `1`.

- [ ] **Step 5: Commit**

```
git add CHANGELOG.md
git commit -m "changelog: event topic accuracy and federation"
```

---

### Task 16: Verification

**Touched packages:** `PKGS="./internal/analyze/events ./internal/analyze ./internal/analyze/config ./internal/pipeline ./internal/registry ./internal/cli ./internal/multirepo ./internal/mcp"`

- [ ] **Step 1: Race tests on every touched package**

```
GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -race -count=1 -p 2 $PKGS
```

Expected: `ok` for all eight.

- [ ] **Step 2: Windows**

```
GOOS=windows go vet $PKGS
for p in $PKGS; do GOOS=windows go test -c -o /dev/null "$p" || exit 1; done
```

Expected: no output, exit 0.

- [ ] **Step 3: Format, vet and lint**

```
gofmt -l internal/ cmd/ pkg/
go vet $PKGS
golangci-lint run $PKGS
```

Expected: no files listed, no findings. `.golangci.yml` enables errcheck, govet, staticcheck, gosec, errorlint and the rest. Fix any finding at its root; no `//nolint` and no exclusion.

- [ ] **Step 4: Fuzz**

```
GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -run '^$' -fuzz '^FuzzExtract$' -fuzztime 90s ./internal/analyze/events
GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -run '^$' -fuzz '^FuzzMaskComments$' -fuzztime 45s ./internal/analyze/events
GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -run '^$' -fuzz '^FuzzMatchesSubscription$' -fuzztime 45s ./internal/analyze/events
```

Expected: each ends `PASS` with no new entry in `testdata/fuzz/`.

- [ ] **Step 5: Performance (hot path: `Extract` runs on every source file)**

```
GOPROXY=off GOFLAGS=-mod=mod nice -n 10 go test -run '^$' -bench '^BenchmarkExtract$' -benchmem -count 6 ./internal/analyze/events | tee /tmp/ws3-bench-after.txt
```

Budget, compared with `/tmp/ws3-bench-base.txt` from Task 1 Step 1 (median of 6 runs per sub-benchmark):
- `ns/op` at most 1.20× the baseline for both `.java` and `.go`;
- `allocs/op` at most baseline + 3 (the masked copy, and the lazily built constant table where an identifier form matched).

Over budget means profiling (`-cpuprofile`) and fixing the cause. The budget is not raised.

The resolve pass reads at most 8 files per unresolved constant, and only when such constants exist. Its whole-run cost is checked on this repository. The 90d7c8f binary is the one at `.../scratchpad/bin/graphlume`, and the new one is built in Step 6. For each binary, run this 3 times in a copy of the repository and take the median real time:

```
graphlume index && time graphlume resolve
```

Budget: the new binary's median is at most 1.10× the 90d7c8f median.

- [ ] **Step 6: End-to-end with the built binary on the verified fixture**

```
go build -o /tmp/ws3/graphlume ./cmd/graphlume
rm -rf /tmp/ws3/ev && mkdir -p /tmp/ws3/ev && cp -R internal/analyze/events/testdata/ev/. /tmp/ws3/ev/
cd /tmp/ws3/ev && git init -q && /tmp/ws3/graphlume init && /tmp/ws3/graphlume index && /tmp/ws3/graphlume resolve
/tmp/ws3/graphlume events --json > /tmp/ws3/events.json
```

Check each original failing case.

| # | Case | Check | Expected |
|---|---|---|---|
| 1 | D6 | `grep -c 'commented-topic\|block-commented-topic\|go-commented-topic' /tmp/ws3/events.json` | `0` |
| 2 | D5 | `/tmp/ws3/graphlume events topic orders-literal` | Consumers lists `consume` (Java) and `consume` (`py/worker.py:7`); never `publish` |
| 3 | Constants | `events topic const-topic` | producer `publish` (high, `via TOPIC_CONST`), consumer `consumeConst` |
| 3 | Constants | `events topic go-const-topic` | producer `Produce` (high) |
| 4 | Tiers | `jq -r '.[] \| select(.topic=="orders-literal") \| .producers[].confidence' /tmp/ws3/events.json` | `high` |
| 4 | Tiers | the same check on `orders.created` | `medium` |
| 5 | Placeholder | `/tmp/ws3/graphlume events` | a row `${app.topic} (unresolved: configuration key app.topic)` |
| 5 | Placeholder | `grep -c '"fqn": "event:kafka:${app.topic}"' /tmp/ws3/events.json` | `0` |
| 6 | D7 | `events topic Orders-Case` and `events topic orders-case` | one producer each (lines 17 and 18) |
| 6 | D7 | `events topic ORDERS-CASE` | exits 1, naming both FQNs |
| 7 | Python `.send` | `grep -c py-http-not-a-topic /tmp/ws3/events.json` | `0` |
| 8 | Test files | `events topic test-only-topic` | `testPublish [test]`; JSON `"test_scope": true` |
| 9 | SQS Go | `events topic orders-queue` | producer `SendSQS` at `gosvc/producer.go:23` |
| 10 | NATS wildcard | `events topic orders.created` | `Nats (subscribed to orders.*)` at `medium` |
| 11 | Still passing | — | `orders-literal`, `rabbit-exchange`, `orders-queue-literal` and `py-queue` present |
| 11 | Still passing | `grep -c http-not-a-topic` | `0` |

D8 two-repo check:

```
rm -rf /tmp/ws3/fed && mkdir -p /tmp/ws3/fed/pub /tmp/ws3/fed/sub
printf 'package main\n\nimport "github.com/segmentio/kafka-go"\n\nfunc publishOrder() *kafka.Writer { return &kafka.Writer{Topic: "orders.created"} }\n\nfunc main() { _ = publishOrder() }\n' > /tmp/ws3/fed/pub/main.go
printf 'package main\n\nimport "github.com/nats-io/nats.go"\n\nfunc sub(nc *nats.Conn) { nc.Subscribe("orders.*", nil) }\n\nfunc main() {}\n' > /tmp/ws3/fed/sub/main.go
printf 'package main\n\nimport "github.com/segmentio/kafka-go"\n\nfunc consume() *kafka.Reader { return kafka.NewReader(kafka.ReaderConfig{Topic: "orders.created"}) }\n' > /tmp/ws3/fed/sub/k.go
printf 'package main\n\nimport "github.com/nats-io/nats.go"\n\nfunc pubNats(nc *nats.Conn) { nc.Publish("orders.created", nil) }\n' > /tmp/ws3/fed/pub/n.go
for d in pub sub; do (cd /tmp/ws3/fed/$d && git init -q && /tmp/ws3/graphlume init && /tmp/ws3/graphlume index && /tmp/ws3/graphlume resolve); done
printf 'members:\n  - name: pub\n    index: pub\n  - name: sub\n    index: sub\n' > /tmp/ws3/fed/estate.yml
cd /tmp/ws3/fed && /tmp/ws3/graphlume workspace sync --members estate.yml && /tmp/ws3/graphlume workspace links pub && /tmp/ws3/graphlume workspace links sub
```

Expected:
- 12. `sync` prints `synced 2 contract(s)` for each member, not 0.
- 12. `links pub` lists two `event_flow` links to `sub`:
  - `kafka:orders.created (topic_literal)` at `medium`;
  - `nats:orders.created (topic_wildcard)` at `medium`.
- 13. `links sub` prints `No links recorded from sub in the last sync.`

- [ ] **Step 7: Commit only if Steps 1-6 required a fix**, with a message naming the fix (for example `git commit -m "events: <what the verification found>"`). Otherwise nothing is committed in this task.

---

## Self-review

- **Spec coverage.** Each verified defect maps to a task, and its first test fails on 90d7c8f:
  - D6 → T1, D5 → T2, D7 → T3 and T12, placeholder → T4 and T5, constants → T6 and T7, tiers → T6-T8 and T10.
  - Python `.send` → T8, SQS Go → T9, NATS wildcards → T10 and T12, test files → T11, D8 → T12, wording → T13.
  - Required extras: the extractor fuzz target is in T8 (plus mask and matcher fuzz in T1 and T10); the false-positive corpus is in T8; docs are T14, the changelog T15, verification T16.
  - Decisions 1-7 each have a recommended default, and the plan implements those defaults.
- **Placeholder scan.** No "TBD", "add error handling" or "similar to Task N". Each step shows the code or the exact text. The one fixture edit in T8 is named, justified, and keeps its assertions.
- **Type and name consistency.** These names are used the same way across tasks:
  - `RefKind` / `RefLiteral` / `RefConstant` / `RefUnresolvedConstant` / `RefPlaceholder`
  - `EventBinding.{Ref,RefName,Annotated}`, `Resolved()`, `DisplayTopic()`, `Detail()`
  - `analyze.{EventFQN,UnresolvedEventFQN,BindingFQN,ParseUnresolvedEventFQN}`
  - `registry.EventTopology.{Unresolved,Ref}`, `EventEndpoint.{MatchedBy,TestScope}`, `registry.{UnresolvedEventRefs,ConstantDeclaringFiles,RebindEventSymbol}`
  - `events.{ConstantValue,IsWildcard,MatchesSubscription,AnnotationWindow}`, `multirepo.EventSource`, `cli.{findTopic,topicLabel,annotateTopology,endpointLabel,siteCount}`
  - The existing helpers called are real: `writeTree`, `indexTree`, `run`, `isolate`, `indexGoProject`, `writeEstate`, `syncWorkspace`, `newFullServer`, `fakeReports`, `reportResult`, `goDirClause`, `FileText`, `SymbolByID`, `BindConfigUsages`, `capability.IsTestPath`, `security.Redact`, `store.InitWorkspaceDB`, `NewWorkspaceManager`, `FindDownstreamLinks`.
- **Invariants.**
  - No `exact` anywhere. Unresolved and wildcard sites are ≤ `medium`, and same-package constants are `medium`; the fuzz target asserts the tiers.
  - Empty relationships are reported as "none in this index", not as absence.
  - No configuration value is read or stored.
  - Placeholder keys pass through `security.Redact`.
  - No network. No migration. Wildcards and test scope are computed when read.
- **Hard rules.**
  - No `t.Skip`, retries, build tags, `//nolint` or exclusions.
  - No assertion is weakened. The AMQP fixture gains an import and keeps all three checks.
  - One logical change per commit. Commit messages carry no attribution line.
