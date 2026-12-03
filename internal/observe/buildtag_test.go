package observe

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
)

// The default binary must not link gRPC: OTLP export has no caller in the
// shipped binary (observe.Init is called only from tests), and the exporter
// alone linked about 10 MB of gRPC. `-tags otel` brings it back.
func TestDefaultBuildLinksNoGRPC(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not on PATH")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	list := func(tags ...string) string {
		args := append([]string{"list", "-deps"}, tags...)
		args = append(args, "./cmd/graphlume")
		cmd := exec.Command("go", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOTOOLCHAIN=local")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	if strings.Contains(list(), "google.golang.org/grpc\n") {
		t.Error("the default build links google.golang.org/grpc")
	}
	if !strings.Contains(list("-tags", "otel"), "google.golang.org/grpc") {
		t.Error("-tags otel no longer links the OTLP exporter")
	}
	if strings.Contains(list("-tags", "otel,graphlume_nootlp"), "google.golang.org/grpc\n") {
		t.Error("graphlume_nootlp no longer wins over otel")
	}
}

func TestOTLPInADefaultBuildNamesTheTag(t *testing.T) {
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "-tags" {
				tags := strings.FieldsFunc(s.Value, func(r rune) bool { return r == ',' || r == ' ' })
				if slices.Contains(tags, "otel") && !slices.Contains(tags, "graphlume_nootlp") {
					t.Skip("skipping default-build check under -tags otel")
				}
			}
		}
	}
	_, err := newOTLPSpanExporter(t.Context(), TelemetryOptions{Endpoint: "localhost:4318"})
	if err == nil || !strings.Contains(err.Error(), "-tags otel") {
		t.Fatalf("err = %v, want one naming -tags otel", err)
	}
}
