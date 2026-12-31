// Command ethereum-rpc-checker monitors blockchain RPC endpoints and exposes
// their health as Prometheus metrics.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"ethereum-rpc-checker/internal/checker"
	"ethereum-rpc-checker/internal/config"
)

// Set at build time with -ldflags "-X main.version=...".
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

const usage = `Blockchain RPC Checker

Checks the health of blockchain RPC endpoints and exposes Prometheus metrics.

Usage: ethereum-rpc-checker [options]

Options:
  -config string   Path to configuration file (default "config.yaml")
  -debug           Enable verbose output (same as "debug: true" in the file)
  -version         Print the version and exit
  -help            Display this help message

See config.example.yaml for the configuration format.
`

func main() {
	configFile := flag.String("config", "config.yaml", "")
	debug := flag.Bool("debug", false, "")
	showVersion := flag.Bool("version", false, "")
	flag.Usage = func() { fmt.Fprint(flag.CommandLine.Output(), usage) }
	flag.Parse()

	if *showVersion {
		fmt.Printf("ethereum-rpc-checker %s (commit %s, built %s)\n", version, commit, date)
		return
	}
	if err := run(*configFile, *debug); err != nil {
		log.Fatalf("❌ %v", err)
	}
}

func run(configFile string, debug bool) error {
	cfg, err := config.Load(configFile)
	if err != nil {
		return err
	}
	cfg.Debug = cfg.Debug || debug
	log.Printf("🚀 Starting Blockchain RPC Checker %s\n%s", version, cfg)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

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
	err = server.Shutdown(shutdownCtx)
	<-checksDone
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("stopping metrics server: %w", err)
	}
	return nil
}
