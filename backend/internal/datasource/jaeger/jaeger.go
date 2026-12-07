// Package jaeger reads traces through the Jaeger query HTTP API
// (/api/traces, /api/traces/{id}), which Jaeger v1 and v2 both serve.
package jaeger

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
)

func init() {
	ds.Register("jaeger", func(cfg ds.Config, c *http.Client) (ds.DataSource, error) {
		if cfg.URL == "" {
			return nil, fmt.Errorf("jaeger: url is required")
		}
		return New(cfg, c), nil
	})
}

// Adapter implements datasource.TracesSource.
type Adapter struct{ ds.HTTPBase }

// New returns a Jaeger adapter.
func New(cfg ds.Config, c *http.Client) *Adapter { return &Adapter{ds.HTTPBase{Cfg: cfg, Client: c}} }

// Health implements DataSource.
func (a *Adapter) Health(ctx context.Context) error {
	return a.Do(ctx, http.MethodGet, "/api/services", nil, nil, nil)
}

type jSpan struct {
	TraceID       string `json:"traceID"`
	SpanID        string `json:"spanID"`
	OperationName string `json:"operationName"`
	References    []struct {
		RefType string `json:"refType"`
		SpanID  string `json:"spanID"`
	} `json:"references"`
	StartTime int64 `json:"startTime"`
	Duration  int64 `json:"duration"`
	Tags      []struct {
		Key   string `json:"key"`
		Value any    `json:"value"`
	} `json:"tags"`
	ProcessID string `json:"processID"`
}

type jTrace struct {
	TraceID   string  `json:"traceID"`
	Spans     []jSpan `json:"spans"`
	Processes map[string]struct {
		ServiceName string `json:"serviceName"`
	} `json:"processes"`
}

type jResp struct {
	Data   []jTrace `json:"data"`
	Errors []struct {
		Msg string `json:"msg"`
	} `json:"errors"`
}

func convert(t jTrace) ds.Trace {
	out := ds.Trace{TraceID: t.TraceID}
	for _, s := range t.Spans {
		attrs := map[string]string{}
		isErr := false
		kind := ""
		msg := ""
		for _, tag := range s.Tags {
			v := fmt.Sprint(tag.Value)
			attrs[tag.Key] = v
			switch tag.Key {
			case "error":
				isErr = isErr || v == "true"
			case "otel.status_code":
				isErr = isErr || v == "ERROR"
			case "span.kind":
				kind = map[string]string{"server": "SERVER", "client": "CLIENT", "producer": "PRODUCER", "consumer": "CONSUMER", "internal": "INTERNAL"}[v]
			case "otel.status_description":
				msg = v
			}
		}
		parent := ""
		for _, r := range s.References {
			if r.RefType == "CHILD_OF" {
				parent = r.SpanID
			}
		}
		out.Spans = append(out.Spans, ds.Span{
			TraceID: s.TraceID, SpanID: s.SpanID, ParentSpanID: parent,
			ServiceName: t.Processes[s.ProcessID].ServiceName,
			Name:        s.OperationName, Kind: kind,
			Start:      time.UnixMicro(s.StartTime).UTC(),
			DurationMs: float64(s.Duration) / 1000,
			IsError:    isErr, StatusMsg: msg, Attributes: attrs,
		})
	}
	return out
}

// SearchTraces implements TracesSource. The Jaeger API requires a service.
func (a *Adapter) SearchTraces(ctx context.Context, q ds.TraceQuery) ([]ds.TraceSummary, error) {
	if q.ServiceName == "" {
		return nil, fmt.Errorf("jaeger: search needs a service.name")
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 20
	}
	v := url.Values{"service": {q.ServiceName}, "limit": {strconv.Itoa(limit)}}
	if !q.Start.IsZero() {
		v.Set("start", strconv.FormatInt(q.Start.UnixMicro(), 10))
	}
	if !q.End.IsZero() {
		v.Set("end", strconv.FormatInt(q.End.UnixMicro(), 10))
	}
	if q.ErrorsOnly {
		v.Set("tags", `{"error":"true"}`)
	}
	var r jResp
	if err := a.Do(ctx, http.MethodGet, "/api/traces", v, nil, &r); err != nil {
		return nil, err
	}
	out := make([]ds.TraceSummary, 0, len(r.Data))
	for _, jt := range r.Data {
		t := convert(jt)
		sum := ds.TraceSummary{TraceID: t.TraceID}
		var root *ds.Span
		var minStart, maxEnd time.Time
		for i := range t.Spans {
			s := &t.Spans[i]
			if s.IsError {
				sum.HasError = true
			}
			if s.ParentSpanID == "" && root == nil {
				root = s
			}
			end := s.Start.Add(time.Duration(s.DurationMs * float64(time.Millisecond)))
			if minStart.IsZero() || s.Start.Before(minStart) {
				minStart = s.Start
			}
			if end.After(maxEnd) {
				maxEnd = end
			}
		}
		if root != nil {
			sum.RootServiceName, sum.RootSpanName = root.ServiceName, root.Name
		}
		sum.Start = minStart
		sum.DurationMs = float64(maxEnd.Sub(minStart).Microseconds()) / 1000
		out = append(out, sum)
	}
	return out, nil
}

// GetTrace implements TracesSource.
func (a *Adapter) GetTrace(ctx context.Context, traceID string) (*ds.Trace, error) {
	var r jResp
	if err := a.Do(ctx, http.MethodGet, "/api/traces/"+url.PathEscape(traceID), nil, nil, &r); err != nil {
		return nil, err
	}
	if len(r.Data) == 0 {
		return nil, fmt.Errorf("jaeger: trace %s not found", traceID)
	}
	t := convert(r.Data[0])
	return &t, nil
}
