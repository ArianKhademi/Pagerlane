package signalyard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
)

// fixture is a CorrelationResponse built from the schema and examples in
// Signalyard's api/openapi.yaml (service checkout, trace 4bf92f35...).
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type recorded struct {
	path  string
	query url.Values
}

func server(t *testing.T, status int, body []byte, got *[]recorded) *Adapter {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got != nil {
			*got = append(*got, recorded{r.URL.Path, r.URL.Query()})
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	a, err := New(ds.Config{Name: "signalyard", Type: "signalyard", URL: srv.URL}, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	return a
}

var (
	start = time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	end   = start.Add(15 * time.Minute)
)

func TestSearchTracesCallsCorrelateAndKeepsErrors(t *testing.T) {
	var got []recorded
	a := server(t, 200, fixture(t, "correlate-spec.json"), &got)
	sums, err := a.SearchTraces(context.Background(), ds.TraceQuery{ServiceName: "checkout", ErrorsOnly: true, Start: start, End: end, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].path != "/v1/correlate" {
		t.Fatalf("requests = %+v", got)
	}
	q := got[0].query
	for k, want := range map[string]string{"service.name": "checkout", "start": "2026-12-07T15:00:00Z", "end": "2026-12-07T15:15:00Z",
		"limit.traces": "100", "limit.logs": "0", "limit.series": "0"} {
		if q.Get(k) != want {
			t.Errorf("%s = %q, want %q", k, q.Get(k), want)
		}
	}
	if len(sums) != 1 {
		t.Fatalf("summaries = %+v (only the trace with an error span should remain)", sums)
	}
	s := sums[0]
	if s.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" || !s.HasError || s.RootServiceName != "checkout" ||
		s.RootSpanName != "POST /api/checkout" || s.DurationMs != 120 || !s.Start.Equal(time.Date(2026, 12, 7, 15, 10, 0, 50e6, time.UTC)) {
		t.Errorf("summary = %+v", s)
	}
}

func TestSearchTracesWithoutErrorsFilterReturnsNewestFirst(t *testing.T) {
	a := server(t, 200, fixture(t, "correlate-spec.json"), nil)
	sums, err := a.SearchTraces(context.Background(), ds.TraceQuery{ServiceName: "checkout", Start: start, End: end})
	if err != nil {
		t.Fatal(err)
	}
	if len(sums) != 2 || sums[0].TraceID != "5cf92f3577b34da6a3ce929d0e0e4737" || sums[0].HasError {
		t.Errorf("summaries = %+v", sums)
	}
}

func TestGetTraceMapsSpans(t *testing.T) {
	var got []recorded
	a := server(t, 200, fixture(t, "correlate-spec.json"), &got)
	tr, err := a.GetTrace(context.Background(), "4bf92f3577b34da6a3ce929d0e0e4736")
	if err != nil {
		t.Fatal(err)
	}
	if got[0].path != "/v1/traces/4bf92f3577b34da6a3ce929d0e0e4736" || got[0].query.Get("limit.logs") != "0" {
		t.Errorf("request = %+v", got[0])
	}
	if len(tr.Spans) != 2 {
		t.Fatalf("spans = %d", len(tr.Spans))
	}
	sp := tr.Spans[0]
	if sp.ServiceName != "payment" || !sp.IsError || sp.StatusMsg != "invalid token" || sp.Kind != "server" ||
		sp.ParentSpanID != "a2fb4a1d1a96d312" || sp.DurationMs != 30 || sp.Attributes["retry"] != "2" {
		t.Errorf("span = %+v", sp)
	}
}

func TestSearchLogsFiltersSeverityOnClient(t *testing.T) {
	var got []recorded
	a := server(t, 200, fixture(t, "correlate-spec.json"), &got)
	recs, err := a.SearchLogs(context.Background(), ds.LogQuery{ServiceNames: []string{"checkout"}, MinSeverity: 13, Start: start, End: end, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if q := got[0].query; q.Get("limit.traces") != "0" || q.Get("limit.logs") != "2000" {
		t.Errorf("query = %v", q)
	}
	// ERROR (17) and WARN (text only, no number) pass; INFO (9) does not.
	if len(recs) != 2 || recs[0].SeverityText != "WARN" || recs[1].Body != "charge failed: invalid token" {
		t.Fatalf("records = %+v", recs)
	}
	r := recs[1]
	if r.ServiceName != "checkout" || r.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" || r.SpanID != "a2fb4a1d1a96d312" {
		t.Errorf("record = %+v", r)
	}
}

func TestSearchLogsByTraceUsesTraceEndpoint(t *testing.T) {
	var got []recorded
	a := server(t, 200, fixture(t, "correlate-spec.json"), &got)
	recs, err := a.SearchLogs(context.Background(), ds.LogQuery{TraceID: "4bf92f3577b34da6a3ce929d0e0e4736"})
	if err != nil {
		t.Fatal(err)
	}
	if got[0].path != "/v1/traces/4bf92f3577b34da6a3ce929d0e0e4736" || len(recs) != 3 {
		t.Errorf("path %s, %d records", got[0].path, len(recs))
	}
}

func TestPartialResponseWithEmptySectionIsAnError(t *testing.T) {
	body := []byte(`{"query":{},"traces":[],"logs":[],"metrics":[],"truncated":[],"partial":true,"warnings":["opensearch spans: connection refused"]}`)
	a := server(t, 200, body, nil)
	_, err := a.SearchTraces(context.Background(), ds.TraceQuery{ServiceName: "checkout"})
	if err == nil || !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("err = %v", err)
	}
}

func TestAllBackendsFailed502IsAnError(t *testing.T) {
	body := []byte(`{"query":{},"traces":[],"logs":[],"metrics":[],"truncated":[],"partial":true,"warnings":["opensearch spans: down","prometheus: down"]}`)
	a := server(t, 502, body, nil)
	if _, err := a.SearchLogs(context.Background(), ds.LogQuery{ServiceNames: []string{"checkout"}}); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Errorf("err = %v", err)
	}
}

func TestSearchWithoutServiceIsRefused(t *testing.T) {
	a := server(t, 200, nil, nil)
	if _, err := a.SearchLogs(context.Background(), ds.LogQuery{}); err == nil {
		t.Error("log search without service or trace should fail")
	}
	if _, err := a.SearchTraces(context.Background(), ds.TraceQuery{}); err == nil {
		t.Error("trace search without service should fail")
	}
}

func TestRoutingMetricsOrAlertsHereIsRejected(t *testing.T) {
	cfg := []ds.Config{{Name: "sy", Type: "signalyard", URL: "http://x"}}
	for _, sig := range []ds.Signal{ds.SignalMetrics, ds.SignalAlerts} {
		if _, err := ds.Build(cfg, map[ds.Signal]string{sig: "sy"}, http.DefaultClient); err == nil {
			t.Errorf("routing %s to signalyard should fail: the API has no PromQL or alerts endpoint", sig)
		}
	}
	if _, err := ds.Build(cfg, map[ds.Signal]string{ds.SignalTraces: "sy", ds.SignalLogs: "sy"}, http.DefaultClient); err != nil {
		t.Errorf("traces and logs: %v", err)
	}
}

func TestBadLimitOption(t *testing.T) {
	if _, err := New(ds.Config{URL: "http://x", Options: map[string]string{"limit_logs": "20000"}}, http.DefaultClient); err == nil {
		t.Error("limit above the API's maximum should be refused")
	}
}

// testdata/correlate-recorded.json is a real /v1/correlate response from
// Signalyard on kind (service payment, synthload with paymentFailure at
// 50%), recorded on 2026-12-09 with limit.traces=1 and limit.logs=3.
func TestRecordedResponse(t *testing.T) {
	a := server(t, 200, fixture(t, "correlate-recorded.json"), nil)
	ctx := context.Background()
	sums, err := a.SearchTraces(ctx, ds.TraceQuery{ServiceName: "payment"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sums) != 1 {
		t.Fatalf("summaries = %+v", sums)
	}
	s := sums[0]
	if s.TraceID != "9d9bc54353f2fbd5bdeab37713befb1d" || s.RootServiceName != "frontend" || s.RootSpanName != "POST /api/checkout" ||
		s.HasError || s.DurationMs < 40.8 || s.DurationMs > 40.9 {
		t.Errorf("summary = %+v", s)
	}
	if errs, _ := a.SearchTraces(ctx, ds.TraceQuery{ServiceName: "payment", ErrorsOnly: true}); len(errs) != 0 {
		t.Errorf("the recorded trace has no error span: %+v", errs)
	}
	tr, err := a.GetTrace(ctx, s.TraceID)
	if err != nil || len(tr.Spans) != 5 || tr.Spans[4].ServiceName != "payment" || tr.Spans[4].ParentSpanID != "8665d137fb60e575" {
		t.Errorf("trace = %+v, %v", tr, err)
	}
	logs, err := a.SearchLogs(ctx, ds.LogQuery{ServiceNames: []string{"payment"}, MinSeverity: 17})
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 2 || logs[0].SeverityText != "ERROR" || logs[0].ServiceName != "payment" || logs[0].TraceID[:8] != "84c378eb" ||
		!logs[0].Timestamp.Equal(time.Date(2026, 12, 9, 6, 41, 55, 779235000, time.UTC)) {
		t.Errorf("logs = %+v", logs)
	}
}
