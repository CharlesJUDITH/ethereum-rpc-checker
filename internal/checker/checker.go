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

	"github.com/CharlesJUDITH/ethereum-rpc-checker/internal/config"
)

// Result is the outcome of one endpoint check. It is part of the JSON output
// of the -once flag, so renaming its fields breaks users.
type Result struct {
	Endpoint    string  `json:"endpoint"`
	Healthy     bool    `json:"healthy"`
	BlockNumber *uint64 `json:"block_number,omitempty"`      // only for block number methods
	BlockAge    *int64  `json:"block_age_seconds,omitempty"` // only with max_block_age
	DurationMS  int64   `json:"duration_ms"`
	Error       string  `json:"error,omitempty"`
}

// Checker checks the configured endpoints and exports the results as metrics.
type Checker struct {
	cfg    config.Config
	client *http.Client

	healthy     *prometheus.GaugeVec
	blockNumber *prometheus.GaugeVec
	duration    *prometheus.GaugeVec
	lastSuccess *prometheus.GaugeVec
	blockTime   *prometheus.GaugeVec

	retryDelay time.Duration
}

// labels identifies an endpoint in the metrics. Prometheus treats an empty
// label as absent, so chain_id only shows for endpoints that configure it.
func labels(e config.Endpoint) []string {
	if e.ChainID == 0 {
		return []string{e.Name, ""}
	}
	return []string{e.Name, strconv.FormatUint(e.ChainID, 10)}
}

// New creates a Checker and registers its metrics with reg.
func New(cfg config.Config, reg prometheus.Registerer) *Checker {
	gauge := func(name, help string) *prometheus.GaugeVec {
		g := prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: name, Help: help}, []string{"endpoint", "chain_id"})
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
		blockTime: gauge("blockchain_block_timestamp_seconds",
			"Unix time of the latest block, only with max_block_age."),
		retryDelay: time.Second,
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

// CheckAll checks every endpoint concurrently, waits for all of them and
// returns their results in configuration order.
func (c *Checker) CheckAll(ctx context.Context) []Result {
	results := make([]Result, len(c.cfg.Endpoints))
	var wg sync.WaitGroup
	for i, endpoint := range c.cfg.Endpoints {
		wg.Go(func() { results[i] = c.check(ctx, endpoint) })
	}
	wg.Wait()
	return results
}

func (c *Checker) check(ctx context.Context, endpoint config.Endpoint) Result {
	name := endpoint.Name
	if c.cfg.Debug {
		name = fmt.Sprintf("%s (%s)", endpoint.Name, config.MaskURL(endpoint.URL))
		log.Printf("🔍 Checking %s with method %s", name, c.cfg.Method)
	}

	checkCtx, cancel := context.WithTimeout(ctx, c.cfg.CheckTimeout())
	defer cancel()

	result, elapsed, err := c.callWithRetry(checkCtx, endpoint, c.cfg.Method)
	if err == nil && c.cfg.Debug {
		log.Printf("📡 Raw result from %s: %s", name, result)
	}
	// Verified after the timed call, so that the duration only covers the method.
	if err == nil && endpoint.ChainID != 0 {
		err = c.verifyChain(checkCtx, endpoint)
	}
	res := Result{Endpoint: endpoint.Name, DurationMS: elapsed.Milliseconds()}
	if ctx.Err() != nil {
		// Shutting down: this says nothing about the endpoint, so leave its metrics alone.
		res.Error = "check interrupted"
		return res
	}
	c.duration.WithLabelValues(labels(endpoint)...).Set(elapsed.Seconds())

	// Only a block number method returns a height. Any result of another
	// method (eth_syncing, eth_chainId, ...) just means that the call worked.
	isBlock := strings.HasSuffix(c.cfg.Method, "_blockNumber")
	var block uint64
	if err == nil && isBlock {
		block, err = parseQuantity(result)
		if err != nil {
			err = fmt.Errorf("invalid block number: %w", err)
		}
	}
	if err == nil && isBlock {
		// Recorded even if the block turns out to be too old.
		c.blockNumber.WithLabelValues(labels(endpoint)...).Set(float64(block))
		res.BlockNumber = &block
	}
	if limit := c.cfg.BlockAgeLimit(endpoint); err == nil && limit > 0 {
		var blockTime time.Time
		blockTime, err = c.latestBlockTime(checkCtx, endpoint)
		if ctx.Err() != nil {
			res.Error = "check interrupted"
			return res
		}
		if err == nil {
			c.blockTime.WithLabelValues(labels(endpoint)...).Set(float64(blockTime.Unix()))
			age := max(time.Since(blockTime), 0).Truncate(time.Second) // clocks may differ slightly
			seconds := int64(age.Seconds())
			res.BlockAge = &seconds
			if age > limit {
				err = fmt.Errorf("latest block is %s old, more than %s", age, limit)
			}
		}
	}
	if err != nil {
		c.healthy.WithLabelValues(labels(endpoint)...).Set(0)
		log.Printf("❌ %s: %s check failed: %v", name, c.cfg.Method, err)
		res.Error = err.Error()
		return res
	}

	res.Healthy = true
	c.healthy.WithLabelValues(labels(endpoint)...).Set(1)
	c.lastSuccess.WithLabelValues(labels(endpoint)...).SetToCurrentTime()
	if isBlock {
		log.Printf("✅ %s: block %d (%s)", name, block, elapsed.Round(time.Millisecond))
		return res
	}
	log.Printf("✅ %s: %s succeeded (%s)", name, c.cfg.Method, elapsed.Round(time.Millisecond))
	return res
}

// callWithRetry calls method, and tries once more after a transient failure if
// ctx leaves enough time. The duration only covers the last attempt.
func (c *Checker) callWithRetry(ctx context.Context, endpoint config.Endpoint, method string, params ...any) (json.RawMessage, time.Duration, error) {
	attempt := func() (json.RawMessage, time.Duration, error) {
		start := time.Now()
		result, err := call(ctx, c.client, endpoint.URL, method, params...)
		return result, time.Since(start), err
	}
	result, elapsed, err := attempt()
	if !isTransient(err) || ctx.Err() != nil {
		return result, elapsed, err
	}
	select {
	case <-ctx.Done():
		return nil, elapsed, err
	case <-time.After(c.retryDelay):
	}
	log.Printf("🔁 %s: retrying %s after: %v", endpoint.Name, method, err)
	return attempt()
}

// latestBlockTime returns the timestamp of the latest block.
func (c *Checker) latestBlockTime(ctx context.Context, endpoint config.Endpoint) (time.Time, error) {
	result, _, err := c.callWithRetry(ctx, endpoint, "eth_getBlockByNumber", "latest", false)
	if err != nil {
		return time.Time{}, fmt.Errorf("getting latest block: %w", err)
	}
	var block struct {
		Timestamp json.RawMessage `json:"timestamp"`
	}
	if err := json.Unmarshal(result, &block); err != nil {
		return time.Time{}, fmt.Errorf("invalid latest block: %w", err)
	}
	seconds, err := parseQuantity(block.Timestamp)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid block timestamp: %w", err)
	}
	return time.Unix(int64(seconds), 0), nil
}

// verifyChain fails when the endpoint does not serve its configured chain.
func (c *Checker) verifyChain(ctx context.Context, endpoint config.Endpoint) error {
	result, _, err := c.callWithRetry(ctx, endpoint, "eth_chainId")
	if err != nil {
		return fmt.Errorf("getting chain ID: %w", err)
	}
	id, err := parseQuantity(result)
	if err != nil {
		return fmt.Errorf("invalid chain ID: %w", err)
	}
	if id != endpoint.ChainID {
		return fmt.Errorf("wrong chain: chain ID is %d, expected %d", id, endpoint.ChainID)
	}
	return nil
}

// parseQuantity decodes a JSON-RPC quantity such as "0x10".
func parseQuantity(raw json.RawMessage) (uint64, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return 0, fmt.Errorf("not a string: %w", err)
	}
	digits, ok := strings.CutPrefix(s, "0x")
	if !ok {
		return 0, fmt.Errorf("%q has no 0x prefix", s)
	}
	n, err := strconv.ParseUint(digits, 16, 64)
	if err != nil {
		return 0, err
	}
	return n, nil
}
