// Package realstack_test runs Pagerlane's adapters against real backends:
// Prometheus, Alertmanager, Tempo and OpenSearch behind an OpenTelemetry
// Collector (deploy/realstack), fed by backend/cmd/synthload with the
// paymentFailure flag on.
//
// It checks what unit tests against recorded responses cannot: the real
// spanmetrics series names and convention labels, exemplars, the alert rule
// firing, the ss4o log mapping, and that a log's trace_id resolves in Tempo.
//
//	PAGERLANE_REALSTACK=1 go test ./internal/datasource/realstack/ -v
package realstack_test

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
	_ "github.com/ArianKhademi/Pagerlane/backend/internal/datasource/all"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func registry(t *testing.T) *ds.Registry {
	t.Helper()
	if os.Getenv("PAGERLANE_REALSTACK") == "" {
		t.Skip("set PAGERLANE_REALSTACK=1 with deploy/realstack and synthload running")
	}
	r, err := ds.Build([]ds.Config{
		{Name: "prometheus", Type: "prometheus", URL: env("PROMETHEUS_URL", "http://localhost:9090")},
		{Name: "alertmanager", Type: "alertmanager", URL: env("ALERTMANAGER_URL", "http://localhost:9093")},
		{Name: "tempo", Type: "tempo", URL: env("TEMPO_URL", "http://localhost:3200")},
		{Name: "opensearch", Type: "opensearch", URL: env("OPENSEARCH_URL", "http://localhost:9200")},
	}, map[ds.Signal]string{
		ds.SignalMetrics: "prometheus", ds.SignalAlerts: "alertmanager",
		ds.SignalTraces: "tempo", ds.SignalLogs: "opensearch",
	}, &http.Client{Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// eventually retries f until it returns true or the wait runs out.
func eventually(t *testing.T, wait time.Duration, what string, f func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(wait)
	last := ""
	for {
		ok, msg := f()
		if ok {
			return
		}
		last = msg
		if time.Now().After(deadline) {
			t.Fatalf("%s: not true after %s (last: %s)", what, wait, last)
		}
		time.Sleep(5 * time.Second)
	}
}

func TestHealth(t *testing.T) {
	r := registry(t)
	// Tempo's /ready answers 503 for a while after start (the first run saw
	// it ~2.5 minutes in), so allow time before calling a backend unhealthy.
	for _, s := range r.Sources() {
		eventually(t, 3*time.Minute, s.Name()+" health", func() (bool, string) {
			if err := s.Health(context.Background()); err != nil {
				return false, err.Error()
			}
			return true, ""
		})
	}
}

func TestSpanMetricsFollowConventions(t *testing.T) {
	r := registry(t)
	ctx := context.Background()
	q := `sum by (service_name, deployment_environment, app_stage, span_kind) (traces_span_metrics_calls_total{service_name="payment"})`
	eventually(t, 2*time.Minute, "payment spanmetrics", func() (bool, string) {
		got, err := r.Metrics().Query(ctx, q, time.Now())
		if err != nil {
			return false, err.Error()
		}
		for _, s := range got {
			l := s.Labels
			if l["deployment_environment"] == "realstack" && l["app_stage"] == "checkout" && l["span_kind"] == "SPAN_KIND_SERVER" {
				return true, ""
			}
		}
		return false, "no series with deployment_environment=realstack, app_stage=checkout"
	})
}

func TestExemplarsCarryTraceIDs(t *testing.T) {
	r := registry(t)
	ctx := context.Background()
	eventually(t, 2*time.Minute, "exemplars", func() (bool, string) {
		ex, err := r.Metrics().Exemplars(ctx, `traces_span_metrics_duration_milliseconds_bucket{service_name="payment"}`, time.Now().Add(-10*time.Minute), time.Now())
		if err != nil {
			return false, err.Error()
		}
		for _, e := range ex {
			if len(e.TraceID) == 32 {
				return true, ""
			}
		}
		return false, "no exemplar with a 32-hex trace id"
	})
}

func TestErrorAlertFires(t *testing.T) {
	r := registry(t)
	ctx := context.Background()
	wait, _ := time.ParseDuration(env("REALSTACK_ALERT_WAIT", "6m"))
	eventually(t, wait, "ServiceHighErrorRate for payment", func() (bool, string) {
		alerts, err := r.Alerts().Alerts(ctx, []ds.Matcher{{Name: "alertname", Value: "ServiceHighErrorRate", IsEqual: true}}, true)
		if err != nil {
			return false, err.Error()
		}
		for _, a := range alerts {
			if a.ServiceName == "payment" && a.Labels["deployment_environment"] == "realstack" {
				return true, ""
			}
		}
		return false, "not firing yet"
	})
}

func TestSilenceRoundTrip(t *testing.T) {
	r := registry(t)
	ctx := context.Background()
	// A matcher no real alert has, so the silence cannot hide anything.
	id, err := r.Alerts().CreateSilence(ctx, ds.Silence{
		Matchers:  []ds.Matcher{{Name: "alertname", Value: "PagerlaneRealstackSilenceTest", IsEqual: true}},
		StartsAt:  time.Now(),
		EndsAt:    time.Now().Add(5 * time.Minute),
		CreatedBy: "realstack-test",
		Comment:   "adapter round trip",
	})
	if err != nil || id == "" {
		t.Fatalf("create silence: id=%q err=%v", id, err)
	}
	sil, err := r.Alerts().Silences(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sil {
		if s.ID == id {
			return
		}
	}
	t.Fatalf("silence %s not listed", id)
}

func TestErrorLogsLinkToTraces(t *testing.T) {
	r := registry(t)
	ctx := context.Background()
	var rec ds.LogRecord
	eventually(t, 3*time.Minute, "payment error logs", func() (bool, string) {
		logs, err := r.Logs().SearchLogs(ctx, ds.LogQuery{
			ServiceNames: []string{"payment"}, MinSeverity: 17,
			Start: time.Now().Add(-15 * time.Minute), End: time.Now(), Limit: 20,
		})
		if err != nil {
			return false, err.Error()
		}
		for _, l := range logs {
			if l.SeverityText == "ERROR" && len(l.TraceID) == 32 && strings.Contains(l.Body, "Payment request failed") {
				rec = l
				return true, ""
			}
		}
		return false, "no ERROR log with a trace id yet"
	})
	if rec.ServiceName != "payment" {
		t.Errorf("service.name = %q", rec.ServiceName)
	}
	// The log's trace must be retrievable from Tempo, with the failing span.
	eventually(t, time.Minute, "log trace in Tempo", func() (bool, string) {
		tr, err := r.Traces().GetTrace(ctx, rec.TraceID)
		if err != nil {
			return false, err.Error()
		}
		for _, s := range tr.Spans {
			if s.ServiceName == "payment" && s.SpanID == rec.SpanID && s.IsError {
				return true, ""
			}
		}
		return false, "span from the log not found or not an error"
	})
}

func TestTempoSearchFindsErrorTraces(t *testing.T) {
	r := registry(t)
	ctx := context.Background()
	eventually(t, 3*time.Minute, "error traces", func() (bool, string) {
		got, err := r.Traces().SearchTraces(ctx, ds.TraceQuery{
			ServiceName: "payment", ErrorsOnly: true,
			Start: time.Now().Add(-15 * time.Minute), End: time.Now(), Limit: 5,
		})
		if err != nil {
			return false, err.Error()
		}
		if len(got) == 0 {
			return false, "no results"
		}
		tr, err := r.Traces().GetTrace(ctx, got[0].TraceID)
		if err != nil {
			return false, err.Error()
		}
		services := map[string]bool{}
		for _, s := range tr.Spans {
			services[s.ServiceName] = true
		}
		if !services["frontend"] || !services["checkout"] || !services["payment"] {
			return false, "trace is missing a service"
		}
		return true, ""
	})
}
