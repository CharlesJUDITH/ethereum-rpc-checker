// Package checker periodically calls RPC endpoints and records their health.
package checker

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"ethereum-rpc-checker/internal/config"
)

// Checker checks the configured endpoints and exports the results as metrics.
type Checker struct {
	cfg    config.Config
	client *http.Client

	healthy     *prometheus.GaugeVec
	blockNumber *prometheus.GaugeVec
	duration    *prometheus.GaugeVec
	lastSuccess *prometheus.GaugeVec
}

// New creates a Checker and registers its metrics with reg.
func New(cfg config.Config, reg prometheus.Registerer) *Checker {
	gauge := func(name, help string) *prometheus.GaugeVec {
		g := prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: name, Help: help}, []string{"endpoint"})
		reg.MustRegister(g)
		return g
	}
	return &Checker{
		cfg:    cfg,
		client: &http.Client{},
		healthy: gauge("blockchain_rpc_healthy",
			"Indicates if the blockchain RPC endpoint is healthy (1 for healthy, 0 for unhealthy)."),
		blockNumber: gauge("blockchain_block_number",
			"The current block number of the blockchain."),
		duration: gauge("blockchain_rpc_check_duration_seconds",
			"Duration of the last check of the RPC endpoint, successful or not."),
		lastSuccess: gauge("blockchain_rpc_last_success_timestamp_seconds",
			"Unix time of the last successful check of the RPC endpoint."),
	}
}

// Run checks all endpoints immediately, then at every interval until ctx is done.
func (c *Checker) Run(ctx context.Context) {
	ticker := time.NewTicker(c.cfg.CheckInterval())
	defer ticker.Stop()
	for {
		c.CheckAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// CheckAll checks every endpoint concurrently and waits for all of them.
func (c *Checker) CheckAll(ctx context.Context) {
	var wg sync.WaitGroup
	for _, endpoint := range c.cfg.Endpoints {
		wg.Go(func() { c.check(ctx, endpoint) })
	}
	wg.Wait()
}

func (c *Checker) check(ctx context.Context, endpoint config.Endpoint) {
	name := endpoint.Name
	if c.cfg.Debug {
		name = fmt.Sprintf("%s (%s)", endpoint.Name, config.MaskURL(endpoint.URL))
		log.Printf("🔍 Checking %s with method %s", name, c.cfg.Method)
	}

	checkCtx, cancel := context.WithTimeout(ctx, c.cfg.CheckTimeout())
	defer cancel()

	start := time.Now()
	result, err := call(checkCtx, c.client, endpoint.URL, c.cfg.Method)
	elapsed := time.Since(start)
	if ctx.Err() != nil {
		return // shutting down: this says nothing about the endpoint
	}
	c.duration.WithLabelValues(endpoint.Name).Set(elapsed.Seconds())

	if err == nil && c.cfg.Debug {
		log.Printf("📡 Raw result from %s: %s", name, result)
	}

	// Only a block number method returns a height. Any result of another
	// method (eth_syncing, eth_chainId, ...) just means that the call worked.
	isBlock := strings.HasSuffix(c.cfg.Method, "_blockNumber")
	var block uint64
	if err == nil && isBlock {
		block, err = parseBlockNumber(result)
	}
	if err != nil {
		c.healthy.WithLabelValues(endpoint.Name).Set(0)
		log.Printf("❌ %s: %s failed: %v", name, c.cfg.Method, err)
		return
	}

	c.healthy.WithLabelValues(endpoint.Name).Set(1)
	c.lastSuccess.WithLabelValues(endpoint.Name).SetToCurrentTime()
	if isBlock {
		c.blockNumber.WithLabelValues(endpoint.Name).Set(float64(block))
		log.Printf("✅ %s: block %d (%s)", name, block, elapsed.Round(time.Millisecond))
		return
	}
	log.Printf("✅ %s: %s succeeded (%s)", name, c.cfg.Method, elapsed.Round(time.Millisecond))
}

func parseBlockNumber(raw json.RawMessage) (uint64, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return 0, fmt.Errorf("block number is not a string: %w", err)
	}
	digits, ok := strings.CutPrefix(s, "0x")
	if !ok {
		return 0, fmt.Errorf("block number %q has no 0x prefix", s)
	}
	n, err := strconv.ParseUint(digits, 16, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid block number: %w", err)
	}
	return n, nil
}
