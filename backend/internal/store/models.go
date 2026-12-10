// Package store persists incidents, the timeline, roles, the audit log,
// detected changes, review drafts and study sessions.
package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"
)

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("store: not found")

// Incident statuses.
const (
	StatusOpen      = "open"
	StatusMitigated = "mitigated"
	StatusResolved  = "resolved"
)

// Responder flow phases, in order.
const (
	PhaseDetect   = "detect"
	PhaseDiagnose = "diagnose"
	PhaseMitigate = "mitigate"
	PhaseReview   = "review"
)

// Phases lists the responder flow in order.
var Phases = []string{PhaseDetect, PhaseDiagnose, PhaseMitigate, PhaseReview}

// Roles an incident can have.
const (
	RoleCommander      = "incident_commander"
	RoleResponder      = "responder"
	RoleCommunications = "communications"
)

// Roles lists every incident role.
var Roles = []string{RoleCommander, RoleResponder, RoleCommunications}

// Timeline event kinds.
const (
	KindAlert     = "alert"
	KindAction    = "action"
	KindNote      = "note"
	KindRole      = "role"
	KindPhase     = "phase"
	KindChange    = "change"
	KindRootCause = "root_cause"
	KindFollowUp  = "follow_up"
)

// Incident is one incident, opened from an alert.
type Incident struct {
	ID               int64             `json:"id"`
	AlertFingerprint string            `json:"alert_fingerprint"`
	AlertName        string            `json:"alertname"`
	ServiceName      string            `json:"service_name"`
	Severity         string            `json:"severity"`
	Title            string            `json:"title"`
	Labels           map[string]string `json:"labels"`
	Status           string            `json:"status"`
	Phase            string            `json:"phase"`
	AlertStartsAt    time.Time         `json:"alert_starts_at"`
	OpenedAt         time.Time         `json:"opened_at"`
	ImpactStart      *time.Time        `json:"impact_start"`
	DiagnosedAt      *time.Time        `json:"diagnosed_at"`
	MitigatedAt      *time.Time        `json:"mitigated_at"`
	ResolvedAt       *time.Time        `json:"resolved_at"`
	RootCause        string            `json:"root_cause"`
	RootCauseBy      string            `json:"root_cause_by"`
}

// TimelineEvent is one entry of an incident's shared timeline.
type TimelineEvent struct {
	ID         int64          `json:"id"`
	IncidentID int64          `json:"incident_id"`
	At         time.Time      `json:"at"`
	Kind       string         `json:"kind"`
	Actor      string         `json:"actor"`
	Summary    string         `json:"summary"`
	Data       map[string]any `json:"data"`
}

// RoleAssignment says who holds a role.
type RoleAssignment struct {
	IncidentID int64     `json:"incident_id"`
	Role       string    `json:"role"`
	Holder     string    `json:"holder"`
	AssignedAt time.Time `json:"assigned_at"`
	AssignedBy string    `json:"assigned_by"`
}

// Audit outcomes.
const (
	OutcomeRequested = "requested"
	OutcomeSucceeded = "succeeded"
	OutcomeFailed    = "failed"
)

// AuditEntry is one append-only audit record. Entries form a hash chain:
// Hash covers the entry's fields and PrevHash, so editing or deleting any
// earlier row breaks every later hash.
type AuditEntry struct {
	ID          int64          `json:"id"`
	At          time.Time      `json:"at"`
	Actor       string         `json:"actor"`
	Action      string         `json:"action"`
	Target      string         `json:"target"`
	Params      map[string]any `json:"params"`
	Effect      string         `json:"effect"`
	BlastRadius string         `json:"blast_radius"`
	Outcome     string         `json:"outcome"`
	Error       string         `json:"error"`
	IncidentID  *int64         `json:"incident_id"`
	PrevHash    string         `json:"prev_hash"`
	Hash        string         `json:"hash"`
}

// ComputeAuditHash returns the chain hash for e given e.PrevHash.
func ComputeAuditHash(e AuditEntry) string {
	payload, _ := json.Marshal(struct {
		At          string         `json:"at"`
		Actor       string         `json:"actor"`
		Action      string         `json:"action"`
		Target      string         `json:"target"`
		Params      map[string]any `json:"params"`
		Effect      string         `json:"effect"`
		BlastRadius string         `json:"blast_radius"`
		Outcome     string         `json:"outcome"`
		Error       string         `json:"error"`
		IncidentID  *int64         `json:"incident_id"`
		PrevHash    string         `json:"prev_hash"`
	}{e.At.UTC().Format(time.RFC3339Nano), e.Actor, e.Action, e.Target, e.Params, e.Effect,
		e.BlastRadius, e.Outcome, e.Error, e.IncidentID, e.PrevHash})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// VerifyAuditChain checks entries (oldest first). It returns the id of the
// first entry whose hash does not match, or 0 when the chain is intact.
func VerifyAuditChain(entries []AuditEntry) int64 {
	prev := ""
	for _, e := range entries {
		if e.PrevHash != prev || ComputeAuditHash(e) != e.Hash {
			return e.ID
		}
		prev = e.Hash
	}
	return 0
}

// Change is something that changed in the system: a feature flag flip or a
// deploy (a new service.version).
type Change struct {
	ID          int64          `json:"id"`
	At          time.Time      `json:"at"`
	Kind        string         `json:"kind"`
	ServiceName string         `json:"service_name"`
	Summary     string         `json:"summary"`
	Source      string         `json:"source"`
	Data        map[string]any `json:"data"`
}

// Review is the editable post-incident review draft.
type Review struct {
	IncidentID int64     `json:"incident_id"`
	Markdown   string    `json:"markdown"`
	UpdatedAt  time.Time `json:"updated_at"`
	UpdatedBy  string    `json:"updated_by"`
}

// StudySession is one timed diagnosis task in the usability study.
type StudySession struct {
	ID           int64      `json:"id"`
	Participant  string     `json:"participant"`
	Scenario     string     `json:"scenario"`
	Tool         string     `json:"tool"`
	TaskPosition int        `json:"task_position"`
	IncidentID   *int64     `json:"incident_id"`
	CreatedAt    time.Time  `json:"created_at"`
	StartedAt    *time.Time `json:"started_at"`
	SubmittedAt  *time.Time `json:"submitted_at"`
	Answer       string     `json:"answer"`
	DurationMs   *int64     `json:"duration_ms"`
}

// Store is implemented by the Postgres store and the in-memory test store.
type Store interface {
	OpenIncident(ctx context.Context, in Incident) (Incident, bool, error)
	GetIncident(ctx context.Context, id int64) (Incident, error)
	ListIncidents(ctx context.Context, status string) ([]Incident, error)
	UpdateIncident(ctx context.Context, in Incident) error

	AddTimeline(ctx context.Context, ev TimelineEvent) (TimelineEvent, error)
	ListTimeline(ctx context.Context, incidentID int64) ([]TimelineEvent, error)

	SetRole(ctx context.Context, a RoleAssignment) error
	ListRoles(ctx context.Context, incidentID int64) ([]RoleAssignment, error)

	AppendAudit(ctx context.Context, e AuditEntry) (AuditEntry, error)
	ListAudit(ctx context.Context, incidentID *int64, limit int) ([]AuditEntry, error)

	AddChange(ctx context.Context, c Change) (Change, error)
	ListChanges(ctx context.Context, start, end time.Time) ([]Change, error)

	SaveReview(ctx context.Context, r Review) error
	GetReview(ctx context.Context, incidentID int64) (Review, error)

	CreateStudySession(ctx context.Context, s StudySession) (StudySession, error)
	StartStudySession(ctx context.Context, id int64, at time.Time, incidentID *int64) (StudySession, error)
	SubmitStudySession(ctx context.Context, id int64, answer string, at time.Time) (StudySession, error)
	GetStudySession(ctx context.Context, id int64) (StudySession, error)
	ListStudySessions(ctx context.Context) ([]StudySession, error)
}
