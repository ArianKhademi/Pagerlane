package review

import (
	"strings"
	"testing"
	"time"

	"github.com/ArianKhademi/Pagerlane/backend/internal/store"
)

var t0 = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

func at(m int) *time.Time { t := t0.Add(time.Duration(m) * time.Minute); return &t }

func TestFactsAndMarkdown(t *testing.T) {
	in := store.Incident{ID: 7, Title: "payment errors", ServiceName: "payment", AlertName: "ServiceHighErrorRate",
		Status: store.StatusResolved, AlertStartsAt: *at(3), ImpactStart: at(0), DiagnosedAt: at(7), MitigatedAt: at(9),
		ResolvedAt: at(20), RootCause: "paymentFailure flag at 50%", RootCauseBy: "dana"}
	tl := []store.TimelineEvent{
		{At: *at(3), Kind: store.KindAlert, Actor: "alertmanager", Summary: "Alert fired"},
		{At: *at(5), Kind: store.KindRole, Actor: "dana", Summary: "dana handed Incident commander to lee",
			Data: map[string]any{"handoff_note": "flag suspected"}},
		{At: *at(9), Kind: store.KindAction, Actor: "lee", Summary: "Change feature flag paymentFailure from \"50%\" to \"off\".",
			Data: map[string]any{"outcome": "succeeded", "audit_id": 2}},
		{At: *at(10), Kind: store.KindFollowUp, Actor: "lee", Summary: "Alert on flag flips in prod"},
	}
	f := ComputeFacts(in, tl)
	if *f.DetectionTime != 3*time.Minute || *f.TimeToDiagnosis != 4*time.Minute || *f.TimeToMitigation != 6*time.Minute || *f.ImpactDuration != 9*time.Minute {
		t.Fatalf("facts = %+v", f)
	}
	md := Markdown(in, tl, []store.RoleAssignment{{Role: store.RoleCommander, Holder: "lee"}})
	for _, want := range []string{
		"| Detection time | 3m 0s |",
		"| Time to mitigation | 6m 0s |",
		"| Impact duration | 9m 0s |",
		"1. 12:09:00 — succeeded by lee",
		"(audit #2)",
		"handoff note: flag suspected",
		"- [ ] Alert on flag flips in prod (raised by lee)",
		"## Contributing factors",
		"- Incident commander: lee",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q", want)
		}
	}
}

func TestMissingTimestampsSayUnknown(t *testing.T) {
	in := store.Incident{ID: 1, Title: "x", AlertStartsAt: t0}
	f := ComputeFacts(in, nil)
	if f.DetectionTime != nil || f.TimeToMitigation != nil {
		t.Fatalf("facts invented: %+v", f)
	}
	md := Markdown(in, nil, nil)
	if !strings.Contains(md, "| Detection time | unknown |") || !strings.Contains(md, "No actions were run") {
		t.Errorf("markdown:\n%s", md)
	}
}

func TestFormatDuration(t *testing.T) {
	d := func(x time.Duration) *time.Duration { return &x }
	cases := map[string]*time.Duration{"unknown": nil, "45s": d(45 * time.Second), "2m 5s": d(125 * time.Second), "1h 0m 1s": d(time.Hour + time.Second), "-30s": d(-30 * time.Second)}
	for want, in := range cases {
		if got := FormatDuration(in); got != want {
			t.Errorf("got %s want %s", got, want)
		}
	}
}
