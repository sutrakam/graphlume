//go:build !otel || graphlume_nootlp

package observe

// The default build: OTLP is excluded (see exporter_otlp.go for the
// measurement). Asking for OTLP in such a build is a configuration error, not
// a silent downgrade to "none": someone who set the exporter to otlp wants
// export, and quietly giving them nothing would be worse than failing.

import (
	"context"
	"errors"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

var errNoOTLP = errors.New(
	"this graphlume build has no OTLP exporter; build with -tags otel to include it, " +
		"or use the stdout exporter")

func newOTLPSpanExporter(context.Context, TelemetryOptions) (sdktrace.SpanExporter, error) {
	return nil, errNoOTLP
}

func newOTLPMetricExporter(context.Context, TelemetryOptions) (sdkmetric.Exporter, error) {
	return nil, errNoOTLP
}
