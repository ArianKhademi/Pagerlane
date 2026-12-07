package datasource

import (
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"
)

// Config describes one adapter instance. It comes straight from the YAML
// config file, so adding a backend never needs code changes.
type Config struct {
	Name    string            `yaml:"name"`
	Type    string            `yaml:"type"`
	URL     string            `yaml:"url"`
	Options map[string]string `yaml:"options"`
	Headers map[string]string `yaml:"headers"`
	Timeout time.Duration     `yaml:"timeout"`
}

// Factory builds an adapter from config.
type Factory func(cfg Config, client *http.Client) (DataSource, error)

var (
	mu        sync.RWMutex
	factories = map[string]Factory{}
)

// Register makes an adapter type available to configuration. Adapter
// packages call it from init.
func Register(typ string, f Factory) {
	mu.Lock()
	defer mu.Unlock()
	factories[typ] = f
}

// Types lists the registered adapter types.
func Types() []string {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]string, 0, len(factories))
	for t := range factories {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// Registry holds the configured adapters and the signal routing.
type Registry struct {
	sources map[string]DataSource
	routes  map[Signal]string
}

// Build creates every configured adapter and checks that each routed signal
// points to an adapter that can serve it.
func Build(cfgs []Config, routes map[Signal]string, client *http.Client) (*Registry, error) {
	r := &Registry{sources: map[string]DataSource{}, routes: routes}
	for _, c := range cfgs {
		mu.RLock()
		f, ok := factories[c.Type]
		mu.RUnlock()
		if !ok {
			return nil, fmt.Errorf("datasource %q: unknown type %q (known: %v)", c.Name, c.Type, Types())
		}
		if _, dup := r.sources[c.Name]; dup {
			return nil, fmt.Errorf("datasource %q: defined twice", c.Name)
		}
		ds, err := f(c, client)
		if err != nil {
			return nil, fmt.Errorf("datasource %q: %w", c.Name, err)
		}
		r.sources[c.Name] = ds
	}
	for sig, name := range routes {
		ds, ok := r.sources[name]
		if !ok {
			return nil, fmt.Errorf("signal %s routed to unknown datasource %q", sig, name)
		}
		if !serves(ds, sig) {
			return nil, fmt.Errorf("signal %s routed to %q (type %s), which cannot serve it", sig, name, ds.Type())
		}
	}
	return r, nil
}

func serves(ds DataSource, sig Signal) bool {
	switch sig {
	case SignalMetrics:
		_, ok := ds.(MetricsSource)
		return ok
	case SignalAlerts:
		_, ok := ds.(AlertsSource)
		return ok
	case SignalTraces:
		_, ok := ds.(TracesSource)
		return ok
	case SignalLogs:
		_, ok := ds.(LogsSource)
		return ok
	}
	return false
}

// Sources returns every configured adapter, sorted by name.
func (r *Registry) Sources() []DataSource {
	out := make([]DataSource, 0, len(r.sources))
	for _, s := range r.sources {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out
}

// Route returns the adapter name serving a signal.
func (r *Registry) Route(s Signal) string { return r.routes[s] }

// Metrics returns the adapter routed for metrics, or nil.
func (r *Registry) Metrics() MetricsSource {
	m, _ := r.sources[r.routes[SignalMetrics]].(MetricsSource)
	return m
}

// Alerts returns the adapter routed for alerts, or nil.
func (r *Registry) Alerts() AlertsSource {
	a, _ := r.sources[r.routes[SignalAlerts]].(AlertsSource)
	return a
}

// Traces returns the adapter routed for traces, or nil.
func (r *Registry) Traces() TracesSource {
	t, _ := r.sources[r.routes[SignalTraces]].(TracesSource)
	return t
}

// Logs returns the adapter routed for logs, or nil.
func (r *Registry) Logs() LogsSource {
	l, _ := r.sources[r.routes[SignalLogs]].(LogsSource)
	return l
}
