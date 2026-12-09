package loki

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
)

func adapter(t *testing.T, body []byte, got *url.Values) *Adapter {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/loki/api/v1/query_range" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if got != nil {
			*got = r.URL.Query()
		}
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return New(ds.Config{Name: "loki", Type: "loki", URL: srv.URL}, srv.Client())
}

var t0 = time.Date(2026, 12, 9, 7, 0, 0, 0, time.UTC)

func TestBuildQuery(t *testing.T) {
	a := New(ds.Config{URL: "http://x"}, http.DefaultClient)
	cases := []struct {
		q    ds.LogQuery
		want string
	}{
		{ds.LogQuery{ServiceNames: []string{"rigforge-worker"}, MinSeverity: 13},
			`{service_name=~"rigforge-worker"} | severity_text=~"(?i)(fatal|critical|error|warn|warning)[0-9]?"`},
		{ds.LogQuery{ServiceNames: []string{"api", "a.b"}, TraceID: "abc"},
			`{service_name=~"api|a\\.b"} | trace_id="abc"`},
		{ds.LogQuery{MinSeverity: 17}, `{service_name=~".+"} | severity_text=~"(?i)(fatal|critical|error)[0-9]?"`},
	}
	for _, c := range cases {
		got, err := a.BuildQuery(c.q)
		if err != nil || got != c.want {
			t.Errorf("BuildQuery(%+v) = %s, %v; want %s", c.q, got, err, c.want)
		}
	}
}

func TestBuildQueryRejectsBadLabelName(t *testing.T) {
	a := New(ds.Config{URL: "http://x", Options: map[string]string{"service_label": `x"} or {y`}}, http.DefaultClient)
	if _, err := a.BuildQuery(ds.LogQuery{}); err == nil {
		t.Error("a label name that is not one should be refused, not spliced into LogQL")
	}
}

// testdata/query_range.json is shaped like Loki 3's response for logs
// ingested over OTLP: structured metadata merged into the stream labels.
func TestSearchLogsMapsStreamsToConventions(t *testing.T) {
	body, err := os.ReadFile("testdata/query_range.json")
	if err != nil {
		t.Fatal(err)
	}
	var got url.Values
	a := adapter(t, body, &got)
	recs, err := a.SearchLogs(context.Background(), ds.LogQuery{ServiceNames: []string{"rigforge-worker"}, MinSeverity: 13, Start: t0, End: t0.Add(5 * time.Minute), Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if got.Get("direction") != "backward" || got.Get("limit") != "50" ||
		got.Get("start") != "1796799600000000000" || got.Get("end") != "1796799900000000001" {
		t.Errorf("params = %v", got)
	}
	// Three records come back; the INFO one is dropped by the numeric
	// check (the fixture plays a Loki that ignored the text filter).
	if len(recs) != 2 {
		t.Fatalf("records = %+v", recs)
	}
	// Newest first across both streams.
	r := recs[0]
	if r.Body != "job failed, dead-lettering after 3 attempts" || r.SeverityText != "ERROR" || r.ServiceName != "rigforge-worker" ||
		r.TraceID != "0af7651916cd43dd8448eb211c80319c" || r.SpanID != "b7ad6b7169203331" {
		t.Errorf("first = %+v", r)
	}
	if !r.Timestamp.Equal(t0.Add(2 * time.Minute)) {
		t.Errorf("ts = %v", r.Timestamp)
	}
	if r.Exception != "ConnectionResetError: [Errno 104] Connection reset by peer" {
		t.Errorf("exception = %q", r.Exception)
	}
	if recs[1].SeverityText != "WARNING" || recs[1].Exception != "" {
		t.Errorf("second = %+v", recs[1])
	}
}

func TestSeverityNumber(t *testing.T) {
	for text, want := range map[string]int{"ERROR": 17, "warning": 13, "Warn": 13, "INFO": 9, "fatal": 21, "CRITICAL": 21, "ERROR2": 17, "": 0, "verbose": 0} {
		if got := SeverityNumber(text); got != want {
			t.Errorf("SeverityNumber(%q) = %d, want %d", text, got, want)
		}
	}
}

func TestMatrixResponseIsAnError(t *testing.T) {
	a := adapter(t, []byte(`{"status":"success","data":{"resultType":"matrix","result":[]}}`), nil)
	if _, err := a.SearchLogs(context.Background(), ds.LogQuery{ServiceNames: []string{"x"}}); err == nil {
		t.Error("a metric query result should be an error")
	}
}

func TestRoutesAsLogsOnly(t *testing.T) {
	cfg := []ds.Config{{Name: "loki", Type: "loki", URL: "http://x"}}
	if _, err := ds.Build(cfg, map[ds.Signal]string{ds.SignalLogs: "loki"}, http.DefaultClient); err != nil {
		t.Errorf("logs: %v", err)
	}
	if _, err := ds.Build(cfg, map[ds.Signal]string{ds.SignalTraces: "loki"}, http.DefaultClient); err == nil {
		t.Error("loki cannot serve traces")
	}
}

// testdata/rigforge-recorded.json is a real response from Rigforge's Loki
// (2026-12-09), for one job's trace: the api's request log and three
// worker lines, each in its own stream because Loki merges structured
// metadata into the stream labels.
func TestRecordedRigforgeResponse(t *testing.T) {
	body, err := os.ReadFile("testdata/rigforge-recorded.json")
	if err != nil {
		t.Fatal(err)
	}
	var got url.Values
	a := adapter(t, body, &got)
	const trace = "0a30ad0ebe749af25538b8d542907420"
	recs, err := a.SearchLogs(context.Background(), ds.LogQuery{TraceID: trace, Start: t0, End: t0.Add(time.Hour), Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if q := got.Get("query"); q != `{service_name=~".+"} | trace_id="`+trace+`"` {
		t.Errorf("query = %s", q)
	}
	if len(recs) != 4 {
		t.Fatalf("records = %d", len(recs))
	}
	want := []string{"job 5b6393c8-a0a6-46c7-8ce0-c136b86eaaa0 done", "", "job 5b6393c8-a0a6-46c7-8ce0-c136b86eaaa0 attempt 1 starting", "request"}
	for i, r := range recs {
		if r.TraceID != trace || r.SeverityText != "INFO" || len(r.SpanID) != 16 {
			t.Errorf("record %d = %+v", i, r)
		}
		if want[i] != "" && r.Body != want[i] {
			t.Errorf("record %d body = %q, want %q", i, r.Body, want[i])
		}
	}
	if recs[3].ServiceName != "rigforge-api" || recs[0].ServiceName != "rigforge-worker" {
		t.Errorf("services = %s, %s", recs[0].ServiceName, recs[3].ServiceName)
	}
}
