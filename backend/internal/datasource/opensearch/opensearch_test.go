package opensearch

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
)

func TestSearchLogsMapsSS4OToConventions(t *testing.T) {
	var sent map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/otel-logs-*/_search" {
			t.Errorf("path = %s", r.URL.Path)
		}
		json.NewDecoder(r.Body).Decode(&sent)
		w.Write([]byte(`{"hits":{"hits":[{"_source":{"observedTimestamp":"2026-12-07T12:00:01.5Z","body":"charge failed",
			"severity":{"text":"ERROR","number":17},"traceId":"t1","spanId":"s1","resource":{"service.name":"payment"}}}]}}`))
	}))
	defer srv.Close()
	a := New(ds.Config{Name: "os", URL: srv.URL}, srv.Client())
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	recs, err := a.SearchLogs(context.Background(), ds.LogQuery{ServiceNames: []string{"payment"}, MinSeverity: 17, Start: start, End: start.Add(time.Minute), Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 {
		t.Fatalf("recs = %d", len(recs))
	}
	r := recs[0]
	if r.ServiceName != "payment" || r.SeverityText != "ERROR" || r.TraceID != "t1" || r.SpanID != "s1" || r.Body != "charge failed" {
		t.Errorf("rec = %+v", r)
	}
	if r.Timestamp.UnixMilli() != start.Add(1500*time.Millisecond).UnixMilli() {
		t.Errorf("ts = %v", r.Timestamp)
	}
	if sent["size"].(float64) != 10 {
		t.Errorf("size = %v", sent["size"])
	}
	filters := sent["query"].(map[string]any)["bool"].(map[string]any)["filter"].([]any)
	if len(filters) != 3 {
		t.Errorf("filters = %v", filters)
	}
}

func TestOptionsOverrideFields(t *testing.T) {
	a := New(ds.Config{Name: "os", URL: "http://x", Options: map[string]string{"index": "logs-*", "body_field": "message"}}, http.DefaultClient)
	if a.F.Index != "logs-*" || a.F.Body != "message" || a.F.Time != DefaultFields.Time {
		t.Errorf("fields = %+v", a.F)
	}
}

func TestLookupNestedAndDotted(t *testing.T) {
	doc := map[string]any{"resource": map[string]any{"service": map[string]any{"name": "nested"}}}
	if got := lookup(doc, "resource.service.name"); got != "nested" {
		t.Errorf("nested = %v", got)
	}
	doc = map[string]any{"resource": map[string]any{"service.name": "dotted"}}
	if got := lookup(doc, "resource.service.name"); got != "dotted" {
		t.Errorf("dotted = %v", got)
	}
}
