// Package api exposes Pagerlane's HTTP API (the BFF the React app calls).
package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/ArianKhademi/Pagerlane/backend/internal/actions"
	"github.com/ArianKhademi/Pagerlane/backend/internal/config"
	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
	"github.com/ArianKhademi/Pagerlane/backend/internal/flags"
	"github.com/ArianKhademi/Pagerlane/backend/internal/incident"
	"github.com/ArianKhademi/Pagerlane/backend/internal/live"
	"github.com/ArianKhademi/Pagerlane/backend/internal/review"
	"github.com/ArianKhademi/Pagerlane/backend/internal/scaler"
	"github.com/ArianKhademi/Pagerlane/backend/internal/store"
	"github.com/ArianKhademi/Pagerlane/backend/internal/study"
	"github.com/ArianKhademi/Pagerlane/backend/internal/telemetry"
)

// UserHeader carries the responder's display name. Pagerlane has no login in
// the demo; in production it sits behind the company's SSO proxy, which sets
// this header.
const UserHeader = "X-Pagerlane-User"

// Server wires the API.
type Server struct {
	Cfg       *config.Config
	Store     store.Store
	Registry  *ds.Registry
	Hub       *live.Hub
	Incidents *incident.Service
	Analyzer  *incident.Analyzer
	Actions   *actions.Service
	Flags     flags.Provider
	Scaler    scaler.Scaler
	Study     *study.Plan
	Metrics   *telemetry.Metrics
	Log       *slog.Logger
	StaticDir string
	Ping      func(context.Context) error
}

type apiError struct {
	Error string `json:"error"`
	Hint  string `json:"hint,omitempty"`
}

func (s *Server) fail(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	hint := ""
	switch {
	case errors.Is(err, store.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, incident.ErrInvalid), errors.Is(err, actions.ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, actions.ErrStale):
		status = http.StatusConflict
		hint = "Review the updated effect and confirm again."
	case errors.Is(err, actions.ErrUnavailable):
		status = http.StatusUnprocessableEntity
	case errors.Is(err, store.ErrAlreadySubmitted), errors.Is(err, store.ErrNotStarted):
		status = http.StatusConflict
	}
	if status == http.StatusInternalServerError && s.Log != nil {
		s.Log.ErrorContext(c.Request.Context(), "request failed", "path", c.FullPath(), "error", err.Error())
	}
	c.AbortWithStatusJSON(status, apiError{Error: err.Error(), Hint: hint})
}

// okJSON encodes before writing the status, so an unencodable value (for
// example a NaN float) becomes a logged 500 instead of an empty 200, which
// the UI shows as an endless "Loading the incident".
func (s *Server) okJSON(c *gin.Context, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		s.fail(c, fmt.Errorf("encode response: %w", err))
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", b)
}

func user(c *gin.Context) string { return strings.TrimSpace(c.GetHeader(UserHeader)) }

func idParam(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		c.AbortWithStatusJSON(http.StatusBadRequest, apiError{Error: "bad incident id"})
		return 0, false
	}
	return id, true
}

func bind(c *gin.Context, v any) bool {
	if err := c.ShouldBindJSON(v); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, apiError{Error: "bad request body: " + err.Error()})
		return false
	}
	return true
}

// Router builds the gin engine.
func (s *Server) Router() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery(), otelgin.Middleware(s.Cfg.ServiceName), s.accessLog())

	r.GET("/healthz", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) })
	r.GET("/readyz", s.ready)

	a := r.Group("/api")
	a.GET("/meta", s.meta)
	a.GET("/datasources/health", s.dsHealth)
	a.GET("/alerts", s.alerts)
	a.POST("/incidents", s.openIncident)
	a.GET("/incidents", s.listIncidents)
	a.GET("/incidents/:id", s.getIncident)
	a.GET("/incidents/:id/summary", s.getIncidentSummary)
	a.GET("/incidents/:id/focus", s.focus)
	a.GET("/incidents/:id/timeline", s.timeline)
	a.GET("/incidents/:id/events", s.events)
	a.POST("/incidents/:id/notes", s.addNote)
	a.POST("/incidents/:id/roles", s.assignRole)
	a.POST("/incidents/:id/handoff", s.handoff)
	a.POST("/incidents/:id/phase", s.phase)
	a.POST("/incidents/:id/root-cause", s.rootCause)
	a.GET("/incidents/:id/flags", s.incidentFlags)
	a.GET("/incidents/:id/review", s.getReview)
	a.PUT("/incidents/:id/review", s.saveReview)
	a.GET("/incidents/:id/review.md", s.exportReview)
	a.GET("/traces/:traceID", s.getTrace)
	a.POST("/actions/preview", s.previewAction)
	a.POST("/actions/execute", s.executeAction)
	a.GET("/audit", s.audit)

	a.GET("/study/plan", s.studyPlan)
	a.GET("/study/sessions", s.studySessions)
	a.GET("/study/sessions.csv", s.studyCSV)
	a.POST("/study/sessions", s.createStudySession)
	a.GET("/study/sessions/:sid", s.getStudySession)
	a.POST("/study/sessions/:sid/start", s.startStudySession)
	a.POST("/study/sessions/:sid/submit", s.submitStudySession)

	if s.StaticDir != "" {
		r.NoRoute(s.static)
	}
	return r
}

func (s *Server) accessLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		if s.Log == nil || c.FullPath() == "/healthz" {
			return
		}
		lvl := slog.LevelInfo
		if c.Writer.Status() >= 500 {
			lvl = slog.LevelError
		}
		s.Log.Log(c.Request.Context(), lvl, "http request", "method", c.Request.Method, "route", c.FullPath(),
			"status", c.Writer.Status(), "duration_ms", time.Since(start).Milliseconds())
	}
}

func (s *Server) static(c *gin.Context) {
	if strings.HasPrefix(c.Request.URL.Path, "/api/") {
		c.JSON(http.StatusNotFound, apiError{Error: "no such endpoint"})
		return
	}
	p := filepath.Join(s.StaticDir, filepath.Clean("/"+c.Request.URL.Path))
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		c.File(p)
		return
	}
	c.File(filepath.Join(s.StaticDir, "index.html"))
}

func (s *Server) ready(c *gin.Context) {
	if s.Ping != nil {
		if err := s.Ping(c.Request.Context()); err != nil {
			c.JSON(http.StatusServiceUnavailable, apiError{Error: "database: " + err.Error()})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) meta(c *gin.Context) {
	var sources []gin.H
	for _, d := range s.Registry.Sources() {
		var signals []string
		for _, sig := range []ds.Signal{ds.SignalMetrics, ds.SignalAlerts, ds.SignalTraces, ds.SignalLogs} {
			if s.Registry.Route(sig) == d.Name() {
				signals = append(signals, string(sig))
			}
		}
		sources = append(sources, gin.H{"name": d.Name(), "type": d.Type(), "routed_signals": signals})
	}
	scaleOK, scaleWhy := false, "No scaler configured."
	if s.Scaler != nil {
		scaleOK, scaleWhy = s.Scaler.Available()
	}
	c.JSON(http.StatusOK, gin.H{
		"environment":   s.Cfg.Environment,
		"version":       telemetry.Version,
		"datasources":   sources,
		"links":         s.Cfg.Links,
		"roles":         store.Roles,
		"phases":        store.Phases,
		"study_enabled": s.Cfg.Study.Enabled,
		"scale":         gin.H{"available": scaleOK, "reason": scaleWhy},
		"flags_enabled": s.Flags != nil,
	})
}

func (s *Server) dsHealth(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	out := []gin.H{}
	for _, d := range s.Registry.Sources() {
		err := d.Health(ctx)
		e := ""
		if err != nil {
			e = err.Error()
		}
		out = append(out, gin.H{"name": d.Name(), "type": d.Type(), "ok": err == nil, "error": e})
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) alerts(c *gin.Context) {
	am := s.Registry.Alerts()
	list, err := am.Alerts(c.Request.Context(), nil, true)
	if err != nil {
		c.JSON(http.StatusBadGateway, apiError{Error: err.Error(), Hint: "Pagerlane could not reach the alert source. Check that Alertmanager is running and routing.alerts in pagerlane.yaml points at it."})
		return
	}
	open, _ := s.Store.ListIncidents(c.Request.Context(), "")
	byFP := map[string]int64{}
	for _, in := range open {
		if in.Status != store.StatusResolved {
			byFP[in.AlertFingerprint] = in.ID
		}
	}
	type row struct {
		ds.Alert
		IncidentID int64 `json:"incident_id,omitempty"`
	}
	out := make([]row, 0, len(list))
	for _, a := range list {
		out = append(out, row{Alert: a, IncidentID: byFP[a.Fingerprint]})
	}
	slices.SortFunc(out, func(a, b row) int { return b.StartsAt.Compare(a.StartsAt) })
	c.JSON(http.StatusOK, out)
}

func (s *Server) openIncident(c *gin.Context) {
	var body struct {
		Fingerprint string `json:"fingerprint" binding:"required"`
	}
	if !bind(c, &body) {
		return
	}
	list, err := s.Registry.Alerts().Alerts(c.Request.Context(), nil, true)
	if err != nil {
		c.JSON(http.StatusBadGateway, apiError{Error: err.Error()})
		return
	}
	for _, a := range list {
		if a.Fingerprint == body.Fingerprint {
			in, created, err := s.Incidents.OpenFromAlert(c.Request.Context(), a, user(c))
			if err != nil {
				s.fail(c, err)
				return
			}
			status := http.StatusOK
			if created {
				status = http.StatusCreated
			}
			c.JSON(status, in)
			return
		}
	}
	c.JSON(http.StatusNotFound, apiError{Error: "that alert is no longer firing", Hint: "Refresh the alert list."})
}

func (s *Server) listIncidents(c *gin.Context) {
	list, err := s.Store.ListIncidents(c.Request.Context(), c.Query("status"))
	if err != nil {
		s.fail(c, err)
		return
	}
	if list == nil {
		list = []store.Incident{}
	}
	c.JSON(http.StatusOK, list)
}

func (s *Server) getIncident(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	v, err := s.Analyzer.Build(c.Request.Context(), id)
	if err != nil {
		s.fail(c, err)
		return
	}
	if s.Metrics != nil {
		s.Metrics.ViewDuration.Record(c.Request.Context(), float64(v.DurationMs))
	}
	s.okJSON(c, v)
}

func (s *Server) getIncidentSummary(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	in, err := s.Store.GetIncident(c.Request.Context(), id)
	if err != nil {
		s.fail(c, err)
		return
	}
	roles, _ := s.Store.ListRoles(c.Request.Context(), id)
	c.JSON(http.StatusOK, gin.H{"incident": in, "roles": roles, "viewers": s.Hub.Viewers(id)})
}

func parseTime(v string) (time.Time, error) {
	if v == "" {
		return time.Time{}, errors.New("missing time")
	}
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return t, nil
	}
	ms, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("bad time %q", v)
	}
	return time.UnixMilli(ms).UTC(), nil
}

func (s *Server) focus(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	in, err := s.Store.GetIncident(c.Request.Context(), id)
	if err != nil {
		s.fail(c, err)
		return
	}
	start, err1 := parseTime(c.Query("start"))
	end, err2 := parseTime(c.Query("end"))
	if err1 != nil || err2 != nil || !end.After(start) {
		c.JSON(http.StatusBadRequest, apiError{Error: "start and end are required and end must be after start"})
		return
	}
	svc := c.DefaultQuery("service", in.ServiceName)
	s.okJSON(c, s.Analyzer.Focus(c.Request.Context(), svc, start, end))
}

func (s *Server) timeline(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	tl, err := s.Store.ListTimeline(c.Request.Context(), id)
	if err != nil {
		s.fail(c, err)
		return
	}
	if tl == nil {
		tl = []store.TimelineEvent{}
	}
	c.JSON(http.StatusOK, tl)
}

// events streams live updates for one incident as Server-Sent Events.
func (s *Server) events(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if _, err := s.Store.GetIncident(c.Request.Context(), id); err != nil {
		s.fail(c, err)
		return
	}
	viewer := c.Query("viewer")
	ch, unsub := s.Hub.Subscribe(id, viewer)
	defer unsub()
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	c.Writer.Flush()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	write := func(ev live.Event) bool {
		b, _ := json.Marshal(ev)
		if _, err := fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", ev.Type, b); err != nil {
			return false
		}
		c.Writer.Flush()
		return true
	}
	write(live.Event{Type: "presence", IncidentID: id, Payload: s.Hub.Viewers(id)})
	for {
		select {
		case <-c.Request.Context().Done():
			return
		case ev, ok := <-ch:
			if !ok || !write(ev) {
				return
			}
		case <-ping.C:
			if _, err := io.WriteString(c.Writer, ": ping\n\n"); err != nil {
				return
			}
			c.Writer.Flush()
		}
	}
}

func requireUser(c *gin.Context) (string, bool) {
	u := user(c)
	if u == "" {
		c.AbortWithStatusJSON(http.StatusBadRequest, apiError{Error: "set your name first", Hint: "Pagerlane records who did what; enter your name in the top bar."})
		return "", false
	}
	return u, true
}

func (s *Server) addNote(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	u, ok := requireUser(c)
	if !ok {
		return
	}
	var body struct {
		Text     string `json:"text"`
		FollowUp bool   `json:"follow_up"`
	}
	if !bind(c, &body) {
		return
	}
	ev, err := s.Incidents.AddNote(c.Request.Context(), id, body.Text, u, body.FollowUp)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, ev)
}

func (s *Server) assignRole(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	u, ok := requireUser(c)
	if !ok {
		return
	}
	var body struct {
		Role   string `json:"role"`
		Holder string `json:"holder"`
	}
	if !bind(c, &body) {
		return
	}
	if err := s.Incidents.AssignRole(c.Request.Context(), id, body.Role, body.Holder, u); err != nil {
		s.fail(c, err)
		return
	}
	roles, _ := s.Store.ListRoles(c.Request.Context(), id)
	c.JSON(http.StatusOK, roles)
}

func (s *Server) handoff(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	u, ok := requireUser(c)
	if !ok {
		return
	}
	var body struct {
		Role string `json:"role"`
		To   string `json:"to"`
		Note string `json:"note"`
	}
	if !bind(c, &body) {
		return
	}
	if err := s.Incidents.Handoff(c.Request.Context(), id, body.Role, body.To, body.Note, u); err != nil {
		s.fail(c, err)
		return
	}
	roles, _ := s.Store.ListRoles(c.Request.Context(), id)
	c.JSON(http.StatusOK, roles)
}

func (s *Server) phase(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	u, ok := requireUser(c)
	if !ok {
		return
	}
	var body struct {
		Phase string `json:"phase"`
	}
	if !bind(c, &body) {
		return
	}
	in, err := s.Incidents.AdvancePhase(c.Request.Context(), id, body.Phase, u)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, in)
}

func (s *Server) rootCause(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	u, ok := requireUser(c)
	if !ok {
		return
	}
	var body struct {
		Text           string `json:"text"`
		StudySessionID int64  `json:"study_session_id"`
	}
	if !bind(c, &body) {
		return
	}
	// Take the submit time before any other work so study timings do not
	// include server processing.
	at := time.Now().UTC()
	in, err := s.Incidents.SubmitRootCause(c.Request.Context(), id, body.Text, u)
	if err != nil {
		s.fail(c, err)
		return
	}
	if s.Metrics != nil {
		s.Metrics.Diagnoses.Add(c.Request.Context(), 1)
	}
	resp := gin.H{"incident": in}
	if body.StudySessionID > 0 {
		sess, err := s.Store.SubmitStudySession(c.Request.Context(), body.StudySessionID, body.Text, at)
		if err != nil {
			resp["study_error"] = err.Error()
		} else {
			resp["study_session"] = sess
		}
	}
	c.JSON(http.StatusOK, resp)
}

// incidentFlags lists feature flags, putting the ones that changed shortly
// before the anomaly first: they are the likeliest rollback targets.
func (s *Server) incidentFlags(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if s.Flags == nil {
		c.JSON(http.StatusOK, gin.H{"flags": []flags.Flag{}, "available": false})
		return
	}
	in, err := s.Store.GetIncident(c.Request.Context(), id)
	if err != nil {
		s.fail(c, err)
		return
	}
	fl, err := s.Flags.List(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusBadGateway, apiError{Error: err.Error(), Hint: "The feature flag service is unreachable, so rollback is unavailable. Check flagd-ui."})
		return
	}
	since := in.AlertStartsAt.Add(-2 * time.Hour)
	changes, _ := s.Store.ListChanges(c.Request.Context(), since, time.Now().UTC())
	recent := map[string]store.Change{}
	for _, ch := range changes {
		if f, ok := ch.Data["flag"].(string); ok && ch.Kind == "flag" {
			recent[f] = ch
		}
	}
	type row struct {
		flags.Flag
		Suspect   bool       `json:"suspect"`
		ChangedAt *time.Time `json:"changed_at,omitempty"`
		Services  []string   `json:"services"`
	}
	out := make([]row, 0, len(fl))
	for _, f := range fl {
		r := row{Flag: f, Services: s.Cfg.Flags.Services[f.Key]}
		if ch, ok := recent[f.Key]; ok && f.DefaultVariant != "off" {
			t := ch.At
			r.Suspect, r.ChangedAt = true, &t
		}
		if f.DefaultVariant != "off" && slices.Contains(r.Services, in.ServiceName) {
			r.Suspect = true
		}
		out = append(out, r)
	}
	slices.SortStableFunc(out, func(a, b row) int {
		if a.Suspect != b.Suspect {
			if a.Suspect {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Key, b.Key)
	})
	c.JSON(http.StatusOK, gin.H{"flags": out, "available": true})
}

func (s *Server) previewAction(c *gin.Context) {
	var req actions.Request
	if !bind(c, &req) {
		return
	}
	p, err := s.Actions.Preview(c.Request.Context(), req)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, p)
}

func (s *Server) executeAction(c *gin.Context) {
	var body struct {
		actions.Request
		Token string `json:"token"`
	}
	if !bind(c, &body) {
		return
	}
	res, err := s.Actions.Execute(c.Request.Context(), body.Request, body.Token, user(c))
	if s.Metrics != nil && !errors.Is(err, actions.ErrInvalid) && !errors.Is(err, actions.ErrStale) {
		outcome := "succeeded"
		if err != nil {
			outcome = "failed"
		}
		s.Metrics.Actions.Add(c.Request.Context(), 1, metric.WithAttributes(
			attribute.String("action", body.Kind), attribute.String("outcome", outcome)))
	}
	if err != nil {
		if res.Audit.ID != 0 {
			// The action ran and failed; the failure is in the audit log.
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error(), "result": res})
			return
		}
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (s *Server) audit(c *gin.Context) {
	var inc *int64
	if v := c.Query("incident_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, apiError{Error: "bad incident_id"})
			return
		}
		inc = &n
	}
	entries, err := s.Store.ListAudit(c.Request.Context(), inc, 1000)
	if err != nil {
		s.fail(c, err)
		return
	}
	if entries == nil {
		entries = []store.AuditEntry{}
	}
	resp := gin.H{"entries": entries}
	if inc == nil {
		all, err := s.Store.ListAudit(c.Request.Context(), nil, 0)
		if err == nil {
			bad := store.VerifyAuditChain(all)
			resp["chain_ok"] = bad == 0
			resp["first_bad_id"] = bad
		}
	}
	c.JSON(http.StatusOK, resp)
}

func (s *Server) draft(ctx context.Context, id int64) (store.Review, bool, error) {
	if r, err := s.Store.GetReview(ctx, id); err == nil {
		return r, true, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return r, false, err
	}
	in, err := s.Store.GetIncident(ctx, id)
	if err != nil {
		return store.Review{}, false, err
	}
	tl, _ := s.Store.ListTimeline(ctx, id)
	roles, _ := s.Store.ListRoles(ctx, id)
	return store.Review{IncidentID: id, Markdown: review.Markdown(in, tl, roles)}, false, nil
}

func (s *Server) getReview(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	if c.Query("regenerate") == "1" {
		in, err := s.Store.GetIncident(c.Request.Context(), id)
		if err != nil {
			s.fail(c, err)
			return
		}
		tl, _ := s.Store.ListTimeline(c.Request.Context(), id)
		roles, _ := s.Store.ListRoles(c.Request.Context(), id)
		c.JSON(http.StatusOK, gin.H{"review": store.Review{IncidentID: id, Markdown: review.Markdown(in, tl, roles)},
			"saved": false, "facts": review.ComputeFacts(in, tl)})
		return
	}
	r, saved, err := s.draft(c.Request.Context(), id)
	if err != nil {
		s.fail(c, err)
		return
	}
	in, _ := s.Store.GetIncident(c.Request.Context(), id)
	tl, _ := s.Store.ListTimeline(c.Request.Context(), id)
	c.JSON(http.StatusOK, gin.H{"review": r, "saved": saved, "facts": review.ComputeFacts(in, tl)})
}

func (s *Server) saveReview(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	u, ok := requireUser(c)
	if !ok {
		return
	}
	var body struct {
		Markdown string `json:"markdown"`
	}
	if !bind(c, &body) {
		return
	}
	if strings.TrimSpace(body.Markdown) == "" {
		c.JSON(http.StatusBadRequest, apiError{Error: "the review is empty"})
		return
	}
	if err := s.Store.SaveReview(c.Request.Context(), store.Review{IncidentID: id, Markdown: body.Markdown, UpdatedBy: u}); err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) exportReview(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	r, _, err := s.draft(c.Request.Context(), id)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="incident-%d-review.md"`, id))
	c.Data(http.StatusOK, "text/markdown; charset=utf-8", []byte(r.Markdown))
}

func (s *Server) getTrace(c *gin.Context) {
	t, err := s.Registry.Traces().GetTrace(c.Request.Context(), c.Param("traceID"))
	if err != nil {
		c.JSON(http.StatusBadGateway, apiError{Error: err.Error(), Hint: "The trace may have aged out of the trace store, or the trace store is unreachable."})
		return
	}
	c.JSON(http.StatusOK, t)
}

// ---- usability study ----

func (s *Server) studyPlan(c *gin.Context) {
	if s.Study == nil {
		c.JSON(http.StatusOK, gin.H{"enabled": false})
		return
	}
	c.JSON(http.StatusOK, gin.H{"enabled": true, "scenarios": s.Study.Scenarios, "schedule": s.Study.Schedule})
}

func (s *Server) studySessions(c *gin.Context) {
	list, err := s.Store.ListStudySessions(c.Request.Context())
	if err != nil {
		s.fail(c, err)
		return
	}
	if list == nil {
		list = []store.StudySession{}
	}
	c.JSON(http.StatusOK, list)
}

// studyCSV exports sessions in the columns of docs/study/results-template.csv.
// The "correct" column is left for the facilitator to grade.
func (s *Server) studyCSV(c *gin.Context) {
	list, err := s.Store.ListStudySessions(c.Request.Context())
	if err != nil {
		s.fail(c, err)
		return
	}
	c.Header("Content-Disposition", `attachment; filename="study-sessions.csv"`)
	c.Header("Content-Type", "text/csv; charset=utf-8")
	w := csv.NewWriter(c.Writer)
	_ = w.Write(study.CSVHeader)
	for _, ss := range list {
		_ = w.Write(study.CSVRow(ss))
	}
	w.Flush()
}

func sid(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("sid"), 10, 64)
	if err != nil || id <= 0 {
		c.AbortWithStatusJSON(http.StatusBadRequest, apiError{Error: "bad session id"})
		return 0, false
	}
	return id, true
}

func (s *Server) createStudySession(c *gin.Context) {
	if s.Study == nil {
		c.JSON(http.StatusNotFound, apiError{Error: "the study harness is disabled", Hint: "Set study.enabled: true in pagerlane.yaml."})
		return
	}
	var body struct {
		Participant  string `json:"participant"`
		Scenario     string `json:"scenario"`
		Tool         string `json:"tool"`
		TaskPosition int    `json:"task_position"`
	}
	if !bind(c, &body) {
		return
	}
	if err := s.Study.Validate(body.Participant, body.Scenario, body.Tool, body.TaskPosition); err != nil {
		c.JSON(http.StatusBadRequest, apiError{Error: err.Error()})
		return
	}
	ss, err := s.Store.CreateStudySession(c.Request.Context(), store.StudySession{
		Participant: body.Participant, Scenario: body.Scenario, Tool: body.Tool, TaskPosition: body.TaskPosition})
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, ss)
}

func (s *Server) getStudySession(c *gin.Context) {
	id, ok := sid(c)
	if !ok {
		return
	}
	ss, err := s.Store.GetStudySession(c.Request.Context(), id)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, ss)
}

func (s *Server) startStudySession(c *gin.Context) {
	at := time.Now().UTC()
	id, ok := sid(c)
	if !ok {
		return
	}
	var body struct {
		IncidentID *int64 `json:"incident_id"`
	}
	_ = c.ShouldBindJSON(&body)
	ss, err := s.Store.StartStudySession(c.Request.Context(), id, at, body.IncidentID)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, ss)
}

func (s *Server) submitStudySession(c *gin.Context) {
	at := time.Now().UTC()
	id, ok := sid(c)
	if !ok {
		return
	}
	var body struct {
		Answer string `json:"answer"`
	}
	if !bind(c, &body) {
		return
	}
	if strings.TrimSpace(body.Answer) == "" {
		c.JSON(http.StatusBadRequest, apiError{Error: "write your root-cause answer before submitting"})
		return
	}
	ss, err := s.Store.SubmitStudySession(c.Request.Context(), id, strings.TrimSpace(body.Answer), at)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, ss)
}
