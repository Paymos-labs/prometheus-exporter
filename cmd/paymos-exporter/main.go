package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/Paymos-labs/prometheus-exporter/internal/collector"
	"github.com/Paymos-labs/prometheus-exporter/internal/config"
	"github.com/Paymos-labs/prometheus-exporter/internal/paymos"
	"github.com/Paymos-labs/prometheus-exporter/internal/version"
)

const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 10 * time.Second
	idleTimeout       = 60 * time.Second
	shutdownTimeout   = 10 * time.Second
)

var landingPageTemplate = template.Must(template.New("index").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>Paymos Prometheus Exporter</title>
  <style>
    body { font-family: system-ui, -apple-system, sans-serif; max-width: 640px; margin: 48px auto; padding: 0 20px; color: #1A1428; background: #F8F7F4; line-height: 1.5; }
    h1 { margin-bottom: 8px; }
    a { color: #E55A2B; }
    code { background: #EFECE6; padding: 2px 6px; border-radius: 4px; }
    ul { padding-left: 20px; }
  </style>
</head>
<body>
  <h1>Paymos Prometheus Exporter</h1>
  <p>Version <code>{{.Version}}</code></p>
  <ul>
    <li><a href="{{.TelemetryPath}}">Metrics ({{.TelemetryPath}})</a></li>
    <li><a href="/healthz">Health check (/healthz)</a></li>
    <li><a href="https://paymos.io/docs/overview">Paymos Documentation</a></li>
  </ul>
</body>
</html>
`))

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

func run(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	cfg, err := config.Load(args, getenv)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			config.WriteUsage(stdout)
			return 0
		}
		fmt.Fprintf(stderr, "configuration error: %v\n", err)
		return 2
	}
	if cfg.ShowVersion {
		fmt.Fprintf(stdout, "paymos-exporter %s (commit=%s, built=%s, go=%s)\n",
			version.Version, version.Commit, version.BuildDate, version.GoVersion())
		return 0
	}

	logger := newLogger(stderr, cfg.LogLevel, cfg.LogFormat)
	logger.Info("starting paymos-exporter",
		"version", version.Version,
		"go_version", version.GoVersion(),
		"config", cfg,
	)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	col, err := buildCollector(ctx, cfg, logger)
	if err != nil {
		logger.Error("failed to initialize collector", "error", err)
		return 1
	}

	reg := buildRegistry(col, !cfg.DisableExporterMetrics)
	srv, err := newServer(cfg, reg, logger)
	if err != nil {
		logger.Error("failed to initialize HTTP server", "error", err)
		return 1
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening for Prometheus scrapes",
			"address", cfg.ListenAddress,
			"telemetry_path", cfg.TelemetryPath,
		)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("HTTP server stopped unexpectedly", "error", err)
			return 1
		}
		return 0
	case <-ctx.Done():
		logger.Info("shutdown signal received, draining HTTP server")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Error("graceful shutdown failed", "error", err)
			return 1
		}
		logger.Info("paymos-exporter stopped cleanly")
		return 0
	}
}

func newLogger(out io.Writer, level slog.Level, format string) *slog.Logger {
	opts := &slog.HandlerOptions{Level: level}
	if format == "json" {
		return slog.New(slog.NewJSONHandler(out, opts))
	}
	return slog.New(slog.NewTextHandler(out, opts))
}

func buildCollector(baseCtx context.Context, cfg config.Config, logger *slog.Logger) (*collector.PaymosCollector, error) {
	var payoutClient collector.PayoutAPI
	var paymentClient collector.PaymentAPI

	clientOpts := []paymos.Option{
		paymos.WithBaseURL(cfg.APIURL),
		paymos.WithRetry(cfg.MaxRetries, 150*time.Millisecond),
	}

	if cfg.Payout.Configured() {
		c, err := paymos.NewClient(cfg.Payout.APIKey, cfg.Payout.APISecret, clientOpts...)
		if err != nil {
			return nil, fmt.Errorf("create payout client: %w", err)
		}
		payoutClient = c
	}
	if cfg.Payment.Configured() {
		c, err := paymos.NewClient(cfg.Payment.APIKey, cfg.Payment.APISecret, clientOpts...)
		if err != nil {
			return nil, fmt.Errorf("create payment client: %w", err)
		}
		paymentClient = c
	}

	return collector.New(collector.Options{
		PayoutClient:  payoutClient,
		PaymentClient: paymentClient,
		BaseContext:   baseCtx,
		ScrapeTimeout: cfg.ScrapeTimeout,
		CacheTTL:      cfg.ScrapeCacheTTL,
		SampleLimit:   cfg.SampleLimit,
		Lookback:      cfg.Lookback,
		ProjectID:     cfg.ProjectID,
		Logger:        logger,
	})
}

func buildRegistry(col *collector.PaymosCollector, includeRuntimeMetrics bool) *prometheus.Registry {
	reg := prometheus.NewRegistry()
	reg.MustRegister(col)
	if includeRuntimeMetrics {
		reg.MustRegister(
			collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
			collectors.NewGoCollector(),
		)
	}
	return reg
}

func newServer(cfg config.Config, reg prometheus.Gatherer, logger *slog.Logger) (*http.Server, error) {
	var landingBuf bytes.Buffer
	if err := landingPageTemplate.Execute(&landingBuf, struct {
		Version       string
		TelemetryPath string
	}{
		Version:       version.Version,
		TelemetryPath: cfg.TelemetryPath,
	}); err != nil {
		return nil, fmt.Errorf("render landing page: %w", err)
	}
	landingBody := landingBuf.Bytes()

	mux := http.NewServeMux()
	mux.Handle(cfg.TelemetryPath, promhttp.HandlerFor(reg, promhttp.HandlerOpts{
		ErrorHandling:       promhttp.ContinueOnError,
		MaxRequestsInFlight: cfg.MaxRequestsInFlight,
		Timeout:             cfg.ScrapeTimeout + 5*time.Second,
		ErrorLog:            slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte("ok\n"))
		}
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(landingBody)
		}
	})

	return &http.Server{
		Addr:              cfg.ListenAddress,
		Handler:           mux,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      cfg.ScrapeTimeout + 10*time.Second,
		IdleTimeout:       idleTimeout,
	}, nil
}
