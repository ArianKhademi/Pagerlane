package actions

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
	"github.com/ArianKhademi/Pagerlane/backend/internal/flags"
	"github.com/ArianKhademi/Pagerlane/backend/internal/incident"
	"github.com/ArianKhademi/Pagerlane/backend/internal/live"
	"github.com/ArianKhademi/Pagerlane/backend/internal/scaler"
	"github.com/ArianKhademi/Pagerlane/backend/internal/store"
)

type fakeFlags struct {
	flags   map[string]string
	failSet error
	sets    int
}

func (f *fakeFlags) List(context.Context) ([]flags.Flag, error) {
	var out []flags.Flag
	for k, v := range f.flags {
		out = append(out, flags.Flag{Key: k, DefaultVariant: v, Variants: []string{"off", "50%", "100%"}})
	}
	return out, nil
}

func (f *fakeFlags) SetDefaultVariant(_ context.Context, k, v string) error {
	if f.failSet != nil {
		return f.failSet
	}
	f.sets++
	f.flags[k] = v
	return nil
}

type fakeAlerts struct {
	alerts   []ds.Alert
	silences []ds.Silence
}

func (f *fakeAlerts) Name() string                 { return "am" }
func (f *fakeAlerts) Type() string                 { return "alertmanager" }
func (f *fakeAlerts) Health(context.Context) error { return nil }
func (f *fakeAlerts) Alerts(_ context.Context, ms []ds.Matcher, _ bool) ([]ds.Alert, error) {
	var out []ds.Alert
	for _, a := range f.alerts {
		ok := true
		for _, m := range ms {
			if a.Labels[m.Name] != m.Value {
				ok = false
			}
		}
		if ok {
			out = append(out, a)
		}
	}
	return out, nil
}
func (f *fakeAlerts) Silences(context.Context) ([]ds.Silence, error) { return f.silences, nil }
func (f *fakeAlerts) CreateSilence(_ context.Context, s ds.Silence) (string, error) {
	f.silences = append(f.silences, s)
	return "sil-1", nil
}

type fixture struct {
	svc   *Service
	st    *store.Memory
	flags *fakeFlags
	am    *fakeAlerts
	inc   store.Incident
	now   time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{
		st:    store.NewMemory(),
		flags: &fakeFlags{flags: map[string]string{"paymentFailure": "50%", "cartFailure": "off"}},
		am: &fakeAlerts{alerts: []ds.Alert{
			{Fingerprint: "f1", Name: "ServiceHighErrorRate", ServiceName: "payment", Labels: map[string]string{"alertname": "ServiceHighErrorRate", "service_name": "payment"}},
			{Fingerprint: "f2", Name: "ServiceHighErrorRate", ServiceName: "cart", Labels: map[string]string{"alertname": "ServiceHighErrorRate", "service_name": "cart"}},
		}},
		now: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC),
	}
	clock := func() time.Time { return f.now }
	incs := &incident.Service{Store: f.st, Hub: live.NewHub(), Now: clock}
	var err error
	f.inc, _, err = incs.OpenFromAlert(context.Background(), f.am.alerts[0], "dana")
	if err != nil {
		t.Fatal(err)
	}
	f.svc = &Service{
		Store: f.st, Incidents: incs, Flags: f.flags, Alerts: f.am,
		Scaler:       scaler.None{Reason: "docker compose has no scaling API"},
		FlagServices: map[string][]string{"paymentFailure": {"payment"}},
		Environment:  "demo", Secret: []byte("test-secret"), Now: clock,
	}
	return f
}

func (f *fixture) flagReq() Request {
	return Request{Kind: KindFlagRollback, IncidentID: f.inc.ID, Params: map[string]any{"flag": "paymentFailure", "variant": "off"}}
}

func TestFlagRollbackPreviewStatesExactEffect(t *testing.T) {
	f := newFixture(t)
	p, err := f.svc.Preview(context.Background(), f.flagReq())
	if err != nil {
		t.Fatal(err)
	}
	if p.Effect != `Change feature flag paymentFailure from "50%" to "off".` {
		t.Errorf("effect = %s", p.Effect)
	}
	if !strings.Contains(p.BlastRadius, "deployment.environment=demo") || !strings.Contains(p.BlastRadius, "payment") {
		t.Errorf("blast radius = %s", p.BlastRadius)
	}
	if p.Undo != `Set paymentFailure back to "50%".` || p.Token == "" || !p.Mitigates {
		t.Errorf("preview = %+v", p)
	}
	if f.flags.sets != 0 {
		t.Error("preview changed state")
	}
}

func TestExecuteWritesAuditTimelineAndMitigates(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	p, _ := f.svc.Preview(ctx, f.flagReq())
	f.now = f.now.Add(30 * time.Second)
	res, err := f.svc.Execute(ctx, f.flagReq(), p.Token, "dana")
	if err != nil {
		t.Fatal(err)
	}
	if f.flags.flags["paymentFailure"] != "off" {
		t.Error("flag not changed")
	}
	audit, _ := f.st.ListAudit(ctx, nil, 0)
	if len(audit) != 2 || audit[0].Outcome != store.OutcomeRequested || audit[1].Outcome != store.OutcomeSucceeded {
		t.Fatalf("audit = %+v", audit)
	}
	if audit[1].Actor != "dana" || audit[1].Effect != p.Effect || audit[1].BlastRadius != p.BlastRadius || *audit[1].IncidentID != f.inc.ID {
		t.Errorf("audit entry = %+v", audit[1])
	}
	if store.VerifyAuditChain(audit) != 0 {
		t.Error("audit chain broken")
	}
	tl, _ := f.st.ListTimeline(ctx, f.inc.ID)
	var sawAction, sawPhase bool
	for _, ev := range tl {
		if ev.Kind == store.KindAction && ev.Data["outcome"] == store.OutcomeSucceeded {
			sawAction = true
		}
		if ev.Kind == store.KindPhase && ev.Data["phase"] == store.PhaseMitigate {
			sawPhase = true
		}
	}
	if !sawAction || !sawPhase {
		t.Errorf("timeline missing action or phase: %+v", tl)
	}
	if res.Incident.Status != store.StatusMitigated || res.Incident.MitigatedAt == nil || !res.Incident.MitigatedAt.Equal(f.now) {
		t.Errorf("incident = %+v", res.Incident)
	}
	ch, _ := f.st.ListChanges(ctx, f.now.Add(-time.Hour), f.now.Add(time.Hour))
	if len(ch) != 1 || ch[0].Kind != "flag" {
		t.Errorf("changes = %+v", ch)
	}
}

func TestExecuteRefusesWhenStateChangedAfterPreview(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	p, _ := f.svc.Preview(ctx, f.flagReq())
	f.flags.flags["paymentFailure"] = "100%" // someone else changed it
	_, err := f.svc.Execute(ctx, f.flagReq(), p.Token, "dana")
	if !errors.Is(err, ErrStale) {
		t.Fatalf("err = %v, want ErrStale", err)
	}
	if f.flags.sets != 0 {
		t.Error("action ran despite stale confirmation")
	}
	if audit, _ := f.st.ListAudit(ctx, nil, 0); len(audit) != 0 {
		t.Errorf("stale request reached the audit log: %+v", audit)
	}
}

func TestExecuteRefusesExpiredTamperedOrMissingToken(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	p, _ := f.svc.Preview(ctx, f.flagReq())

	other := f.flagReq()
	other.Params["variant"] = "100%"
	if _, err := f.svc.Execute(ctx, other, p.Token, "dana"); !errors.Is(err, ErrStale) {
		t.Errorf("token reused for different params: err = %v", err)
	}
	if _, err := f.svc.Execute(ctx, f.flagReq(), "", "dana"); !errors.Is(err, ErrInvalid) {
		t.Errorf("missing token: err = %v", err)
	}
	if _, err := f.svc.Execute(ctx, f.flagReq(), p.Token, ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("missing actor: err = %v", err)
	}
	f.now = f.now.Add(3 * time.Minute)
	if _, err := f.svc.Execute(ctx, f.flagReq(), p.Token, "dana"); !errors.Is(err, ErrStale) {
		t.Errorf("expired token: err = %v", err)
	}
	if f.flags.sets != 0 {
		t.Error("an invalid request changed a flag")
	}
}

func TestNoOpRollbackIsRejected(t *testing.T) {
	f := newFixture(t)
	req := Request{Kind: KindFlagRollback, IncidentID: f.inc.ID, Params: map[string]any{"flag": "cartFailure"}}
	if _, err := f.svc.Preview(context.Background(), req); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
}

func TestFailedActionIsAuditedAsFailed(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.flags.failSet = errors.New("flagd-ui unreachable")
	p, _ := f.svc.Preview(ctx, f.flagReq())
	_, err := f.svc.Execute(ctx, f.flagReq(), p.Token, "dana")
	if err == nil {
		t.Fatal("expected failure")
	}
	audit, _ := f.st.ListAudit(ctx, nil, 0)
	if len(audit) != 2 || audit[1].Outcome != store.OutcomeFailed || audit[1].Error != "flagd-ui unreachable" {
		t.Fatalf("audit = %+v", audit)
	}
	in, _ := f.st.GetIncident(ctx, f.inc.ID)
	if in.MitigatedAt != nil || in.Status != store.StatusOpen {
		t.Errorf("failed action marked incident mitigated: %+v", in)
	}
}

func TestScaleUnavailableExplainsWhy(t *testing.T) {
	f := newFixture(t)
	req := Request{Kind: KindScale, IncidentID: f.inc.ID, Params: map[string]any{"service": "payment", "replicas": float64(3)}}
	p, err := f.svc.Preview(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if p.Available || p.Reason != "docker compose has no scaling API" || p.Token != "" {
		t.Fatalf("preview = %+v", p)
	}
	if _, err := f.svc.Execute(context.Background(), req, "1.x", "dana"); err == nil {
		t.Fatal("expected execute to fail")
	}
}

type fakeScaler struct{ replicas map[string]int }

func (f *fakeScaler) Available() (bool, string) { return true, "" }
func (f *fakeScaler) Replicas(_ context.Context, s string) (int, error) {
	return f.replicas[s], nil
}
func (f *fakeScaler) Scale(_ context.Context, s string, n int) error { f.replicas[s] = n; return nil }

func TestScaleToZeroWarnsAboutCallers(t *testing.T) {
	f := newFixture(t)
	sc := &fakeScaler{replicas: map[string]int{"payment": 2}}
	f.svc.Scaler = sc
	req := Request{Kind: KindScale, IncidentID: f.inc.ID, Params: map[string]any{"service": "payment", "replicas": float64(0)}}
	p, err := f.svc.Preview(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.BlastRadius, "every caller of it will fail") || p.Effect != "Change payment from 2 to 0 replica(s)." {
		t.Errorf("preview = %+v", p)
	}
	if _, err := f.svc.Execute(context.Background(), req, p.Token, "dana"); err != nil || sc.replicas["payment"] != 0 {
		t.Fatalf("err=%v replicas=%d", err, sc.replicas["payment"])
	}
	bad := Request{Kind: KindScale, IncidentID: f.inc.ID, Params: map[string]any{"service": "payment", "replicas": float64(1.5)}}
	if _, err := f.svc.Preview(context.Background(), bad); !errors.Is(err, ErrInvalid) {
		t.Errorf("fractional replicas: err = %v", err)
	}
}

func TestSilencePreviewCountsMatchingAlertsAndDoesNotMitigate(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	req := Request{Kind: KindSilence, IncidentID: f.inc.ID, Params: map[string]any{"duration_minutes": float64(30)}}
	p, err := f.svc.Preview(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p.BlastRadius, "1 alert(s) match right now across payment") || p.Mitigates {
		t.Errorf("preview = %+v", p)
	}
	if !strings.Contains(p.Effect, `alertname="ServiceHighErrorRate", service_name="payment"`) || !strings.Contains(p.Effect, "30 minutes") {
		t.Errorf("effect = %s", p.Effect)
	}
	res, err := f.svc.Execute(ctx, req, p.Token, "dana")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.am.silences) != 1 || f.am.silences[0].CreatedBy != "dana" || !f.am.silences[0].EndsAt.Equal(f.now.Add(30*time.Minute)) {
		t.Errorf("silences = %+v", f.am.silences)
	}
	if res.Detail["silence_id"] != "sil-1" {
		t.Errorf("detail = %v", res.Detail)
	}
	in, _ := f.st.GetIncident(ctx, f.inc.ID)
	if in.MitigatedAt != nil {
		t.Error("silencing must not count as mitigation")
	}
}

func TestAuditChainDetectsTampering(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	p, _ := f.svc.Preview(ctx, f.flagReq())
	if _, err := f.svc.Execute(ctx, f.flagReq(), p.Token, "dana"); err != nil {
		t.Fatal(err)
	}
	audit, _ := f.st.ListAudit(ctx, nil, 0)
	if err := f.st.TamperAuditForTest(audit[0].ID, func(e *store.AuditEntry) { e.Actor = "mallory" }); err != nil {
		t.Fatal(err)
	}
	audit, _ = f.st.ListAudit(ctx, nil, 0)
	if bad := store.VerifyAuditChain(audit); bad != audit[0].ID {
		t.Fatalf("VerifyAuditChain = %d, want %d", bad, audit[0].ID)
	}
}
