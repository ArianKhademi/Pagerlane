// Package prometheus reads metrics through the Prometheus HTTP API
// (/api/v1/query, /api/v1/query_range, /api/v1/query_exemplars).
package prometheus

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
	ds.Register("prometheus", func(cfg ds.Config, c *http.Client) (ds.DataSource, error) {
		if cfg.URL == "" {
			return nil, fmt.Errorf("prometheus: url is required")
		}
		return New(cfg, c), nil
	})
}

// Adapter implements datasource.MetricsSource.
type Adapter struct{ ds.HTTPBase }

// New returns a Prometheus adapter.
func New(cfg ds.Config, c *http.Client) *Adapter {
	return &Adapter{ds.HTTPBase{Cfg: cfg, Client: c}}
}

type apiResp[T any] struct {
	Status    string `json:"status"`
	Data      T      `json:"data"`
	ErrorType string `json:"errorType"`
	Error     string `json:"error"`
}

type matrixData struct {
	ResultType string `json:"resultType"`
	Result     []struct {
		Metric map[string]string `json:"metric"`
		Values [][2]any          `json:"values"`
		Value  [2]any            `json:"value"`
	} `json:"result"`
}

// Health implements DataSource.
func (a *Adapter) Health(ctx context.Context) error {
	return a.Do(ctx, http.MethodGet, "/-/ready", nil, nil, nil)
}

// QueryRange implements MetricsSource.
func (a *Adapter) QueryRange(ctx context.Context, query string, start, end time.Time, step time.Duration) ([]ds.Series, error) {
	q := url.Values{
		"query": {query},
		"start": {fmtTime(start)},
		"end":   {fmtTime(end)},
		"step":  {strconv.FormatFloat(step.Seconds(), 'f', -1, 64)},
	}
	var r apiResp[matrixData]
	if err := a.Do(ctx, http.MethodGet, "/api/v1/query_range", q, nil, &r); err != nil {
		return nil, err
	}
	if r.Status != "success" {
		return nil, fmt.Errorf("prometheus: %s: %s", r.ErrorType, r.Error)
	}
	out := make([]ds.Series, 0, len(r.Data.Result))
	for _, s := range r.Data.Result {
		ser := ds.Series{Labels: s.Metric, Points: make([]ds.Point, 0, len(s.Values))}
		for _, v := range s.Values {
			t, val, err := parsePair(v)
			if err != nil {
				return nil, err
			}
			ser.Points = append(ser.Points, ds.Point{T: t, V: val})
		}
		out = append(out, ser)
	}
	return out, nil
}

// Query implements MetricsSource.
func (a *Adapter) Query(ctx context.Context, query string, at time.Time) ([]ds.Sample, error) {
	q := url.Values{"query": {query}, "time": {fmtTime(at)}}
	var r apiResp[matrixData]
	if err := a.Do(ctx, http.MethodGet, "/api/v1/query", q, nil, &r); err != nil {
		return nil, err
	}
	if r.Status != "success" {
		return nil, fmt.Errorf("prometheus: %s: %s", r.ErrorType, r.Error)
	}
	if r.Data.ResultType != "vector" {
		return nil, fmt.Errorf("prometheus: expected vector result, got %s", r.Data.ResultType)
	}
	out := make([]ds.Sample, 0, len(r.Data.Result))
	for _, s := range r.Data.Result {
		t, v, err := parsePair(s.Value)
		if err != nil {
			return nil, err
		}
		out = append(out, ds.Sample{Labels: s.Metric, Value: v, T: t})
	}
	return out, nil
}

type exemplarData []struct {
	SeriesLabels map[string]string `json:"seriesLabels"`
	Exemplars    []struct {
		Labels    map[string]string `json:"labels"`
		Value     string            `json:"value"`
		Timestamp float64           `json:"timestamp"`
	} `json:"exemplars"`
}

// Exemplars implements MetricsSource.
func (a *Adapter) Exemplars(ctx context.Context, query string, start, end time.Time) ([]ds.Exemplar, error) {
	q := url.Values{"query": {query}, "start": {fmtTime(start)}, "end": {fmtTime(end)}}
	var r apiResp[exemplarData]
	if err := a.Do(ctx, http.MethodGet, "/api/v1/query_exemplars", q, nil, &r); err != nil {
		return nil, err
	}
	if r.Status != "success" {
		return nil, fmt.Errorf("prometheus: %s: %s", r.ErrorType, r.Error)
	}
	var out []ds.Exemplar
	for _, s := range r.Data {
		for _, e := range s.Exemplars {
			v, _ := strconv.ParseFloat(e.Value, 64)
			tid := e.Labels["trace_id"]
			if tid == "" {
				tid = e.Labels["traceID"]
			}
			sid := e.Labels["span_id"]
			if sid == "" {
				sid = e.Labels["spanID"]
			}
			out = append(out, ds.Exemplar{
				Labels:  s.SeriesLabels,
				TraceID: tid,
				SpanID:  sid,
				Value:   v,
				T:       floatTime(e.Timestamp),
			})
		}
	}
	return out, nil
}

func fmtTime(t time.Time) string {
	return strconv.FormatFloat(float64(t.UnixMilli())/1000, 'f', 3, 64)
}

func floatTime(f float64) time.Time {
	sec := int64(f)
	return time.Unix(sec, int64((f-float64(sec))*1e9)).UTC()
}

func parsePair(p [2]any) (time.Time, float64, error) {
	ts, ok := p[0].(float64)
	if !ok {
		return time.Time{}, 0, fmt.Errorf("prometheus: bad timestamp %v", p[0])
	}
	s, ok := p[1].(string)
	if !ok {
		return time.Time{}, 0, fmt.Errorf("prometheus: bad value %v", p[1])
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return time.Time{}, 0, fmt.Errorf("prometheus: bad value %q: %w", s, err)
	}
	return floatTime(ts), v, nil
}
