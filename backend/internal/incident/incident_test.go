package incident

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/ArianKhademi/Pagerlane/backend/internal/config"
	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
	"github.com/ArianKhademi/Pagerlane/backend/internal/live"
	"github.com/ArianKhademi/Pagerlane/backend/internal/store"
)

var t0 = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

func newSvc() (*Service, *store.Memory) {
	st := store.NewMemory()
	return &Service{Store: st, Hub: live.NewHub(), Now: func() time.Time { return t0 }}, st
}

var alert = ds.Alert{Fingerprint: "f1", Name: "ServiceHighErrorRate", ServiceName: "payment", StartsAt: t0.Add(-5 * time.Minute),
	Labels: map[string]string{"alertname": "ServiceHighErrorRate", "service_name": "payment"}}

func TestOpenFromAlertIsIdempotentAndMakesOpenerCommander(t *testing.T) {
	s, st := newSvc()
	ctx := context.Background()
	in, created, err := s.OpenFromAlert(ctx, alert, "dana")
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	again, created, _ := s.OpenFromAlert(ctx, alert, "lee")
	if created || again.ID != in.ID {
		t.Fatal("second open created a new incident")
	}
	roles, _ := st.ListRoles(ctx, in.ID)
	if len(roles) != 1 || roles[0].Role != store.RoleCommander || roles[0].Holder != "dana" {
		t.Fatalf("roles = %+v", roles)
	}
	if in.Phase != store.PhaseDetect || in.Title != "ServiceHighErrorRate on payment" {
		t.Errorf("incident = %+v", in)
	}
}

func TestHandoffRequiresNote(t *testing.T) {
	s, st := newSvc()
	ctx := context.Background()
	in, _, _ := s.OpenFromAlert(ctx, alert, "dana")
	if err := s.Handoff(ctx, in.ID, store.RoleCommander, "lee", "", "dana"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no note: err = %v", err)
	}
	if err := s.Handoff(ctx, in.ID, store.RoleCommander, "lee", "ok", "dana"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("short note: err = %v", err)
	}
	note := "Payment errors since 11:55; flag rollback pending; watch error ratio"
	if err := s.Handoff(ctx, in.ID, store.RoleCommander, "lee", note, "dana"); err != nil {
		t.Fatal(err)
	}
	roles, _ := st.ListRoles(ctx, in.ID)
	if roles[0].Holder != "lee" {
		t.Fatalf("roles = %+v", roles)
	}
	tl, _ := st.ListTimeline(ctx, in.ID)
	last := tl[len(tl)-1]
	if last.Kind != store.KindRole || last.Data["handoff_note"] != note || last.Data["from"] != "dana" {
		t.Errorf("timeline = %+v", last)
	}
	if err := s.Handoff(ctx, in.ID, store.RoleCommander, "lee", note, "lee"); !errors.Is(err, ErrInvalid) {
		t.Errorf("handoff to current holder: err = %v", err)
	}
}

func TestAssignRoleRefusesToOverwriteHolder(t *testing.T) {
	s, _ := newSvc()
	ctx := context.Background()
	in, _, _ := s.OpenFromAlert(ctx, alert, "dana")
	if err := s.AssignRole(ctx, in.ID, store.RoleCommander, "lee", "lee"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
	if err := s.AssignRole(ctx, in.ID, store.RoleCommunications, "sam", "dana"); err != nil {
		t.Fatal(err)
	}
	if err := s.AssignRole(ctx, in.ID, "scribe", "sam", "dana"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown role: err = %v", err)
	}
}

func TestPhasesOnlyMoveForward(t *testing.T) {
	s, _ := newSvc()
	ctx := context.Background()
	in, _, _ := s.OpenFromAlert(ctx, alert, "dana")
	in, _ = s.SubmitRootCause(ctx, in.ID, "paymentFailure flag at 50%", "dana")
	if in.Phase != store.PhaseDiagnose || in.DiagnosedAt == nil {
		t.Fatalf("after root cause: %+v", in)
	}
	in, _ = s.AdvancePhase(ctx, in.ID, store.PhaseDetect, "dana")
	if in.Phase != store.PhaseDiagnose {
		t.Fatal("phase moved backwards")
	}
	in, _ = s.AdvancePhase(ctx, in.ID, store.PhaseReview, "dana")
	if in.Phase != store.PhaseReview || in.Status != store.StatusResolved || in.ResolvedAt == nil {
		t.Fatalf("after review: %+v", in)
	}
	if _, err := s.SubmitRootCause(ctx, in.ID, "  ", "dana"); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty root cause: err = %v", err)
	}
}

func series(vals ...float64) []ds.Point {
	pts := make([]ds.Point, len(vals))
	for i, v := range vals {
		pts[i] = ds.Point{T: t0.Add(time.Duration(i) * time.Minute), V: v}
	}
	return pts
}

func TestDetectAnomalyFindsStartBeforeAlert(t *testing.T) {
	// Baseline ~0.002, errors jump at minute 20, alert fires at minute 23.
	vals := make([]float64, 30)
	for i := range vals {
		vals[i] = 0.002
		if i >= 20 {
			vals[i] = 0.4
		}
	}
	pts := series(vals...)
	alertAt := t0.Add(23 * time.Minute)
	w := Window{Start: t0, End: t0.Add(29 * time.Minute), AnomalyStart: alertAt, AnomalyEnd: t0.Add(29 * time.Minute), AnomalySource: "alert"}
	got := DetectAnomaly(w, pts, alertAt, 10*time.Minute, 0.01, 2)
	if got.AnomalySource != "metric" || !got.AnomalyStart.Equal(t0.Add(20*time.Minute)) || !got.AnomalyEnd.Equal(w.End) {
		t.Fatalf("window = %+v", got)
	}
	if got.Baseline != 0.002 || got.Threshold != 0.01 {
		t.Errorf("baseline=%v threshold=%v", got.Baseline, got.Threshold)
	}
}

func TestDetectAnomalyEndsWhenRecovered(t *testing.T) {
	vals := []float64{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0.5, 0.5, 0.5, 0, 0, 0}
	pts := series(vals...)
	alertAt := t0.Add(13 * time.Minute)
	w := Window{Start: t0, End: t0.Add(17 * time.Minute)}
	got := DetectAnomaly(w, pts, alertAt, 5*time.Minute, 0.01, 2)
	if !got.AnomalyStart.Equal(t0.Add(12*time.Minute)) || !got.AnomalyEnd.Equal(t0.Add(15*time.Minute)) {
		t.Fatalf("window = %+v", got)
	}
}

func TestDetectAnomalyKeepsAlertStartWhenNoSignal(t *testing.T) {
	pts := series(0, 0, 0, 0, 0)
	alertAt := t0.Add(3 * time.Minute)
	w := Window{Start: t0, End: t0.Add(4 * time.Minute), AnomalyStart: alertAt, AnomalySource: "alert"}
	got := DetectAnomaly(w, pts, alertAt, time.Minute, 0.01, 2)
	if got.AnomalySource != "alert" || !got.AnomalyStart.Equal(alertAt) {
		t.Fatalf("window = %+v", got)
	}
}

func TestInitialWindowDefaults(t *testing.T) {
	w := InitialWindow(t0, t0.Add(20*time.Minute), nil, 30*time.Minute)
	if !w.Start.Equal(t0.Add(-30*time.Minute)) || !w.End.Equal(t0.Add(20*time.Minute)) || w.Step != 25*time.Second {
		t.Fatalf("window = %+v", w)
	}
	long := InitialWindow(t0, t0.Add(10*time.Hour), nil, 30*time.Minute)
	if long.End.Sub(long.Start) != 6*time.Hour {
		t.Errorf("window not capped: %v", long.End.Sub(long.Start))
	}
}

func TestAffectedServicesClassifiesCallersAndDependencies(t *testing.T) {
	tr := &ds.Trace{TraceID: "t1", Spans: []ds.Span{
		{SpanID: "1", ServiceName: "frontend", IsError: true},
		{SpanID: "2", ParentSpanID: "1", ServiceName: "checkout", IsError: true},
		{SpanID: "3", ParentSpanID: "2", ServiceName: "payment", IsError: true},
		{SpanID: "4", ParentSpanID: "3", ServiceName: "flagd"},
		{SpanID: "5", ParentSpanID: "2", ServiceName: "currency"},
	}}
	got := AffectedServices("payment", []*ds.Trace{tr, tr})
	want := map[string]string{"frontend": "caller", "checkout": "caller", "flagd": "dependency"}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for _, a := range got {
		if want[a.ServiceName] != a.Relation {
			t.Errorf("%s: relation %s, want %s", a.ServiceName, a.Relation, want[a.ServiceName])
		}
		if a.Traces != 1 {
			t.Errorf("%s counted in %d traces, want 1 (same trace twice)", a.ServiceName, a.Traces)
		}
	}
	if got[0].ErrorSpans == 0 {
		t.Error("services with errors should sort first")
	}
}

func TestPatternGroupsVariableParts(t *testing.T) {
	a := Pattern(`Payment request failed. Invalid token. app.loyalty.level=gold order 4b7e1c62-8a0f-4a5f-9c55-b2a0f1a2b3c4 took 812ms from 10.0.0.12:5050`)
	b := Pattern(`Payment request failed. Invalid token. app.loyalty.level=gold order 11111111-2222-3333-4444-555555555555 took 90ms from 10.0.0.9:5050`)
	if a != b {
		t.Fatalf("patterns differ:\n%s\n%s", a, b)
	}
	recs := []ds.LogRecord{
		{ServiceName: "payment", Body: "charge failed for user 1", TraceID: "t1", Timestamp: t0},
		{ServiceName: "payment", Body: "charge failed for user 2", TraceID: "t2", Timestamp: t0.Add(time.Second)},
		{ServiceName: "payment", Body: "connection reset", Timestamp: t0},
	}
	g := GroupLogs(recs, 10)
	if len(g) != 2 || g[0].Count != 2 || len(g[0].TraceIDs) != 2 || g[0].Sample.Body != "charge failed for user 2" {
		t.Fatalf("groups = %+v", g)
	}
}

func TestRenderQuery(t *testing.T) {
	q, err := Render(`rate(x{service_name="{{.Service}}"}[{{.Range}}])`, "cart", 90*time.Second)
	if err != nil || q != `rate(x{service_name="cart"}[90s])` {
		t.Fatalf("q=%s err=%v", q, err)
	}
	q, _ = Render(`[{{.Range}}]`, "x", 5*time.Second)
	if q != "[60s]" {
		t.Errorf("min range not applied: %s", q)
	}
}

func TestBaselineSkipsEarlierIncidents(t *testing.T) {
	t0 := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	alertAt := t0.Add(40 * time.Minute)
	// 0-30 min: an earlier fault (40% errors) from 5 to 25 min; then healthy
	// (1%) until a new fault at 35 min.
	var pts []ds.Point
	for m := 0; m <= 45; m++ {
		v := 0.01
		if (m >= 5 && m <= 25) || m >= 35 {
			v = 0.4
		}
		pts = append(pts, ds.Point{T: t0.Add(time.Duration(m) * time.Minute), V: v})
	}
	w := Window{Start: t0, End: t0.Add(45 * time.Minute), Step: time.Minute}
	if got := DetectAnomaly(w, pts, alertAt, 5*time.Minute, 0.01, 2); got.AnomalySource == "metric" {
		t.Fatalf("without exclusion the polluted baseline (%.2f) should hide the new fault", got.Baseline)
	}
	prev := store.Incident{ID: 1, ServiceName: "payment", AlertStartsAt: t0.Add(8 * time.Minute), MitigatedAt: ptrTime(t0.Add(24 * time.Minute))}
	self := store.Incident{ID: 2, ServiceName: "payment", AlertStartsAt: alertAt}
	other := store.Incident{ID: 3, ServiceName: "cart", AlertStartsAt: t0.Add(time.Minute)}
	ex := EarlierIncidents([]store.Incident{prev, self, other}, self, t0.Add(45*time.Minute), 3*time.Minute)
	if len(ex) != 1 {
		t.Fatalf("exclusions = %+v", ex)
	}
	got := DetectAnomaly(w, pts, alertAt, 5*time.Minute, 0.01, 2, ex...)
	if got.AnomalySource != "metric" || got.Baseline != 0.01 || !got.AnomalyStart.Equal(t0.Add(35*time.Minute)) {
		t.Fatalf("got source %s baseline %.2f start %s", got.AnomalySource, got.Baseline, got.AnomalyStart)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

// A step with no requests is NaN in Prometheus; the view must still encode.
func TestFinitePointsKeepsViewEncodable(t *testing.T) {
	pts := []ds.Point{{T: t0, V: 0.5}, {T: t0.Add(15 * time.Second), V: math.NaN()}, {T: t0.Add(30 * time.Second), V: math.Inf(1)}, {T: t0.Add(45 * time.Second), V: 0.25}}
	got := finitePoints(pts)
	if len(got) != 2 || got[0].V != 0.5 || got[1].V != 0.25 {
		t.Fatalf("got %+v", got)
	}
	if _, err := json.Marshal(View{Series: map[string][]ds.Point{"error_ratio": got}}); err != nil {
		t.Fatalf("marshal: %v", err)
	}
}

func TestRenderScopedAddsSpanMatcher(t *testing.T) {
	tmpl := `x{service_name="{{.Service}}"{{.SpanMatch}}}`
	q, err := RenderScoped(tmpl, "cart", "POST /oteldemo.CartService/EmptyCart", time.Minute)
	if err != nil || q != `x{service_name="cart",span_name="POST /oteldemo.CartService/EmptyCart"}` {
		t.Fatalf("q=%s err=%v", q, err)
	}
	if q, _ := Render(tmpl, "cart", time.Minute); q != `x{service_name="cart"}` {
		t.Errorf("unscoped: %s", q)
	}
}

type rangeOnly struct {
	ds.MetricsSource
	got []string
}

func (r *rangeOnly) QueryRange(_ context.Context, q string, start, _ time.Time, _ time.Duration) ([]ds.Series, error) {
	r.got = append(r.got, q)
	return []ds.Series{{Points: []ds.Point{{T: start, V: 3}, {T: start.Add(time.Minute), V: math.NaN()}}}}, nil
}

func TestChartsApplyByAlertAndRenderService(t *testing.T) {
	a := &Analyzer{Cfg: config.Analysis{MinRateRange: 2 * time.Minute}, Charts: []config.Chart{
		{Title: "Lag", Query: `max(redis_stream_group_lag{stream="jobs"})`, Alerts: []string{"RigforgeQueueBacklog"}},
		{Title: "Rate", Query: `sum(rate(x{service_name="{{.Service}}"}[{{.Range}}]))`},
	}}
	m := &rangeOnly{}
	w := Window{Start: anomaly.Add(-time.Hour), End: anomaly, Step: time.Minute}
	cs := a.charts(context.Background(), m, "RigforgeDeadLetters", "rigforge-worker", w)
	if len(cs) != 1 || cs[0].Title != "Rate" || cs[0].Query != `sum(rate(x{service_name="rigforge-worker"}[120s]))` {
		t.Fatalf("charts = %+v", cs)
	}
	if len(cs[0].Points) != 1 {
		t.Errorf("NaN points should be dropped: %+v", cs[0].Points)
	}
	if cs = a.charts(context.Background(), m, "RigforgeQueueBacklog", "rigforge-worker", w); len(cs) != 2 {
		t.Errorf("both charts apply to the backlog alert: %+v", cs)
	}
}

func TestGroupLogsSplitsByException(t *testing.T) {
	at := anomaly
	recs := []ds.LogRecord{
		{Timestamp: at, ServiceName: "w", Body: "job 1 attempt 1 failed", Exception: "ConnectionResetError: [Errno 104] Connection reset by peer"},
		{Timestamp: at, ServiceName: "w", Body: "job 2 attempt 3 failed", Exception: "ConnectionResetError: [Errno 104] Connection reset by peer"},
		{Timestamp: at, ServiceName: "w", Body: "job 3 attempt 1 failed", Exception: "ReadTimeoutError: read timed out"},
		{Timestamp: at, ServiceName: "w", Body: "job 4 attempt 1 failed"},
	}
	gs := GroupLogs(recs, 10)
	if len(gs) != 3 || gs[0].Count != 2 {
		t.Fatalf("groups = %+v", gs)
	}
	if gs[0].Pattern != "job <n> attempt <n> failed · ConnectionResetError: [Errno <n>] Connection reset by peer" {
		t.Errorf("pattern = %q", gs[0].Pattern)
	}
}

func TestSignalStartFindsWhenTheRuleBeganToHold(t *testing.T) {
	var pts []ds.Point
	// Lag 0 for 10 minutes, then climbing above 5 from minute 12; the
	// rule ("for: 10m") fires at minute 22.
	for i := 0; i < 25; i++ {
		v := 0.0
		if i >= 11 {
			v = float64(i - 5)
		}
		pts = append(pts, ds.Point{T: anomaly.Add(time.Duration(i) * time.Minute), V: v})
	}
	s := &AlertSignal{Op: ">", Threshold: 5, Points: pts}
	got, ok := SignalStart(s, anomaly.Add(22*time.Minute))
	if !ok || !got.Equal(anomaly.Add(11*time.Minute)) {
		t.Errorf("start = %v %v, want minute 11", got, ok)
	}
	if _, ok := SignalStart(s, anomaly.Add(5*time.Minute)); ok {
		t.Error("the condition does not hold at minute 5")
	}
	if _, ok := SignalStart(nil, anomaly); ok {
		t.Error("nil signal")
	}
	// Alert start a moment before the first holding sample is still found.
	if got, ok := SignalStart(s, anomaly.Add(10*time.Minute+30*time.Second)); !ok || !got.Equal(anomaly.Add(11*time.Minute)) {
		t.Errorf("look-ahead: %v %v", got, ok)
	}
}
