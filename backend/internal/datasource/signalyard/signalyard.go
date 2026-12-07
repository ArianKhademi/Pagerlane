// Package signalyard is a placeholder adapter for Signalyard's unified query
// API. It registers the "signalyard" type so configs can reference it today;
// every query returns datasource.ErrNotImplemented until the API exists.
// Switching Pagerlane to Signalyard later means implementing these methods
// here and changing the routing block in config, with no other code changes.
package signalyard

import (
	"context"
	"net/http"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
)

func init() {
	ds.Register("signalyard", func(cfg ds.Config, c *http.Client) (ds.DataSource, error) {
		return &Adapter{ds.HTTPBase{Cfg: cfg, Client: c}}, nil
	})
}

// Adapter implements every signal interface as a stub.
type Adapter struct{ ds.HTTPBase }

// Health implements DataSource.
func (a *Adapter) Health(context.Context) error { return ds.ErrNotImplemented }

// QueryRange implements MetricsSource.
func (a *Adapter) QueryRange(context.Context, string, time.Time, time.Time, time.Duration) ([]ds.Series, error) {
	return nil, ds.ErrNotImplemented
}

// Query implements MetricsSource.
func (a *Adapter) Query(context.Context, string, time.Time) ([]ds.Sample, error) {
	return nil, ds.ErrNotImplemented
}

// Exemplars implements MetricsSource.
func (a *Adapter) Exemplars(context.Context, string, time.Time, time.Time) ([]ds.Exemplar, error) {
	return nil, ds.ErrNotImplemented
}

// Alerts implements AlertsSource.
func (a *Adapter) Alerts(context.Context, []ds.Matcher, bool) ([]ds.Alert, error) {
	return nil, ds.ErrNotImplemented
}

// Silences implements AlertsSource.
func (a *Adapter) Silences(context.Context) ([]ds.Silence, error) { return nil, ds.ErrNotImplemented }

// CreateSilence implements AlertsSource.
func (a *Adapter) CreateSilence(context.Context, ds.Silence) (string, error) {
	return "", ds.ErrNotImplemented
}

// SearchTraces implements TracesSource.
func (a *Adapter) SearchTraces(context.Context, ds.TraceQuery) ([]ds.TraceSummary, error) {
	return nil, ds.ErrNotImplemented
}

// GetTrace implements TracesSource.
func (a *Adapter) GetTrace(context.Context, string) (*ds.Trace, error) {
	return nil, ds.ErrNotImplemented
}

// SearchLogs implements LogsSource.
func (a *Adapter) SearchLogs(context.Context, ds.LogQuery) ([]ds.LogRecord, error) {
	return nil, ds.ErrNotImplemented
}
