package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"go.opentelemetry.io/otel/trace"
)

func TestLogsUseConventionFields(t *testing.T) {
	var buf bytes.Buffer
	log := NewLogger(&buf, "pagerlane", slog.LevelDebug)
	tid, _ := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	sid, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
	ctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid}))
	log.ErrorContext(ctx, "flag write failed", "flag", "paymentFailure")
	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"trace_id": "4bf92f3577b34da6a3ce929d0e0e4736", "span_id": "00f067aa0ba902b7",
		"severity_text": "ERROR", "service.name": "pagerlane", "body": "flag write failed",
	}
	for k, v := range want {
		if rec[k] != v {
			t.Errorf("%s = %v, want %s", k, rec[k], v)
		}
	}
	if _, ok := rec["msg"]; ok {
		t.Error("slog's msg key leaked")
	}
}

func TestSeverityText(t *testing.T) {
	cases := map[slog.Level]string{slog.LevelDebug: "DEBUG", slog.LevelInfo: "INFO", slog.LevelWarn: "WARN", slog.LevelError: "ERROR", slog.LevelError + 4: "FATAL", slog.LevelDebug - 4: "TRACE"}
	for l, want := range cases {
		if got := SeverityText(l); got != want {
			t.Errorf("%v -> %s, want %s", l, got, want)
		}
	}
}
