// Package incident owns the incident lifecycle: opening from an alert, the
// responder flow (Detect, Diagnose, Mitigate, Review), roles and handoffs,
// notes, and the shared timeline.
package incident

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
	"github.com/ArianKhademi/Pagerlane/backend/internal/live"
	"github.com/ArianKhademi/Pagerlane/backend/internal/store"
)

// ErrInvalid marks a request the caller must fix.
var ErrInvalid = errors.New("invalid request")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// Service implements incident operations. Every change is written to the
// timeline and pushed to live viewers.
type Service struct {
	Store store.Store
	Hub   *live.Hub
	Now   func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// Record writes a timeline event and broadcasts it.
func (s *Service) Record(ctx context.Context, ev store.TimelineEvent) (store.TimelineEvent, error) {
	if ev.At.IsZero() {
		ev.At = s.now()
	}
	ev, err := s.Store.AddTimeline(ctx, ev)
	if err != nil {
		return ev, err
	}
	if s.Hub != nil {
		s.Hub.Publish(live.Event{Type: "timeline", IncidentID: ev.IncidentID, Payload: ev})
	}
	return ev, nil
}

func (s *Service) broadcastIncident(in store.Incident) {
	if s.Hub != nil {
		s.Hub.Publish(live.Event{Type: "incident", IncidentID: in.ID, Payload: in})
	}
}

// OpenFromAlert returns the open incident for an alert, creating it (and its
// first timeline entries) when there is none. The opener becomes incident
// commander of a new incident.
func (s *Service) OpenFromAlert(ctx context.Context, a ds.Alert, opener string) (store.Incident, bool, error) {
	if a.Fingerprint == "" {
		return store.Incident{}, false, invalid("alert has no fingerprint")
	}
	title := a.Summary
	if title == "" {
		title = a.Name
		if a.ServiceName != "" {
			title += " on " + a.ServiceName
		}
	}
	in, created, err := s.Store.OpenIncident(ctx, store.Incident{
		AlertFingerprint: a.Fingerprint,
		AlertName:        a.Name,
		ServiceName:      a.ServiceName,
		Severity:         a.Severity,
		Title:            title,
		Labels:           a.Labels,
		AlertStartsAt:    a.StartsAt.UTC(),
	})
	if err != nil || !created {
		return in, created, err
	}
	if _, err := s.Record(ctx, store.TimelineEvent{
		IncidentID: in.ID, At: a.StartsAt.UTC(), Kind: store.KindAlert, Actor: "alertmanager",
		Summary: fmt.Sprintf("Alert %s started firing", a.Name),
		Data:    map[string]any{"labels": a.Labels, "annotations": a.Annotations, "fingerprint": a.Fingerprint},
	}); err != nil {
		return in, created, err
	}
	if _, err := s.Record(ctx, store.TimelineEvent{
		IncidentID: in.ID, Kind: store.KindPhase, Actor: opener,
		Summary: fmt.Sprintf("%s opened the incident (phase: Detect)", nonEmpty(opener)),
		Data:    map[string]any{"phase": store.PhaseDetect},
	}); err != nil {
		return in, created, err
	}
	if opener != "" {
		if err := s.assign(ctx, in.ID, store.RoleCommander, opener, opener, ""); err != nil {
			return in, created, err
		}
	}
	return in, true, nil
}

func nonEmpty(s string) string {
	if s == "" {
		return "Someone"
	}
	return s
}

// RoleLabel is the display name of a role.
func RoleLabel(role string) string {
	switch role {
	case store.RoleCommander:
		return "Incident commander"
	case store.RoleResponder:
		return "Responder"
	case store.RoleCommunications:
		return "Communications"
	}
	return role
}

func (s *Service) assign(ctx context.Context, id int64, role, holder, by, note string) error {
	if err := s.Store.SetRole(ctx, store.RoleAssignment{IncidentID: id, Role: role, Holder: holder, AssignedBy: by, AssignedAt: s.now()}); err != nil {
		return err
	}
	summary := fmt.Sprintf("%s is now %s", holder, RoleLabel(role))
	data := map[string]any{"role": role, "holder": holder}
	if note != "" {
		data["handoff_note"] = note
	}
	if _, err := s.Record(ctx, store.TimelineEvent{IncidentID: id, Kind: store.KindRole, Actor: by, Summary: summary, Data: data}); err != nil {
		return err
	}
	if s.Hub != nil {
		roles, _ := s.Store.ListRoles(ctx, id)
		s.Hub.Publish(live.Event{Type: "roles", IncidentID: id, Payload: roles})
	}
	return nil
}

// AssignRole fills a role that nobody holds yet.
func (s *Service) AssignRole(ctx context.Context, id int64, role, holder, by string) error {
	if !slices.Contains(store.Roles, role) {
		return invalid("unknown role %q", role)
	}
	if strings.TrimSpace(holder) == "" {
		return invalid("say who takes the role")
	}
	roles, err := s.Store.ListRoles(ctx, id)
	if err != nil {
		return err
	}
	for _, r := range roles {
		if r.Role == role && r.Holder != "" {
			return invalid("%s is held by %s; use a handoff with a note instead", RoleLabel(role), r.Holder)
		}
	}
	return s.assign(ctx, id, role, strings.TrimSpace(holder), by, "")
}

// Handoff moves a held role to someone else. A handoff note is required so
// the next person knows the current state.
func (s *Service) Handoff(ctx context.Context, id int64, role, to, note, by string) error {
	if !slices.Contains(store.Roles, role) {
		return invalid("unknown role %q", role)
	}
	to, note = strings.TrimSpace(to), strings.TrimSpace(note)
	if to == "" {
		return invalid("say who the role goes to")
	}
	if len(note) < 10 {
		return invalid("a handoff note is required (at least 10 characters): what is known, what was tried, what is next")
	}
	roles, err := s.Store.ListRoles(ctx, id)
	if err != nil {
		return err
	}
	from := ""
	for _, r := range roles {
		if r.Role == role {
			from = r.Holder
		}
	}
	if from == to {
		return invalid("%s already holds %s", to, RoleLabel(role))
	}
	if err := s.Store.SetRole(ctx, store.RoleAssignment{IncidentID: id, Role: role, Holder: to, AssignedBy: by, AssignedAt: s.now()}); err != nil {
		return err
	}
	summary := fmt.Sprintf("%s handed %s to %s", nonEmpty(from), RoleLabel(role), to)
	if _, err := s.Record(ctx, store.TimelineEvent{IncidentID: id, Kind: store.KindRole, Actor: by, Summary: summary,
		Data: map[string]any{"role": role, "from": from, "holder": to, "handoff_note": note}}); err != nil {
		return err
	}
	if s.Hub != nil {
		roles, _ := s.Store.ListRoles(ctx, id)
		s.Hub.Publish(live.Event{Type: "roles", IncidentID: id, Payload: roles})
	}
	return nil
}

// AddNote adds a free-text note. Notes marked as follow-ups are listed in the
// review draft.
func (s *Service) AddNote(ctx context.Context, id int64, text, by string, followUp bool) (store.TimelineEvent, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return store.TimelineEvent{}, invalid("a note cannot be empty")
	}
	kind := store.KindNote
	if followUp {
		kind = store.KindFollowUp
	}
	return s.Record(ctx, store.TimelineEvent{IncidentID: id, Kind: kind, Actor: by, Summary: text})
}

func phaseIndex(p string) int { return slices.Index(store.Phases, p) }

// AdvancePhase moves the incident forward to phase. Moving backwards is
// refused so the flow stays explicit; repeating the current phase is a no-op.
func (s *Service) AdvancePhase(ctx context.Context, id int64, phase, by string) (store.Incident, error) {
	in, err := s.Store.GetIncident(ctx, id)
	if err != nil {
		return in, err
	}
	if phaseIndex(phase) < 0 {
		return in, invalid("unknown phase %q", phase)
	}
	if phaseIndex(phase) <= phaseIndex(in.Phase) {
		return in, nil
	}
	in.Phase = phase
	now := s.now()
	switch phase {
	case store.PhaseReview:
		if in.ResolvedAt == nil {
			in.ResolvedAt = &now
		}
		in.Status = store.StatusResolved
	}
	if err := s.Store.UpdateIncident(ctx, in); err != nil {
		return in, err
	}
	if _, err := s.Record(ctx, store.TimelineEvent{IncidentID: id, Kind: store.KindPhase, Actor: by,
		Summary: fmt.Sprintf("Phase moved to %s", PhaseLabel(phase)), Data: map[string]any{"phase": phase}}); err != nil {
		return in, err
	}
	s.broadcastIncident(in)
	return in, nil
}

// PhaseLabel is the display name of a phase.
func PhaseLabel(p string) string {
	if p == "" {
		return ""
	}
	return strings.ToUpper(p[:1]) + p[1:]
}

// SubmitRootCause records the responder's diagnosis and moves the incident to
// Diagnose (if it was still in Detect).
func (s *Service) SubmitRootCause(ctx context.Context, id int64, text, by string) (store.Incident, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return store.Incident{}, invalid("write the suspected root cause")
	}
	in, err := s.Store.GetIncident(ctx, id)
	if err != nil {
		return in, err
	}
	now := s.now()
	in.RootCause, in.RootCauseBy = text, by
	if in.DiagnosedAt == nil {
		in.DiagnosedAt = &now
	}
	if phaseIndex(in.Phase) < phaseIndex(store.PhaseDiagnose) {
		in.Phase = store.PhaseDiagnose
	}
	if err := s.Store.UpdateIncident(ctx, in); err != nil {
		return in, err
	}
	if _, err := s.Record(ctx, store.TimelineEvent{IncidentID: id, Kind: store.KindRootCause, Actor: by,
		Summary: "Root cause: " + text}); err != nil {
		return in, err
	}
	s.broadcastIncident(in)
	return in, nil
}

// MarkMitigated is called after a successful mitigating action.
func (s *Service) MarkMitigated(ctx context.Context, id int64, by string) (store.Incident, error) {
	in, err := s.Store.GetIncident(ctx, id)
	if err != nil {
		return in, err
	}
	changed := false
	if in.MitigatedAt == nil {
		now := s.now()
		in.MitigatedAt = &now
		changed = true
	}
	if in.Status == store.StatusOpen {
		in.Status = store.StatusMitigated
		changed = true
	}
	prevPhase := in.Phase
	if phaseIndex(in.Phase) < phaseIndex(store.PhaseMitigate) {
		in.Phase = store.PhaseMitigate
		changed = true
	}
	if !changed {
		return in, nil
	}
	if err := s.Store.UpdateIncident(ctx, in); err != nil {
		return in, err
	}
	if prevPhase != in.Phase {
		if _, err := s.Record(ctx, store.TimelineEvent{IncidentID: id, Kind: store.KindPhase, Actor: by,
			Summary: "Phase moved to Mitigate", Data: map[string]any{"phase": store.PhaseMitigate}}); err != nil {
			return in, err
		}
	}
	s.broadcastIncident(in)
	return in, nil
}

// SetImpactStart stores the start of the anomaly window once it is known.
func (s *Service) SetImpactStart(ctx context.Context, id int64, t time.Time) error {
	in, err := s.Store.GetIncident(ctx, id)
	if err != nil {
		return err
	}
	if in.ImpactStart != nil && in.ImpactStart.Equal(t) {
		return nil
	}
	t = t.UTC()
	in.ImpactStart = &t
	return s.Store.UpdateIncident(ctx, in)
}
