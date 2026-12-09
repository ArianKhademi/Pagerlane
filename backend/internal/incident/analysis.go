package incident

import (
	"regexp"
	"sort"
	"strings"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
	"github.com/ArianKhademi/Pagerlane/backend/internal/store"
)

// Window is the time range the incident view shows. The anomaly window is
// highlighted on every chart.
type Window struct {
	Start         time.Time     `json:"start"`
	End           time.Time     `json:"end"`
	AnomalyStart  time.Time     `json:"anomaly_start"`
	AnomalyEnd    time.Time     `json:"anomaly_end"`
	Step          time.Duration `json:"step_ns"`
	AnomalySource string        `json:"anomaly_source"`
	Threshold     float64       `json:"threshold"`
	Baseline      float64       `json:"baseline"`
}

// TimeRange is a closed time interval.
type TimeRange struct{ From, To time.Time }

func inAny(t time.Time, rs []TimeRange) bool {
	for _, r := range rs {
		if !t.Before(r.From) && !t.After(r.To) {
			return true
		}
	}
	return false
}

// EarlierIncidents returns the periods of other incidents on the same
// service, padded by margin on both sides, so the baseline is not computed
// from a previous fault (for example the previous task in a study session).
func EarlierIncidents(all []store.Incident, self store.Incident, now time.Time, margin time.Duration) []TimeRange {
	var out []TimeRange
	for _, in := range all {
		if in.ID == self.ID || in.ServiceName != self.ServiceName || !in.AlertStartsAt.Before(self.AlertStartsAt) {
			continue
		}
		from := in.AlertStartsAt
		if in.ImpactStart != nil && in.ImpactStart.Before(from) {
			from = *in.ImpactStart
		}
		to := now
		if in.MitigatedAt != nil {
			to = *in.MitigatedAt
		} else if in.ResolvedAt != nil {
			to = *in.ResolvedAt
		}
		out = append(out, TimeRange{From: from.Add(-margin), To: to.Add(margin)})
	}
	return out
}

// InitialWindow is the default time range for an incident: from LeadTime
// before the alert started until now (or shortly after resolution).
func InitialWindow(alertStart, now time.Time, resolved *time.Time, lead time.Duration) Window {
	end := now
	if resolved != nil && resolved.Add(10*time.Minute).Before(now) {
		end = resolved.Add(10 * time.Minute)
	}
	start := alertStart.Add(-lead)
	if end.Sub(start) > 6*time.Hour {
		start = end.Add(-6 * time.Hour)
	}
	return Window{Start: start, End: end, AnomalyStart: alertStart, AnomalyEnd: end, Step: StepFor(start, end), AnomalySource: "alert"}
}

// StepFor picks a query step giving about 120 points, at least 15s.
func StepFor(start, end time.Time) time.Duration {
	step := end.Sub(start) / 120
	if step < 15*time.Second {
		step = 15 * time.Second
	}
	return step.Round(time.Second)
}

func median(vs []float64) float64 {
	if len(vs) == 0 {
		return 0
	}
	c := append([]float64(nil), vs...)
	sort.Float64s(c)
	m := len(c) / 2
	if len(c)%2 == 1 {
		return c[m]
	}
	return (c[m-1] + c[m]) / 2
}

// DetectAnomaly refines a window from an error-ratio series. The baseline is
// the median ratio before alertStart-gap. A point is anomalous when it is
// above max(minRatio, baseline*factor). The anomaly starts at the earliest
// point of the anomalous run that contains (or ends just before) the alert
// start, and ends at the last anomalous point (or the window end if still
// anomalous). If the series never crosses the threshold near the alert, the
// alert start is kept and AnomalySource stays "alert".
func DetectAnomaly(w Window, pts []ds.Point, alertStart time.Time, gap time.Duration, minRatio, factor float64, exclude ...TimeRange) Window {
	if len(pts) == 0 {
		return w
	}
	var base []float64
	for _, p := range pts {
		if p.T.Before(alertStart.Add(-gap)) && !inAny(p.T, exclude) {
			base = append(base, p.V)
		}
	}
	b := median(base)
	th := b * factor
	if th < minRatio {
		th = minRatio
	}
	w.Baseline, w.Threshold = b, th
	// Index of the last point at or before the alert start.
	idx := -1
	for i, p := range pts {
		if !p.T.After(alertStart) {
			idx = i
		}
	}
	if idx < 0 {
		idx = 0
	}
	// Find an anomalous point at or just before/after the alert start.
	anchor := -1
	for i := idx; i >= 0 && i >= idx-3; i-- {
		if pts[i].V > th {
			anchor = i
			break
		}
	}
	if anchor < 0 {
		for i := idx + 1; i < len(pts) && i <= idx+3; i++ {
			if pts[i].V > th {
				anchor = i
				break
			}
		}
	}
	if anchor < 0 {
		return w
	}
	first := anchor
	for first > 0 && pts[first-1].V > th {
		first--
	}
	last := anchor
	for last < len(pts)-1 && pts[last+1].V > th {
		last++
	}
	w.AnomalyStart = pts[first].T
	if last == len(pts)-1 {
		w.AnomalyEnd = w.End
	} else {
		w.AnomalyEnd = pts[last+1].T
	}
	w.AnomalySource = "metric"
	return w
}

// MeanBetween averages points in [from, to).
func MeanBetween(pts []ds.Point, from, to time.Time, exclude ...TimeRange) (float64, bool) {
	sum, n := 0.0, 0
	for _, p := range pts {
		if !p.T.Before(from) && p.T.Before(to) && !inAny(p.T, exclude) {
			sum += p.V
			n++
		}
	}
	if n == 0 {
		return 0, false
	}
	return sum / float64(n), true
}

// AffectedService is a service that shows errors in the failing traces.
type AffectedService struct {
	ServiceName string `json:"service_name"`
	Relation    string `json:"relation"` // "caller" or "dependency"
	ErrorSpans  int    `json:"error_spans"`
	Spans       int    `json:"spans"`
	Traces      int    `json:"traces"`
}

// AffectedServices walks failing traces and classifies every other service
// as a caller (an ancestor of a span of service) or a dependency (a
// descendant). Error spans are counted so the most affected come first.
func AffectedServices(service string, traces []*ds.Trace) []AffectedService {
	type key struct{ svc, rel string }
	acc := map[key]*AffectedService{}
	seen := map[key]map[string]bool{}
	for _, t := range traces {
		if t == nil {
			continue
		}
		byID := map[string]*ds.Span{}
		for i := range t.Spans {
			byID[t.Spans[i].SpanID] = &t.Spans[i]
		}
		rel := map[string]string{} // spanID -> relation
		for i := range t.Spans {
			s := &t.Spans[i]
			if s.ServiceName != service {
				continue
			}
			// Ancestors are callers.
			for p := byID[s.ParentSpanID]; p != nil; p = byID[p.ParentSpanID] {
				if p.ServiceName != service {
					rel[p.SpanID] = "caller"
				}
			}
		}
		// Descendants: a span is a dependency span if some ancestor belongs
		// to service.
		for i := range t.Spans {
			s := &t.Spans[i]
			if s.ServiceName == service || rel[s.SpanID] != "" {
				continue
			}
			for p := byID[s.ParentSpanID]; p != nil; p = byID[p.ParentSpanID] {
				if p.ServiceName == service {
					rel[s.SpanID] = "dependency"
					break
				}
			}
		}
		for id, r := range rel {
			s := byID[id]
			k := key{s.ServiceName, r}
			a := acc[k]
			if a == nil {
				a = &AffectedService{ServiceName: s.ServiceName, Relation: r}
				acc[k] = a
				seen[k] = map[string]bool{}
			}
			a.Spans++
			if s.IsError {
				a.ErrorSpans++
			}
			if !seen[k][t.TraceID] {
				seen[k][t.TraceID] = true
				a.Traces++
			}
		}
	}
	out := make([]AffectedService, 0, len(acc))
	for _, a := range acc {
		out = append(out, *a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ErrorSpans != out[j].ErrorSpans {
			return out[i].ErrorSpans > out[j].ErrorSpans
		}
		if out[i].Relation != out[j].Relation {
			return out[i].Relation < out[j].Relation
		}
		return out[i].ServiceName < out[j].ServiceName
	})
	return out
}

// LogGroup is a set of log lines with the same message pattern.
type LogGroup struct {
	Pattern     string       `json:"pattern"`
	ServiceName string       `json:"service.name"`
	Severity    string       `json:"severity_text"`
	Count       int          `json:"count"`
	FirstSeen   time.Time    `json:"first_seen"`
	LastSeen    time.Time    `json:"last_seen"`
	Sample      ds.LogRecord `json:"sample"`
	TraceIDs    []string     `json:"trace_ids"`
}

var (
	reUUID   = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	reHex    = regexp.MustCompile(`(?i)\b(0x)?[0-9a-f]{12,}\b`)
	reIP     = regexp.MustCompile(`\b\d{1,3}(\.\d{1,3}){3}(:\d+)?\b`)
	reNum    = regexp.MustCompile(`\d+(\.\d+)?`)
	reQuoted = regexp.MustCompile(`"[^"]{0,200}"|'[^']{0,200}'`)
	reSpace  = regexp.MustCompile(`\s+`)
)

// Pattern normalises a log message so lines that differ only in ids,
// numbers, addresses or quoted values group together.
func Pattern(body string) string {
	s := reUUID.ReplaceAllString(body, "<uuid>")
	s = reIP.ReplaceAllString(s, "<addr>")
	s = reHex.ReplaceAllString(s, "<id>")
	s = reQuoted.ReplaceAllString(s, `"…"`)
	s = reNum.ReplaceAllString(s, "<n>")
	s = reSpace.ReplaceAllString(strings.TrimSpace(s), " ")
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

// GroupLogs groups records by service and pattern, most frequent first.
func GroupLogs(recs []ds.LogRecord, top int) []LogGroup {
	type key struct{ svc, pat string }
	acc := map[key]*LogGroup{}
	for _, r := range recs {
		pat := Pattern(r.Body)
		if r.Exception != "" {
			// Group by the cause too: "attempt failed" from a timeout and
			// from a reset are different problems.
			pat = Pattern(r.Body + " · " + r.Exception)
		}
		k := key{r.ServiceName, pat}
		g := acc[k]
		if g == nil {
			g = &LogGroup{Pattern: k.pat, ServiceName: r.ServiceName, Severity: r.SeverityText, Sample: r, FirstSeen: r.Timestamp, LastSeen: r.Timestamp}
			acc[k] = g
		}
		g.Count++
		if r.Timestamp.Before(g.FirstSeen) {
			g.FirstSeen = r.Timestamp
		}
		if r.Timestamp.After(g.LastSeen) {
			g.LastSeen = r.Timestamp
			g.Sample = r
		}
		if r.TraceID != "" && len(g.TraceIDs) < 5 && !containsStr(g.TraceIDs, r.TraceID) {
			g.TraceIDs = append(g.TraceIDs, r.TraceID)
		}
	}
	out := make([]LogGroup, 0, len(acc))
	for _, g := range acc {
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Pattern < out[j].Pattern
	})
	if top > 0 && len(out) > top {
		out = out[:top]
	}
	return out
}

func containsStr(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}
