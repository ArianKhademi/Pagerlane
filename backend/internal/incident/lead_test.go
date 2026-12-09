package incident

import (
	"strings"
	"testing"
	"time"

	"github.com/ArianKhademi/Pagerlane/backend/internal/store"
)

var anomaly = time.Date(2026, 12, 9, 7, 0, 0, 0, time.UTC)

func change(id int64, before time.Duration, svc, source string) store.Change {
	return store.Change{ID: id, At: anomaly.Add(-before), Kind: "flag", ServiceName: svc, Source: source, Summary: "change " + svc}
}

func TestLeadPicksLatestRelatedChangeInWindow(t *testing.T) {
	chs := []store.Change{
		change(1, 20*time.Minute, "payment", "flagd"),
		change(2, 2*time.Minute, "payment", "flagd"),
		change(3, time.Minute, "cart", "flagd"), // later, but another service
	}
	l := LeadChange(chs, "payment", nil, anomaly, 30*time.Minute)
	if l.Change == nil || l.Change.ID != 2 {
		t.Fatalf("lead = %+v", l)
	}
}

func TestLeadIncludesDependencyFromTraces(t *testing.T) {
	chs := []store.Change{change(1, 3*time.Minute, "payment", "flagd")}
	aff := []AffectedService{{ServiceName: "payment", Relation: "dependency"}}
	if l := LeadChange(chs, "checkout", aff, anomaly, 30*time.Minute); l.Change == nil || l.Change.ID != 1 {
		t.Errorf("a change on a dependency in the failing traces should lead: %+v", l)
	}
	// A caller's change does not explain the callee's errors.
	aff[0].Relation = "caller"
	if l := LeadChange(chs, "checkout", aff, anomaly, 30*time.Minute); l.Change != nil {
		t.Errorf("a change on a caller should not lead: %+v", l)
	}
}

func TestLeadSaysSoWhenNothingRelatedHappened(t *testing.T) {
	chs := []store.Change{
		change(1, 5*time.Minute, "cart", "flagd"),          // unrelated service
		change(2, 5*time.Minute, "", "flagd"),              // flag mapped to no service
		change(3, 90*time.Minute, "rigforge-worker", "x"),  // related, too early
		change(4, -10*time.Minute, "rigforge-worker", "x"), // after the anomaly
		change(5, time.Minute, "rigforge-worker", "pagerlane"),
	}
	l := LeadChange(chs, "rigforge-worker", nil, anomaly, 30*time.Minute)
	if l.Change != nil {
		t.Fatalf("lead = %+v, want none", l.Change)
	}
	for _, want := range []string{
		"No flag flip or deploy on rigforge-worker or its dependencies in the 30 minutes before the anomaly.",
		"2 changes on other or unmapped services, not shown as the lead.",
		"1 related change earlier than that.",
	} {
		if !strings.Contains(l.Note, want) {
			t.Errorf("note %q lacks %q", l.Note, want)
		}
	}
}

func TestLeadAllowsOneMinuteAfterDetectedStart(t *testing.T) {
	chs := []store.Change{change(1, -50*time.Second, "payment", "flagd")}
	if l := LeadChange(chs, "payment", nil, anomaly, 30*time.Minute); l.Change == nil {
		t.Error("a change 50 s after the detected start (sampling lag) should still lead")
	}
	chs = []store.Change{change(1, -3*time.Minute, "payment", "flagd")}
	if l := LeadChange(chs, "payment", nil, anomaly, 30*time.Minute); l.Change != nil {
		t.Error("a change 3 minutes after the start is not 'just before'")
	}
}

func TestLeadEmptyNote(t *testing.T) {
	l := LeadChange(nil, "redis", nil, anomaly, time.Hour)
	if l.Change != nil || l.Note != "No flag flip or deploy on redis or its dependencies in the hour before the anomaly." {
		t.Errorf("lead = %+v", l)
	}
}
