package datasource

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

// OTLP JSON as returned by Tempo's trace-by-id endpoints. Tempo has returned
// both {"batches": [...]} and {"trace": {"resourceSpans": [...]}} across
// versions, and ids as either hex or base64; ParseOTLPTrace accepts all of them.

type otlpAnyValue struct {
	StringValue *string  `json:"stringValue"`
	IntValue    any      `json:"intValue"`
	BoolValue   *bool    `json:"boolValue"`
	DoubleValue *float64 `json:"doubleValue"`
}

func (v otlpAnyValue) String() string {
	switch {
	case v.StringValue != nil:
		return *v.StringValue
	case v.IntValue != nil:
		return fmt.Sprint(v.IntValue)
	case v.BoolValue != nil:
		return strconv.FormatBool(*v.BoolValue)
	case v.DoubleValue != nil:
		return strconv.FormatFloat(*v.DoubleValue, 'f', -1, 64)
	}
	return ""
}

type otlpKV struct {
	Key   string       `json:"key"`
	Value otlpAnyValue `json:"value"`
}

type otlpSpan struct {
	TraceID           string   `json:"traceId"`
	SpanID            string   `json:"spanId"`
	ParentSpanID      string   `json:"parentSpanId"`
	Name              string   `json:"name"`
	Kind              any      `json:"kind"`
	StartTimeUnixNano string   `json:"startTimeUnixNano"`
	EndTimeUnixNano   string   `json:"endTimeUnixNano"`
	Attributes        []otlpKV `json:"attributes"`
	Status            struct {
		Code    any    `json:"code"`
		Message string `json:"message"`
	} `json:"status"`
}

type otlpResourceSpans struct {
	Resource struct {
		Attributes []otlpKV `json:"attributes"`
	} `json:"resource"`
	ScopeSpans []struct {
		Spans []otlpSpan `json:"spans"`
	} `json:"scopeSpans"`
	InstrumentationLibrarySpans []struct {
		Spans []otlpSpan `json:"spans"`
	} `json:"instrumentationLibrarySpans"`
}

type otlpTraceDoc struct {
	Batches       []otlpResourceSpans `json:"batches"`
	ResourceSpans []otlpResourceSpans `json:"resourceSpans"`
	Trace         *struct {
		ResourceSpans []otlpResourceSpans `json:"resourceSpans"`
	} `json:"trace"`
}

// NormalizeID turns a hex or base64 encoded id into lower-case hex.
func NormalizeID(s string) string {
	if s == "" {
		return ""
	}
	if _, err := hex.DecodeString(s); err == nil && (len(s) == 32 || len(s) == 16) {
		return s
	}
	if b, err := base64.StdEncoding.DecodeString(s); err == nil {
		return hex.EncodeToString(b)
	}
	return s
}

var spanKinds = map[string]string{
	"0": "UNSPECIFIED", "1": "INTERNAL", "2": "SERVER", "3": "CLIENT", "4": "PRODUCER", "5": "CONSUMER",
	"SPAN_KIND_UNSPECIFIED": "UNSPECIFIED", "SPAN_KIND_INTERNAL": "INTERNAL", "SPAN_KIND_SERVER": "SERVER",
	"SPAN_KIND_CLIENT": "CLIENT", "SPAN_KIND_PRODUCER": "PRODUCER", "SPAN_KIND_CONSUMER": "CONSUMER",
}

func parseNanos(s string) time.Time {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(0, n).UTC()
}

// ParseOTLPTrace decodes an OTLP JSON trace document.
func ParseOTLPTrace(traceID string, data []byte) (*Trace, error) {
	var doc otlpTraceDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	rss := doc.Batches
	if len(rss) == 0 {
		rss = doc.ResourceSpans
	}
	if len(rss) == 0 && doc.Trace != nil {
		rss = doc.Trace.ResourceSpans
	}
	t := &Trace{TraceID: NormalizeID(traceID)}
	for _, rs := range rss {
		svc := ""
		for _, kv := range rs.Resource.Attributes {
			if kv.Key == "service.name" {
				svc = kv.Value.String()
			}
		}
		groups := rs.ScopeSpans
		groups = append(groups, rs.InstrumentationLibrarySpans...)
		for _, g := range groups {
			for _, s := range g.Spans {
				start := parseNanos(s.StartTimeUnixNano)
				end := parseNanos(s.EndTimeUnixNano)
				attrs := map[string]string{}
				for _, kv := range s.Attributes {
					attrs[kv.Key] = kv.Value.String()
				}
				code := fmt.Sprint(s.Status.Code)
				t.Spans = append(t.Spans, Span{
					TraceID:      NormalizeID(s.TraceID),
					SpanID:       NormalizeID(s.SpanID),
					ParentSpanID: NormalizeID(s.ParentSpanID),
					ServiceName:  svc,
					Name:         s.Name,
					Kind:         spanKinds[fmt.Sprint(s.Kind)],
					Start:        start,
					DurationMs:   float64(end.Sub(start).Microseconds()) / 1000,
					IsError:      code == "2" || code == "STATUS_CODE_ERROR",
					StatusMsg:    s.Status.Message,
					Attributes:   attrs,
				})
			}
		}
	}
	if t.TraceID == "" && len(t.Spans) > 0 {
		t.TraceID = t.Spans[0].TraceID
	}
	return t, nil
}
