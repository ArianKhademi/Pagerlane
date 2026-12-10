package incident

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"sync"
	"text/template"
	"time"

	"github.com/ArianKhademi/Pagerlane/backend/internal/config"
	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
	"github.com/ArianKhademi/Pagerlane/backend/internal/store"
)

// Section reports how one part of the view loaded, so the UI can show a
// specific empty or error state instead of a blank panel.
type Section struct {
	OK    bool   `json:"ok"`
	Empty bool   `json:"empty"`
	Error string `json:"error,omitempty"`
	Hint  string `json:"hint,omitempty"`
}

// Metric compares a value in the anomaly window with its baseline. Nil
// pointers mean "no data", which the UI shows as such rather than as zero.
type Metric struct {
	Current  *float64 `json:"current"`
	Baseline *float64 `json:"baseline"`
}

// Endpoint is one affected operation (span name) of the service.
type Endpoint struct {
	Name               string   `json:"name"`
	ErrorRatio         *float64 `json:"error_ratio"`
	BaselineErrorRatio *float64 `json:"baseline_error_ratio"`
	P95Ms              *float64 `json:"p95_ms"`
	BaselineP95Ms      *float64 `json:"baseline_p95_ms"`
	RequestRate        *float64 `json:"request_rate"`
}

// View is everything the service incident screen shows.
type View struct {
	Incident    store.Incident        `json:"incident"`
	Window      Window                `json:"window"`
	ErrorRatio  Metric                `json:"error_ratio"`
	LatencyP95  Metric                `json:"latency_p95_ms"`
	RequestRate Metric                `json:"request_rate"`
	Series      map[string][]ds.Point `json:"series"`
	// Scope is the endpoint (span_name) the headline tiles and charts are
	// limited to, from the alert's labels; empty means the whole service.
	Scope string `json:"scope,omitempty"`
	// AlertSignal is the alert rule's own series, when its expression is a
	// simple threshold.
	AlertSignal *AlertSignal `json:"alert_signal,omitempty"`
	// Charts are the configured extra charts that apply to this alert.
	Charts      []ChartSeries          `json:"charts,omitempty"`
	Endpoints   []Endpoint             `json:"endpoints"`
	Affected    []AffectedService      `json:"affected_services"`
	Changes     []store.Change         `json:"changes"`
	Lead        Lead                   `json:"lead"`
	LogGroups   []LogGroup             `json:"log_groups"`
	Traces      []ds.TraceSummary      `json:"traces"`
	Exemplars   []ds.Exemplar          `json:"exemplars"`
	Sections    map[string]Section     `json:"sections"`
	Roles       []store.RoleAssignment `json:"roles"`
	Timeline    []store.TimelineEvent  `json:"timeline"`
	GeneratedAt time.Time              `json:"generated_at"`
	DurationMs  int64                  `json:"build_duration_ms"`
}

// ChartSeries is one configured chart with its data.
type ChartSeries struct {
	config.Chart
	Points []ds.Point `json:"points"`
	Error  string     `json:"error,omitempty"`
}

// Analyzer builds views from the configured data sources.
type Analyzer struct {
	Registry *ds.Registry
	Store    store.Store
	Service  *Service
	Queries  config.Queries
	Cfg      config.Analysis
	Charts   []config.Chart
	Now      func() time.Time

	exprs sync.Map // incident ID -> alert rule expression
}

func (a *Analyzer) rng(d time.Duration) time.Duration {
	if d < a.Cfg.MinRateRange {
		return a.Cfg.MinRateRange
	}
	return d
}

func (a *Analyzer) now() time.Time {
	if a.Now != nil {
		return a.Now().UTC()
	}
	return time.Now().UTC()
}

// Render fills a query template. rng is raised to at least one minute.
func Render(tmpl, service string, rng time.Duration) (string, error) {
	return RenderScoped(tmpl, service, "", rng)
}

// RenderScoped also fills {{.SpanMatch}}: `,span_name="<span>"` when span is
// set, empty otherwise.
func RenderScoped(tmpl, service, span string, rng time.Duration) (string, error) {
	t, err := template.New("q").Option("missingkey=error").Parse(tmpl)
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	secs := int(math.Max(60, math.Round(rng.Seconds())))
	match := ""
	if span != "" {
		match = `,span_name=` + strconv.Quote(span)
	}
	err = t.Execute(&b, map[string]string{"Service": service, "Range": fmt.Sprintf("%ds", secs), "SpanMatch": match})
	return b.String(), err
}

// MinLogSeverity is the lowest OpenTelemetry severity number shown as an
// error log: 13 = WARN. On the full OpenTelemetry Demo no service logs at
// ERROR (17); the payment failures are WARN and everything else is INFO, so
// an ERROR floor left the section empty for every fault.
const MinLogSeverity = 13

// finitePoints drops NaN and ±Inf points. Prometheus returns NaN for a
// ratio whose denominator is zero (a step with no requests); JSON cannot
// encode NaN, so one such point used to make the whole view an empty 200.
// Found on the full OpenTelemetry Demo.
func finitePoints(pts []ds.Point) []ds.Point {
	out := make([]ds.Point, 0, len(pts))
	for _, p := range pts {
		if !math.IsNaN(p.V) && !math.IsInf(p.V, 0) {
			out = append(out, p)
		}
	}
	return out
}

func ptr(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

func sectionFromErr(err error, empty bool, hint string) Section {
	if err != nil {
		return Section{OK: false, Error: err.Error(), Hint: hint}
	}
	return Section{OK: true, Empty: empty, Hint: hint}
}

// Build assembles the full view. Each section loads concurrently and fails
// on its own; a backend outage shows up as one panel's error state.
func (a *Analyzer) Build(ctx context.Context, id int64) (*View, error) {
	began := time.Now()
	in, err := a.Store.GetIncident(ctx, id)
	if err != nil {
		return nil, err
	}
	v := &View{Incident: in, Sections: map[string]Section{}, Series: map[string][]ds.Point{}}
	now := a.now()
	w := InitialWindow(in.AlertStartsAt, now, in.ResolvedAt, a.Cfg.LeadTime)
	m := a.Registry.Metrics()
	svc := in.ServiceName
	// Alerts per endpoint (span_name label) scope the headline series to it.
	span := in.Labels["span_name"]
	v.Scope = span

	// Earlier incidents on this service are left out of the baseline.
	var exclude []TimeRange
	if all, err := a.Store.ListIncidents(ctx, ""); err == nil {
		exclude = EarlierIncidents(all, in, now, 3*time.Minute)
	}

	// 1. Error-ratio series first: it decides the anomaly window everything
	// else uses.
	if m != nil && svc != "" {
		q, err := RenderScoped(a.Queries.ErrorRatio, svc, span, a.rng(2*w.Step))
		if err == nil {
			var series []ds.Series
			series, err = m.QueryRange(ctx, q, w.Start, w.End, w.Step)
			if err == nil && len(series) > 0 {
				v.Series["error_ratio"] = finitePoints(series[0].Points)
				w = DetectAnomaly(w, v.Series["error_ratio"], in.AlertStartsAt, a.Cfg.BaselineGap, a.Cfg.MinErrorRatio, a.Cfg.BaselineFactor, exclude...)
			}
		}
		v.Sections["metrics"] = sectionFromErr(err, len(v.Series["error_ratio"]) == 0,
			"No error-ratio data for this service. Check that span metrics reach Prometheus with the service_name label.")
	} else {
		v.Sections["metrics"] = Section{OK: false, Error: "no metrics source or the alert has no service_name label",
			Hint: "Add a service_name label to the alert rule so Pagerlane knows which service to show."}
	}
	// The alert rule's own signal is needed for the window when the error
	// ratio shows nothing (a queue, a restart, CPU), so it is read first.
	var sig *AlertSignal
	if m != nil {
		sig = a.alertSignal(ctx, m, in.ID, in.AlertFingerprint, in.Labels, w.Start, w.End, w.Step)
	}
	if w.AnomalySource != "metric" {
		if t, ok := SignalStart(sig, in.AlertStartsAt); ok && t.Before(in.AlertStartsAt.Add(-a.Cfg.MinRateRange)) {
			// The rule's condition held for a while before it fired
			// (its "for:"); the anomaly starts when it began to hold.
			w.AnomalyStart, w.AnomalySource = t, "signal"
		} else {
			// No clear start: the alert fired on a rate over
			// MinRateRange, so the evidence starts about that long before it.
			w.AnomalyStart = in.AlertStartsAt.Add(-a.Cfg.MinRateRange)
		}
	}
	if w.AnomalySource != "alert" && (in.ImpactStart == nil || !in.ImpactStart.Equal(w.AnomalyStart)) && a.Service != nil {
		_ = a.Service.SetImpactStart(ctx, in.ID, w.AnomalyStart)
		t := w.AnomalyStart
		v.Incident.ImpactStart = &t
	}
	v.Window = w
	v.AlertSignal = sig

	baseEnd := w.AnomalyStart.Add(-a.Cfg.BaselineGap / 2)
	baseRange := baseEnd.Sub(w.Start)
	if baseRange < time.Minute {
		baseRange = time.Minute
	}
	anomRange := w.AnomalyEnd.Sub(w.AnomalyStart)
	if anomRange < time.Minute {
		anomRange = time.Minute
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	set := func(f func()) { mu.Lock(); f(); mu.Unlock() }
	run := func(f func()) { wg.Add(1); go func() { defer wg.Done(); f() }() }

	if m != nil && svc != "" {
		run(func() {
			for _, name := range []string{"latency_p95", "request_rate"} {
				tmpl := a.Queries.LatencyP95
				if name == "request_rate" {
					tmpl = a.Queries.RequestRate
				}
				q, err := RenderScoped(tmpl, svc, span, a.rng(2*w.Step))
				if err != nil {
					continue
				}
				if s, err := m.QueryRange(ctx, q, w.Start, w.End, w.Step); err == nil && len(s) > 0 {
					set(func() { v.Series[name] = finitePoints(s[0].Points) })
				}
			}
			set(func() {
				v.ErrorRatio = compare(v.Series["error_ratio"], w, baseEnd, exclude)
				v.LatencyP95 = compare(v.Series["latency_p95"], w, baseEnd, exclude)
				v.RequestRate = compare(v.Series["request_rate"], w, baseEnd, exclude)
			})
		})
		run(func() {
			cs := a.charts(ctx, m, in.AlertName, svc, w)
			set(func() { v.Charts = cs })
		})
		run(func() {
			eps, err := a.endpoints(ctx, m, svc, w.AnomalyEnd, a.rng(anomRange), baseEnd, a.rng(baseRange))
			// The endpoint baselines are one range query over the whole
			// baseline window; if an earlier incident falls inside it they
			// would include that fault, so show "no data" instead.
			if overlaps(exclude, w.Start, baseEnd) {
				for i := range eps {
					eps[i].BaselineErrorRatio, eps[i].BaselineP95Ms = nil, nil
				}
			}
			set(func() {
				v.Endpoints = eps
				v.Sections["endpoints"] = sectionFromErr(err, len(eps) == 0, "No per-endpoint data in this window.")
			})
		})
		run(func() {
			q, err := Render(a.Queries.ExemplarSeries, svc, w.Step)
			var ex []ds.Exemplar
			if err == nil {
				ex, err = m.Exemplars(ctx, q, w.AnomalyStart, w.AnomalyEnd)
			}
			sort.Slice(ex, func(i, j int) bool { return ex[i].Value > ex[j].Value })
			if len(ex) > 20 {
				ex = ex[:20]
			}
			set(func() {
				v.Exemplars = ex
				v.Sections["exemplars"] = sectionFromErr(err, len(ex) == 0,
					"No exemplars in the anomaly window. Exemplars need the span metrics connector with exemplars enabled.")
			})
		})
	}

	if t := a.Registry.Traces(); t != nil && svc != "" {
		run(func() {
			sums, err := t.SearchTraces(ctx, ds.TraceQuery{ServiceName: svc, ErrorsOnly: true, Start: w.AnomalyStart, End: w.AnomalyEnd, Limit: 20})
			var full []*ds.Trace
			if err == nil {
				for i, s := range sums {
					if i >= a.Cfg.TraceSamples {
						break
					}
					if tr, terr := t.GetTrace(ctx, s.TraceID); terr == nil {
						full = append(full, tr)
					}
				}
			}
			aff := AffectedServices(svc, full)
			set(func() {
				v.Traces = sums
				v.Affected = aff
				v.Sections["traces"] = sectionFromErr(err, len(sums) == 0,
					"No failing traces for this service in the anomaly window. The fault may be latency rather than errors: check the latency chart.")
				v.Sections["affected_services"] = sectionFromErr(err, len(aff) == 0,
					"No other services appear in the sampled failing traces.")
			})
		})
	}

	if l := a.Registry.Logs(); l != nil {
		run(func() {
			names := []string{}
			if svc != "" {
				names = append(names, svc)
			}
			recs, err := l.SearchLogs(ctx, ds.LogQuery{ServiceNames: names, MinSeverity: MinLogSeverity, Start: w.AnomalyStart.Add(-2 * time.Minute), End: w.AnomalyEnd, Limit: a.Cfg.LogLimit})
			groups := GroupLogs(recs, 10)
			set(func() {
				v.LogGroups = groups
				v.Sections["logs"] = sectionFromErr(err, len(groups) == 0,
					"No WARN, ERROR or FATAL logs from this service in the anomaly window. Widen the window or check the affected services.")
			})
		})
	}

	run(func() {
		ch, err := a.Store.ListChanges(ctx, w.AnomalyStart.Add(-2*time.Hour), now)
		set(func() {
			v.Changes = ch
			v.Sections["changes"] = sectionFromErr(err, len(ch) == 0,
				"No flag flips or deploys in the two hours before the anomaly.")
		})
	})
	run(func() {
		roles, _ := a.Store.ListRoles(ctx, id)
		tl, _ := a.Store.ListTimeline(ctx, id)
		set(func() { v.Roles, v.Timeline = roles, tl })
	})
	wg.Wait()
	// After the traces: a change on a dependency they show counts.
	v.Lead = LeadChange(v.Changes, svc, v.Affected, w.AnomalyStart, a.Cfg.ChangeLeadWindow)
	v.GeneratedAt = now
	v.DurationMs = time.Since(began).Milliseconds()
	return v, nil
}

// charts runs the configured extra charts that apply to alertname.
func (a *Analyzer) charts(ctx context.Context, m ds.MetricsSource, alertname, svc string, w Window) []ChartSeries {
	var out []ChartSeries
	for _, c := range a.Charts {
		if len(c.Alerts) > 0 && !containsStr(c.Alerts, alertname) {
			continue
		}
		cs := ChartSeries{Chart: c}
		q, err := Render(c.Query, svc, a.rng(2*w.Step))
		if err == nil {
			var series []ds.Series
			if series, err = m.QueryRange(ctx, q, w.Start, w.End, w.Step); err == nil && len(series) > 0 {
				cs.Points = finitePoints(series[0].Points)
			}
		}
		if err != nil {
			cs.Error = err.Error()
		}
		cs.Query = q
		out = append(out, cs)
	}
	return out
}

func compare(pts []ds.Point, w Window, baseEnd time.Time, exclude []TimeRange) Metric {
	var m Metric
	if cur, ok := MeanBetween(pts, w.AnomalyStart, w.AnomalyEnd.Add(time.Nanosecond)); ok {
		m.Current = ptr(cur)
	} else {
		// The window can be shorter than one step right after an alert
		// fires; show the latest observation instead of nothing.
		for i := len(pts) - 1; i >= 0; i-- {
			if !pts[i].T.After(w.AnomalyEnd) {
				m.Current = ptr(pts[i].V)
				break
			}
		}
	}
	if b, ok := MeanBetween(pts, w.Start, baseEnd, exclude...); ok {
		m.Baseline = ptr(b)
	}
	return m
}

func (a *Analyzer) endpoints(ctx context.Context, m ds.MetricsSource, svc string, at time.Time, rng time.Duration, baseAt time.Time, baseRng time.Duration) ([]Endpoint, error) {
	byName := map[string]*Endpoint{}
	get := func(n string) *Endpoint {
		if byName[n] == nil {
			byName[n] = &Endpoint{Name: n}
		}
		return byName[n]
	}
	type qd struct {
		tmpl string
		at   time.Time
		rng  time.Duration
		set  func(*Endpoint, *float64)
	}
	qs := []qd{
		{a.Queries.EndpointErrorRatio, at, rng, func(e *Endpoint, v *float64) { e.ErrorRatio = v }},
		{a.Queries.EndpointErrorRatio, baseAt, baseRng, func(e *Endpoint, v *float64) { e.BaselineErrorRatio = v }},
		{a.Queries.EndpointLatencyP95, at, rng, func(e *Endpoint, v *float64) { e.P95Ms = v }},
		{a.Queries.EndpointLatencyP95, baseAt, baseRng, func(e *Endpoint, v *float64) { e.BaselineP95Ms = v }},
		{a.Queries.EndpointRequests, at, rng, func(e *Endpoint, v *float64) { e.RequestRate = v }},
	}
	var firstErr error
	for _, q := range qs {
		text, err := Render(q.tmpl, svc, q.rng)
		if err != nil {
			return nil, err
		}
		samples, err := m.Query(ctx, text, q.at)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for _, s := range samples {
			q.set(get(s.Labels["span_name"]), ptr(s.Value))
		}
	}
	out := make([]Endpoint, 0, len(byName))
	for _, e := range byName {
		out = append(out, *e)
	}
	val := func(p *float64) float64 {
		if p == nil {
			return -1
		}
		return *p
	}
	sort.Slice(out, func(i, j int) bool {
		if val(out[i].ErrorRatio) != val(out[j].ErrorRatio) {
			return val(out[i].ErrorRatio) > val(out[j].ErrorRatio)
		}
		return out[i].Name < out[j].Name
	})
	if len(out) == 0 {
		return nil, firstErr
	}
	return out, nil
}

// FocusResult holds traces and logs for a window the responder clicked on a
// chart.
type FocusResult struct {
	Start     time.Time          `json:"start"`
	End       time.Time          `json:"end"`
	Traces    []ds.TraceSummary  `json:"traces"`
	LogGroups []LogGroup         `json:"log_groups"`
	Exemplars []ds.Exemplar      `json:"exemplars"`
	Sections  map[string]Section `json:"sections"`
}

// Focus returns traces, logs and exemplars for one service in [start, end].
// It powers the one-click jump from a metric spike.
func (a *Analyzer) Focus(ctx context.Context, svc string, start, end time.Time) *FocusResult {
	r := &FocusResult{Start: start, End: end, Sections: map[string]Section{}}
	var wg sync.WaitGroup
	var mu sync.Mutex
	if t := a.Registry.Traces(); t != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := t.SearchTraces(ctx, ds.TraceQuery{ServiceName: svc, ErrorsOnly: true, Start: start, End: end, Limit: 20})
			mu.Lock()
			r.Traces = s
			r.Sections["traces"] = sectionFromErr(err, len(s) == 0, "No failing traces in this window.")
			mu.Unlock()
		}()
	}
	if l := a.Registry.Logs(); l != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			recs, err := l.SearchLogs(ctx, ds.LogQuery{ServiceNames: []string{svc}, MinSeverity: MinLogSeverity, Start: start, End: end, Limit: a.Cfg.LogLimit})
			g := GroupLogs(recs, 10)
			mu.Lock()
			r.LogGroups = g
			r.Sections["logs"] = sectionFromErr(err, len(g) == 0, "No WARN, ERROR or FATAL logs in this window.")
			mu.Unlock()
		}()
	}
	if m := a.Registry.Metrics(); m != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			q, err := Render(a.Queries.ExemplarSeries, svc, time.Minute)
			var ex []ds.Exemplar
			if err == nil {
				ex, err = m.Exemplars(ctx, q, start, end)
			}
			mu.Lock()
			r.Exemplars = ex
			r.Sections["exemplars"] = sectionFromErr(err, len(ex) == 0, "No exemplars in this window.")
			mu.Unlock()
		}()
	}
	wg.Wait()
	return r
}

func overlaps(rs []TimeRange, from, to time.Time) bool {
	for _, r := range rs {
		if r.From.Before(to) && r.To.After(from) {
			return true
		}
	}
	return false
}
