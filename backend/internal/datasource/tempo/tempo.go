// Package tempo reads traces through the Grafana Tempo HTTP API
// (/api/search with TraceQL, /api/traces/{id}).
package tempo

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
)

func init() {
	ds.Register("tempo", func(cfg ds.Config, c *http.Client) (ds.DataSource, error) {
		if cfg.URL == "" {
			return nil, fmt.Errorf("tempo: url is required")
		}
		return New(cfg, c), nil
	})
}

// Adapter implements datasource.TracesSource.
type Adapter struct{ ds.HTTPBase }

// New returns a Tempo adapter.
func New(cfg ds.Config, c *http.Client) *Adapter { return &Adapter{ds.HTTPBase{Cfg: cfg, Client: c}} }

// Health implements DataSource.
func (a *Adapter) Health(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(a.Cfg.URL, "/")+"/ready", nil)
	if err != nil {
		return err
	}
	resp, err := a.Client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("tempo: /ready returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// TraceQL builds the search expression for a query. Exported for tests.
func TraceQL(q ds.TraceQuery) string {
	var conds []string
	if q.ServiceName != "" {
		conds = append(conds, fmt.Sprintf("resource.service.name = %s", strconv.Quote(q.ServiceName)))
	}
	if q.ErrorsOnly {
		conds = append(conds, "status = error")
	}
	if len(conds) == 0 {
		return "{}"
	}
	return "{ " + strings.Join(conds, " && ") + " }"
}

type searchResp struct {
	Traces []struct {
		TraceID           string  `json:"traceID"`
		RootServiceName   string  `json:"rootServiceName"`
		RootTraceName     string  `json:"rootTraceName"`
		StartTimeUnixNano string  `json:"startTimeUnixNano"`
		DurationMs        float64 `json:"durationMs"`
	} `json:"traces"`
}

// SearchTraces implements TracesSource.
func (a *Adapter) SearchTraces(ctx context.Context, q ds.TraceQuery) ([]ds.TraceSummary, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 20
	}
	v := url.Values{
		"q":     {TraceQL(q)},
		"limit": {strconv.Itoa(limit)},
	}
	if !q.Start.IsZero() {
		v.Set("start", strconv.FormatInt(q.Start.Unix(), 10))
	}
	if !q.End.IsZero() {
		v.Set("end", strconv.FormatInt(q.End.Unix(), 10))
	}
	var r searchResp
	if err := a.Do(ctx, http.MethodGet, "/api/search", v, nil, &r); err != nil {
		return nil, err
	}
	out := make([]ds.TraceSummary, 0, len(r.Traces))
	for _, t := range r.Traces {
		n, _ := strconv.ParseInt(t.StartTimeUnixNano, 10, 64)
		out = append(out, ds.TraceSummary{
			TraceID:         ds.NormalizeID(t.TraceID),
			RootServiceName: t.RootServiceName,
			RootSpanName:    t.RootTraceName,
			Start:           time.Unix(0, n).UTC(),
			DurationMs:      t.DurationMs,
			HasError:        q.ErrorsOnly,
		})
	}
	return out, nil
}

// GetTrace implements TracesSource.
func (a *Adapter) GetTrace(ctx context.Context, traceID string) (*ds.Trace, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		strings.TrimRight(a.Cfg.URL, "/")+"/api/traces/"+url.PathEscape(traceID), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := a.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("tempo: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("tempo: trace %s not found", traceID)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tempo: HTTP %d", resp.StatusCode)
	}
	return ds.ParseOTLPTrace(traceID, data)
}
