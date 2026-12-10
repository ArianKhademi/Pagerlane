// Package opensearch reads logs through the OpenSearch _search API. Field
// names default to the OpenTelemetry Collector opensearch exporter's ss4o
// mapping and can be overridden in config; results are always returned with
// the field names from docs/conventions.md.
package opensearch

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
)

func init() {
	ds.Register("opensearch", func(cfg ds.Config, c *http.Client) (ds.DataSource, error) {
		if cfg.URL == "" {
			return nil, fmt.Errorf("opensearch: url is required")
		}
		return New(cfg, c), nil
	})
}

// Fields maps convention fields to document fields.
type Fields struct {
	Index, Time, Service, ServiceKeyword, Severity, SeverityNumber, TraceID, SpanID, Body string
}

// DefaultFields matches the collector's ss4o mapping with dynamic mapping.
var DefaultFields = Fields{
	Index:          "otel-logs-*",
	Time:           "observedTimestamp",
	Service:        "resource.service.name",
	ServiceKeyword: "resource.service.name.keyword",
	Severity:       "severity.text",
	SeverityNumber: "severity.number",
	TraceID:        "traceId",
	SpanID:         "spanId",
	Body:           "body",
}

// Adapter implements datasource.LogsSource.
type Adapter struct {
	ds.HTTPBase
	F Fields
}

// New returns an OpenSearch adapter. Options override DefaultFields:
// index, time_field, service_field, service_keyword_field, severity_field,
// severity_number_field, trace_id_field, span_id_field, body_field.
func New(cfg ds.Config, c *http.Client) *Adapter {
	f := DefaultFields
	o := cfg.Options
	set := func(dst *string, key string) {
		if v := o[key]; v != "" {
			*dst = v
		}
	}
	set(&f.Index, "index")
	set(&f.Time, "time_field")
	set(&f.Service, "service_field")
	set(&f.ServiceKeyword, "service_keyword_field")
	set(&f.Severity, "severity_field")
	set(&f.SeverityNumber, "severity_number_field")
	set(&f.TraceID, "trace_id_field")
	set(&f.SpanID, "span_id_field")
	set(&f.Body, "body_field")
	return &Adapter{HTTPBase: ds.HTTPBase{Cfg: cfg, Client: c}, F: f}
}

// Health implements DataSource.
func (a *Adapter) Health(ctx context.Context) error {
	return a.Do(ctx, http.MethodGet, "/_cluster/health", nil, nil, nil)
}

// BuildQuery returns the _search body for a LogQuery. Exported for tests.
func (a *Adapter) BuildQuery(q ds.LogQuery) map[string]any {
	var filters []any
	rng := map[string]any{"format": "strict_date_optional_time"}
	if !q.Start.IsZero() {
		rng["gte"] = q.Start.UTC().Format(time.RFC3339Nano)
	}
	if !q.End.IsZero() {
		rng["lte"] = q.End.UTC().Format(time.RFC3339Nano)
	}
	filters = append(filters, map[string]any{"range": map[string]any{a.F.Time: rng}})
	if len(q.ServiceNames) > 0 {
		filters = append(filters, map[string]any{"terms": map[string]any{a.F.ServiceKeyword: q.ServiceNames}})
	}
	if q.MinSeverity > 0 {
		filters = append(filters, map[string]any{"range": map[string]any{a.F.SeverityNumber: map[string]any{"gte": q.MinSeverity}}})
	}
	if q.TraceID != "" {
		filters = append(filters, map[string]any{"term": map[string]any{a.F.TraceID: q.TraceID}})
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 200
	}
	return map[string]any{
		"size":  limit,
		"sort":  []any{map[string]any{a.F.Time: map[string]any{"order": "desc"}}},
		"query": map[string]any{"bool": map[string]any{"filter": filters}},
	}
}

// lookup walks a dotted path through nested maps, also accepting keys that
// themselves contain dots (OpenSearch keeps the source document as sent).
func lookup(doc map[string]any, path string) any {
	if v, ok := doc[path]; ok {
		return v
	}
	for i := 0; i < len(path); i++ {
		if path[i] != '.' {
			continue
		}
		head, rest := path[:i], path[i+1:]
		if sub, ok := doc[head].(map[string]any); ok {
			if v := lookup(sub, rest); v != nil {
				return v
			}
		}
	}
	return nil
}

func str(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// SearchLogs implements LogsSource.
func (a *Adapter) SearchLogs(ctx context.Context, q ds.LogQuery) ([]ds.LogRecord, error) {
	body, err := json.Marshal(a.BuildQuery(q))
	if err != nil {
		return nil, err
	}
	var resp struct {
		Hits struct {
			Hits []struct {
				Source map[string]any `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
	}
	path := "/" + url.PathEscape(a.F.Index) + "/_search"
	v := url.Values{"ignore_unavailable": {"true"}, "allow_no_indices": {"true"}}
	if err := a.Do(ctx, http.MethodPost, path, v, bytes.NewReader(body), &resp); err != nil {
		return nil, err
	}
	out := make([]ds.LogRecord, 0, len(resp.Hits.Hits))
	for _, h := range resp.Hits.Hits {
		src := h.Source
		ts, _ := time.Parse(time.RFC3339Nano, str(lookup(src, a.F.Time)))
		out = append(out, ds.LogRecord{
			Timestamp:    ts,
			TraceID:      str(lookup(src, a.F.TraceID)),
			SpanID:       str(lookup(src, a.F.SpanID)),
			SeverityText: str(lookup(src, a.F.Severity)),
			ServiceName:  str(lookup(src, a.F.Service)),
			Body:         str(lookup(src, a.F.Body)),
		})
	}
	return out, nil
}
