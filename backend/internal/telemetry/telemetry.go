// Package telemetry instruments Pagerlane itself with OpenTelemetry, using
// the resource attributes and log fields from docs/conventions.md.
package telemetry

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/ArianKhademi/Pagerlane/backend/internal/conventions"
)

// Version is set at build time with -ldflags.
var Version = "dev"

// Resource returns Pagerlane's resource. Kubernetes attributes are added
// when the downward API sets the matching env vars.
func Resource(service, env string) *resource.Resource {
	attrs := []attribute.KeyValue{
		attribute.String(conventions.AttrServiceName, service),
		attribute.String(conventions.AttrServiceVersion, Version),
		attribute.String(conventions.AttrDeploymentEnvironment, env),
		attribute.String(conventions.AttrAppStage, "respond"),
	}
	for env, key := range map[string]string{
		"K8S_NAMESPACE_NAME": conventions.AttrK8sNamespace,
		"K8S_POD_NAME":       conventions.AttrK8sPod,
		"K8S_CONTAINER_NAME": conventions.AttrK8sContainer,
	} {
		if v := os.Getenv(env); v != "" {
			attrs = append(attrs, attribute.String(key, v))
		}
	}
	return resource.NewSchemaless(attrs...)
}

// Setup starts trace and metric export over OTLP gRPC when
// OTEL_EXPORTER_OTLP_ENDPOINT is set. It returns a shutdown function.
func Setup(ctx context.Context, service, env string) (func(context.Context) error, error) {
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" {
		return func(context.Context) error { return nil }, nil
	}
	res := Resource(service, env)
	te, err := otlptracegrpc.New(ctx)
	if err != nil {
		return nil, err
	}
	tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(te), sdktrace.WithResource(res))
	otel.SetTracerProvider(tp)
	me, err := otlpmetricgrpc.New(ctx)
	if err != nil {
		return nil, err
	}
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(sdkmetric.NewPeriodicReader(me, sdkmetric.WithInterval(15*time.Second))), sdkmetric.WithResource(res))
	otel.SetMeterProvider(mp)
	return func(ctx context.Context) error {
		return errors.Join(tp.Shutdown(ctx), mp.Shutdown(ctx))
	}, nil
}

// Metrics are Pagerlane's own instruments.
type Metrics struct {
	Actions      metric.Int64Counter
	ViewDuration metric.Float64Histogram
	Diagnoses    metric.Int64Counter
}

// NewMetrics creates the instruments on the global meter provider.
func NewMetrics() *Metrics {
	m := otel.Meter("pagerlane")
	a, _ := m.Int64Counter("pagerlane.actions", metric.WithDescription("Mitigation actions executed, by kind and outcome"))
	v, _ := m.Float64Histogram("pagerlane.incident_view.duration", metric.WithUnit("ms"),
		metric.WithDescription("Time to assemble the service incident view"))
	d, _ := m.Int64Counter("pagerlane.root_causes", metric.WithDescription("Root-cause answers submitted"))
	return &Metrics{Actions: a, ViewDuration: v, Diagnoses: d}
}

// LogHandler writes JSON logs with the field names from
// docs/conventions.md: trace_id, span_id, severity_text, service.name, body.
type LogHandler struct {
	inner   slog.Handler
	service string
}

// NewLogger returns a logger writing convention-shaped JSON to w.
func NewLogger(w io.Writer, service string, level slog.Level) *slog.Logger {
	inner := slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) > 0 {
				return a
			}
			switch a.Key {
			case slog.MessageKey:
				a.Key = conventions.LogBody
			case slog.LevelKey:
				a.Key = conventions.LogSeverityText
				lvl, _ := a.Value.Any().(slog.Level)
				a.Value = slog.StringValue(SeverityText(lvl))
			case slog.TimeKey:
				a.Key = "timestamp"
			}
			return a
		},
	})
	return slog.New(&LogHandler{inner: inner, service: service})
}

// SeverityText maps slog levels to OpenTelemetry severity text.
func SeverityText(l slog.Level) string {
	switch {
	case l < slog.LevelDebug:
		return "TRACE"
	case l < slog.LevelInfo:
		return "DEBUG"
	case l < slog.LevelWarn:
		return "INFO"
	case l < slog.LevelError:
		return "WARN"
	case l < slog.LevelError+4:
		return "ERROR"
	}
	return "FATAL"
}

// Enabled implements slog.Handler.
func (h *LogHandler) Enabled(ctx context.Context, l slog.Level) bool { return h.inner.Enabled(ctx, l) }

// Handle implements slog.Handler.
func (h *LogHandler) Handle(ctx context.Context, r slog.Record) error {
	sc := trace.SpanContextFromContext(ctx)
	tid, sid := "", ""
	if sc.IsValid() {
		tid, sid = sc.TraceID().String(), sc.SpanID().String()
	}
	r.AddAttrs(
		slog.String(conventions.LogTraceID, tid),
		slog.String(conventions.LogSpanID, sid),
		slog.String(conventions.LogServiceName, h.service),
	)
	return h.inner.Handle(ctx, r)
}

// WithAttrs implements slog.Handler.
func (h *LogHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return &LogHandler{inner: h.inner.WithAttrs(as), service: h.service}
}

// WithGroup implements slog.Handler.
func (h *LogHandler) WithGroup(name string) slog.Handler {
	return &LogHandler{inner: h.inner.WithGroup(name), service: h.service}
}
