// Package datasource defines the adapter interfaces Pagerlane reads through.
// Each backend (Prometheus, Alertmanager, Tempo, Jaeger, OpenSearch, Loki and
// Signalyard's query API) implements one or more of the signal interfaces. Which
// adapter serves which signal is decided by configuration only.
package datasource

import (
	"context"
	"errors"
	"time"
)

// ErrNotImplemented is returned by an adapter for an operation its backend
// does not offer (for example creating a silence where there is no
// Alertmanager).
var ErrNotImplemented = errors.New("datasource: not implemented by this adapter")

// Signal names a kind of telemetry.
type Signal string

const (
	SignalMetrics Signal = "metrics"
	SignalAlerts  Signal = "alerts"
	SignalTraces  Signal = "traces"
	SignalLogs    Signal = "logs"
)

// DataSource is implemented by every adapter.
type DataSource interface {
	Name() string
	Type() string
	Health(ctx context.Context) error
}

// Point is one sample of a time series.
type Point struct {
	T time.Time `json:"t"`
	V float64   `json:"v"`
}

// Series is a labelled time series.
type Series struct {
	Labels map[string]string `json:"labels"`
	Points []Point           `json:"points"`
}

// Sample is an instant vector element.
type Sample struct {
	Labels map[string]string `json:"labels"`
	Value  float64           `json:"value"`
	T      time.Time         `json:"t"`
}

// Exemplar links a metric observation to a trace.
type Exemplar struct {
	Labels  map[string]string `json:"labels"`
	TraceID string            `json:"trace_id"`
	SpanID  string            `json:"span_id"`
	Value   float64           `json:"value"`
	T       time.Time         `json:"t"`
}

// MetricsSource serves metrics.
type MetricsSource interface {
	DataSource
	QueryRange(ctx context.Context, query string, start, end time.Time, step time.Duration) ([]Series, error)
	Query(ctx context.Context, query string, at time.Time) ([]Sample, error)
	Exemplars(ctx context.Context, query string, start, end time.Time) ([]Exemplar, error)
}

// Alert is a firing or resolved alert.
type Alert struct {
	Fingerprint  string            `json:"fingerprint"`
	Name         string            `json:"alertname"`
	State        string            `json:"state"`
	Severity     string            `json:"severity"`
	ServiceName  string            `json:"service_name"`
	Summary      string            `json:"summary"`
	Description  string            `json:"description"`
	Labels       map[string]string `json:"labels"`
	Annotations  map[string]string `json:"annotations"`
	StartsAt     time.Time         `json:"starts_at"`
	EndsAt       time.Time         `json:"ends_at"`
	GeneratorURL string            `json:"generator_url"`
	SilencedBy   []string          `json:"silenced_by"`
	// ServiceFromConfig is set when the alert has no service_name label and
	// ServiceName came from the alert_services map in Pagerlane's config.
	ServiceFromConfig bool `json:"service_from_config,omitempty"`
}

// Matcher is an Alertmanager label matcher.
type Matcher struct {
	Name    string `json:"name"`
	Value   string `json:"value"`
	IsRegex bool   `json:"isRegex"`
	IsEqual bool   `json:"isEqual"`
}

// Silence is an Alertmanager silence.
type Silence struct {
	ID        string    `json:"id,omitempty"`
	Matchers  []Matcher `json:"matchers"`
	StartsAt  time.Time `json:"startsAt"`
	EndsAt    time.Time `json:"endsAt"`
	CreatedBy string    `json:"createdBy"`
	Comment   string    `json:"comment"`
	State     string    `json:"state,omitempty"`
}

// AlertsSource serves alerts and silences.
type AlertsSource interface {
	DataSource
	Alerts(ctx context.Context, filter []Matcher, includeSilenced bool) ([]Alert, error)
	Silences(ctx context.Context) ([]Silence, error)
	CreateSilence(ctx context.Context, s Silence) (string, error)
}

// TraceQuery selects traces.
type TraceQuery struct {
	ServiceName string
	ErrorsOnly  bool
	Start, End  time.Time
	Limit       int
}

// TraceSummary is one search result.
type TraceSummary struct {
	TraceID         string    `json:"trace_id"`
	RootServiceName string    `json:"root_service_name"`
	RootSpanName    string    `json:"root_span_name"`
	Start           time.Time `json:"start"`
	DurationMs      float64   `json:"duration_ms"`
	HasError        bool      `json:"has_error"`
}

// Span is one span of a trace, normalised across backends.
type Span struct {
	TraceID      string            `json:"trace_id"`
	SpanID       string            `json:"span_id"`
	ParentSpanID string            `json:"parent_span_id"`
	ServiceName  string            `json:"service_name"`
	Name         string            `json:"name"`
	Kind         string            `json:"kind"`
	Start        time.Time         `json:"start"`
	DurationMs   float64           `json:"duration_ms"`
	IsError      bool              `json:"is_error"`
	StatusMsg    string            `json:"status_message"`
	Attributes   map[string]string `json:"attributes"`
}

// Trace is a full trace.
type Trace struct {
	TraceID string `json:"trace_id"`
	Spans   []Span `json:"spans"`
}

// TracesSource serves traces.
type TracesSource interface {
	DataSource
	SearchTraces(ctx context.Context, q TraceQuery) ([]TraceSummary, error)
	GetTrace(ctx context.Context, traceID string) (*Trace, error)
}

// LogQuery selects log records.
type LogQuery struct {
	ServiceNames []string
	MinSeverity  int // OpenTelemetry severity number; 17 = ERROR
	Start, End   time.Time
	TraceID      string
	Limit        int
}

// LogRecord uses the field names from docs/conventions.md.
type LogRecord struct {
	Timestamp    time.Time `json:"timestamp"`
	TraceID      string    `json:"trace_id"`
	SpanID       string    `json:"span_id"`
	SeverityText string    `json:"severity_text"`
	ServiceName  string    `json:"service.name"`
	Body         string    `json:"body"`
	// Exception is "exception.type: exception.message" (OpenTelemetry
	// semantic conventions) when the record carries one. Loggers often put
	// the cause here and only "attempt failed" in the body.
	Exception string `json:"exception,omitempty"`
}

// LogsSource serves logs.
type LogsSource interface {
	DataSource
	SearchLogs(ctx context.Context, q LogQuery) ([]LogRecord, error)
}
