// Package actions runs mitigation actions behind an explicit confirmation.
//
// Every action is two calls. Preview reads current state and returns the
// exact effect, the blast radius, how to undo it, and a short-lived
// confirmation token bound to both the request and the state it was computed
// from. Execute recomputes the preview and refuses to run if the token does
// not match, so a responder can never run an action whose effect differs from
// the one they confirmed (for example because someone else already flipped
// the flag). Both the request and the outcome are appended to the audit log
// and the incident timeline.
package actions

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ArianKhademi/Pagerlane/backend/internal/conventions"
	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
	"github.com/ArianKhademi/Pagerlane/backend/internal/datasource/alertmanager"
	"github.com/ArianKhademi/Pagerlane/backend/internal/flags"
	"github.com/ArianKhademi/Pagerlane/backend/internal/incident"
	"github.com/ArianKhademi/Pagerlane/backend/internal/scaler"
	"github.com/ArianKhademi/Pagerlane/backend/internal/store"
)

// Action kinds.
const (
	KindFlagRollback = "flag_rollback"
	KindScale        = "scale"
	KindSilence      = "silence"
)

var (
	// ErrInvalid marks a request the caller must fix.
	ErrInvalid = errors.New("invalid action")
	// ErrStale means state changed after the preview; preview again.
	ErrStale = errors.New("the confirmation no longer matches the current state; review the new effect and confirm again")
	// ErrUnavailable means the action cannot run in this environment.
	ErrUnavailable = errors.New("action unavailable")
)

// Request names an action and its parameters.
type Request struct {
	Kind       string         `json:"kind"`
	IncidentID int64          `json:"incident_id"`
	Params     map[string]any `json:"params"`
}

// Preview is what the confirmation dialog shows.
type Preview struct {
	Kind        string    `json:"kind"`
	Title       string    `json:"title"`
	Effect      string    `json:"effect"`
	BlastRadius string    `json:"blast_radius"`
	Affected    []string  `json:"affected"`
	Undo        string    `json:"undo"`
	Mitigates   bool      `json:"mitigates"`
	Available   bool      `json:"available"`
	Reason      string    `json:"unavailable_reason,omitempty"`
	Token       string    `json:"token,omitempty"`
	ExpiresAt   time.Time `json:"expires_at"`
	state       string
}

// Result is returned after Execute.
type Result struct {
	Preview  Preview          `json:"preview"`
	Audit    store.AuditEntry `json:"audit"`
	Incident store.Incident   `json:"incident"`
	Detail   map[string]any   `json:"detail"`
}

// Service runs actions.
type Service struct {
	Store     store.Store
	Incidents *incident.Service
	Flags     flags.Provider
	Alerts    ds.AlertsSource
	Scaler    scaler.Scaler
	// FlagServices maps a flag key to the services that evaluate it, for the
	// blast radius. Unknown flags are reported as "every service that
	// evaluates <flag>".
	FlagServices map[string][]string
	Environment  string
	Secret       []byte
	TokenTTL     time.Duration
	Now          func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) ttl() time.Duration {
	if s.TokenTTL > 0 {
		return s.TokenTTL
	}
	return 2 * time.Minute
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

func paramString(p map[string]any, key string) string {
	v, _ := p[key].(string)
	return strings.TrimSpace(v)
}

func paramInt(p map[string]any, key string, def int) (int, error) {
	switch v := p[key].(type) {
	case nil:
		return def, nil
	case float64:
		if v != float64(int(v)) {
			return 0, invalid("%s must be a whole number", key)
		}
		return int(v), nil
	case int:
		return v, nil
	case string:
		n, err := strconv.Atoi(v)
		if err != nil {
			return 0, invalid("%s must be a whole number", key)
		}
		return n, nil
	}
	return 0, invalid("%s must be a whole number", key)
}

// token binds the request, the observed state and the expiry.
func (s *Service) token(req Request, state string, exp time.Time) string {
	canon, _ := json.Marshal(struct {
		Kind     string         `json:"k"`
		Incident int64          `json:"i"`
		Params   map[string]any `json:"p"`
		State    string         `json:"s"`
		Exp      int64          `json:"e"`
	}{req.Kind, req.IncidentID, req.Params, state, exp.Unix()})
	mac := hmac.New(sha256.New, s.Secret)
	mac.Write(canon)
	return strconv.FormatInt(exp.Unix(), 10) + "." + hex.EncodeToString(mac.Sum(nil))
}

// Preview computes the effect of a request without running it.
func (s *Service) Preview(ctx context.Context, req Request) (Preview, error) {
	if req.IncidentID == 0 {
		return Preview{}, invalid("actions run inside an incident")
	}
	if req.Params == nil {
		req.Params = map[string]any{}
	}
	in, err := s.Store.GetIncident(ctx, req.IncidentID)
	if err != nil {
		return Preview{}, err
	}
	var p Preview
	switch req.Kind {
	case KindFlagRollback:
		p, err = s.previewFlag(ctx, req)
	case KindScale:
		p, err = s.previewScale(ctx, req)
	case KindSilence:
		p, err = s.previewSilence(ctx, req, in)
	default:
		return Preview{}, invalid("unknown action %q", req.Kind)
	}
	if err != nil {
		return p, err
	}
	p.Kind = req.Kind
	if p.Available {
		p.ExpiresAt = s.now().Add(s.ttl()).Truncate(time.Second)
		p.Token = s.token(req, p.state, p.ExpiresAt)
	}
	return p, nil
}

func (s *Service) previewFlag(ctx context.Context, req Request) (Preview, error) {
	key := paramString(req.Params, "flag")
	if key == "" {
		return Preview{}, invalid("choose a feature flag")
	}
	if s.Flags == nil {
		return Preview{Available: false, Reason: "No feature flag provider is configured."}, nil
	}
	all, err := s.Flags.List(ctx)
	if err != nil {
		return Preview{}, fmt.Errorf("reading feature flags: %w", err)
	}
	var f *flags.Flag
	for i := range all {
		if all[i].Key == key {
			f = &all[i]
		}
	}
	if f == nil {
		return Preview{}, invalid("feature flag %q does not exist", key)
	}
	target := paramString(req.Params, "variant")
	if target == "" {
		target = "off"
	}
	if !slices.Contains(f.Variants, target) {
		return Preview{}, invalid("flag %s has no variant %q (variants: %s)", key, target, strings.Join(f.Variants, ", "))
	}
	if f.DefaultVariant == target {
		return Preview{}, invalid("flag %s is already %q; nothing to roll back", key, target)
	}
	services := s.FlagServices[key]
	radius := fmt.Sprintf("Every request in %s=%s that evaluates %s", conventions.AttrDeploymentEnvironment, s.env(), key)
	if len(services) > 0 {
		radius += fmt.Sprintf(", in %d service(s): %s", len(services), strings.Join(services, ", "))
	}
	radius += ". flagd pushes the change to connected services within seconds."
	return Preview{
		Title:       fmt.Sprintf("Roll back feature flag %s", key),
		Effect:      fmt.Sprintf("Change feature flag %s from %q to %q.", key, f.DefaultVariant, target),
		BlastRadius: radius,
		Affected:    services,
		Undo:        fmt.Sprintf("Set %s back to %q.", key, f.DefaultVariant),
		Mitigates:   true,
		Available:   true,
		state:       "flag:" + key + "=" + f.DefaultVariant,
	}, nil
}

func (s *Service) env() string {
	if s.Environment == "" {
		return "unknown"
	}
	return s.Environment
}

func (s *Service) previewScale(ctx context.Context, req Request) (Preview, error) {
	svc := paramString(req.Params, "service")
	if svc == "" {
		return Preview{}, invalid("choose a service")
	}
	replicas, err := paramInt(req.Params, "replicas", -1)
	if err != nil {
		return Preview{}, err
	}
	if replicas < 0 || replicas > 50 {
		return Preview{}, invalid("replicas must be between 0 and 50")
	}
	if s.Scaler == nil {
		return Preview{Title: "Scale " + svc, Available: false, Reason: "No scaler is configured."}, nil
	}
	if ok, why := s.Scaler.Available(); !ok {
		return Preview{Title: "Scale " + svc, Available: false, Reason: why}, nil
	}
	cur, err := s.Scaler.Replicas(ctx, svc)
	if err != nil {
		return Preview{}, fmt.Errorf("reading replicas for %s: %w", svc, err)
	}
	if cur == replicas {
		return Preview{}, invalid("%s already runs %d replica(s)", svc, replicas)
	}
	radius := fmt.Sprintf("Only %s=%s. ", conventions.AttrServiceName, svc)
	if replicas == 0 {
		radius += "Scaling to 0 stops the service: every caller of it will fail."
	} else if replicas < cur {
		radius += "Fewer replicas means less capacity: in-flight requests on removed pods are cut off."
	} else {
		radius += "New pods take time to become ready; the load is unchanged until they do."
	}
	return Preview{
		Title:       "Scale " + svc,
		Effect:      fmt.Sprintf("Change %s from %d to %d replica(s).", svc, cur, replicas),
		BlastRadius: radius,
		Affected:    []string{svc},
		Undo:        fmt.Sprintf("Scale %s back to %d replica(s).", svc, cur),
		Mitigates:   true,
		Available:   true,
		state:       fmt.Sprintf("replicas:%s=%d", svc, cur),
	}, nil
}

// silenceMatchers returns the matchers for a silence: explicit ones from
// params, or alertname and service_name from the incident's alert.
func silenceMatchers(req Request, in store.Incident) ([]ds.Matcher, error) {
	if raw, ok := req.Params["matchers"].(map[string]any); ok && len(raw) > 0 {
		var ms []ds.Matcher
		for k, v := range raw {
			sv, ok := v.(string)
			if !ok || sv == "" {
				return nil, invalid("matcher %s needs a value", k)
			}
			ms = append(ms, ds.Matcher{Name: k, Value: sv, IsEqual: true})
		}
		sort.Slice(ms, func(i, j int) bool { return ms[i].Name < ms[j].Name })
		return ms, nil
	}
	ms := []ds.Matcher{{Name: "alertname", Value: in.AlertName, IsEqual: true}}
	if in.ServiceName != "" {
		ms = append(ms, ds.Matcher{Name: conventions.LabelServiceName, Value: in.ServiceName, IsEqual: true})
	}
	return ms, nil
}

func (s *Service) previewSilence(ctx context.Context, req Request, in store.Incident) (Preview, error) {
	if s.Alerts == nil {
		return Preview{Title: "Silence alert", Available: false, Reason: "No alert source is configured."}, nil
	}
	mins, err := paramInt(req.Params, "duration_minutes", 60)
	if err != nil {
		return Preview{}, err
	}
	if mins < 5 || mins > 24*60 {
		return Preview{}, invalid("silence for between 5 minutes and 24 hours")
	}
	ms, err := silenceMatchers(req, in)
	if err != nil {
		return Preview{}, err
	}
	matching, err := s.Alerts.Alerts(ctx, ms, true)
	if err != nil {
		return Preview{}, fmt.Errorf("reading alerts: %w", err)
	}
	var parts, names []string
	for _, m := range ms {
		parts = append(parts, alertmanager.MatcherString(m))
	}
	svcSet := map[string]bool{}
	for _, a := range matching {
		names = append(names, a.Fingerprint)
		if a.ServiceName != "" {
			svcSet[a.ServiceName] = true
		}
	}
	sort.Strings(names)
	var svcs []string
	for k := range svcSet {
		svcs = append(svcs, k)
	}
	sort.Strings(svcs)
	end := s.now().Add(time.Duration(mins) * time.Minute)
	radius := fmt.Sprintf("%d alert(s) match right now", len(matching))
	if len(svcs) > 0 {
		radius += " across " + strings.Join(svcs, ", ")
	}
	radius += ". Any new alert with the same labels is also silenced until the silence ends. Silencing hides notifications; it does not fix anything."
	return Preview{
		Title:       "Silence alert",
		Effect:      fmt.Sprintf("Alertmanager stops notifying for alerts matching {%s} for %d minutes (until %s UTC).", strings.Join(parts, ", "), mins, end.Format("15:04")),
		BlastRadius: radius,
		Affected:    svcs,
		Undo:        "Expire the silence in Alertmanager.",
		Mitigates:   false,
		Available:   true,
		state:       "alerts:" + strings.Join(names, ","),
	}, nil
}

func incidentPtr(id int64) *int64 { return &id }

// Execute runs a previewed action. actor must be non-empty.
func (s *Service) Execute(ctx context.Context, req Request, token, actor string) (Result, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return Result{}, invalid("say who you are before running an action")
	}
	if req.Params == nil {
		req.Params = map[string]any{}
	}
	if token == "" {
		return Result{}, invalid("confirm the action first")
	}
	expStr, _, _ := strings.Cut(token, ".")
	expUnix, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil {
		return Result{}, invalid("malformed confirmation token")
	}
	exp := time.Unix(expUnix, 0).UTC()
	if s.now().After(exp) {
		return Result{}, fmt.Errorf("%w (the confirmation expired)", ErrStale)
	}
	p, err := s.Preview(ctx, req)
	if err != nil {
		// A preview error after confirmation (e.g. the flag is already off)
		// means state moved on.
		if errors.Is(err, ErrInvalid) {
			return Result{}, fmt.Errorf("%w: %v", ErrStale, err)
		}
		return Result{}, err
	}
	if !p.Available {
		return Result{}, fmt.Errorf("%w: %s", ErrUnavailable, p.Reason)
	}
	if !hmac.Equal([]byte(token), []byte(s.token(req, p.state, exp))) {
		return Result{}, ErrStale
	}
	target := targetOf(req)
	base := store.AuditEntry{
		Actor: actor, Action: req.Kind, Target: target, Params: req.Params,
		Effect: p.Effect, BlastRadius: p.BlastRadius, IncidentID: incidentPtr(req.IncidentID),
	}
	reqEntry := base
	reqEntry.Outcome = store.OutcomeRequested
	reqEntry.At = s.now()
	if _, err := s.Store.AppendAudit(ctx, reqEntry); err != nil {
		return Result{}, fmt.Errorf("writing audit log (action not run): %w", err)
	}

	detail, runErr := s.run(ctx, req, actor)

	out := base
	out.At = s.now()
	out.Outcome = store.OutcomeSucceeded
	if runErr != nil {
		out.Outcome = store.OutcomeFailed
		out.Error = runErr.Error()
	}
	entry, err := s.Store.AppendAudit(ctx, out)
	if err != nil {
		return Result{}, fmt.Errorf("action %s but the audit log write failed: %w", out.Outcome, err)
	}
	summary := p.Effect
	if runErr != nil {
		summary = "FAILED: " + p.Effect + " (" + runErr.Error() + ")"
	}
	data := map[string]any{"kind": req.Kind, "params": req.Params, "outcome": out.Outcome, "audit_id": entry.ID,
		"blast_radius": p.BlastRadius, "undo": p.Undo}
	for k, v := range detail {
		data[k] = v
	}
	if _, err := s.Incidents.Record(ctx, store.TimelineEvent{IncidentID: req.IncidentID, Kind: store.KindAction,
		Actor: actor, Summary: summary, Data: data}); err != nil {
		return Result{}, err
	}
	if runErr != nil {
		return Result{Preview: p, Audit: entry, Detail: detail}, runErr
	}
	if req.Kind == KindFlagRollback {
		_, _ = s.Store.AddChange(ctx, store.Change{At: out.At, Kind: "flag", Summary: p.Effect, Source: "pagerlane",
			ServiceName: strings.Join(p.Affected, ","), Data: map[string]any{"flag": target, "actor": actor, "to": flagVariant(req)}})
	}
	in, _ := s.Store.GetIncident(ctx, req.IncidentID)
	if p.Mitigates {
		if in, err = s.Incidents.MarkMitigated(ctx, req.IncidentID, actor); err != nil {
			return Result{}, err
		}
	}
	return Result{Preview: p, Audit: entry, Incident: in, Detail: detail}, nil
}

func targetOf(req Request) string {
	switch req.Kind {
	case KindFlagRollback:
		return paramString(req.Params, "flag")
	case KindScale:
		return paramString(req.Params, "service")
	case KindSilence:
		return fmt.Sprintf("incident:%d", req.IncidentID)
	}
	return ""
}

func (s *Service) run(ctx context.Context, req Request, actor string) (map[string]any, error) {
	switch req.Kind {
	case KindFlagRollback:
		v := paramString(req.Params, "variant")
		if v == "" {
			v = "off"
		}
		return nil, s.Flags.SetDefaultVariant(ctx, paramString(req.Params, "flag"), v)
	case KindScale:
		n, _ := paramInt(req.Params, "replicas", -1)
		return nil, s.Scaler.Scale(ctx, paramString(req.Params, "service"), n)
	case KindSilence:
		in, err := s.Store.GetIncident(ctx, req.IncidentID)
		if err != nil {
			return nil, err
		}
		ms, err := silenceMatchers(req, in)
		if err != nil {
			return nil, err
		}
		mins, _ := paramInt(req.Params, "duration_minutes", 60)
		comment := paramString(req.Params, "comment")
		if comment == "" {
			comment = fmt.Sprintf("Silenced from Pagerlane incident #%d", req.IncidentID)
		}
		now := s.now()
		id, err := s.Alerts.CreateSilence(ctx, ds.Silence{Matchers: ms, StartsAt: now,
			EndsAt: now.Add(time.Duration(mins) * time.Minute), CreatedBy: actor, Comment: comment})
		return map[string]any{"silence_id": id}, err
	}
	return nil, invalid("unknown action %q", req.Kind)
}

// flagVariant is the variant a flag_rollback request sets.
func flagVariant(req Request) string {
	if v := paramString(req.Params, "variant"); v != "" {
		return v
	}
	return "off"
}
