package datasource_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
	_ "github.com/ArianKhademi/Pagerlane/backend/internal/datasource/all"
)

var routes = map[ds.Signal]string{
	ds.SignalMetrics: "prom", ds.SignalAlerts: "am", ds.SignalTraces: "tempo", ds.SignalLogs: "os",
}

func baseCfgs() []ds.Config {
	return []ds.Config{
		{Name: "prom", Type: "prometheus", URL: "http://p"},
		{Name: "am", Type: "alertmanager", URL: "http://a"},
		{Name: "tempo", Type: "tempo", URL: "http://t"},
		{Name: "os", Type: "opensearch", URL: "http://o"},
	}
}

func TestBuildRoutesEverySignal(t *testing.T) {
	r, err := ds.Build(baseCfgs(), routes, http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	if r.Metrics() == nil || r.Alerts() == nil || r.Traces() == nil || r.Logs() == nil {
		t.Fatal("a routed signal has no adapter")
	}
	if got := len(r.Sources()); got != 4 {
		t.Fatalf("sources = %d, want 4", got)
	}
}

func TestBuildRejectsUnknownType(t *testing.T) {
	cfgs := append(baseCfgs(), ds.Config{Name: "x", Type: "graphite", URL: "http://g"})
	_, err := ds.Build(cfgs, routes, http.DefaultClient)
	if err == nil || !strings.Contains(err.Error(), "unknown type") {
		t.Fatalf("err = %v, want unknown type", err)
	}
}

func TestBuildRejectsWrongSignal(t *testing.T) {
	bad := map[ds.Signal]string{ds.SignalMetrics: "am", ds.SignalAlerts: "am", ds.SignalTraces: "tempo", ds.SignalLogs: "os"}
	_, err := ds.Build(baseCfgs(), bad, http.DefaultClient)
	if err == nil || !strings.Contains(err.Error(), "cannot serve") {
		t.Fatalf("err = %v, want cannot serve", err)
	}
}

func TestBuildRejectsDuplicateNames(t *testing.T) {
	cfgs := append(baseCfgs(), ds.Config{Name: "prom", Type: "prometheus", URL: "http://p2"})
	if _, err := ds.Build(cfgs, routes, http.DefaultClient); err == nil {
		t.Fatal("expected duplicate-name error")
	}
}

// Swapping a backend (here: Jaeger instead of Tempo, and a second
// Prometheus standing in for Rigforge) is config only.
func TestSwapBackendsByConfigOnly(t *testing.T) {
	cfgs := []ds.Config{
		{Name: "rigforge-metrics", Type: "prometheus", URL: "http://rigforge:9090"},
		{Name: "am", Type: "alertmanager", URL: "http://a"},
		{Name: "jaeger", Type: "jaeger", URL: "http://j"},
		{Name: "os", Type: "opensearch", URL: "http://o"},
	}
	r, err := ds.Build(cfgs, map[ds.Signal]string{
		ds.SignalMetrics: "rigforge-metrics", ds.SignalAlerts: "am", ds.SignalTraces: "jaeger", ds.SignalLogs: "os",
	}, http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	if r.Traces().Type() != "jaeger" || r.Metrics().Name() != "rigforge-metrics" {
		t.Fatalf("routing not applied: traces=%s metrics=%s", r.Traces().Type(), r.Metrics().Name())
	}
}

type fixedAlerts struct{ as []ds.Alert }

func (f fixedAlerts) Name() string                                   { return "am" }
func (f fixedAlerts) Type() string                                   { return "fixed" }
func (f fixedAlerts) Health(context.Context) error                   { return nil }
func (f fixedAlerts) Silences(context.Context) ([]ds.Silence, error) { return nil, nil }
func (f fixedAlerts) CreateSilence(context.Context, ds.Silence) (string, error) {
	return "", nil
}
func (f fixedAlerts) Alerts(context.Context, []ds.Matcher, bool) ([]ds.Alert, error) {
	out := make([]ds.Alert, len(f.as))
	copy(out, f.as)
	return out, nil
}

func TestAlertServicesFillOnlyMissingServiceNames(t *testing.T) {
	ds.Register("fixed-alerts", func(ds.Config, *http.Client) (ds.DataSource, error) {
		return fixedAlerts{[]ds.Alert{
			{Name: "RigforgeDeadLetters"},
			{Name: "RigforgeDeadLetters", ServiceName: "labelled"},
			{Name: "Unmapped"},
		}}, nil
	})
	r, err := ds.Build([]ds.Config{{Name: "am", Type: "fixed-alerts"}}, map[ds.Signal]string{ds.SignalAlerts: "am"}, http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	r.SetAlertServices(map[string]string{"RigforgeDeadLetters": "rigforge-worker"})
	as, _ := r.Alerts().Alerts(context.Background(), nil, false)
	if as[0].ServiceName != "rigforge-worker" || !as[0].ServiceFromConfig {
		t.Errorf("unlabelled alert = %+v", as[0])
	}
	if as[1].ServiceName != "labelled" || as[1].ServiceFromConfig {
		t.Errorf("a service_name label must win over config: %+v", as[1])
	}
	if as[2].ServiceName != "" || as[2].ServiceFromConfig {
		t.Errorf("unmapped alert = %+v", as[2])
	}
}
