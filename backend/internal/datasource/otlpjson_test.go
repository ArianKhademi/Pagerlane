package datasource_test

import (
	"testing"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
)

var testTime = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

func TestNormalizeID(t *testing.T) {
	cases := map[string]string{
		"4bf92f3577b34da6a3ce929d0e0e4736": "4bf92f3577b34da6a3ce929d0e0e4736",
		"S/kvNXezTaajzpKdDg5HNg==":         "4bf92f3577b34da6a3ce929d0e0e4736",
		"":                                 "",
	}
	for in, want := range cases {
		if got := ds.NormalizeID(in); got != want {
			t.Errorf("NormalizeID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseOTLPTraceVariants(t *testing.T) {
	batches := `{"batches":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"checkout"}}]},
	 "scopeSpans":[{"spans":[{"traceId":"S/kvNXezTaajzpKdDg5HNg==","spanId":"APBnqgupArc=","name":"PlaceOrder","kind":"SPAN_KIND_SERVER",
	 "startTimeUnixNano":"1000000000","endTimeUnixNano":"1250000000","status":{"code":"STATUS_CODE_ERROR","message":"boom"},
	 "attributes":[{"key":"rpc.method","value":{"stringValue":"PlaceOrder"}},{"key":"n","value":{"intValue":"3"}}]}]}]}]}`
	tr, err := ds.ParseOTLPTrace("4bf92f3577b34da6a3ce929d0e0e4736", []byte(batches))
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Spans) != 1 {
		t.Fatalf("spans = %d", len(tr.Spans))
	}
	s := tr.Spans[0]
	if s.ServiceName != "checkout" || s.Kind != "SERVER" || !s.IsError || s.DurationMs != 250 {
		t.Errorf("span = %+v", s)
	}
	if s.SpanID != "00f067aa0ba902b7" || s.Attributes["n"] != "3" {
		t.Errorf("ids/attrs = %s %v", s.SpanID, s.Attributes)
	}

	v2 := `{"trace":{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"payment"}}]},
	 "scopeSpans":[{"spans":[{"traceId":"4bf92f3577b34da6a3ce929d0e0e4736","spanId":"00f067aa0ba902b7","parentSpanId":"00f067aa0ba902b8",
	 "name":"charge","kind":2,"startTimeUnixNano":"0","endTimeUnixNano":"1000000","status":{"code":0}}]}]}]}}`
	tr, err = ds.ParseOTLPTrace("4bf92f3577b34da6a3ce929d0e0e4736", []byte(v2))
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Spans) != 1 || tr.Spans[0].ServiceName != "payment" || tr.Spans[0].Kind != "SERVER" || tr.Spans[0].IsError {
		t.Errorf("v2 span = %+v", tr.Spans)
	}
}
