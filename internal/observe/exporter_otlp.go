//go:build otel && !graphlume_nootlp

package observe

// OTLP export is compiled in by default, but it is not free at the binary
// level. go.opentelemetry.io/otel/exporters/otlp/.../otlpconfig imports
// google.golang.org/grpc even for the HTTP transport, which drags the whole
// gRPC stack into the link. Measured on darwin/amd64, CGO_ENABLED=0, Go 1.25:
//
//	stdout exporters only .................. 7.06 MB
//	stdout + OTLP/HTTP exporters ........... 20.45 MB
//
// The exporter is compiled in only with `-tags otel`. Nothing in the shipped
// binary calls observe.Init (only this package's tests do), so in a default
// build OTLP was ~10 MB of unreachable gRPC and an egress path nobody could
// turn on. Measured 2026-12-02, darwin/arm64, -s -w: 78.4 MB with it, 68.0 MB
// without; 67 linked modules against 58. `graphlume_nootlp` still wins over
// `otel`, so an existing build script that sets it keeps the small binary.
//
// HTTP rather than gRPC is chosen for the wire protocol regardless: every OTLP
// collector accepts it, it traverses proxies a developer machine is likely to
// sit behind, and it needs no keepalive tuning.

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// errNoEndpoint rejects OTLP without a destination. There is no default
// collector address on purpose: guessing localhost:4318 would mean a typo in a
// config file silently starts sending data somewhere.
var errNoEndpoint = errors.New("telemetry exporter is otlp but no endpoint is configured")

func newOTLPSpanExporter(ctx context.Context, opts TelemetryOptions) (sdktrace.SpanExporter, error) {
	if opts.Endpoint == "" {
		return nil, errNoEndpoint
	}
	o := []otlptracehttp.Option{}
	if isURL(opts.Endpoint) {
		o = append(o, otlptracehttp.WithEndpointURL(opts.Endpoint))
	} else {
		o = append(o, otlptracehttp.WithEndpoint(opts.Endpoint))
		if opts.Insecure {
			o = append(o, otlptracehttp.WithInsecure())
		}
	}
	if len(opts.Headers) > 0 {
		o = append(o, otlptracehttp.WithHeaders(opts.Headers))
	}
	exp, err := otlptracehttp.New(ctx, o...)
	if err != nil {
		return nil, fmt.Errorf("otlp trace exporter: %w", err)
	}
	return exp, nil
}

func newOTLPMetricExporter(ctx context.Context, opts TelemetryOptions) (sdkmetric.Exporter, error) {
	if opts.Endpoint == "" {
		return nil, errNoEndpoint
	}
	o := []otlpmetrichttp.Option{}
	if isURL(opts.Endpoint) {
		o = append(o, otlpmetrichttp.WithEndpointURL(opts.Endpoint))
	} else {
		o = append(o, otlpmetrichttp.WithEndpoint(opts.Endpoint))
		if opts.Insecure {
			o = append(o, otlpmetrichttp.WithInsecure())
		}
	}
	if len(opts.Headers) > 0 {
		o = append(o, otlpmetrichttp.WithHeaders(opts.Headers))
	}
	exp, err := otlpmetrichttp.New(ctx, o...)
	if err != nil {
		return nil, fmt.Errorf("otlp metric exporter: %w", err)
	}
	return exp, nil
}

func isURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}
