package pdg

import (
	"context"
	"go/build"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// BenchmarkSurveyNetHTTP measures the --pdg pass on the Go standard
// library's net/http sources (the corpus the batch-3 storage bench reports
// parse cost on). It reports functions, skipped functions and graph nodes.
func BenchmarkSurveyNetHTTP(b *testing.B) {
	dir := filepath.Join(build.Default.GOROOT, "src", "net", "http")
	entries, err := os.ReadDir(dir)
	if err != nil {
		b.Skip("no net/http sources:", err)
	}
	var srcs []Source
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			b.Fatal(err)
		}
		text := string(data)
		srcs = append(srcs, Source{Path: e.Name(), Lang: "go", Text: func(context.Context) (string, bool, error) { return text, true, nil }})
	}
	b.ResetTimer()
	var rec Record
	for i := 0; i < b.N; i++ {
		if rec, err = Survey(context.Background(), 1, srcs, Options{}); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(rec.Files), "files")
	b.ReportMetric(float64(rec.Functions), "funcs")
	b.ReportMetric(float64(rec.Skipped), "skipped")
	b.ReportMetric(float64(rec.Nodes), "nodes")
}
