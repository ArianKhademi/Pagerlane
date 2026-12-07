package tempo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
)

func TestTraceQL(t *testing.T) {
	if got := TraceQL(ds.TraceQuery{ServiceName: "cart", ErrorsOnly: true}); got != `{ resource.service.name = "cart" && status = error }` {
		t.Errorf("got %s", got)
	}
	if got := TraceQL(ds.TraceQuery{}); got != "{}" {
		t.Errorf("got %s", got)
	}
}

func TestSearchAndGet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/search":
			q := r.URL.Query()
			if q.Get("start") != "1765108800" || q.Get("limit") != "5" {
				t.Errorf("params = %v", q)
			}
			w.Write([]byte(`{"traces":[{"traceID":"4bf92f3577b34da6a3ce929d0e0e4736","rootServiceName":"frontend",
				"rootTraceName":"GET /api/cart","startTimeUnixNano":"1765108800000000000","durationMs":42}]}`))
		case "/api/traces/4bf92f3577b34da6a3ce929d0e0e4736":
			w.Write([]byte(`{"batches":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"cart"}}]},
				"scopeSpans":[{"spans":[{"traceId":"4bf92f3577b34da6a3ce929d0e0e4736","spanId":"00f067aa0ba902b7","name":"GetCart",
				"startTimeUnixNano":"1","endTimeUnixNano":"2","status":{"code":2}}]}]}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	a := New(ds.Config{Name: "tempo", URL: srv.URL}, srv.Client())
	start := time.Unix(1765108800, 0)
	res, err := a.SearchTraces(context.Background(), ds.TraceQuery{ServiceName: "cart", ErrorsOnly: true, Start: start, End: start.Add(time.Hour), Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].RootServiceName != "frontend" || res[0].DurationMs != 42 || !res[0].Start.Equal(start) {
		t.Fatalf("res = %+v", res)
	}
	tr, err := a.GetTrace(context.Background(), res[0].TraceID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Spans) != 1 || !tr.Spans[0].IsError || tr.Spans[0].ServiceName != "cart" {
		t.Fatalf("trace = %+v", tr)
	}
	if _, err := a.GetTrace(context.Background(), "missing"); err == nil {
		t.Error("expected not found")
	}
}
