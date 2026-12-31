package checker

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/CharlesJUDITH/ethereum-rpc-checker/internal/config"
)

func newServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newChecker(method string, urls ...string) *Checker {
	cfg := config.Config{
		Interval: config.Interval(time.Minute),
		Timeout:  config.Timeout(time.Second),
		Method:   method,
	}
	for i, u := range urls {
		cfg.Endpoints = append(cfg.Endpoints, config.Endpoint{Name: string(rune('a' + i)), URL: u})
	}
	return New(cfg, prometheus.NewRegistry())
}

func TestCheck(t *testing.T) {
	const block = "eth_blockNumber"
	tests := map[string]struct {
		method, body string
		status       int
		healthy      float64
		block        float64 // 0 means that the metric must be absent
	}{
		"block number":        {block, `{"result":"0x10"}`, 200, 1, 16},
		"other chain":         {"kaia_blockNumber", `{"result":"0x10"}`, 200, 1, 16},
		"boolean result":      {"eth_syncing", `{"result":false}`, 200, 1, 0},
		"chain id":            {"eth_chainId", `{"result":"0x1"}`, 200, 1, 0},
		"rpc error":           {block, `{"error":{"code":-32601,"message":"no"}}`, 200, 0, 0},
		"http error":          {block, `{"result":"0x10"}`, 503, 0, 0},
		"not json":            {block, `<html>`, 200, 0, 0},
		"null result":         {block, `{"result":null}`, 200, 0, 0},
		"no prefix":           {block, `{"result":"10"}`, 200, 0, 0},
		"no digits":           {block, `{"result":"0x"}`, 200, 0, 0},
		"block is not string": {block, `{"result":16}`, 200, 0, 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			c := newChecker(tt.method, newServer(t, tt.status, tt.body).URL)
			c.CheckAll(t.Context())
			if got := testutil.ToFloat64(c.healthy); got != tt.healthy {
				t.Errorf("healthy = %v, want %v", got, tt.healthy)
			}
			if got := testutil.CollectAndCount(c.lastSuccess); got != int(tt.healthy) {
				t.Errorf("last success series = %d, want %v", got, tt.healthy)
			}
			if tt.block == 0 {
				if n := testutil.CollectAndCount(c.blockNumber); n != 0 {
					t.Errorf("unexpected block number metric")
				}
			} else if got := testutil.ToFloat64(c.blockNumber); got != tt.block {
				t.Errorf("block = %v, want %v", got, tt.block)
			}
		})
	}
}

func TestRequestFormat(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected request: %s %v", r.Method, r.Header)
		}
		json.NewDecoder(r.Body).Decode(&got)
		io.WriteString(w, `{"result":"0x1"}`)
	}))
	defer srv.Close()
	newChecker("eth_blockNumber", srv.URL).CheckAll(t.Context())
	params, isList := got["params"].([]any)
	if got["jsonrpc"] != "2.0" || got["method"] != "eth_blockNumber" || got["id"] == nil || !isList || len(params) != 0 {
		t.Errorf("unexpected body: %v", got)
	}
}

func TestSlowEndpointTimesOutWithoutBlockingOthers(t *testing.T) {
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer slow.Close()
	defer close(release)
	fast := newServer(t, 200, `{"result":"0x1"}`)

	c := newChecker("eth_blockNumber", slow.URL, slow.URL, fast.URL)
	start := time.Now()
	c.CheckAll(t.Context())
	if d := time.Since(start); d > 1900*time.Millisecond {
		t.Errorf("checks took %s, so they are not concurrent", d)
	}
	for name, want := range map[string]float64{"a": 0, "b": 0, "c": 1} {
		if got := testutil.ToFloat64(c.healthy.WithLabelValues(name, "")); got != want {
			t.Errorf("healthy{%s} = %v, want %v", name, got, want)
		}
	}
}

func TestRunChecksImmediatelyAndStops(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	called := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"result":"0x1"}`)
		called <- struct{}{}
	}))
	defer srv.Close()
	done := make(chan struct{})
	go func() { defer close(done); newChecker("eth_blockNumber", srv.URL).Run(ctx) }()

	for _, step := range []struct {
		name string
		ch   chan struct{}
	}{{"first check", called}, {"stop", done}} {
		select {
		case <-step.ch:
			cancel()
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %s", step.name)
		}
	}
}

func TestLogsDoNotLeakURLSecrets(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)

	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close() // connection refused
	c := newChecker("eth_blockNumber", srv.URL+"/v3/SECRET?key=SECRET")
	c.cfg.Debug = true
	c.CheckAll(t.Context())
	if out := buf.String(); !strings.Contains(out, "❌") || strings.Contains(out, "SECRET") {
		t.Errorf("want a failure without the secret, got: %s", out)
	}
}

func TestChainID(t *testing.T) {
	tests := map[string]struct {
		chainResponse string
		healthy       bool
		err           string
	}{
		"right chain": {`{"result":"0x1"}`, true, ""},
		"wrong chain": {`{"result":"0xa"}`, false, "chain ID is 10, expected 1"},
		"rpc error":   {`{"error":{"code":1,"message":"no"}}`, false, "getting chain ID"},
		"not a chain": {`{"result":true}`, false, "invalid chain ID"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				if strings.Contains(string(body), "eth_chainId") {
					io.WriteString(w, tt.chainResponse)
					return
				}
				io.WriteString(w, `{"result":"0x10"}`)
			}))
			defer srv.Close()
			c := newChecker("eth_blockNumber", srv.URL)
			c.cfg.Endpoints[0].ChainID = 1

			res := c.CheckAll(t.Context())[0]
			if res.Healthy != tt.healthy || !strings.Contains(res.Error, tt.err) {
				t.Errorf("unexpected result: %+v", res)
			}
			// The block number of another chain must not be reported.
			if (res.BlockNumber != nil) != tt.healthy || testutil.CollectAndCount(c.blockNumber) != map[bool]int{true: 1}[tt.healthy] {
				t.Errorf("unexpected block number: %+v", res)
			}
			if got := testutil.ToFloat64(c.healthy.WithLabelValues("a", "1")); (got == 1) != tt.healthy {
				t.Errorf("healthy = %v", got)
			}
		})
	}
}
