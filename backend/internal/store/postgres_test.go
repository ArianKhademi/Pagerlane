package store

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// These tests need a throwaway database:
//
//	PAGERLANE_TEST_DATABASE_URL=postgres://... go test ./internal/store/
//
// CI starts one as a service container.
func testDB(t *testing.T) *Postgres {
	t.Helper()
	url := os.Getenv("PAGERLANE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PAGERLANE_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	// Start from an empty schema. The audit triggers block TRUNCATE, so drop
	// the schema instead.
	raw, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	p, err := OpenPostgres(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func TestPostgresAuditLogIsAppendOnly(t *testing.T) {
	p := testDB(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, err := p.AppendAudit(ctx, AuditEntry{Actor: "dana", Action: "flag_rollback", Target: "paymentFailure",
			Params: map[string]any{"flag": "paymentFailure", "n": i}, Outcome: OutcomeSucceeded}); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := p.ListAudit(ctx, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("entries = %d", len(entries))
	}
	if bad := VerifyAuditChain(entries); bad != 0 {
		t.Fatalf("chain broken at %d after a read back from Postgres", bad)
	}
	for _, stmt := range []string{
		`UPDATE audit_log SET actor='mallory' WHERE id=1`,
		`DELETE FROM audit_log WHERE id=1`,
		`TRUNCATE audit_log`,
	} {
		_, err := p.db.Exec(ctx, stmt)
		if err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Errorf("%s: err = %v, want append-only rejection", stmt, err)
		}
	}
}

func TestPostgresOpenIncidentDedupesUnresolved(t *testing.T) {
	p := testDB(t)
	ctx := context.Background()
	in := Incident{AlertFingerprint: "f1", AlertName: "A", ServiceName: "payment", Title: "t", AlertStartsAt: time.Now().UTC()}
	a, created, err := p.OpenIncident(ctx, in)
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	b, created, err := p.OpenIncident(ctx, in)
	if err != nil || created || b.ID != a.ID {
		t.Fatalf("dedupe failed: created=%v id=%d/%d err=%v", created, a.ID, b.ID, err)
	}
	now := time.Now().UTC()
	a.Status, a.ResolvedAt = StatusResolved, &now
	if err := p.UpdateIncident(ctx, a); err != nil {
		t.Fatal(err)
	}
	c, created, err := p.OpenIncident(ctx, in)
	if err != nil || !created || c.ID == a.ID {
		t.Fatalf("new incident after resolve: created=%v err=%v", created, err)
	}
}

func TestPostgresTimelineRolesReviewStudy(t *testing.T) {
	p := testDB(t)
	ctx := context.Background()
	in, _, err := p.OpenIncident(ctx, Incident{AlertFingerprint: "f", AlertName: "A", Title: "t", AlertStartsAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.AddTimeline(ctx, TimelineEvent{IncidentID: in.ID, Kind: KindNote, Actor: "dana", Summary: "hi", Data: map[string]any{"x": 1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.AddTimeline(ctx, TimelineEvent{IncidentID: 9999, Kind: KindNote, Summary: "x"}); err != ErrNotFound {
		t.Errorf("timeline for missing incident: err = %v", err)
	}
	tl, _ := p.ListTimeline(ctx, in.ID)
	if len(tl) != 1 || tl[0].Data["x"].(float64) != 1 {
		t.Errorf("timeline = %+v", tl)
	}
	if err := p.SetRole(ctx, RoleAssignment{IncidentID: in.ID, Role: RoleCommander, Holder: "dana"}); err != nil {
		t.Fatal(err)
	}
	if err := p.SetRole(ctx, RoleAssignment{IncidentID: in.ID, Role: RoleCommander, Holder: "lee"}); err != nil {
		t.Fatal(err)
	}
	roles, _ := p.ListRoles(ctx, in.ID)
	if len(roles) != 1 || roles[0].Holder != "lee" {
		t.Errorf("roles = %+v", roles)
	}
	if err := p.SaveReview(ctx, Review{IncidentID: in.ID, Markdown: "# r", UpdatedBy: "dana"}); err != nil {
		t.Fatal(err)
	}
	r, err := p.GetReview(ctx, in.ID)
	if err != nil || r.Markdown != "# r" {
		t.Errorf("review = %+v err=%v", r, err)
	}
	s, err := p.CreateStudySession(ctx, StudySession{Participant: "P1", Scenario: "S1", Tool: "pagerlane", TaskPosition: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.SubmitStudySession(ctx, s.ID, "x", time.Now()); err != ErrNotStarted {
		t.Errorf("submit before start: err = %v", err)
	}
	start := time.Now().UTC().Truncate(time.Millisecond)
	if _, err := p.StartStudySession(ctx, s.ID, start, &in.ID); err != nil {
		t.Fatal(err)
	}
	// A second start must not move the start time.
	if _, err := p.StartStudySession(ctx, s.ID, start.Add(time.Minute), nil); err != nil {
		t.Fatal(err)
	}
	done, err := p.SubmitStudySession(ctx, s.ID, "paymentFailure flag", start.Add(83500*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if *done.DurationMs != 83500 || *done.IncidentID != in.ID {
		t.Errorf("session = %+v", done)
	}
	if _, err := p.SubmitStudySession(ctx, s.ID, "again", time.Now()); err != ErrAlreadySubmitted {
		t.Errorf("double submit: err = %v", err)
	}
}
