// Package config loads pagerlane.yaml. Data sources, signal routing and
// queries all live here, so pointing Pagerlane at another stack (Rigforge,
// Signalyard) is a config change.
package config

import (
	"fmt"
	"os"
	"time"

	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
	"gopkg.in/yaml.v3"
)

// Config is the whole file.
type Config struct {
	Listen      string               `yaml:"listen"`
	DatabaseURL string               `yaml:"database_url"`
	Environment string               `yaml:"environment"`
	ServiceName string               `yaml:"service_name"`
	DataSources []ds.Config          `yaml:"datasources"`
	Routing     map[ds.Signal]string `yaml:"routing"`
	// AlertServices names the service for alerts whose rules set no
	// service_name label (alert name -> service.name). Such alerts are
	// marked in the UI as mapped by config.
	AlertServices map[string]string `yaml:"alert_services"`
	Queries       Queries           `yaml:"queries"`
	// Charts are extra System state charts for causes that are not in the
	// request metrics (queue lag, consumers, a dependency's uptime).
	Charts   []Chart      `yaml:"charts"`
	Analysis Analysis     `yaml:"analysis"`
	Flags    FlagsConfig  `yaml:"flags"`
	Scaler   ScalerConfig `yaml:"scaler"`
	Links    Links        `yaml:"links"`
	Study    Study        `yaml:"study"`
	// ActionSecret signs confirmation tokens. Set PAGERLANE_ACTION_SECRET.
	ActionSecret string `yaml:"-"`
}

// Queries are Go templates over {{.Service}}, {{.Range}} and {{.Selector}}.
// They use the Prometheus label names from docs/conventions.md.
type Queries struct {
	ErrorRatio         string `yaml:"error_ratio"`
	RequestRate        string `yaml:"request_rate"`
	LatencyP95         string `yaml:"latency_p95"`
	EndpointErrorRatio string `yaml:"endpoint_error_ratio"`
	EndpointRequests   string `yaml:"endpoint_requests"`
	EndpointLatencyP95 string `yaml:"endpoint_latency_p95"`
	ExemplarSeries     string `yaml:"exemplar_series"`
	ServiceVersions    string `yaml:"service_versions"`
}

// Chart is one extra System state chart. Query is a PromQL template over
// {{.Service}} and {{.Range}} that should return one series (the first is
// shown). Alerts limits it to incidents from those alert names; empty
// means every incident.
type Chart struct {
	Title  string   `yaml:"title" json:"title"`
	Query  string   `yaml:"query" json:"query"`
	Unit   string   `yaml:"unit" json:"unit"` // count, ratio, seconds, ms, bytes, per_second
	Alerts []string `yaml:"alerts" json:"-"`
}

// Analysis tunes the incident view.
type Analysis struct {
	// LeadTime is shown before the anomaly start.
	LeadTime time.Duration `yaml:"lead_time"`
	// BaselineGap separates the baseline from the alert.
	BaselineGap time.Duration `yaml:"baseline_gap"`
	// MinErrorRatio is the smallest error ratio counted as anomalous.
	MinErrorRatio float64 `yaml:"min_error_ratio"`
	// BaselineFactor: anomalous means above baseline * factor.
	BaselineFactor float64 `yaml:"baseline_factor"`
	TraceSamples   int     `yaml:"trace_samples"`
	// MinRateRange is the smallest range used in rate(); it must cover at
	// least two samples of the slowest metric export interval.
	MinRateRange time.Duration `yaml:"min_rate_range"`
	LogLimit     int           `yaml:"log_limit"`
	// ChangeLeadWindow is how long before the anomaly a flag flip or deploy
	// may be and still be offered as "Change just before".
	ChangeLeadWindow time.Duration `yaml:"change_lead_window"`
}

// FlagsConfig configures the feature flag provider.
type FlagsConfig struct {
	Type string `yaml:"type"` // "flagd-ui" or ""
	URL  string `yaml:"url"`
	// Services maps a flag to the services that evaluate it.
	Services map[string][]string `yaml:"services"`
	// PollInterval for change detection.
	PollInterval time.Duration `yaml:"poll_interval"`
}

// ScalerConfig configures scaling.
type ScalerConfig struct {
	Type      string `yaml:"type"` // "kubernetes" or "none"
	Namespace string `yaml:"namespace"`
	Reason    string `yaml:"reason"`
}

// Links are deep links shown in the UI so responders can jump to the raw tool.
type Links struct {
	Grafana      string `yaml:"grafana" json:"grafana"`
	Prometheus   string `yaml:"prometheus" json:"prometheus"`
	Alertmanager string `yaml:"alertmanager" json:"alertmanager"`
	Traces       string `yaml:"traces" json:"traces"`
}

// Study configures the usability study harness.
type Study struct {
	Enabled   bool       `yaml:"enabled"`
	Scenarios []Scenario `yaml:"scenarios"`
}

// Scenario is one scripted incident. A flag-flip scenario sets Flag and
// Variant; any other sets Inject, the command that causes it. Environment
// names the stack it runs on (each has its own Pagerlane and Grafana).
type Scenario struct {
	ID          string `yaml:"id" json:"id"`
	Title       string `yaml:"title" json:"title"`
	Environment string `yaml:"environment" json:"environment"`
	Flag        string `yaml:"flag" json:"flag,omitempty"`
	Variant     string `yaml:"variant" json:"variant,omitempty"`
	Inject      string `yaml:"inject" json:"inject"`
	Reset       string `yaml:"reset" json:"reset"`
	AlertName   string `yaml:"alertname" json:"alertname"`
	Service     string `yaml:"service" json:"service"`
	RootCause   string `yaml:"root_cause" json:"-"`
}

// Defaults fills unset values.
func (c *Config) Defaults() {
	if c.Listen == "" {
		c.Listen = ":8088"
	}
	if c.ServiceName == "" {
		c.ServiceName = "pagerlane"
	}
	if c.Environment == "" {
		c.Environment = "demo"
	}
	q := &c.Queries
	const sel = `service_name="{{.Service}}",span_kind=~"SPAN_KIND_SERVER|SPAN_KIND_CONSUMER"`
	def := func(dst *string, v string) {
		if *dst == "" {
			*dst = v
		}
	}
	// {{.SpanMatch}} narrows the headline series to the alert's endpoint
	// when the alert carries a span_name label (empty otherwise), so a
	// fault on one low-traffic operation is not diluted by the service.
	const scoped = sel + `{{.SpanMatch}}`
	def(&q.ErrorRatio, `(sum(rate(traces_span_metrics_calls_total{`+scoped+`,status_code="STATUS_CODE_ERROR"}[{{.Range}}])) or vector(0)) / sum(rate(traces_span_metrics_calls_total{`+scoped+`}[{{.Range}}]))`)
	def(&q.RequestRate, `sum(rate(traces_span_metrics_calls_total{`+scoped+`}[{{.Range}}]))`)
	def(&q.LatencyP95, `histogram_quantile(0.95, sum by (le) (rate(traces_span_metrics_duration_milliseconds_bucket{`+scoped+`}[{{.Range}}])))`)
	// Endpoints with no errors get 0 rather than no series ("no data").
	def(&q.EndpointErrorRatio, `(sum by (span_name) (rate(traces_span_metrics_calls_total{`+sel+`,status_code="STATUS_CODE_ERROR"}[{{.Range}}])) or (0 * sum by (span_name) (rate(traces_span_metrics_calls_total{`+sel+`}[{{.Range}}])))) / sum by (span_name) (rate(traces_span_metrics_calls_total{`+sel+`}[{{.Range}}]))`)
	def(&q.EndpointRequests, `sum by (span_name) (rate(traces_span_metrics_calls_total{`+sel+`}[{{.Range}}]))`)
	def(&q.EndpointLatencyP95, `histogram_quantile(0.95, sum by (span_name, le) (rate(traces_span_metrics_duration_milliseconds_bucket{`+sel+`}[{{.Range}}])))`)
	def(&q.ExemplarSeries, `traces_span_metrics_duration_milliseconds_bucket{service_name="{{.Service}}"}`)
	def(&q.ServiceVersions, `count by (service_name, service_version) (target_info)`)
	a := &c.Analysis
	if a.LeadTime == 0 {
		a.LeadTime = 30 * time.Minute
	}
	if a.BaselineGap == 0 {
		a.BaselineGap = 10 * time.Minute
	}
	if a.MinErrorRatio == 0 {
		a.MinErrorRatio = 0.01
	}
	if a.BaselineFactor == 0 {
		a.BaselineFactor = 2
	}
	if a.MinRateRange == 0 {
		a.MinRateRange = 2 * time.Minute
	}
	if a.TraceSamples == 0 {
		a.TraceSamples = 5
	}
	if a.LogLimit == 0 {
		a.LogLimit = 500
	}
	if a.ChangeLeadWindow == 0 {
		a.ChangeLeadWindow = 30 * time.Minute
	}
	if c.Flags.PollInterval == 0 {
		c.Flags.PollInterval = 10 * time.Second
	}
	if c.Scaler.Type == "" {
		c.Scaler.Type = "none"
	}
}

// Load reads and validates a config file. ${VAR} references are expanded
// from the environment.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse([]byte(os.ExpandEnv(string(raw))))
}

// Parse decodes config bytes.
func Parse(raw []byte) (*Config, error) {
	var c Config
	dec := yaml.NewDecoder(bytesReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	c.Defaults()
	if v := os.Getenv("DATABASE_URL"); v != "" {
		c.DatabaseURL = v
	}
	c.ActionSecret = os.Getenv("PAGERLANE_ACTION_SECRET")
	for _, sig := range []ds.Signal{ds.SignalMetrics, ds.SignalAlerts, ds.SignalTraces, ds.SignalLogs} {
		if c.Routing[sig] == "" {
			return nil, fmt.Errorf("config: routing.%s is not set", sig)
		}
	}
	return &c, nil
}
