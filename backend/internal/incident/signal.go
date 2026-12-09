package incident

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
)

// AlertSignal is the series the alert rule itself evaluates, drawn so that
// alerts that are not about errors (CPU, consumer lag) show their evidence.
// Found on the full OpenTelemetry Demo: for ServiceHighCpu and
// KafkaConsumerLagHigh the error-ratio tiles were flat and nothing showed
// why the alert fired.
type AlertSignal struct {
	Expr      string     `json:"expr"`
	Op        string     `json:"op"`
	Threshold float64    `json:"threshold"`
	Points    []ds.Point `json:"points"`
}

var trailingCmp = regexp.MustCompile(`(?s)^(.*?)\s*(>=|<=|==|!=|>|<)\s*(-?[0-9][0-9.eE+-]*)\s*$`)
var hasCmp = regexp.MustCompile(`(>=|<=|==|!=|>|<|\band\b|\bor\b|\bunless\b)`)

// SplitThreshold splits "<expr> <op> <number>" into its parts. It refuses
// expressions with further comparisons or set operators (the error-ratio
// rule), whose left side alone would not be the alerting signal.
func SplitThreshold(expr string) (signal, op string, threshold float64, ok bool) {
	m := trailingCmp.FindStringSubmatch(strings.TrimSpace(expr))
	if m == nil || hasCmp.MatchString(m[1]) {
		return "", "", 0, false
	}
	t, err := strconv.ParseFloat(m[3], 64)
	if err != nil {
		return "", "", 0, false
	}
	return strings.TrimSpace(m[1]), m[2], t, true
}

// ExprFromGeneratorURL reads g0.expr from a Prometheus generator URL.
func ExprFromGeneratorURL(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return p.Query().Get("g0.expr")
}

// alertExpr finds the firing alert's rule expression (from its generator
// URL) and remembers it per incident, since the alert may resolve later.
func (a *Analyzer) alertExpr(ctx context.Context, id int64, fingerprint string) string {
	if v, ok := a.exprs.Load(id); ok {
		return v.(string)
	}
	src := a.Registry.Alerts()
	if src == nil {
		return ""
	}
	alerts, err := src.Alerts(ctx, nil, true)
	if err != nil {
		return ""
	}
	for _, al := range alerts {
		if al.Fingerprint == fingerprint {
			e := ExprFromGeneratorURL(al.GeneratorURL)
			if e != "" {
				a.exprs.Store(id, e)
			}
			return e
		}
	}
	return ""
}

// alertSignal returns the alert rule's signal over the window, or nil when
// the rule has no simple "<expr> <op> <number>" shape.
func (a *Analyzer) alertSignal(ctx context.Context, m ds.MetricsSource, id int64, fingerprint string, labels map[string]string, start, end time.Time, step time.Duration) *AlertSignal {
	expr := a.alertExpr(ctx, id, fingerprint)
	sig, op, thr, ok := SplitThreshold(expr)
	if !ok {
		return nil
	}
	series, err := m.QueryRange(ctx, sig, start, end, step)
	if err != nil || len(series) == 0 {
		return nil
	}
	return &AlertSignal{Expr: sig, Op: op, Threshold: thr, Points: finitePoints(MatchSeries(series, labels).Points)}
}

// MatchSeries picks the series whose labels agree with the alert's on every
// label they share (the rule may return one series per consumer group or
// container), falling back to the first.
func MatchSeries(series []ds.Series, alert map[string]string) ds.Series {
	best, bestShared := 0, -1
	for i, s := range series {
		shared, ok := 0, true
		for k, v := range s.Labels {
			if av, has := alert[k]; has {
				if av != v {
					ok = false
					break
				}
				shared++
			}
		}
		if ok && shared > bestShared {
			best, bestShared = i, shared
		}
	}
	return series[best]
}
