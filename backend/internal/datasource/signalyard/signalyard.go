// Package signalyard reads traces and logs through Signalyard's correlation
// query API (api/openapi.yaml in the Signalyard repo, version 1.0.0):
//
//	GET /v1/correlate?service.name=&start=&end=&limit.traces=&limit.spans=&limit.logs=&limit.series=
//	GET /v1/traces/{trace_id}?limit.spans=&limit.logs=&limit.series=
//
// Both return one CorrelationResponse with traces, logs and metric series
// together. The adapter implements TracesSource and LogsSource only. The
// API has no PromQL endpoint (its metrics section is every series of one
// service, unaggregated) and no alerts endpoint, so metrics and alerts must
// be routed elsewhere (Signalyard's Prometheus is a plain Prometheus, so
// the prometheus adapter reads it); routing either signal here is refused
// at startup by datasource.Build.
//
// The API cannot filter by status or severity. SearchTraces with ErrorsOnly
// and SearchLogs with MinSeverity filter on the client, after asking for up
// to limit_traces traces and limit_logs logs (options).
package signalyard

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
)

func init() {
	ds.Register("signalyard", func(cfg ds.Config, c *http.Client) (ds.DataSource, error) {
		if cfg.URL == "" {
			return nil, fmt.Errorf("signalyard: url is required")
		}
		return New(cfg, c)
	})
}

// Adapter implements datasource.TracesSource and datasource.LogsSource.
type Adapter struct {
	ds.HTTPBase
	// LimitTraces and LimitLogs are what the adapter asks the API for
	// before filtering errors and severities on its side.
	LimitTraces, LimitLogs, LimitSpans int
}

// New builds an adapter. Options: limit_traces (default 100), limit_logs
// (default 2000), limit_spans (default 5000). The API caps each at 10000.
func New(cfg ds.Config, c *http.Client) (*Adapter, error) {
	a := &Adapter{HTTPBase: ds.HTTPBase{Cfg: cfg, Client: c}, LimitTraces: 100, LimitLogs: 2000, LimitSpans: 5000}
	for key, dst := range map[string]*int{"limit_traces": &a.LimitTraces, "limit_logs": &a.LimitLogs, "limit_spans": &a.LimitSpans} {
		if v := cfg.Options[key]; v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > 10000 {
				return nil, fmt.Errorf("signalyard: option %s must be 0..10000, got %q", key, v)
			}
			*dst = n
		}
	}
	return a, nil
}

// Health implements DataSource: the API serves its own spec.
func (a *Adapter) Health(ctx context.Context) error {
	return a.Do(ctx, http.MethodGet, "/openapi.yaml", nil, nil, nil)
}

// Response is the CorrelationResponse schema.
type Response struct {
	Query struct {
		Service string    `json:"service.name"`
		TraceID string    `json:"trace_id"`
		Start   time.Time `json:"start"`
		End     time.Time `json:"end"`
	} `json:"query"`
	Traces    []Trace     `json:"traces"`
	Logs      []LogRecord `json:"logs"`
	Truncated []string    `json:"truncated"`
	Partial   bool        `json:"partial"`
	Warnings  []string    `json:"warnings"`
}

// Trace is the Trace schema.
type Trace struct {
	TraceID  string   `json:"trace_id"`
	Services []string `json:"services"`
	Spans    []Span   `json:"spans"`
}

// Span is the Span schema (Resource fields are flattened into it).
type Span struct {
	Timestamp     time.Time      `json:"@timestamp"`
	DurationNs    int64          `json:"duration_ns"`
	TraceID       string         `json:"trace_id"`
	SpanID        string         `json:"span_id"`
	ParentSpanID  string         `json:"parent_span_id"`
	Name          string         `json:"name"`
	Kind          string         `json:"kind"`
	StatusCode    string         `json:"status_code"`
	StatusMessage string         `json:"status_message"`
	ServiceName   string         `json:"service.name"`
	Attributes    map[string]any `json:"attributes"`
}

// LogRecord is the LogRecord schema.
type LogRecord struct {
	Timestamp      time.Time `json:"@timestamp"`
	TraceID        string    `json:"trace_id"`
	SpanID         string    `json:"span_id"`
	SeverityText   string    `json:"severity_text"`
	SeverityNumber int       `json:"severity_number"`
	Body           string    `json:"body"`
	ServiceName    string    `json:"service.name"`
}

func (a *Adapter) get(ctx context.Context, path string, v url.Values) (*Response, error) {
	var r Response
	if err := a.Do(ctx, http.MethodGet, path, v, nil, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// partialErr turns a partial response whose wanted section came back empty
// into an error, so the UI shows "Signalyard could not read X" instead of
// "nothing found".
func partialErr(r *Response, empty bool) error {
	if r.Partial && empty {
		return fmt.Errorf("signalyard: partial response: %s", strings.Join(r.Warnings, "; "))
	}
	return nil
}

func rfc(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// Correlate calls /v1/correlate for one service.
func (a *Adapter) Correlate(ctx context.Context, service string, start, end time.Time, traces, spans, logs int) (*Response, error) {
	v := url.Values{
		"service.name": {service},
		"limit.traces": {strconv.Itoa(traces)},
		"limit.spans":  {strconv.Itoa(spans)},
		"limit.logs":   {strconv.Itoa(logs)},
		"limit.series": {"0"},
	}
	if !start.IsZero() {
		v.Set("start", rfc(start))
	}
	if !end.IsZero() {
		v.Set("end", rfc(end))
	}
	return a.get(ctx, "/v1/correlate", v)
}

func spanError(s Span) bool { return strings.EqualFold(s.StatusCode, "error") }

// Summarize turns a correlated trace into a search result: the root is the
// span without a parent in the trace (the earliest span if none is).
func Summarize(t Trace) ds.TraceSummary {
	out := ds.TraceSummary{TraceID: t.TraceID}
	if len(t.Spans) == 0 {
		return out
	}
	ids := map[string]bool{}
	for _, s := range t.Spans {
		ids[s.SpanID] = true
	}
	root := -1
	for i, s := range t.Spans {
		if s.ParentSpanID == "" || !ids[s.ParentSpanID] {
			if root < 0 || s.Timestamp.Before(t.Spans[root].Timestamp) {
				root = i
			}
		}
		if spanError(s) {
			out.HasError = true
		}
	}
	if root < 0 {
		root = 0
	}
	r := t.Spans[root]
	out.RootServiceName, out.RootSpanName, out.Start = r.ServiceName, r.Name, r.Timestamp
	out.DurationMs = float64(r.DurationNs) / 1e6
	return out
}

// SearchTraces implements TracesSource.
func (a *Adapter) SearchTraces(ctx context.Context, q ds.TraceQuery) ([]ds.TraceSummary, error) {
	if q.ServiceName == "" {
		return nil, fmt.Errorf("signalyard: trace search needs a service (the API has no cross-service search)")
	}
	r, err := a.Correlate(ctx, q.ServiceName, q.Start, q.End, a.LimitTraces, a.LimitSpans, 0)
	if err != nil {
		return nil, err
	}
	var out []ds.TraceSummary
	for _, t := range r.Traces {
		s := Summarize(t)
		if q.ErrorsOnly && !s.HasError {
			continue
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start.After(out[j].Start) })
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, partialErr(r, len(r.Traces) == 0)
}

// GetTrace implements TracesSource.
func (a *Adapter) GetTrace(ctx context.Context, traceID string) (*ds.Trace, error) {
	v := url.Values{"limit.spans": {strconv.Itoa(a.LimitSpans)}, "limit.logs": {"0"}, "limit.series": {"0"}}
	r, err := a.get(ctx, "/v1/traces/"+url.PathEscape(traceID), v)
	if err != nil {
		return nil, err
	}
	if len(r.Traces) == 0 {
		if err := partialErr(r, true); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("signalyard: trace %s not found", traceID)
	}
	tr := &ds.Trace{TraceID: traceID}
	for _, s := range r.Traces[0].Spans {
		attrs := map[string]string{}
		for k, v := range s.Attributes {
			attrs[k] = fmt.Sprint(v)
		}
		tr.Spans = append(tr.Spans, ds.Span{
			TraceID: s.TraceID, SpanID: s.SpanID, ParentSpanID: s.ParentSpanID,
			ServiceName: s.ServiceName, Name: s.Name, Kind: s.Kind, Start: s.Timestamp,
			DurationMs: float64(s.DurationNs) / 1e6, IsError: spanError(s), StatusMsg: s.StatusMessage,
			Attributes: attrs,
		})
	}
	return tr, nil
}

// severityNumber returns the record's OpenTelemetry severity number, from
// severity_text when the number is missing.
func severityNumber(l LogRecord) int {
	if l.SeverityNumber > 0 {
		return l.SeverityNumber
	}
	switch strings.ToUpper(strings.TrimSpace(l.SeverityText)) {
	case "TRACE":
		return 1
	case "DEBUG":
		return 5
	case "INFO":
		return 9
	case "WARN", "WARNING":
		return 13
	case "ERROR":
		return 17
	case "FATAL", "CRITICAL":
		return 21
	}
	return 0
}

func convert(l LogRecord) ds.LogRecord {
	return ds.LogRecord{Timestamp: l.Timestamp, TraceID: l.TraceID, SpanID: l.SpanID,
		SeverityText: l.SeverityText, ServiceName: l.ServiceName, Body: l.Body}
}

// SearchLogs implements LogsSource.
func (a *Adapter) SearchLogs(ctx context.Context, q ds.LogQuery) ([]ds.LogRecord, error) {
	var recs []LogRecord
	switch {
	case q.TraceID != "":
		v := url.Values{"limit.spans": {"0"}, "limit.logs": {strconv.Itoa(a.LimitLogs)}, "limit.series": {"0"}}
		r, err := a.get(ctx, "/v1/traces/"+url.PathEscape(q.TraceID), v)
		if err != nil {
			return nil, err
		}
		if err := partialErr(r, len(r.Logs) == 0); err != nil {
			return nil, err
		}
		recs = r.Logs
	case len(q.ServiceNames) > 0:
		for _, svc := range q.ServiceNames {
			r, err := a.Correlate(ctx, svc, q.Start, q.End, 0, 0, a.LimitLogs)
			if err != nil {
				return nil, err
			}
			if err := partialErr(r, len(r.Logs) == 0); err != nil {
				return nil, err
			}
			recs = append(recs, r.Logs...)
		}
	default:
		return nil, fmt.Errorf("signalyard: log search needs a service or a trace id (the API has no cross-service search)")
	}
	var out []ds.LogRecord
	for _, l := range recs {
		if q.MinSeverity > 0 && severityNumber(l) < q.MinSeverity {
			continue
		}
		if !q.Start.IsZero() && l.Timestamp.Before(q.Start) || !q.End.IsZero() && l.Timestamp.After(q.End) {
			continue
		}
		out = append(out, convert(l))
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Timestamp.After(out[j].Timestamp) })
	if q.Limit > 0 && len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, nil
}

// Compile-time checks.
var (
	_ ds.TracesSource = (*Adapter)(nil)
	_ ds.LogsSource   = (*Adapter)(nil)
)
