package http

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"

	"github.com/labstack/echo/v4"
	echomw "github.com/labstack/echo/v4/middleware"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	custommw "github.com/machinarchy/machinarchy/internal/transport/http/middleware"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

// NewOperationsServer creates health and metrics endpoints for a background
// worker process. It deliberately does not register application API routes.
// Of cfg it reads the metrics settings: with an address of its own, /metrics
// (and profiles, when on) are only there; without, /metrics is on this
// server's port, which serves nothing but this and the health checks.
func NewOperationsServer(database DatabaseReadiness, cfg bootconfig.Config, dependencies ...ReadinessChecker) (*Server, error) {
	if database == nil {
		return nil, errors.New("operations server database dependency is required")
	}

	readiness := make([]ReadinessChecker, 0, 1+len(dependencies))
	readiness = append(readiness, readinessCheck{name: "database", check: database.CheckReadiness})
	readiness = append(readiness, dependencies...)
	if err := validateReadinessCheckers(readiness); err != nil {
		return nil, err
	}

	registry := prometheus.NewRegistry()
	registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Namespace: "machinarchy", Name: "db_connections_open",
			Help: "Open database connections.",
		}, func() float64 { return float64(database.DatabaseStats().OpenConnections) }),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Namespace: "machinarchy", Name: "db_connections_in_use",
			Help: "Database connections currently in use.",
		}, func() float64 { return float64(database.DatabaseStats().InUse) }),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Namespace: "machinarchy", Name: "db_connections_idle",
			Help: "Idle database connections.",
		}, func() float64 { return float64(database.DatabaseStats().Idle) }),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Namespace: "machinarchy", Name: "db_connections_max_open",
			Help: "Configured maximum open database connections.",
		}, func() float64 { return float64(database.DatabaseStats().MaxOpenConnections) }),
		prometheus.NewCounterFunc(prometheus.CounterOpts{
			Namespace: "machinarchy", Name: "db_connection_waits_total",
			Help: "Cumulative waits for an available database connection.",
		}, func() float64 { return float64(database.DatabaseStats().WaitCount) }),
	)

	e := echo.New()
	e.HTTPErrorHandler = httperr.Handler
	e.HideBanner = true
	e.IPExtractor = echo.ExtractIPDirect()
	e.Use(echomw.RequestID())
	e.Use(custommw.Logging())
	e.Use(custommw.SecurityHeaders(false))
	e.Use(custommw.Recover())

	s := &Server{
		registry:       registry,
		metricsHandler: promhttp.HandlerFor(registry, promhttp.HandlerOpts{}),
		readiness:      readiness,
	}
	s.alive.Store(true)
	e.GET("/healthz", s.liveHandler)
	e.GET("/healthz/live", s.liveHandler)
	e.GET("/healthz/ready", s.readyHandler)
	if address := cfg.MetricsAddr(); address != "" {
		s.useMetricsListener(address, cfg.PprofEnabled)
	} else {
		e.GET("/metrics", s.metricsEndpoint)
	}
	s.httpServer = &http.Server{
		Handler:           custommw.BoundMethod(otelhttp.NewHandler(e, "machinarchy.http.server")),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
		ErrorLog:          slog.NewLogLogger(slog.Default().Handler(), slog.LevelError),
	}
	return s, nil
}
