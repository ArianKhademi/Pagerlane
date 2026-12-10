package alertmanager

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
)

func TestAlertsFilterAndMapping(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if got := q["filter"]; len(got) != 2 || got[0] != `alertname="ServiceHighErrorRate"` || got[1] != `service_name=~"pay.*"` {
			t.Errorf("filter = %v", got)
		}
		if q.Get("silenced") != "true" {
			t.Errorf("silenced = %s", q.Get("silenced"))
		}
		w.Write([]byte(`[{"fingerprint":"f1","labels":{"alertname":"ServiceHighErrorRate","service_name":"payment","severity":"critical"},
			"annotations":{"summary":"payment errors"},"startsAt":"2026-12-07T12:00:00Z","endsAt":"2026-12-07T13:00:00Z",
			"status":{"state":"active","silencedBy":[]}}]`))
	}))
	defer srv.Close()
	a := New(ds.Config{Name: "am", URL: srv.URL}, srv.Client())
	got, err := a.Alerts(context.Background(), []ds.Matcher{
		{Name: "alertname", Value: "ServiceHighErrorRate", IsEqual: true},
		{Name: "service_name", Value: "pay.*", IsRegex: true, IsEqual: true},
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ServiceName != "payment" || got[0].Severity != "critical" || got[0].Summary != "payment errors" {
		t.Fatalf("got %+v", got)
	}
}

func TestCreateSilence(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v2/silences" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		json.NewDecoder(r.Body).Decode(&body)
		w.Write([]byte(`{"silenceID":"s-123"}`))
	}))
	defer srv.Close()
	a := New(ds.Config{Name: "am", URL: srv.URL}, srv.Client())
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	id, err := a.CreateSilence(context.Background(), ds.Silence{
		Matchers: []ds.Matcher{{Name: "alertname", Value: "X", IsEqual: true}},
		StartsAt: start, EndsAt: start.Add(time.Hour), CreatedBy: "dana", Comment: "c",
	})
	if err != nil || id != "s-123" {
		t.Fatalf("id=%q err=%v", id, err)
	}
	if body["endsAt"] != "2026-12-07T13:00:00Z" || body["createdBy"] != "dana" {
		t.Errorf("body = %v", body)
	}
}

func TestCreateSilenceValidates(t *testing.T) {
	a := New(ds.Config{Name: "am", URL: "http://unused"}, http.DefaultClient)
	now := time.Now()
	if _, err := a.CreateSilence(context.Background(), ds.Silence{StartsAt: now, EndsAt: now.Add(time.Hour)}); err == nil {
		t.Error("expected error for no matchers")
	}
	if _, err := a.CreateSilence(context.Background(), ds.Silence{Matchers: []ds.Matcher{{Name: "a", Value: "b"}}, StartsAt: now, EndsAt: now}); err == nil {
		t.Error("expected error for zero-length silence")
	}
}

func TestMatcherString(t *testing.T) {
	cases := []struct {
		m    ds.Matcher
		want string
	}{
		{ds.Matcher{Name: "a", Value: "b", IsEqual: true}, `a="b"`},
		{ds.Matcher{Name: "a", Value: "b"}, `a!="b"`},
		{ds.Matcher{Name: "a", Value: "b.*", IsRegex: true, IsEqual: true}, `a=~"b.*"`},
		{ds.Matcher{Name: "a", Value: "b.*", IsRegex: true}, `a!~"b.*"`},
	}
	for _, c := range cases {
		if got := MatcherString(c.m); got != c.want {
			t.Errorf("%+v -> %s, want %s", c.m, got, c.want)
		}
	}
}
