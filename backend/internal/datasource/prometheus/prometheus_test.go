package prometheus

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
)

func TestQueryRange(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query_range" {
			t.Errorf("path = %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("query") != `up{service_name="cart"}` || q.Get("step") != "15" || q.Get("start") != "1765108800.000" {
			t.Errorf("query params = %v", q)
		}
		w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[
			{"metric":{"service_name":"cart"},"values":[[1765108800,"0.5"],[1765108815,"NaN"]]}]}}`))
	}))
	defer srv.Close()
	a := New(ds.Config{Name: "prom", Type: "prometheus", URL: srv.URL}, srv.Client())
	start := time.Unix(1765108800, 0)
	got, err := a.QueryRange(context.Background(), `up{service_name="cart"}`, start, start.Add(time.Minute), 15*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].Points) != 2 || got[0].Points[0].V != 0.5 || got[0].Labels["service_name"] != "cart" {
		t.Fatalf("got %+v", got)
	}
	if !got[0].Points[0].T.Equal(start) {
		t.Errorf("t = %v", got[0].Points[0].T)
	}
}

func TestQueryErrorSurfacesBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"status":"error","errorType":"bad_data","error":"parse error at char 4"}`))
	}))
	defer srv.Close()
	a := New(ds.Config{Name: "prom", URL: srv.URL}, srv.Client())
	_, err := a.Query(context.Background(), "up{", time.Now())
	if err == nil || !contains(err.Error(), "parse error at char 4") {
		t.Fatalf("err = %v", err)
	}
}

func TestExemplars(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status":"success","data":[{"seriesLabels":{"service_name":"payment"},
			"exemplars":[{"labels":{"trace_id":"abc","span_id":"def"},"value":"812.5","timestamp":1765108800.5}]}]}`))
	}))
	defer srv.Close()
	a := New(ds.Config{Name: "prom", URL: srv.URL}, srv.Client())
	ex, err := a.Exemplars(context.Background(), "x", time.Now(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(ex) != 1 || ex[0].TraceID != "abc" || ex[0].SpanID != "def" || ex[0].Value != 812.5 {
		t.Fatalf("ex = %+v", ex)
	}
	if ex[0].T.UnixMilli() != 1765108800500 {
		t.Errorf("t = %v", ex[0].T)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
