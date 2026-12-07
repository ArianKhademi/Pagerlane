package store

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Postgres is the production Store.
type Postgres struct{ db *pgxpool.Pool }

// OpenPostgres connects and applies pending migrations.
func OpenPostgres(ctx context.Context, url string) (*Postgres, error) {
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("postgres: %w", err)
	}
	p := &Postgres{db: db}
	if err := p.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return p, nil
}

// Close releases the pool.
func (p *Postgres) Close() { p.db.Close() }

// Ping checks the connection.
func (p *Postgres) Ping(ctx context.Context) error { return p.db.Ping(ctx) }

func (p *Postgres) migrate(ctx context.Context) error {
	if _, err := p.db.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, n := range names {
		var exists bool
		if err := p.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE name=$1)`, n).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		sqlText, err := migrations.ReadFile(n)
		if err != nil {
			return err
		}
		tx, err := p.db.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(sqlText)); err != nil {
			tx.Rollback(ctx)
			return fmt.Errorf("migration %s: %w", n, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (name) VALUES ($1)`, n); err != nil {
			tx.Rollback(ctx)
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
	}
	return nil
}

const incidentCols = `id, alert_fingerprint, alertname, service_name, severity, title, labels, status, phase,
	alert_starts_at, opened_at, impact_start, diagnosed_at, mitigated_at, resolved_at, root_cause, root_cause_by`

func scanIncident(row pgx.Row) (Incident, error) {
	var in Incident
	var labels []byte
	err := row.Scan(&in.ID, &in.AlertFingerprint, &in.AlertName, &in.ServiceName, &in.Severity, &in.Title, &labels,
		&in.Status, &in.Phase, &in.AlertStartsAt, &in.OpenedAt, &in.ImpactStart, &in.DiagnosedAt, &in.MitigatedAt,
		&in.ResolvedAt, &in.RootCause, &in.RootCauseBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return in, ErrNotFound
	}
	if err != nil {
		return in, err
	}
	_ = json.Unmarshal(labels, &in.Labels)
	return in, nil
}

// OpenIncident implements Store. It returns the existing unresolved incident
// for the alert when there is one.
func (p *Postgres) OpenIncident(ctx context.Context, in Incident) (Incident, bool, error) {
	labels, _ := json.Marshal(in.Labels)
	if in.Status == "" {
		in.Status = StatusOpen
	}
	if in.Phase == "" {
		in.Phase = PhaseDetect
	}
	row := p.db.QueryRow(ctx, `INSERT INTO incidents (alert_fingerprint, alertname, service_name, severity, title, labels,
		status, phase, alert_starts_at, impact_start)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (alert_fingerprint) WHERE status <> 'resolved' DO NOTHING
		RETURNING `+incidentCols,
		in.AlertFingerprint, in.AlertName, in.ServiceName, in.Severity, in.Title, labels, in.Status, in.Phase,
		in.AlertStartsAt, in.ImpactStart)
	out, err := scanIncident(row)
	if err == nil {
		return out, true, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return out, false, err
	}
	out, err = scanIncident(p.db.QueryRow(ctx, `SELECT `+incidentCols+` FROM incidents
		WHERE alert_fingerprint=$1 AND status <> 'resolved'`, in.AlertFingerprint))
	return out, false, err
}

// GetIncident implements Store.
func (p *Postgres) GetIncident(ctx context.Context, id int64) (Incident, error) {
	return scanIncident(p.db.QueryRow(ctx, `SELECT `+incidentCols+` FROM incidents WHERE id=$1`, id))
}

// ListIncidents implements Store.
func (p *Postgres) ListIncidents(ctx context.Context, status string) ([]Incident, error) {
	rows, err := p.db.Query(ctx, `SELECT `+incidentCols+` FROM incidents WHERE ($1='' OR status=$1) ORDER BY id DESC LIMIT 200`, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Incident
	for rows.Next() {
		in, err := scanIncident(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// UpdateIncident implements Store.
func (p *Postgres) UpdateIncident(ctx context.Context, in Incident) error {
	tag, err := p.db.Exec(ctx, `UPDATE incidents SET status=$2, phase=$3, impact_start=$4, diagnosed_at=$5,
		mitigated_at=$6, resolved_at=$7, root_cause=$8, root_cause_by=$9 WHERE id=$1`,
		in.ID, in.Status, in.Phase, in.ImpactStart, in.DiagnosedAt, in.MitigatedAt, in.ResolvedAt, in.RootCause, in.RootCauseBy)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// AddTimeline implements Store.
func (p *Postgres) AddTimeline(ctx context.Context, ev TimelineEvent) (TimelineEvent, error) {
	if ev.At.IsZero() {
		ev.At = time.Now().UTC()
	}
	data, _ := json.Marshal(nonNil(ev.Data))
	err := p.db.QueryRow(ctx, `INSERT INTO timeline_events (incident_id, at, kind, actor, summary, data)
		VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`, ev.IncidentID, ev.At, ev.Kind, ev.Actor, ev.Summary, data).Scan(&ev.ID)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23503" {
		return ev, ErrNotFound
	}
	return ev, err
}

// ListTimeline implements Store.
func (p *Postgres) ListTimeline(ctx context.Context, id int64) ([]TimelineEvent, error) {
	rows, err := p.db.Query(ctx, `SELECT id, incident_id, at, kind, actor, summary, data FROM timeline_events
		WHERE incident_id=$1 ORDER BY at, id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TimelineEvent
	for rows.Next() {
		var ev TimelineEvent
		var data []byte
		if err := rows.Scan(&ev.ID, &ev.IncidentID, &ev.At, &ev.Kind, &ev.Actor, &ev.Summary, &data); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(data, &ev.Data)
		out = append(out, ev)
	}
	return out, rows.Err()
}

// SetRole implements Store.
func (p *Postgres) SetRole(ctx context.Context, a RoleAssignment) error {
	if a.AssignedAt.IsZero() {
		a.AssignedAt = time.Now().UTC()
	}
	_, err := p.db.Exec(ctx, `INSERT INTO incident_roles (incident_id, role, holder, assigned_at, assigned_by)
		VALUES ($1,$2,$3,$4,$5) ON CONFLICT (incident_id, role) DO UPDATE
		SET holder=EXCLUDED.holder, assigned_at=EXCLUDED.assigned_at, assigned_by=EXCLUDED.assigned_by`,
		a.IncidentID, a.Role, a.Holder, a.AssignedAt, a.AssignedBy)
	return err
}

// ListRoles implements Store.
func (p *Postgres) ListRoles(ctx context.Context, id int64) ([]RoleAssignment, error) {
	rows, err := p.db.Query(ctx, `SELECT incident_id, role, holder, assigned_at, assigned_by FROM incident_roles
		WHERE incident_id=$1 ORDER BY role`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RoleAssignment
	for rows.Next() {
		var a RoleAssignment
		if err := rows.Scan(&a.IncidentID, &a.Role, &a.Holder, &a.AssignedAt, &a.AssignedBy); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// auditLockKey serialises audit appends so the hash chain stays linear.
const auditLockKey = 7_201_2026

// AppendAudit implements Store.
func (p *Postgres) AppendAudit(ctx context.Context, e AuditEntry) (AuditEntry, error) {
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	// Postgres stores microseconds; hash what will be read back.
	e.At = e.At.UTC().Truncate(time.Microsecond)
	e.Params = nonNil(e.Params)
	tx, err := p.db.Begin(ctx)
	if err != nil {
		return e, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, auditLockKey); err != nil {
		return e, err
	}
	err = tx.QueryRow(ctx, `SELECT hash FROM audit_log ORDER BY id DESC LIMIT 1`).Scan(&e.PrevHash)
	if errors.Is(err, pgx.ErrNoRows) {
		e.PrevHash = ""
	} else if err != nil {
		return e, err
	}
	// Round-trip params through JSON so the hash matches what is read back.
	params, _ := json.Marshal(e.Params)
	_ = json.Unmarshal(params, &e.Params)
	e.Hash = ComputeAuditHash(e)
	err = tx.QueryRow(ctx, `INSERT INTO audit_log (at, actor, action, target, params, effect, blast_radius, outcome,
		error, incident_id, prev_hash, hash) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING id`,
		e.At, e.Actor, e.Action, e.Target, params, e.Effect, e.BlastRadius, e.Outcome, e.Error, e.IncidentID,
		e.PrevHash, e.Hash).Scan(&e.ID)
	if err != nil {
		return e, err
	}
	return e, tx.Commit(ctx)
}

// ListAudit implements Store. Entries come oldest first.
func (p *Postgres) ListAudit(ctx context.Context, incidentID *int64, limit int) ([]AuditEntry, error) {
	if limit <= 0 {
		limit = 10000
	}
	rows, err := p.db.Query(ctx, `SELECT * FROM (SELECT id, at, actor, action, target, params, effect, blast_radius,
		outcome, error, incident_id, prev_hash, hash FROM audit_log WHERE ($1::bigint IS NULL OR incident_id=$1)
		ORDER BY id DESC LIMIT $2) t ORDER BY id`, incidentID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		var params []byte
		if err := rows.Scan(&e.ID, &e.At, &e.Actor, &e.Action, &e.Target, &params, &e.Effect, &e.BlastRadius,
			&e.Outcome, &e.Error, &e.IncidentID, &e.PrevHash, &e.Hash); err != nil {
			return nil, err
		}
		e.At = e.At.UTC()
		_ = json.Unmarshal(params, &e.Params)
		out = append(out, e)
	}
	return out, rows.Err()
}

// AddChange implements Store.
func (p *Postgres) AddChange(ctx context.Context, c Change) (Change, error) {
	data, _ := json.Marshal(nonNil(c.Data))
	err := p.db.QueryRow(ctx, `INSERT INTO changes (at, kind, service_name, summary, source, data)
		VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`, c.At, c.Kind, c.ServiceName, c.Summary, c.Source, data).Scan(&c.ID)
	return c, err
}

// ListChanges implements Store.
func (p *Postgres) ListChanges(ctx context.Context, start, end time.Time) ([]Change, error) {
	rows, err := p.db.Query(ctx, `SELECT id, at, kind, service_name, summary, source, data FROM changes
		WHERE at BETWEEN $1 AND $2 ORDER BY at`, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Change
	for rows.Next() {
		var c Change
		var data []byte
		if err := rows.Scan(&c.ID, &c.At, &c.Kind, &c.ServiceName, &c.Summary, &c.Source, &data); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(data, &c.Data)
		out = append(out, c)
	}
	return out, rows.Err()
}

// SaveReview implements Store.
func (p *Postgres) SaveReview(ctx context.Context, r Review) error {
	_, err := p.db.Exec(ctx, `INSERT INTO reviews (incident_id, markdown, updated_at, updated_by) VALUES ($1,$2,now(),$3)
		ON CONFLICT (incident_id) DO UPDATE SET markdown=EXCLUDED.markdown, updated_at=now(), updated_by=EXCLUDED.updated_by`,
		r.IncidentID, r.Markdown, r.UpdatedBy)
	return err
}

// GetReview implements Store.
func (p *Postgres) GetReview(ctx context.Context, id int64) (Review, error) {
	var r Review
	err := p.db.QueryRow(ctx, `SELECT incident_id, markdown, updated_at, updated_by FROM reviews WHERE incident_id=$1`, id).
		Scan(&r.IncidentID, &r.Markdown, &r.UpdatedAt, &r.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

const sessionCols = `id, participant, scenario, tool, task_position, incident_id, created_at, started_at, submitted_at, answer, duration_ms`

func scanSession(row pgx.Row) (StudySession, error) {
	var s StudySession
	err := row.Scan(&s.ID, &s.Participant, &s.Scenario, &s.Tool, &s.TaskPosition, &s.IncidentID, &s.CreatedAt, &s.StartedAt,
		&s.SubmittedAt, &s.Answer, &s.DurationMs)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, ErrNotFound
	}
	return s, err
}

// CreateStudySession implements Store.
func (p *Postgres) CreateStudySession(ctx context.Context, s StudySession) (StudySession, error) {
	return scanSession(p.db.QueryRow(ctx, `INSERT INTO study_sessions (participant, scenario, tool, task_position)
		VALUES ($1,$2,$3,$4) RETURNING `+sessionCols, s.Participant, s.Scenario, s.Tool, s.TaskPosition))
}

// StartStudySession implements Store. Only the first start counts.
func (p *Postgres) StartStudySession(ctx context.Context, id int64, at time.Time, incidentID *int64) (StudySession, error) {
	_, err := p.db.Exec(ctx, `UPDATE study_sessions SET started_at=$2, incident_id=COALESCE($3, incident_id)
		WHERE id=$1 AND started_at IS NULL`, id, at, incidentID)
	if err != nil {
		return StudySession{}, err
	}
	return p.GetStudySession(ctx, id)
}

// SubmitStudySession implements Store.
func (p *Postgres) SubmitStudySession(ctx context.Context, id int64, answer string, at time.Time) (StudySession, error) {
	s, err := scanSession(p.db.QueryRow(ctx, `UPDATE study_sessions SET submitted_at=$2, answer=$3,
		duration_ms=(EXTRACT(EPOCH FROM ($2 - started_at)) * 1000)::bigint
		WHERE id=$1 AND submitted_at IS NULL AND started_at IS NOT NULL RETURNING `+sessionCols, id, at, answer))
	if errors.Is(err, ErrNotFound) {
		if cur, gerr := p.GetStudySession(ctx, id); gerr == nil {
			if cur.StartedAt == nil {
				return cur, ErrNotStarted
			}
			return cur, ErrAlreadySubmitted
		}
	}
	return s, err
}

// GetStudySession implements Store.
func (p *Postgres) GetStudySession(ctx context.Context, id int64) (StudySession, error) {
	return scanSession(p.db.QueryRow(ctx, `SELECT `+sessionCols+` FROM study_sessions WHERE id=$1`, id))
}

// ListStudySessions implements Store.
func (p *Postgres) ListStudySessions(ctx context.Context) ([]StudySession, error) {
	rows, err := p.db.Query(ctx, `SELECT `+sessionCols+` FROM study_sessions ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StudySession
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func nonNil(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}
