// Command fakestack is a test double for the observability APIs Pagerlane
// reads (Prometheus, Alertmanager v2, Tempo, OpenSearch) and for flagd-ui.
// It simulates one fault: while the paymentFailure flag is not "off", the
// payment service fails a share of requests, an alert fires, and failing
// traces and error logs appear.
//
// It exists so the UI can be developed and end-to-end tested without the
// 20-container OpenTelemetry Demo. Numbers it produces are synthetic and
// must never be reported as measurements; the real demo E2E job runs
// against the actual OpenTelemetry Demo.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type flagState struct {
	Variant string
	Since   time.Time
}

type stack struct {
	mu       sync.Mutex
	flags    map[string]map[string]any
	history  []flagState // paymentFailure history
	silences []map[string]any
}

func newStack(faultAgo time.Duration) *stack {
	now := time.Now().UTC()
	s := &stack{flags: map[string]map[string]any{}}
	for _, k := range []string{"paymentFailure", "cartFailure", "productCatalogFailure", "adHighCpu", "kafkaQueueProblems"} {
		s.flags[k] = map[string]any{
			"state": "ENABLED", "defaultVariant": "off", "description": "Fake " + k,
			"variants": map[string]any{"off": false, "on": true, "50%": 0.5, "100%": 1.0},
		}
	}
	s.history = []flagState{{Variant: "off", Since: now.Add(-24 * time.Hour)}}
	if faultAgo > 0 {
		s.flags["paymentFailure"]["defaultVariant"] = "50%"
		s.history = append(s.history, flagState{Variant: "50%", Since: now.Add(-faultAgo)})
	}
	return s
}

func (s *stack) variantAt(t time.Time) string {
	v := "off"
	for _, h := range s.history {
		if !h.Since.After(t) {
			v = h.Variant
		}
	}
	return v
}

func (s *stack) faultStart() (time.Time, bool) {
	last := s.history[len(s.history)-1]
	if last.Variant == "off" {
		return time.Time{}, false
	}
	return last.Since, true
}

func errRatio(variant string, t time.Time) float64 {
	switch variant {
	case "off":
		return 0.002 + 0.001*math.Sin(float64(t.Unix())/97)
	case "100%":
		return 1
	}
	return 0.48 + 0.03*math.Sin(float64(t.Unix())/53)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func parseT(v string) time.Time {
	f, _ := strconv.ParseFloat(v, 64)
	return time.Unix(0, int64(f*1e9)).UTC()
}

func (s *stack) value(query string, t time.Time) (float64, string) {
	v := s.variantAt(t)
	switch {
	case strings.Contains(query, "histogram_quantile"):
		if v != "off" {
			return 420 + 40*math.Sin(float64(t.Unix())/41), "p95"
		}
		return 85 + 5*math.Sin(float64(t.Unix())/61), "p95"
	case strings.Contains(query, "STATUS_CODE_ERROR") && strings.Contains(query, "/"):
		return errRatio(v, t), "ratio"
	default:
		return 12 + math.Sin(float64(t.Unix())/71), "rate"
	}
}

func (s *stack) prom(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	q := r.URL.Query().Get("query")
	if !strings.Contains(q, `service_name="payment"`) && !strings.Contains(q, "target_info") {
		writeJSON(w, map[string]any{"status": "success", "data": map[string]any{"resultType": "vector", "result": []any{}}})
		return
	}
	switch r.URL.Path {
	case "/api/v1/query_range":
		start, end := parseT(r.URL.Query().Get("start")), parseT(r.URL.Query().Get("end"))
		step, _ := strconv.ParseFloat(r.URL.Query().Get("step"), 64)
		var vals [][2]any
		for t := start; !t.After(end); t = t.Add(time.Duration(step * float64(time.Second))) {
			v, _ := s.value(q, t)
			vals = append(vals, [2]any{float64(t.UnixMilli()) / 1000, strconv.FormatFloat(v, 'f', 6, 64)})
		}
		writeJSON(w, map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix",
			"result": []any{map[string]any{"metric": map[string]string{}, "values": vals}}}})
	case "/api/v1/query":
		t := time.Now().UTC()
		if tv := r.URL.Query().Get("time"); tv != "" {
			t = parseT(tv)
		}
		if strings.Contains(q, "target_info") {
			writeJSON(w, map[string]any{"status": "success", "data": map[string]any{"resultType": "vector", "result": []any{
				map[string]any{"metric": map[string]string{"service_name": "payment", "service_version": "3.1.0"}, "value": []any{float64(t.Unix()), "1"}}}}})
			return
		}
		var res []any
		for _, ep := range []string{"oteldemo.PaymentService/Charge", "grpc.health.v1.Health/Check"} {
			v, _ := s.value(q, t)
			if ep != "oteldemo.PaymentService/Charge" && strings.Contains(q, "STATUS_CODE_ERROR") {
				v = 0
			}
			res = append(res, map[string]any{"metric": map[string]string{"span_name": ep}, "value": []any{float64(t.Unix()), strconv.FormatFloat(v, 'f', 6, 64)}})
		}
		writeJSON(w, map[string]any{"status": "success", "data": map[string]any{"resultType": "vector", "result": res}})
	case "/api/v1/query_exemplars":
		start := parseT(r.URL.Query().Get("start"))
		var ex []any
		for i := 0; i < 5; i++ {
			ex = append(ex, map[string]any{"labels": map[string]string{"trace_id": fmt.Sprintf("%032x", 0xabc0+i), "span_id": fmt.Sprintf("%016x", 0x10+i)},
				"value": strconv.Itoa(380 + i*25), "timestamp": float64(start.Add(time.Duration(i)*time.Minute).UnixMilli()) / 1000})
		}
		writeJSON(w, map[string]any{"status": "success", "data": []any{map[string]any{"seriesLabels": map[string]string{"service_name": "payment"}, "exemplars": ex}}})
	default:
		writeJSON(w, map[string]any{"status": "success"})
	}
}

func (s *stack) am(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case r.URL.Path == "/api/v2/status":
		writeJSON(w, map[string]any{"cluster": map[string]any{"status": "ready"}})
	case r.URL.Path == "/api/v2/alerts":
		start, firing := s.faultStart()
		if !firing {
			writeJSON(w, []any{})
			return
		}
		writeJSON(w, []any{map[string]any{
			"fingerprint": "fake-" + strconv.FormatInt(start.Unix(), 10),
			"labels":      map[string]string{"alertname": "ServiceHighErrorRate", "service_name": "payment", "severity": "critical"},
			"annotations": map[string]string{"summary": "payment is failing more than 5% of requests"},
			"startsAt":    start.Add(2 * time.Minute).Format(time.RFC3339), "endsAt": time.Now().Add(time.Hour).Format(time.RFC3339),
			"status": map[string]any{"state": "active", "silencedBy": []string{}},
		}})
	case r.URL.Path == "/api/v2/silences" && r.Method == http.MethodPost:
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.silences = append(s.silences, body)
		writeJSON(w, map[string]any{"silenceID": fmt.Sprintf("fake-silence-%d", len(s.silences))})
	case r.URL.Path == "/api/v2/silences":
		writeJSON(w, []any{})
	default:
		http.NotFound(w, r)
	}
}

func (s *stack) tempo(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	start, firing := s.faultStart()
	s.mu.Unlock()
	switch {
	case r.URL.Path == "/ready":
		w.Write([]byte("ready"))
	case r.URL.Path == "/api/search":
		var traces []any
		if firing {
			for i := 0; i < 6; i++ {
				traces = append(traces, map[string]any{"traceID": fmt.Sprintf("%032x", 0xabc0+i), "rootServiceName": "frontend",
					"rootTraceName": "POST /api/checkout", "startTimeUnixNano": strconv.FormatInt(start.Add(time.Duration(i)*20*time.Second).UnixNano(), 10), "durationMs": 300 + i*17})
			}
		}
		writeJSON(w, map[string]any{"traces": traces})
	case strings.HasPrefix(r.URL.Path, "/api/traces/"):
		id := strings.TrimPrefix(r.URL.Path, "/api/traces/")
		t0 := start.UnixNano()
		span := func(sid, parent, svc, name string, off, dur int64, errSpan bool, msg string) map[string]any {
			code := 0
			if errSpan {
				code = 2
			}
			return map[string]any{"resource": map[string]any{"attributes": []any{map[string]any{"key": "service.name", "value": map[string]any{"stringValue": svc}}}},
				"scopeSpans": []any{map[string]any{"spans": []any{map[string]any{"traceId": id, "spanId": sid, "parentSpanId": parent, "name": name, "kind": 2,
					"startTimeUnixNano": strconv.FormatInt(t0+off*1e6, 10), "endTimeUnixNano": strconv.FormatInt(t0+(off+dur)*1e6, 10),
					"status": map[string]any{"code": code, "message": msg}}}}}}
		}
		writeJSON(w, map[string]any{"batches": []any{
			span("0000000000000001", "", "frontend", "POST /api/checkout", 0, 320, true, ""),
			span("0000000000000002", "0000000000000001", "checkout", "oteldemo.CheckoutService/PlaceOrder", 5, 300, true, "failed to charge card"),
			span("0000000000000003", "0000000000000002", "payment", "oteldemo.PaymentService/Charge", 20, 250, true, "Payment request failed. Invalid token."),
			span("0000000000000004", "0000000000000003", "flagd", "flagd.evaluation.v1.Service/ResolveFloat", 22, 2, false, ""),
			span("0000000000000005", "0000000000000002", "currency", "oteldemo.CurrencyService/Convert", 8, 3, false, ""),
		}})
	default:
		http.NotFound(w, r)
	}
}

func (s *stack) opensearch(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/_cluster/health" {
		writeJSON(w, map[string]any{"status": "green"})
		return
	}
	s.mu.Lock()
	start, firing := s.faultStart()
	s.mu.Unlock()
	var hits []any
	if firing {
		for i := 0; i < 40; i++ {
			ts := start.Add(time.Duration(i) * 7 * time.Second)
			body := fmt.Sprintf("Payment request failed. Invalid token. app.loyalty.level=gold order %08x-1111-2222-3333-444455556666", i)
			if i%5 == 0 {
				body = fmt.Sprintf("failed to charge card: could not charge the card: rpc error: code = Unknown desc = Payment request failed after %dms", 200+i)
			}
			svc := "payment"
			if i%5 == 0 {
				svc = "checkout"
			}
			hits = append(hits, map[string]any{"_source": map[string]any{"observedTimestamp": ts.Format(time.RFC3339Nano), "body": body,
				"severity": map[string]any{"text": "ERROR", "number": 17}, "traceId": fmt.Sprintf("%032x", 0xabc0+i%6), "spanId": "0000000000000003",
				"resource": map[string]any{"service.name": svc}}})
		}
	}
	writeJSON(w, map[string]any{"hits": map[string]any{"hits": hits}})
}

func (s *stack) flagd(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch r.URL.Path {
	case "/api/read":
		writeJSON(w, map[string]any{"flags": s.flags})
	case "/api/write":
		var body struct {
			Data struct {
				Flags map[string]map[string]any `json:"flags"`
			} `json:"data"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		prev, _ := s.flags["paymentFailure"]["defaultVariant"].(string)
		s.flags = body.Data.Flags
		if v, _ := s.flags["paymentFailure"]["defaultVariant"].(string); v != prev {
			s.history = append(s.history, flagState{Variant: v, Since: time.Now().UTC()})
		}
		writeJSON(w, map[string]any{})
	default:
		http.NotFound(w, r)
	}
}

func main() {
	faultAgo := flag.Duration("fault-ago", 6*time.Minute, "start with paymentFailure=50% this long ago (0 = healthy)")
	flag.Parse()
	s := newStack(*faultAgo)
	serve := func(addr string, h http.HandlerFunc) {
		go func() { log.Fatal(http.ListenAndServe(addr, h)) }()
	}
	serve(":19090", s.prom)
	serve(":19093", s.am)
	serve(":13200", s.tempo)
	serve(":19200", s.opensearch)
	serve(":14000", s.flagd)
	log.Printf("fakestack: prometheus :19090, alertmanager :19093, tempo :13200, opensearch :19200, flagd-ui :14000")
	select {}
}
