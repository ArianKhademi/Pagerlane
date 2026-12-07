package store

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

// Memory is an in-memory Store used by unit tests and by `-store=memory`.
// Like the Postgres store, it only ever appends to the audit log.
type Memory struct {
	mu        sync.Mutex
	now       func() time.Time
	incidents map[int64]Incident
	timeline  []TimelineEvent
	roles     map[[2]any]RoleAssignment
	audit     []AuditEntry
	changes   []Change
	reviews   map[int64]Review
	sessions  map[int64]StudySession
	seq       int64
}

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory {
	return &Memory{
		now:       time.Now,
		incidents: map[int64]Incident{},
		roles:     map[[2]any]RoleAssignment{},
		reviews:   map[int64]Review{},
		sessions:  map[int64]StudySession{},
	}
}

func (m *Memory) next() int64 { m.seq++; return m.seq }

// OpenIncident implements Store.
func (m *Memory) OpenIncident(_ context.Context, in Incident) (Incident, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, ex := range m.incidents {
		if ex.AlertFingerprint == in.AlertFingerprint && ex.Status != StatusResolved {
			return ex, false, nil
		}
	}
	in.ID = m.next()
	if in.Status == "" {
		in.Status = StatusOpen
	}
	if in.Phase == "" {
		in.Phase = PhaseDetect
	}
	if in.OpenedAt.IsZero() {
		in.OpenedAt = m.now().UTC()
	}
	m.incidents[in.ID] = in
	return in, true, nil
}

// GetIncident implements Store.
func (m *Memory) GetIncident(_ context.Context, id int64) (Incident, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in, ok := m.incidents[id]
	if !ok {
		return Incident{}, ErrNotFound
	}
	return in, nil
}

// ListIncidents implements Store.
func (m *Memory) ListIncidents(_ context.Context, status string) ([]Incident, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Incident
	for _, in := range m.incidents {
		if status == "" || in.Status == status {
			out = append(out, in)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out, nil
}

// UpdateIncident implements Store.
func (m *Memory) UpdateIncident(_ context.Context, in Incident) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.incidents[in.ID]; !ok {
		return ErrNotFound
	}
	m.incidents[in.ID] = in
	return nil
}

// AddTimeline implements Store.
func (m *Memory) AddTimeline(_ context.Context, ev TimelineEvent) (TimelineEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.incidents[ev.IncidentID]; !ok {
		return ev, ErrNotFound
	}
	ev.ID = m.next()
	if ev.At.IsZero() {
		ev.At = m.now().UTC()
	}
	m.timeline = append(m.timeline, ev)
	return ev, nil
}

// ListTimeline implements Store.
func (m *Memory) ListTimeline(_ context.Context, id int64) ([]TimelineEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []TimelineEvent
	for _, ev := range m.timeline {
		if ev.IncidentID == id {
			out = append(out, ev)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out, nil
}

// SetRole implements Store.
func (m *Memory) SetRole(_ context.Context, a RoleAssignment) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a.AssignedAt.IsZero() {
		a.AssignedAt = m.now().UTC()
	}
	m.roles[[2]any{a.IncidentID, a.Role}] = a
	return nil
}

// ListRoles implements Store.
func (m *Memory) ListRoles(_ context.Context, id int64) ([]RoleAssignment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []RoleAssignment
	for _, a := range m.roles {
		if a.IncidentID == id {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Role < out[j].Role })
	return out, nil
}

// AppendAudit implements Store.
func (m *Memory) AppendAudit(_ context.Context, e AuditEntry) (AuditEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e.At.IsZero() {
		e.At = m.now().UTC()
	}
	e.ID = m.next()
	e.PrevHash = ""
	if n := len(m.audit); n > 0 {
		e.PrevHash = m.audit[n-1].Hash
	}
	e.Hash = ComputeAuditHash(e)
	m.audit = append(m.audit, e)
	return e, nil
}

// ListAudit implements Store. Entries come oldest first.
func (m *Memory) ListAudit(_ context.Context, incidentID *int64, limit int) ([]AuditEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []AuditEntry
	for _, e := range m.audit {
		if incidentID == nil || (e.IncidentID != nil && *e.IncidentID == *incidentID) {
			out = append(out, e)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

// TamperAuditForTest overwrites an audit entry in place. It exists only so
// tests can prove VerifyAuditChain catches edits; nothing else calls it.
func (m *Memory) TamperAuditForTest(id int64, f func(*AuditEntry)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.audit {
		if m.audit[i].ID == id {
			f(&m.audit[i])
			return nil
		}
	}
	return errors.New("no such entry")
}

// AddChange implements Store.
func (m *Memory) AddChange(_ context.Context, c Change) (Change, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c.ID = m.next()
	m.changes = append(m.changes, c)
	return c, nil
}

// ListChanges implements Store.
func (m *Memory) ListChanges(_ context.Context, start, end time.Time) ([]Change, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Change
	for _, c := range m.changes {
		if !c.At.Before(start) && !c.At.After(end) {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out, nil
}

// SaveReview implements Store.
func (m *Memory) SaveReview(_ context.Context, r Review) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.UpdatedAt.IsZero() {
		r.UpdatedAt = m.now().UTC()
	}
	m.reviews[r.IncidentID] = r
	return nil
}

// GetReview implements Store.
func (m *Memory) GetReview(_ context.Context, id int64) (Review, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.reviews[id]
	if !ok {
		return Review{}, ErrNotFound
	}
	return r, nil
}

// CreateStudySession implements Store.
func (m *Memory) CreateStudySession(_ context.Context, s StudySession) (StudySession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s.ID = m.next()
	if s.CreatedAt.IsZero() {
		s.CreatedAt = m.now().UTC()
	}
	m.sessions[s.ID] = s
	return s, nil
}

// StartStudySession implements Store. Only the first start counts.
func (m *Memory) StartStudySession(_ context.Context, id int64, at time.Time, incidentID *int64) (StudySession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok {
		return s, ErrNotFound
	}
	if s.StartedAt == nil {
		s.StartedAt = &at
		if incidentID != nil {
			s.IncidentID = incidentID
		}
		m.sessions[id] = s
	}
	return s, nil
}

// SubmitStudySession implements Store. A session can be submitted once.
func (m *Memory) SubmitStudySession(_ context.Context, id int64, answer string, at time.Time) (StudySession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok {
		return s, ErrNotFound
	}
	if s.SubmittedAt != nil {
		return s, ErrAlreadySubmitted
	}
	if s.StartedAt == nil {
		return s, ErrNotStarted
	}
	d := at.Sub(*s.StartedAt).Milliseconds()
	s.SubmittedAt, s.Answer, s.DurationMs = &at, answer, &d
	m.sessions[id] = s
	return s, nil
}

// GetStudySession implements Store.
func (m *Memory) GetStudySession(_ context.Context, id int64) (StudySession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	if !ok {
		return s, ErrNotFound
	}
	return s, nil
}

// ListStudySessions implements Store.
func (m *Memory) ListStudySessions(_ context.Context) ([]StudySession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []StudySession
	for _, s := range m.sessions {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// ErrAlreadySubmitted is returned when a study session is submitted twice.
var ErrAlreadySubmitted = errors.New("store: study session already submitted")

// ErrNotStarted is returned when a study session is submitted before it started.
var ErrNotStarted = errors.New("store: study session has not started")
