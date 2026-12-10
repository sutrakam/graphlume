package dispatch

import (
	"testing"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

func find(edges []Edge, ch Channel, key string) *Edge {
	for i := range edges {
		if edges[i].Channel == ch && edges[i].Key == key {
			return &edges[i]
		}
	}
	return nil
}

func TestReactSetStateRenderEdge(t *testing.T) {
	edges := Extract([]File{
		{"src/Counter.tsx", []byte(`import React, { useState } from 'react';
export function Counter() {
  const [count, setCount] = useState(0);
  const inc = () => {
    setCount(count + 1);
  };
  return <div><Label text="x" /><button onClick={inc}>+</button></div>;
}
`)},
		{"src/Label.tsx", []byte(`export function Label(props) {
  return <span>{props.text}</span>;
}
`)},
	})
	e := find(edges, ChannelReactState, "setCount")
	if e == nil {
		t.Fatalf("no setState edge: %+v", edges)
	}
	if e.From.Function != "inc" || e.To.Function != "Counter" || e.Confidence != model.ConfidenceMedium {
		t.Fatalf("bad edge %+v", e)
	}
	j := find(edges, ChannelReactJSX, "Label")
	if j == nil || j.From.Function != "Counter" || j.To.File != "src/Label.tsx" {
		t.Fatalf("bad jsx edge %+v", j)
	}
}

func TestEventEmitterEdge(t *testing.T) {
	edges := Extract([]File{
		{"a.ts", []byte("export function start() {\n  bus.emit('job.done', 1);\n}\n")},
		{"b.ts", []byte("export function wire() {\n  bus.on('job.done', handle);\n}\n")},
		{"c.ts", []byte("export function sock() {\n  io.emit('chat', 1);\n}\n")},
		{"d.ts", []byte("export function sockin() {\n  socket.on('chat', h);\n}\n")},
	})
	e := find(edges, ChannelEmitter, "job.done")
	if e == nil || e.From.Function != "start" || e.To.Function != "wire" || e.Confidence != model.ConfidenceMedium {
		t.Fatalf("bad emitter edge %+v in %+v", e, edges)
	}
	if find(edges, ChannelSocket, "chat") == nil {
		t.Fatalf("no socket edge: %+v", edges)
	}
}

func TestNestOnEventEdge(t *testing.T) {
	edges := Extract([]File{
		{"orders.service.ts", []byte("export class OrdersService {\n  create() {\n    this.emitter.emit('order.created', {});\n  }\n}\n")},
		{"mail.listener.ts", []byte("export class MailListener {\n  @OnEvent('order.created')\n  handleCreated(p) {\n    send(p);\n  }\n}\n")},
	})
	e := find(edges, ChannelNestEvent, "order.created")
	if e == nil || e.From.Function != "create" || e.To.Function != "handleCreated" {
		t.Fatalf("bad nest edge %+v in %+v", e, edges)
	}
}

func TestHalfFlowNotShipped(t *testing.T) {
	edges := Extract([]File{
		{"a.ts", []byte("export function a() {\n  bus.emit('lonely', 1);\n}\n")},
		{"b.ts", []byte("export function b() {\n  bus.on('orphan', h);\n}\n")},
		{"C.tsx", []byte("export function C() {\n  const x = setGhost(1);\n  return <Missing />;\n}\n")},
	})
	if len(edges) != 0 {
		t.Fatalf("half flows shipped: %+v", edges)
	}
}
