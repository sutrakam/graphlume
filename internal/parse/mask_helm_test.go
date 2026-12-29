package parse

import (
	"strings"
	"testing"
)

func TestHelmTemplateDoesNotStopAtByteZero(t *testing.T) {
	src := `apiVersion: v1
kind: Service
metadata:
  name: {{ include "graphlume.name" . }}
  labels:
    {{- include "graphlume.labels" . | nindent 4 }}
spec:
  type: ClusterIP
  ports:
    - name: http
      port: 8080
anchor: &svc graphlume
`
	res := parse(t, "service.yaml", src)
	if res.ParsedBytes == 0 && res.Status != StatusOK {
		t.Fatalf("parse stopped at byte 0: status %v err %v", res.Status, res.Err)
	}
	if res.Status != StatusOK && res.Status != StatusPartial {
		t.Fatalf("status %v err %v", res.Status, res.Err)
	}
	found := false
	for _, s := range res.Symbols {
		if s.Name == "svc" {
			found = true
		}
	}
	if !found {
		t.Errorf("anchor svc was not indexed; symbols %v status %v err %v", symbolNames(res), res.Status, res.Err)
	}
	if strings.Contains(fmtErr(res), "byte 0") {
		t.Errorf("still reports a stop at byte 0: %v", res.Err)
	}
}

func fmtErr(res *Result) string {
	if res.Err == nil {
		return ""
	}
	return res.Err.Error()
}

func TestMaskHelmKeepsLengthAndNewlines(t *testing.T) {
	src := []byte("a: {{ .Values.x }}\nb: 1\n")
	got := maskHelmTemplates(src)
	if len(got) != len(src) {
		t.Fatalf("length %d, want %d", len(got), len(src))
	}
	if strings.Count(string(got), "\n") != strings.Count(string(src), "\n") {
		t.Fatalf("newlines changed: %q", got)
	}
	if strings.Contains(string(got), "{{") {
		t.Fatalf("action still present: %q", got)
	}
}
