// Package loki reads logs from Grafana Loki with LogQL over
// /loki/api/v1/query_range. It implements the same LogsSource interface as
// the OpenSearch adapter, so switching logs between the two is a routing
// change in config.
//
// The default field names match Loki 3's native OTLP ingestion, which is
// what Rigforge's collector writes: service.name becomes the stream label
// service_name, and trace_id, span_id and severity_text are stored as
// structured metadata. Without the categorize-labels response flag, Loki
// returns structured metadata merged into each stream's labels, which is
// what this adapter reads. Results are returned with the field names from
// docs/conventions.md.
package loki

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
)

func init() {
	ds.Register("loki", func(cfg ds.Config, c *http.Client) (ds.DataSource, error) {
		if cfg.URL == "" {
			return nil, fmt.Errorf("loki: url is required")
		}
		return New(cfg, c), nil
	})
}

// Fields maps convention fields to Loki label or structured-metadata names.
type Fields struct {
	Service, TraceID, SpanID, Severity, SeverityNumber string
	ExceptionType, ExceptionMessage                    string
}

// DefaultFields matches Loki's OTLP ingestion.
var DefaultFields = Fields{
	Service:          "service_name",
	TraceID:          "trace_id",
	SpanID:           "span_id",
	Severity:         "severity_text",
	SeverityNumber:   "severity_number",
	ExceptionType:    "exception_type",
	ExceptionMessage: "exception_message",
}

// Adapter implements datasource.LogsSource.
type Adapter struct {
	ds.HTTPBase
	F Fields
	// Selector is a stream selector used when a query names no service,
	// because LogQL needs at least one non-empty matcher.
	Selector string
}

// New returns a Loki adapter. Options override DefaultFields: service_label,
// trace_id_field, span_id_field, severity_field, severity_number_field; and
// selector (default `{service_name=~".+"}`). A tenant for multi-tenant Loki
// goes in headers as X-Scope-OrgID.
func New(cfg ds.Config, c *http.Client) *Adapter {
	f := DefaultFields
	o := cfg.Options
	set := func(dst *string, key string) {
		if v := o[key]; v != "" {
			*dst = v
		}
	}
	set(&f.Service, "service_label")
	set(&f.TraceID, "trace_id_field")
	set(&f.SpanID, "span_id_field")
	set(&f.Severity, "severity_field")
	set(&f.SeverityNumber, "severity_number_field")
	sel := o["selector"]
	if sel == "" {
		sel = "{" + f.Service + `=~".+"}`
	}
	return &Adapter{HTTPBase: ds.HTTPBase{Cfg: cfg, Client: c}, F: f, Selector: sel}
}

// exception joins the OTel exception type and message, either may be empty.
func exception(typ, msg string) string {
	switch {
	case typ == "":
		return msg
	case msg == "":
		return typ
	}
	return typ + ": " + msg
}

// Health implements DataSource.
func (a *Adapter) Health(ctx context.Context) error {
	var out struct {
		Status string `json:"status"`
	}
	return a.Do(ctx, http.MethodGet, "/loki/api/v1/labels", nil, nil, &out)
}

// severityTexts lists the level names at or above each OpenTelemetry
// severity range start (TRACE 1, DEBUG 5, INFO 9, WARN 13, ERROR 17,
// FATAL 21), as written by the common SDKs and log bridges.
var severityTexts = []struct {
	min   int
	names []string
}{
	{21, []string{"fatal", "critical"}},
	{17, []string{"error"}},
	{13, []string{"warn", "warning"}},
	{9, []string{"info", "information", "notice"}},
	{5, []string{"debug"}},
	{1, []string{"trace"}},
}

// textsAtLeast returns the level names whose range starts at or above min
// (min 13 gives warn, warning, error, fatal, critical).
func textsAtLeast(min int) []string {
	var out []string
	for _, s := range severityTexts {
		// A range [start, start+3] counts if any of it is >= min.
		if s.min+3 >= min {
			out = append(out, s.names...)
		}
	}
	return out
}

// SeverityNumber maps a severity text to the start of its range, 0 if
// unknown. Numbered variants (WARN2, ERROR3) map to their range start.
func SeverityNumber(text string) int {
	t := strings.ToLower(strings.TrimRight(strings.TrimSpace(text), "0123456789"))
	for _, s := range severityTexts {
		for _, n := range s.names {
			if t == n {
				return s.min
			}
		}
	}
	return 0
}

var labelNameRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// quote renders a LogQL string literal.
func quote(s string) string { return strconv.Quote(s) }

// BuildQuery returns the LogQL for a LogQuery. Exported for tests.
func (a *Adapter) BuildQuery(q ds.LogQuery) (string, error) {
	for _, n := range []string{a.F.Service, a.F.TraceID, a.F.Severity} {
		if !labelNameRe.MatchString(n) {
			return "", fmt.Errorf("loki: %q is not a valid label name", n)
		}
	}
	var b strings.Builder
	if len(q.ServiceNames) > 0 {
		parts := make([]string, len(q.ServiceNames))
		for i, s := range q.ServiceNames {
			parts[i] = regexp.QuoteMeta(s)
		}
		b.WriteString("{" + a.F.Service + "=~" + quote(strings.Join(parts, "|")) + "}")
	} else {
		b.WriteString(a.Selector)
	}
	if q.TraceID != "" {
		b.WriteString(" | " + a.F.TraceID + "=" + quote(q.TraceID))
	}
	if q.MinSeverity > 0 {
		b.WriteString(" | " + a.F.Severity + "=~" + quote("(?i)("+strings.Join(textsAtLeast(q.MinSeverity), "|")+")[0-9]?"))
	}
	return b.String(), nil
}

type streamsResponse struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Stream map[string]string `json:"stream"`
			Values [][]string        `json:"values"`
		} `json:"result"`
	} `json:"data"`
}

// SearchLogs implements LogsSource.
func (a *Adapter) SearchLogs(ctx context.Context, q ds.LogQuery) ([]ds.LogRecord, error) {
	logql, err := a.BuildQuery(q)
	if err != nil {
		return nil, err
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 200
	}
	end := q.End
	if end.IsZero() {
		end = time.Now()
	}
	startT := q.Start
	if startT.IsZero() {
		startT = end.Add(-time.Hour)
	}
	v := url.Values{
		"query":     {logql},
		"start":     {strconv.FormatInt(startT.UnixNano(), 10)},
		"end":       {strconv.FormatInt(end.UnixNano()+1, 10)}, // end is exclusive in Loki
		"limit":     {strconv.Itoa(limit)},
		"direction": {"backward"},
	}
	var resp streamsResponse
	if err := a.Do(ctx, http.MethodGet, "/loki/api/v1/query_range", v, nil, &resp); err != nil {
		return nil, err
	}
	if resp.Data.ResultType != "" && resp.Data.ResultType != "streams" {
		return nil, fmt.Errorf("loki: expected streams, got %s", resp.Data.ResultType)
	}
	var out []ds.LogRecord
	for _, s := range resp.Data.Result {
		for _, val := range s.Values {
			if len(val) < 2 {
				continue
			}
			ns, err := strconv.ParseInt(val[0], 10, 64)
			if err != nil {
				continue
			}
			rec := ds.LogRecord{
				Timestamp:    time.Unix(0, ns).UTC(),
				TraceID:      s.Stream[a.F.TraceID],
				SpanID:       s.Stream[a.F.SpanID],
				SeverityText: s.Stream[a.F.Severity],
				ServiceName:  s.Stream[a.F.Service],
				Body:         val[1],
				Exception:    exception(s.Stream[a.F.ExceptionType], s.Stream[a.F.ExceptionMessage]),
			}
			// The LogQL filter already applied the floor by name; this
			// also honours a numeric severity when the stream has one.
			if q.MinSeverity > 0 {
				n, _ := strconv.Atoi(s.Stream[a.F.SeverityNumber])
				if n == 0 {
					n = SeverityNumber(rec.SeverityText)
				}
				if n < q.MinSeverity {
					continue
				}
			}
			out = append(out, rec)
		}
	}
	// Streams come back one after another; merge them newest first.
	sort.SliceStable(out, func(i, j int) bool { return out[i].Timestamp.After(out[j].Timestamp) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

var _ ds.LogsSource = (*Adapter)(nil)
