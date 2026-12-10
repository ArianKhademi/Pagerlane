// Command synthload is a small synthetic workload for the "realstack"
// environment: real Prometheus, Alertmanager, Tempo, OpenSearch and an
// OpenTelemetry Collector, fed by three simulated services instead of the
// 20-container OpenTelemetry Demo.
//
// It sends OTLP traces and logs for frontend -> checkout -> payment, shaped
// like the demo's checkout path, and serves a flagd-ui compatible API
// (/api/read, /api/write). The paymentFailure flag sets the share of payment
// Charge calls that fail, exactly as in the demo; the other flags exist so
// the flag list looks like the demo's, but have no effect.
//
// With -metrics it also exports two OTLP metrics per server span,
// synthload.server.calls (counter: span.name, span.kind, status) and
// synthload.server.duration (histogram, ms), for pipelines that store what
// applications send but compute no span metrics of their own (Signalyard).
//
// The telemetry is synthetic. What realstack verifies is the pipeline
// (collector transforms, spanmetrics names, Prometheus OTLP translation,
// alert rules, Tempo and OpenSearch mappings) and Pagerlane's adapters and
// UI against those real backends. Latencies and error counts it produces are
// not measurements of any real system.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploggrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/metric"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// flags is the flagd-ui compatible flag store.
type flags struct {
	mu    sync.Mutex
	flags map[string]map[string]any
}

func newFlags() *flags {
	// Same variants as the demo's demo.flagd.json (its "90%" really is 0.95).
	pct := map[string]any{"off": 0, "10%": 0.1, "25%": 0.25, "50%": 0.5, "75%": 0.75, "90%": 0.95, "100%": 1}
	onoff := map[string]any{"off": false, "on": true}
	f := &flags{flags: map[string]map[string]any{
		"paymentFailure":        {"state": "ENABLED", "defaultVariant": "off", "description": "Fail payment service charge requests n%", "variants": pct},
		"cartFailure":           {"state": "ENABLED", "defaultVariant": "off", "description": "No effect in synthload", "variants": onoff},
		"productCatalogFailure": {"state": "ENABLED", "defaultVariant": "off", "description": "No effect in synthload", "variants": onoff},
		"adHighCpu":             {"state": "ENABLED", "defaultVariant": "off", "description": "No effect in synthload", "variants": onoff},
		"kafkaQueueProblems":    {"state": "ENABLED", "defaultVariant": "off", "description": "No effect in synthload", "variants": map[string]any{"off": 0, "on": 100}},
	}}
	return f
}

func (f *flags) failureRatio() float64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	pf := f.flags["paymentFailure"]
	v, _ := pf["defaultVariant"].(string)
	vars, _ := pf["variants"].(map[string]any)
	switch x := vars[v].(type) {
	case float64:
		return x
	case int:
		return float64(x)
	}
	return 0
}

func (f *flags) set(name, variant string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	fl, ok := f.flags[name]
	if !ok {
		return fmt.Errorf("unknown flag %q", name)
	}
	if _, ok := fl["variants"].(map[string]any)[variant]; !ok {
		return fmt.Errorf("flag %q has no variant %q", name, variant)
	}
	fl["defaultVariant"] = variant
	return nil
}

func (f *flags) handler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/api/read" && r.Method == http.MethodGet:
		f.mu.Lock()
		defer f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"flags": f.flags})
	case r.URL.Path == "/api/write" && r.Method == http.MethodPost:
		var body struct {
			Data struct {
				Flags map[string]map[string]any `json:"flags"`
			} `json:"data"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Data.Flags == nil {
			http.Error(w, `{"error":"expected {"data":{"flags":{...}}}"}`, http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		for name, nf := range body.Data.Flags {
			if v, ok := nf["defaultVariant"].(string); ok {
				if cur, ok := f.flags[name]; ok {
					if _, ok := cur["variants"].(map[string]any)[v]; ok {
						if cur["defaultVariant"] != v {
							log.Printf("flag %s: %v -> %s", name, cur["defaultVariant"], v)
						}
						cur["defaultVariant"] = v
					}
				}
			}
		}
		f.mu.Unlock()
		_, _ = w.Write([]byte("{}"))
	default:
		http.NotFound(w, r)
	}
}

type service struct {
	name   string
	tp     *sdktrace.TracerProvider
	lp     *sdklog.LoggerProvider
	mp     *sdkmetric.MeterProvider // nil without -metrics
	tracer trace.Tracer
	logger otellog.Logger
	calls  metric.Int64Counter
	dur    metric.Float64Histogram
}

// serverDone records the -metrics instruments for a server span that
// started at began; failed marks an error status.
func (s *service) serverDone(ctx context.Context, span string, began time.Time, failed bool) {
	if s.mp == nil {
		return
	}
	status := "ok"
	if failed {
		status = "error"
	}
	attrs := metric.WithAttributes(attribute.String("span.name", span), attribute.String("span.kind", "server"), attribute.String("status", status))
	s.calls.Add(ctx, 1, attrs)
	s.dur.Record(ctx, float64(time.Since(began).Microseconds())/1000, attrs)
}

func newService(ctx context.Context, name, endpoint, env string, withMetrics bool) (*service, error) {
	res, err := resource.New(ctx, resource.WithAttributes(
		attribute.String("service.name", name),
		attribute.String("service.version", "synthload-1"),
		attribute.String("service.namespace", "synthload"),
		attribute.String("deployment.environment.name", env),
	))
	if err != nil {
		return nil, err
	}
	te, err := otlptracegrpc.New(ctx, otlptracegrpc.WithEndpoint(endpoint), otlptracegrpc.WithInsecure())
	if err != nil {
		return nil, err
	}
	le, err := otlploggrpc.New(ctx, otlploggrpc.WithEndpoint(endpoint), otlploggrpc.WithInsecure())
	if err != nil {
		return nil, err
	}
	tp := sdktrace.NewTracerProvider(sdktrace.WithResource(res), sdktrace.WithBatcher(te, sdktrace.WithBatchTimeout(2*time.Second)))
	lp := sdklog.NewLoggerProvider(sdklog.WithResource(res), sdklog.WithProcessor(sdklog.NewBatchProcessor(le, sdklog.WithExportInterval(2*time.Second))))
	svc := &service{name: name, tp: tp, lp: lp, tracer: tp.Tracer("synthload"), logger: lp.Logger("synthload")}
	if withMetrics {
		me, err := otlpmetricgrpc.New(ctx, otlpmetricgrpc.WithEndpoint(endpoint), otlpmetricgrpc.WithInsecure())
		if err != nil {
			return nil, err
		}
		// Cumulative temporality (the SDK default), which Prometheus remote
		// write needs.
		svc.mp = sdkmetric.NewMeterProvider(sdkmetric.WithResource(res),
			sdkmetric.WithReader(sdkmetric.NewPeriodicReader(me, sdkmetric.WithInterval(10*time.Second))))
		m := svc.mp.Meter("synthload")
		if svc.calls, err = m.Int64Counter("synthload.server.calls", metric.WithDescription("Server spans by name and status")); err != nil {
			return nil, err
		}
		if svc.dur, err = m.Float64Histogram("synthload.server.duration", metric.WithUnit("ms"),
			metric.WithExplicitBucketBoundaries(5, 10, 25, 50, 100, 250, 500, 1000, 2500)); err != nil {
			return nil, err
		}
	}
	return svc, nil
}

func (s *service) log(ctx context.Context, sev otellog.Severity, sevText, body string) {
	var r otellog.Record
	now := time.Now()
	r.SetTimestamp(now)
	r.SetObservedTimestamp(now)
	r.SetSeverity(sev)
	r.SetSeverityText(sevText)
	r.SetBody(attribute.StringValue(body))
	s.logger.Emit(ctx, r)
}

// sleep simulates work; returns the duration so the caller can pace itself.
func work(base, jitter time.Duration) {
	time.Sleep(base + time.Duration(rand.Int64N(int64(jitter))))
}

type app struct {
	frontend, checkout, payment *service
	flags                       *flags
}

// order runs one simulated checkout request.
func (a *app) order(ctx context.Context) {
	began := time.Now()
	ctx, fe := a.frontend.tracer.Start(ctx, "POST /api/checkout", trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(attribute.String("http.request.method", "POST"), attribute.String("http.route", "/api/checkout")))
	defer fe.End()
	var err error
	defer func() { a.frontend.serverDone(ctx, "POST /api/checkout", began, err != nil) }()
	work(2*time.Millisecond, 3*time.Millisecond)

	cctx, feClient := a.frontend.tracer.Start(ctx, "oteldemo.CheckoutService/PlaceOrder", trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("rpc.system", "grpc"), attribute.String("rpc.service", "oteldemo.CheckoutService")))
	err = a.placeOrder(cctx)
	if err != nil {
		feClient.SetStatus(codes.Error, err.Error())
	}
	feClient.End()

	if err != nil {
		fe.SetStatus(codes.Error, "checkout failed")
		fe.SetAttributes(attribute.Int("http.response.status_code", 500))
		a.frontend.log(ctx, otellog.SeverityError, "ERROR", "Error: 13 INTERNAL: failed to charge card: could not charge the card: rpc error: code = Unknown desc = Payment request failed. Invalid token.")
		return
	}
	fe.SetAttributes(attribute.Int("http.response.status_code", 200))
}

func (a *app) placeOrder(ctx context.Context) (err error) {
	began := time.Now()
	ctx, co := a.checkout.tracer.Start(ctx, "oteldemo.CheckoutService/PlaceOrder", trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(attribute.String("rpc.system", "grpc"), attribute.String("rpc.service", "oteldemo.CheckoutService")))
	defer co.End()
	defer func() { a.checkout.serverDone(ctx, "oteldemo.CheckoutService/PlaceOrder", began, err != nil) }()
	work(5*time.Millisecond, 10*time.Millisecond)

	pctx, coClient := a.checkout.tracer.Start(ctx, "oteldemo.PaymentService/Charge", trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("rpc.system", "grpc"), attribute.String("rpc.service", "oteldemo.PaymentService")))
	err = a.charge(pctx)
	if err != nil {
		coClient.SetStatus(codes.Error, err.Error())
	}
	coClient.End()
	if err != nil {
		co.SetStatus(codes.Error, "failed to charge card")
		a.checkout.log(ctx, otellog.SeverityError, "ERROR", fmt.Sprintf("failed to charge card: could not charge the card: %v", err))
		return err
	}
	a.checkout.log(ctx, otellog.SeverityInfo, "INFO", fmt.Sprintf("order placed: app.order.id=%d", rand.IntN(1_000_000)))
	return nil
}

func (a *app) charge(ctx context.Context) (err error) {
	began := time.Now()
	ctx, p := a.payment.tracer.Start(ctx, "oteldemo.PaymentService/Charge", trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(attribute.String("rpc.system", "grpc"), attribute.String("rpc.service", "oteldemo.PaymentService")))
	defer p.End()
	defer func() { a.payment.serverDone(ctx, "oteldemo.PaymentService/Charge", began, err != nil) }()
	work(10*time.Millisecond, 30*time.Millisecond)
	if rand.Float64() < a.flags.failureRatio() {
		err = fmt.Errorf("Payment request failed. Invalid token. demo.user_context.loyalty_level=gold")
		p.RecordError(err)
		p.SetStatus(codes.Error, err.Error())
		a.payment.log(ctx, otellog.SeverityError, "ERROR", err.Error())
		return err
	}
	amount := 10 + rand.IntN(500)
	p.SetAttributes(attribute.Int("app.payment.amount", amount))
	a.payment.log(ctx, otellog.SeverityInfo, "INFO", "Transaction complete.")
	return nil
}

func main() {
	endpoint := flag.String("otlp", envOr("OTLP_ENDPOINT", "localhost:4317"), "collector OTLP gRPC endpoint (host:port)")
	listen := flag.String("listen", envOr("FLAGS_LISTEN", ":14001"), "address for the flagd-ui compatible API")
	rps := flag.Float64("rps", 4, "checkout requests per second")
	env := flag.String("env", "realstack", "deployment.environment.name for every service")
	injectAfter := flag.Duration("inject-after", 0, "set paymentFailure to -inject-variant after this long (0 = never)")
	injectVariant := flag.String("inject-variant", "50%", "variant used by -inject-after")
	withMetrics := flag.Bool("metrics", false, "also export synthload.server.calls and synthload.server.duration over OTLP")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	a := &app{flags: newFlags()}
	var err error
	for _, p := range []struct {
		dst  **service
		name string
	}{{&a.frontend, "frontend"}, {&a.checkout, "checkout"}, {&a.payment, "payment"}} {
		if *p.dst, err = newService(ctx, p.name, *endpoint, *env, *withMetrics); err != nil {
			log.Fatalf("synthload: %v", err)
		}
	}

	go func() {
		log.Printf("synthload: flagd-ui API on %s", *listen)
		log.Fatal(http.ListenAndServe(*listen, http.HandlerFunc(a.flags.handler)))
	}()
	if *injectAfter > 0 {
		time.AfterFunc(*injectAfter, func() {
			if err := a.flags.set("paymentFailure", *injectVariant); err != nil {
				log.Printf("synthload: inject: %v", err)
				return
			}
			log.Printf("synthload: injected paymentFailure=%s", *injectVariant)
		})
	}

	interval := time.Duration(float64(time.Second) / *rps)
	tick := time.NewTicker(interval)
	defer tick.Stop()
	log.Printf("synthload: %s req/s to %s, env %s", strconv.FormatFloat(*rps, 'f', -1, 64), *endpoint, *env)
	for {
		select {
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			for _, s := range []*service{a.frontend, a.checkout, a.payment} {
				_ = s.tp.Shutdown(shutdown)
				_ = s.lp.Shutdown(shutdown)
				if s.mp != nil {
					_ = s.mp.Shutdown(shutdown)
				}
			}
			return
		case <-tick.C:
			go a.order(context.Background())
		}
	}
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}
