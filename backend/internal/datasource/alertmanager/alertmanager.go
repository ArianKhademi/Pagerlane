// Package alertmanager reads alerts and manages silences through the
// Alertmanager API v2.
package alertmanager

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/ArianKhademi/Pagerlane/backend/internal/conventions"
	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
)

func init() {
	ds.Register("alertmanager", func(cfg ds.Config, c *http.Client) (ds.DataSource, error) {
		if cfg.URL == "" {
			return nil, fmt.Errorf("alertmanager: url is required")
		}
		return New(cfg, c), nil
	})
}

// Adapter implements datasource.AlertsSource.
type Adapter struct{ ds.HTTPBase }

// New returns an Alertmanager adapter.
func New(cfg ds.Config, c *http.Client) *Adapter {
	return &Adapter{ds.HTTPBase{Cfg: cfg, Client: c}}
}

// Health implements DataSource.
func (a *Adapter) Health(ctx context.Context) error {
	return a.Do(ctx, http.MethodGet, "/api/v2/status", nil, nil, nil)
}

type gettableAlert struct {
	Fingerprint  string            `json:"fingerprint"`
	Labels       map[string]string `json:"labels"`
	Annotations  map[string]string `json:"annotations"`
	StartsAt     time.Time         `json:"startsAt"`
	EndsAt       time.Time         `json:"endsAt"`
	GeneratorURL string            `json:"generatorURL"`
	Status       struct {
		State      string   `json:"state"`
		SilencedBy []string `json:"silencedBy"`
	} `json:"status"`
}

// MatcherString renders a matcher in Alertmanager filter syntax.
func MatcherString(m ds.Matcher) string {
	op := "="
	switch {
	case m.IsRegex && m.IsEqual:
		op = "=~"
	case m.IsRegex && !m.IsEqual:
		op = "!~"
	case !m.IsRegex && !m.IsEqual:
		op = "!="
	}
	return m.Name + op + strconv.Quote(m.Value)
}

// Alerts implements AlertsSource.
func (a *Adapter) Alerts(ctx context.Context, filter []ds.Matcher, includeSilenced bool) ([]ds.Alert, error) {
	q := url.Values{
		"active":    {"true"},
		"silenced":  {strconv.FormatBool(includeSilenced)},
		"inhibited": {"false"},
	}
	for _, m := range filter {
		q.Add("filter", MatcherString(m))
	}
	var raw []gettableAlert
	if err := a.Do(ctx, http.MethodGet, "/api/v2/alerts", q, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]ds.Alert, 0, len(raw))
	for _, r := range raw {
		out = append(out, ds.Alert{
			Fingerprint:  r.Fingerprint,
			Name:         r.Labels["alertname"],
			State:        r.Status.State,
			Severity:     r.Labels["severity"],
			ServiceName:  r.Labels[conventions.LabelServiceName],
			Summary:      r.Annotations["summary"],
			Description:  r.Annotations["description"],
			Labels:       r.Labels,
			Annotations:  r.Annotations,
			StartsAt:     r.StartsAt,
			EndsAt:       r.EndsAt,
			GeneratorURL: r.GeneratorURL,
			SilencedBy:   r.Status.SilencedBy,
		})
	}
	return out, nil
}

type gettableSilence struct {
	ID        string       `json:"id"`
	Matchers  []ds.Matcher `json:"matchers"`
	StartsAt  time.Time    `json:"startsAt"`
	EndsAt    time.Time    `json:"endsAt"`
	CreatedBy string       `json:"createdBy"`
	Comment   string       `json:"comment"`
	Status    struct {
		State string `json:"state"`
	} `json:"status"`
}

// Silences implements AlertsSource.
func (a *Adapter) Silences(ctx context.Context) ([]ds.Silence, error) {
	var raw []gettableSilence
	if err := a.Do(ctx, http.MethodGet, "/api/v2/silences", nil, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]ds.Silence, 0, len(raw))
	for _, r := range raw {
		out = append(out, ds.Silence{
			ID: r.ID, Matchers: r.Matchers, StartsAt: r.StartsAt, EndsAt: r.EndsAt,
			CreatedBy: r.CreatedBy, Comment: r.Comment, State: r.Status.State,
		})
	}
	return out, nil
}

// CreateSilence implements AlertsSource.
func (a *Adapter) CreateSilence(ctx context.Context, s ds.Silence) (string, error) {
	if len(s.Matchers) == 0 {
		return "", fmt.Errorf("alertmanager: a silence needs at least one matcher")
	}
	if !s.EndsAt.After(s.StartsAt) {
		return "", fmt.Errorf("alertmanager: silence must end after it starts")
	}
	body, err := json.Marshal(map[string]any{
		"matchers":  s.Matchers,
		"startsAt":  s.StartsAt.UTC().Format(time.RFC3339),
		"endsAt":    s.EndsAt.UTC().Format(time.RFC3339),
		"createdBy": s.CreatedBy,
		"comment":   s.Comment,
	})
	if err != nil {
		return "", err
	}
	var resp struct {
		SilenceID string `json:"silenceID"`
	}
	if err := a.Do(ctx, http.MethodPost, "/api/v2/silences", nil, bytes.NewReader(body), &resp); err != nil {
		return "", err
	}
	return resp.SilenceID, nil
}
