// Package livetest runs the Signalyard and Loki adapters against the real
// services. Each test is skipped unless its environment variable is set:
//
//	PAGERLANE_SIGNALYARD=1 go test ./internal/datasource/livetest/ -run Signalyard -v
//	    Signalyard on kind (query API on localhost:28080) with
//	    synthload -metrics -otlp localhost:24317 and paymentFailure on.
//	PAGERLANE_RIGFORGE=1 go test ./internal/datasource/livetest/ -run Loki -v
//	    Rigforge's compose observability stack (Loki on localhost:3100)
//	    after at least one job has run.
package livetest

import (
	"context"
	"net/http"
	"os"
	"regexp"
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

var hex32 = regexp.MustCompile(`^[0-9a-f]{32}$`)

func build(t *testing.T, gate string, cfg ds.Config, routes map[ds.Signal]string) *ds.Registry {
	t.Helper()
	if os.Getenv(gate) == "" {
		t.Skipf("set %s=1 with the stack running", gate)
	}
	r, err := ds.Build([]ds.Config{cfg}, routes, &http.Client{Timeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Sources()[0].Health(context.Background()); err != nil {
		t.Fatalf("health: %v", err)
	}
	return r
}

func TestSignalyardTracesAndLogsCorrelate(t *testing.T) {
	r := build(t, "PAGERLANE_SIGNALYARD",
		ds.Config{Name: "signalyard", Type: "signalyard", URL: env("SIGNALYARD_URL", "http://localhost:28080")},
		map[ds.Signal]string{ds.SignalTraces: "signalyard", ds.SignalLogs: "signalyard"})
	ctx := context.Background()
	svc := env("SIGNALYARD_SERVICE", "payment")
	end := time.Now()
	start := end.Add(-10 * time.Minute)

	sums, err := r.Traces().SearchTraces(ctx, ds.TraceQuery{ServiceName: svc, ErrorsOnly: true, Start: start, End: end, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(sums) == 0 {
		t.Fatalf("no failing traces for %s in the last 10 minutes; is paymentFailure on?", svc)
	}
	t.Logf("%d failing traces; newest %s root %s %q %.1f ms", len(sums), sums[0].TraceID, sums[0].RootServiceName, sums[0].RootSpanName, sums[0].DurationMs)
	for _, s := range sums {
		if !s.HasError || !hex32.MatchString(s.TraceID) || s.RootServiceName == "" || s.Start.Before(start.Add(-time.Minute)) {
			t.Errorf("summary = %+v", s)
		}
	}

	tr, err := r.Traces().GetTrace(ctx, sums[0].TraceID)
	if err != nil {
		t.Fatal(err)
	}
	services, errSpan := map[string]bool{}, false
	for _, sp := range tr.Spans {
		services[sp.ServiceName] = true
		if sp.ServiceName == svc && sp.IsError {
			errSpan = true
		}
	}
	t.Logf("trace %s: %d spans across %v", tr.TraceID, len(tr.Spans), services)
	if !services[svc] || !errSpan {
		t.Errorf("trace should contain a failing %s span", svc)
	}

	logs, err := r.Logs().SearchLogs(ctx, ds.LogQuery{ServiceNames: []string{svc}, MinSeverity: 17, Start: start, End: end, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) == 0 {
		t.Fatal("no ERROR logs")
	}
	l := logs[0]
	t.Logf("%d ERROR logs; newest %s %s %q trace %s", len(logs), l.Timestamp.Format(time.RFC3339), l.SeverityText, l.Body, l.TraceID)
	if l.ServiceName != svc || l.SeverityText != "ERROR" || !hex32.MatchString(l.TraceID) {
		t.Errorf("log = %+v", l)
	}
	// The log's trace resolves through the same API, and asking for the
	// trace's logs returns it.
	if _, err := r.Traces().GetTrace(ctx, l.TraceID); err != nil {
		t.Errorf("log's trace: %v", err)
	}
	byTrace, err := r.Logs().SearchLogs(ctx, ds.LogQuery{TraceID: l.TraceID})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, x := range byTrace {
		found = found || (x.TraceID == l.TraceID && x.Body == l.Body)
	}
	if !found {
		t.Errorf("logs by trace %s (%d) do not include the log", l.TraceID, len(byTrace))
	}
}
