package datasource_test

import (
	"context"
	"errors"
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

func TestSignalyardStubServesEverySignalButReturnsNotImplemented(t *testing.T) {
	cfgs := []ds.Config{{Name: "sy", Type: "signalyard", URL: "http://signalyard"}}
	all := map[ds.Signal]string{ds.SignalMetrics: "sy", ds.SignalAlerts: "sy", ds.SignalTraces: "sy", ds.SignalLogs: "sy"}
	r, err := ds.Build(cfgs, all, http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := r.Metrics().Query(ctx, "up", testTime); !errors.Is(err, ds.ErrNotImplemented) {
		t.Errorf("metrics err = %v", err)
	}
	if _, err := r.Alerts().Alerts(ctx, nil, false); !errors.Is(err, ds.ErrNotImplemented) {
		t.Errorf("alerts err = %v", err)
	}
	if _, err := r.Traces().GetTrace(ctx, "x"); !errors.Is(err, ds.ErrNotImplemented) {
		t.Errorf("traces err = %v", err)
	}
	if _, err := r.Logs().SearchLogs(ctx, ds.LogQuery{}); !errors.Is(err, ds.ErrNotImplemented) {
		t.Errorf("logs err = %v", err)
	}
}
