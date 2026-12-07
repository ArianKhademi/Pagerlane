package jaeger

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
)

const body = `{"data":[{"traceID":"t1","processes":{"p1":{"serviceName":"frontend"},"p2":{"serviceName":"payment"}},
 "spans":[
  {"traceID":"t1","spanID":"a","operationName":"POST /checkout","startTime":1000000,"duration":5000,"processID":"p1",
   "tags":[{"key":"span.kind","value":"server"}],"references":[]},
  {"traceID":"t1","spanID":"b","operationName":"Charge","startTime":1001000,"duration":2000,"processID":"p2",
   "tags":[{"key":"otel.status_code","value":"ERROR"},{"key":"otel.status_description","value":"invalid token"}],
   "references":[{"refType":"CHILD_OF","spanID":"a"}]}]}]}`

func TestSearchUsesErrorTagAndSummarises(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("service") != "payment" || r.URL.Query().Get("tags") != `{"error":"true"}` {
			t.Errorf("query = %v", r.URL.Query())
		}
		w.Write([]byte(body))
	}))
	defer srv.Close()
	a := New(ds.Config{Name: "j", URL: srv.URL}, srv.Client())
	res, err := a.SearchTraces(context.Background(), ds.TraceQuery{ServiceName: "payment", ErrorsOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || !res[0].HasError || res[0].RootServiceName != "frontend" || res[0].DurationMs != 5 {
		t.Fatalf("res = %+v", res)
	}
}

func TestSearchNeedsService(t *testing.T) {
	a := New(ds.Config{Name: "j", URL: "http://unused"}, http.DefaultClient)
	if _, err := a.SearchTraces(context.Background(), ds.TraceQuery{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestGetTraceParents(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
	defer srv.Close()
	a := New(ds.Config{Name: "j", URL: srv.URL}, srv.Client())
	tr, err := a.GetTrace(context.Background(), "t1")
	if err != nil {
		t.Fatal(err)
	}
	if tr.Spans[1].ParentSpanID != "a" || tr.Spans[1].ServiceName != "payment" || tr.Spans[1].StatusMsg != "invalid token" || tr.Spans[0].Kind != "SERVER" {
		t.Fatalf("spans = %+v", tr.Spans)
	}
}
