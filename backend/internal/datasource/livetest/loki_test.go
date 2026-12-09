package livetest

import (
	"context"
	"testing"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
	"github.com/ArianKhademi/Pagerlane/backend/internal/datasource/loki"
)

// Rigforge's Loki, fed over OTLP by its Collector. Checks the label names
// docs/conventions.md promises (service_name as a stream label; trace_id,
// span_id and severity_text as structured metadata) by querying them.
func TestLokiRigforgeLogs(t *testing.T) {
	r := build(t, "PAGERLANE_RIGFORGE",
		ds.Config{Name: "loki", Type: "loki", URL: env("LOKI_URL", "http://localhost:3100")},
		map[ds.Signal]string{ds.SignalLogs: "loki"})
	ctx := context.Background()
	svc := env("RIGFORGE_SERVICE", "rigforge-worker")
	end := time.Now()
	start := end.Add(-30 * time.Minute)

	recs, err := r.Logs().SearchLogs(ctx, ds.LogQuery{ServiceNames: []string{svc}, Start: start, End: end, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) == 0 {
		t.Fatalf("no %s logs in the last 30 minutes; has a job run?", svc)
	}
	var withTrace *ds.LogRecord
	for i, l := range recs {
		if l.ServiceName != svc || l.Timestamp.Before(start) || l.Timestamp.After(end.Add(time.Second)) {
			t.Errorf("record %d = %+v", i, l)
		}
		if i > 0 && l.Timestamp.After(recs[i-1].Timestamp) {
			t.Errorf("not newest first at %d", i)
		}
		if withTrace == nil && hex32.MatchString(l.TraceID) {
			withTrace = &recs[i]
		}
	}
	t.Logf("%d %s logs; newest %s %q", len(recs), svc, recs[0].SeverityText, recs[0].Body)
	if withTrace == nil {
		t.Fatal("no record carries a trace_id")
	}

	byTrace, err := r.Logs().SearchLogs(ctx, ds.LogQuery{TraceID: withTrace.TraceID, Start: start, End: end, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	services := map[string]int{}
	for _, l := range byTrace {
		if l.TraceID != withTrace.TraceID {
			t.Errorf("trace filter leaked %+v", l)
		}
		services[l.ServiceName]++
	}
	t.Logf("trace %s: %d logs by service %v", withTrace.TraceID, len(byTrace), services)
	if len(byTrace) == 0 {
		t.Error("trace_id lookup found nothing")
	}

	warn, err := r.Logs().SearchLogs(ctx, ds.LogQuery{ServiceNames: []string{svc}, MinSeverity: 13, Start: start, End: end, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range warn {
		if loki.SeverityNumber(l.SeverityText) < 13 {
			t.Errorf("below WARN: %+v", l)
		}
	}
	t.Logf("%d WARN-or-above logs", len(warn))
}
