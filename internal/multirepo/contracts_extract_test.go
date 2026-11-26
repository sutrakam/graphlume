package multirepo

import "testing"

func TestExtractContractsProtoOpenAPIKafka(t *testing.T) {
	proto := `syntax = "proto3";
package billing.v1;
service ChargeService {
  rpc Create(CreateReq) returns (CreateResp);
}`
	gotProto := ExtractContractsFromContent("api/billing.proto", proto)
	if len(gotProto) != 1 || gotProto[0].URI != "grpc://billing.v1.ChargeService/Create" || gotProto[0].Confidence != "exact" {
		t.Fatalf("unexpected proto contracts: %+v", gotProto)
	}

	oas := `openapi: 3.0.0
paths:
  /v1/charges:
    post:
      summary: Create charge`
	gotOAS := ExtractContractsFromContent("docs/openapi.yaml", oas)
	if len(gotOAS) != 1 || gotOAS[0].URI != "http:///v1/charges" {
		t.Fatalf("unexpected openapi contracts: %+v", gotOAS)
	}

	goSrc := `func emit() {
	producer.Publish("orders.created", payload)
	consumer.Subscribe("orders.created", handle)
}`
	gotKafka := ExtractContractsFromContent("svc/events.go", goSrc)
	if len(gotKafka) != 2 || gotKafka[0].URI != "kafka://orders.created" || gotKafka[0].Role != "producer" || gotKafka[1].Role != "consumer" {
		t.Fatalf("unexpected kafka contracts: %+v", gotKafka)
	}
}
