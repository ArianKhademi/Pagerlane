// Package changes watches for things that change system behaviour (feature
// flag flips and deploys) and for alerts resolving, and records them so the
// incident view can show recent changes next to the anomaly.
package changes

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/ArianKhademi/Pagerlane/backend/internal/conventions"
	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
	"github.com/ArianKhademi/Pagerlane/backend/internal/flags"
	"github.com/ArianKhademi/Pagerlane/backend/internal/incident"
	"github.com/ArianKhademi/Pagerlane/backend/internal/store"
)

// Watcher polls flags, service versions and alerts.
type Watcher struct {
	Store         store.Store
	Incidents     *incident.Service
	Flags         flags.Provider
	FlagServices  map[string][]string
	Metrics       ds.MetricsSource
	Alerts        ds.AlertsSource
	VersionsQuery string
	Interval      time.Duration
	Log           *slog.Logger
	Now           func() time.Time

	flagState    map[string]string
	versionState map[string]string
	resolved     map[int64]bool
}

func (w *Watcher) now() time.Time {
	if w.Now != nil {
		return w.Now().UTC()
	}
	return time.Now().UTC()
}

// Run polls until ctx is done.
func (w *Watcher) Run(ctx context.Context) {
	t := time.NewTicker(w.Interval)
	defer t.Stop()
	for {
		w.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick runs one poll of every source.
func (w *Watcher) Tick(ctx context.Context) {
	if w.flagState == nil {
		w.flagState, w.versionState, w.resolved = map[string]string{}, map[string]string{}, map[int64]bool{}
	}
	if w.Flags != nil {
		if err := w.pollFlags(ctx); err != nil && w.Log != nil {
			w.Log.WarnContext(ctx, "flag poll failed", "error", err)
		}
	}
	if w.Metrics != nil && w.VersionsQuery != "" {
		if err := w.pollVersions(ctx); err != nil && w.Log != nil {
			w.Log.WarnContext(ctx, "version poll failed", "error", err)
		}
	}
	if w.Alerts != nil {
		if err := w.pollAlerts(ctx); err != nil && w.Log != nil {
			w.Log.WarnContext(ctx, "alert poll failed", "error", err)
		}
	}
}

func (w *Watcher) pollFlags(ctx context.Context) error {
	fs, err := w.Flags.List(ctx)
	if err != nil {
		return err
	}
	first := len(w.flagState) == 0
	for _, f := range fs {
		prev, known := w.flagState[f.Key]
		w.flagState[f.Key] = f.DefaultVariant
		svc := ""
		if s := w.FlagServices[f.Key]; len(s) > 0 {
			svc = s[0]
		}
		if first && f.DefaultVariant != "" && f.DefaultVariant != "off" {
			// A flag already on when Pagerlane starts watching: the flip
			// time is unknown, but responders should still see it.
			if err := w.recordAlreadyOn(ctx, f.Key, f.DefaultVariant, svc); err != nil {
				return err
			}
			continue
		}
		if first || !known || prev == f.DefaultVariant {
			continue
		}
		if dup, err := w.madeByPagerlane(ctx, f.Key, f.DefaultVariant); err != nil {
			return err
		} else if dup {
			continue
		}
		if _, err := w.Store.AddChange(ctx, store.Change{
			At: w.now(), Kind: "flag", ServiceName: svc, Source: "flagd",
			Summary: fmt.Sprintf("Feature flag %s changed from %q to %q", f.Key, prev, f.DefaultVariant),
			Data:    map[string]any{"flag": f.Key, "from": prev, "to": f.DefaultVariant},
		}); err != nil {
			return err
		}
	}
	return nil
}

// madeByPagerlane reports whether Pagerlane itself recorded this flip (a
// rollback action) since the previous poll, so it is not listed twice.
func (w *Watcher) madeByPagerlane(ctx context.Context, key, variant string) (bool, error) {
	now := w.now()
	window := 2 * w.Interval
	if window < 2*time.Minute {
		window = 2 * time.Minute
	}
	recent, err := w.Store.ListChanges(ctx, now.Add(-window), now)
	if err != nil {
		return false, err
	}
	for _, c := range recent {
		if c.Source == "pagerlane" && c.Data["flag"] == key && c.Data["to"] == variant {
			return true, nil
		}
	}
	return false, nil
}

// recordAlreadyOn records a flag found on at startup, unless the latest
// recorded change for that flag already says it is in this variant (so a
// restart does not add a duplicate).
func (w *Watcher) recordAlreadyOn(ctx context.Context, key, variant, svc string) error {
	now := w.now()
	recent, err := w.Store.ListChanges(ctx, now.Add(-7*24*time.Hour), now)
	if err != nil {
		return err
	}
	for i := len(recent) - 1; i >= 0; i-- {
		c := recent[i]
		if c.Kind != "flag" || c.Data["flag"] != key {
			continue
		}
		if c.Data["to"] == variant {
			return nil
		}
		break
	}
	_, err = w.Store.AddChange(ctx, store.Change{
		At: now, Kind: "flag", ServiceName: svc, Source: "flagd",
		Summary: fmt.Sprintf("Feature flag %s is %q when Pagerlane started watching; when it was set is unknown", key, variant),
		Data:    map[string]any{"flag": key, "to": variant, "flip_time_known": false},
	})
	return err
}

func (w *Watcher) pollVersions(ctx context.Context) error {
	samples, err := w.Metrics.Query(ctx, w.VersionsQuery, w.now())
	if err != nil {
		return err
	}
	first := len(w.versionState) == 0
	for _, s := range samples {
		svc := s.Labels[conventions.LabelServiceName]
		ver := s.Labels["service_version"]
		if svc == "" || ver == "" {
			continue
		}
		prev, known := w.versionState[svc]
		if known && prev >= ver && prev != ver {
			// Several versions can be live during a rollout; keep the newest
			// seen so a rollout is reported once.
			continue
		}
		w.versionState[svc] = ver
		if first || !known || prev == ver {
			continue
		}
		if _, err := w.Store.AddChange(ctx, store.Change{
			At: w.now(), Kind: "deploy", ServiceName: svc, Source: "prometheus",
			Summary: fmt.Sprintf("%s deployed %s=%s (was %s)", svc, conventions.AttrServiceVersion, ver, prev),
			Data:    map[string]any{"from": prev, "to": ver},
		}); err != nil {
			return err
		}
	}
	return nil
}

func (w *Watcher) pollAlerts(ctx context.Context) error {
	open, err := w.Store.ListIncidents(ctx, "")
	if err != nil {
		return err
	}
	firing, err := w.Alerts.Alerts(ctx, nil, true)
	if err != nil {
		return err
	}
	active := map[string]bool{}
	for _, a := range firing {
		active[a.Fingerprint] = true
	}
	for _, in := range open {
		if in.Status == store.StatusResolved || w.resolved[in.ID] {
			continue
		}
		if active[in.AlertFingerprint] {
			continue
		}
		w.resolved[in.ID] = true
		if alreadyRecorded(ctx, w.Store, in.ID) {
			continue
		}
		if _, err := w.Incidents.Record(ctx, store.TimelineEvent{IncidentID: in.ID, Kind: store.KindAlert,
			Actor: "alertmanager", Summary: fmt.Sprintf("Alert %s is no longer firing", in.AlertName),
			Data: map[string]any{"fingerprint": in.AlertFingerprint, "state": "resolved"}}); err != nil {
			return err
		}
	}
	return nil
}

func alreadyRecorded(ctx context.Context, s store.Store, id int64) bool {
	tl, err := s.ListTimeline(ctx, id)
	if err != nil {
		return false
	}
	for _, ev := range tl {
		if ev.Kind == store.KindAlert && ev.Data["state"] == "resolved" {
			return true
		}
	}
	return false
}
