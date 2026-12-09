// Command pagerlane runs the Pagerlane backend (BFF).
package main

import (
	"context"
	"crypto/rand"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/ArianKhademi/Pagerlane/backend/internal/actions"
	"github.com/ArianKhademi/Pagerlane/backend/internal/api"
	"github.com/ArianKhademi/Pagerlane/backend/internal/changes"
	"github.com/ArianKhademi/Pagerlane/backend/internal/config"
	ds "github.com/ArianKhademi/Pagerlane/backend/internal/datasource"
	_ "github.com/ArianKhademi/Pagerlane/backend/internal/datasource/all"
	"github.com/ArianKhademi/Pagerlane/backend/internal/flags"
	"github.com/ArianKhademi/Pagerlane/backend/internal/incident"
	"github.com/ArianKhademi/Pagerlane/backend/internal/live"
	"github.com/ArianKhademi/Pagerlane/backend/internal/scaler"
	"github.com/ArianKhademi/Pagerlane/backend/internal/store"
	"github.com/ArianKhademi/Pagerlane/backend/internal/study"
	"github.com/ArianKhademi/Pagerlane/backend/internal/telemetry"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "study-schedule" {
		if err := printSchedule(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	cfgPath := flag.String("config", "pagerlane.yaml", "config file")
	storeKind := flag.String("store", "postgres", "postgres or memory")
	staticDir := flag.String("static", os.Getenv("PAGERLANE_STATIC_DIR"), "directory with the built web app")
	flag.Parse()
	if err := run(*cfgPath, *storeKind, *staticDir); err != nil {
		fmt.Fprintln(os.Stderr, "pagerlane:", err)
		os.Exit(1)
	}
}

func printSchedule(args []string) error {
	fs := flag.NewFlagSet("study-schedule", flag.ExitOnError)
	cfgPath := fs.String("config", "pagerlane.yaml", "config file")
	n := fs.Int("participants", 5, "number of participants")
	_ = fs.Parse(args)
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	if err := study.CheckTaskSet(cfg.Study.Scenarios); err != nil {
		return err
	}
	w := csv.NewWriter(os.Stdout)
	_ = w.Write([]string{"participant", "task_position", "scenario", "tool"})
	for _, a := range study.BuildSchedule(cfg.Study.Scenarios, *n) {
		_ = w.Write([]string{a.Participant, strconv.Itoa(a.TaskPosition), a.Scenario, a.Tool})
	}
	w.Flush()
	return w.Error()
}

func run(cfgPath, storeKind, staticDir string) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	log := telemetry.NewLogger(os.Stdout, cfg.ServiceName, slog.LevelInfo)
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	shutdown, err := telemetry.Setup(ctx, cfg.ServiceName, cfg.Environment)
	if err != nil {
		return fmt.Errorf("telemetry: %w", err)
	}
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = shutdown(c)
	}()

	httpClient := &http.Client{Timeout: 15 * time.Second, Transport: otelhttp.NewTransport(http.DefaultTransport)}
	reg, err := ds.Build(cfg.DataSources, cfg.Routing, httpClient)
	if err != nil {
		return err
	}
	reg.SetAlertServices(cfg.AlertServices)

	var st store.Store
	var ping func(context.Context) error
	switch storeKind {
	case "memory":
		st = store.NewMemory()
		log.Warn("using the in-memory store: data is lost on restart")
	case "postgres":
		if cfg.DatabaseURL == "" {
			return errors.New("database_url (or DATABASE_URL) is required with -store=postgres")
		}
		var pg *store.Postgres
		for attempt := 1; ; attempt++ {
			pg, err = store.OpenPostgres(ctx, cfg.DatabaseURL)
			if err == nil || attempt == 30 {
				break
			}
			log.Warn("waiting for postgres", "attempt", attempt, "error", err.Error())
			time.Sleep(2 * time.Second)
		}
		if err != nil {
			return err
		}
		defer pg.Close()
		st, ping = pg, pg.Ping
	default:
		return fmt.Errorf("unknown store %q", storeKind)
	}

	var fp flags.Provider
	if cfg.Flags.Type == "flagd-ui" {
		fp = &flags.FlagdUI{URL: cfg.Flags.URL, Client: httpClient}
	}
	var sc scaler.Scaler = scaler.None{Reason: cfg.Scaler.Reason}
	if cfg.Scaler.Type == "kubernetes" {
		k, err := scaler.InClusterKubernetes(cfg.Scaler.Namespace)
		if err != nil {
			log.Warn("kubernetes scaler unavailable", "error", err.Error())
			sc = scaler.None{Reason: "Kubernetes API not reachable: " + err.Error()}
		} else {
			sc = k
		}
	}
	if r, ok := sc.(scaler.None); ok && r.Reason == "" {
		sc = scaler.None{Reason: "Scaling needs an orchestrator API. This environment has none configured (scaler.type: none)."}
	}

	secret := []byte(cfg.ActionSecret)
	if len(secret) == 0 {
		secret = make([]byte, 32)
		_, _ = rand.Read(secret)
		log.Warn("PAGERLANE_ACTION_SECRET is not set; using a random key (confirmations reset on restart)")
	}

	hub := live.NewHub()
	inc := &incident.Service{Store: st, Hub: hub}
	act := &actions.Service{
		Store: st, Incidents: inc, Flags: fp, Alerts: reg.Alerts(), Scaler: sc,
		FlagServices: cfg.Flags.Services, Environment: cfg.Environment, Secret: secret,
	}
	an := &incident.Analyzer{Registry: reg, Store: st, Service: inc, Queries: cfg.Queries, Cfg: cfg.Analysis, Charts: cfg.Charts}

	var plan *study.Plan
	if cfg.Study.Enabled {
		if err := study.CheckTaskSet(cfg.Study.Scenarios); err != nil {
			return err
		}
		plan = study.NewPlan(cfg.Study.Scenarios, 5)
	}

	w := &changes.Watcher{
		Store: st, Incidents: inc, Flags: fp, FlagServices: cfg.Flags.Services,
		Metrics: reg.Metrics(), Alerts: reg.Alerts(), VersionsQuery: cfg.Queries.ServiceVersions,
		Interval: cfg.Flags.PollInterval, Log: log,
	}
	go w.Run(ctx)

	srv := &api.Server{
		Cfg: cfg, Store: st, Registry: reg, Hub: hub, Incidents: inc, Analyzer: an, Actions: act,
		Flags: fp, Scaler: sc, Study: plan, Metrics: telemetry.NewMetrics(), Log: log,
		StaticDir: staticDir, Ping: ping,
	}
	hs := &http.Server{Addr: cfg.Listen, Handler: srv.Router(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(c)
	}()
	log.Info("pagerlane listening", "addr", cfg.Listen, "store", storeKind, "environment", cfg.Environment)
	if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
