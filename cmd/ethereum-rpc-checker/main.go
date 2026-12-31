// Command ethereum-rpc-checker monitors blockchain RPC endpoints and exposes
// their health as Prometheus metrics.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/CharlesJUDITH/ethereum-rpc-checker/internal/checker"
	"github.com/CharlesJUDITH/ethereum-rpc-checker/internal/config"
)

// Set at build time with -ldflags "-X main.version=...".
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

const (
	exitOK        = 0
	exitUnhealthy = 1
	exitError     = 2
)

const usage = `Blockchain RPC Checker

Checks the health of blockchain RPC endpoints and exposes Prometheus metrics.

Usage: ethereum-rpc-checker [options]

Options:
  -config string   Path to configuration file (default "config.yaml")
  -debug           Enable verbose output (same as "debug: true" in the file)
  -once            Check every endpoint once, print the results as JSON and exit
  -version         Print the version and exit
  -help            Display this help message

Exit codes:
  0   Success; with -once, every endpoint is healthy
  1   With -once, at least one endpoint is unhealthy
  2   The program could not run, for example because of an invalid configuration

See config.example.yaml for the configuration format.
`

// buildVersion falls back to the module version for "go install" builds.
func buildVersion() string {
	if version == "dev" {
		if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
			return info.Main.Version
		}
	}
	return version
}

func main() {
	configFile := flag.String("config", "config.yaml", "")
	verbose := flag.Bool("debug", false, "")
	once := flag.Bool("once", false, "")
	showVersion := flag.Bool("version", false, "")
	flag.Usage = func() { fmt.Fprint(flag.CommandLine.Output(), usage) }
	flag.Parse()

	if *showVersion {
		fmt.Printf("ethereum-rpc-checker %s (commit %s, built %s)\n", buildVersion(), commit, date)
		return
	}
	os.Exit(run(*configFile, *verbose, *once, os.Stdout))
}

// run returns the exit code of the program.
func run(configFile string, verbose, once bool, stdout io.Writer) int {
	cfg, err := config.Load(configFile)
	if err != nil {
		log.Printf("❌ %v", err)
		return exitError
	}
	cfg.Debug = cfg.Debug || verbose

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if once {
		return checkOnce(ctx, cfg, stdout)
	}
	if err := serve(ctx, cfg); err != nil {
		log.Printf("❌ %v", err)
		return exitError
	}
	return exitOK
}

// checkOnce writes only JSON to stdout; logs go to stderr.
func checkOnce(ctx context.Context, cfg config.Config, stdout io.Writer) int {
	report := struct {
		Healthy   bool             `json:"healthy"`
		Method    string           `json:"method"`
		Endpoints []checker.Result `json:"endpoints"`
	}{Healthy: true, Method: cfg.Method}

	report.Endpoints = checker.New(cfg, prometheus.NewRegistry()).CheckAll(ctx)
	for _, r := range report.Endpoints {
		report.Healthy = report.Healthy && r.Healthy
	}

	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(report); err != nil {
		log.Printf("❌ writing results: %v", err)
		return exitError
	}
	if ctx.Err() != nil {
		return exitError
	}
	if !report.Healthy {
		return exitUnhealthy
	}
	return exitOK
}

// serve checks the endpoints periodically and serves metrics until ctx is done.
func serve(ctx context.Context, cfg config.Config) error {
	log.Printf("🚀 Starting Blockchain RPC Checker %s\n%s", buildVersion(), cfg)

	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.Handler())
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "ok")
	})
	server := &http.Server{
		Addr:              cfg.Prometheus.Address,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() { serverErr <- server.ListenAndServe() }()
	log.Printf("📊 Serving metrics on %s/metrics", cfg.Prometheus.Address)

	checksDone := make(chan struct{})
	go func() {
		defer close(checksDone)
		checker.New(cfg, prometheus.DefaultRegisterer).Run(ctx)
	}()

	select {
	case err := <-serverErr:
		return fmt.Errorf("metrics server: %w", err)
	case <-ctx.Done():
	}

	log.Println("👋 Shutting down...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := server.Shutdown(shutdownCtx)
	<-checksDone
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("stopping metrics server: %w", err)
	}
	return nil
}
