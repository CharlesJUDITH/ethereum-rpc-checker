package config

import (
	"strings"
	"testing"
	"time"
)

func TestParseDefaults(t *testing.T) {
	cfg, err := Parse([]byte("endpoints: [{name: a, url: 'http://localhost:8545'}]"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CheckInterval() != 5*time.Minute || cfg.CheckTimeout() != 30*time.Second || cfg.Method != "eth_blockNumber" || cfg.Prometheus.Address != ":8080" {
		t.Errorf("unexpected defaults: %+v", cfg)
	}
}

func TestExampleConfigIsValid(t *testing.T) {
	if _, err := Load("../../config.example.yaml"); err != nil {
		t.Fatal(err)
	}
}

func TestParseErrors(t *testing.T) {
	const ok = "endpoints: [{name: a, url: 'http://localhost'}]\n"
	tests := map[string]struct{ yaml, want string }{
		"empty file":     {"", "at least one endpoint"},
		"unknown field":  {ok + "nope: 1", "nope"},
		"zero interval":  {ok + "interval: 0", "interval"},
		"zero timeout":   {ok + "timeout: 0", "timeout"},
		"short interval": {ok + "interval: 100ms", "interval"},
		"bad interval":   {ok + "interval: often", "not a duration"},
		"negative age":   {ok + "max_block_age: -1m", "max_block_age"},
		"age, no unit":   {ok + "max_block_age: 120", "120"},
		"endpoint age":   {"endpoints: [{name: a, url: 'http://x', max_block_age: -1m}]", "endpoint #1: max_block_age"},
		"bad chain id":   {"endpoints: [{name: a, url: 'http://x', chain_id: mainnet}]", "mainnet"},
		"bad variable":   {"endpoints: [{name: a, url: 'http://x/${A-B}'}]", "invalid variable"},
		"empty method":   {ok + "method: ''", "method"},
		"empty address":  {ok + "prometheus: {address: ''}", "address"},
		"missing name":   {"endpoints: [{url: 'http://localhost'}]", "name cannot be empty"},
		"missing url":    {"endpoints: [{name: a}]", "url cannot be empty"},
		"bad scheme":     {"endpoints: [{name: a, url: 'ws://localhost'}]", "http://"},
		"no host":        {"endpoints: [{name: a, url: 'http://'}]", "no host"},
		"duplicate name": {"endpoints: [{name: a, url: 'http://x'}, {name: a, url: 'http://y'}]", "duplicate"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(tt.yaml))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got error %v, want one containing %q", err, tt.want)
			}
		})
	}
}

func TestBlockAgeLimit(t *testing.T) {
	const endpoints = `endpoints:
  - {name: inherits, url: 'http://x'}
  - {name: overrides, url: 'http://x', max_block_age: 30s}
  - {name: disabled, url: 'http://x', max_block_age: 0s}
`
	tests := map[string]struct {
		yaml string
		want [3]time.Duration
	}{
		"with global limit":    {endpoints + "max_block_age: 2m", [3]time.Duration{2 * time.Minute, 30 * time.Second, 0}},
		"without global limit": {endpoints, [3]time.Duration{0, 30 * time.Second, 0}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cfg, err := Parse([]byte(tt.yaml))
			if err != nil {
				t.Fatal(err)
			}
			for i, e := range cfg.Endpoints {
				if got := cfg.BlockAgeLimit(e); got != tt.want[i] {
					t.Errorf("%s: got %s, want %s", e.Name, got, tt.want[i])
				}
			}
		})
	}
}

func TestSecretsAreHidden(t *testing.T) {
	for _, raw := range []string{
		"https://node.example/v3/SECRET",
		"https://node.example/?apikey=SECRET",
		"https://user:SECRET@node.example",
		"https://SECRET@node.example",
	} {
		if got := MaskURL(raw); got != "https://node.example/***" {
			t.Errorf("MaskURL(%q) = %q", raw, got)
		}
		cfg := Config{Debug: true, Endpoints: []Endpoint{{Name: "a", URL: raw}}}
		if strings.Contains(cfg.String(), "SECRET") {
			t.Errorf("String() leaks the secret of %q", raw)
		}
	}
	if got := MaskURL("http://localhost:8545"); got != "http://localhost:8545" {
		t.Errorf("plain URL changed to %q", got)
	}
	_, err := Parse([]byte("endpoints: [{name: a, url: 'https://node.example/%zzSECRET'}]"))
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("want an error without the secret, got %v", err)
	}
}

func TestDurations(t *testing.T) {
	tests := map[string]struct{ interval, timeout time.Duration }{
		"interval: 2":                 {2 * time.Minute, 30 * time.Second},
		"interval: 15s":               {15 * time.Second, 15 * time.Second}, // default timeout follows
		"interval: 1h\ntimeout: 45":   {time.Hour, 45 * time.Second},
		"interval: 15s\ntimeout: 20s": {15 * time.Second, 20 * time.Second},
	}
	for yaml, want := range tests {
		cfg, err := Parse([]byte("endpoints: [{name: a, url: 'http://x'}]\n" + yaml))
		if err != nil {
			t.Errorf("%q: %v", yaml, err)
			continue
		}
		if cfg.CheckInterval() != want.interval || cfg.CheckTimeout() != want.timeout {
			t.Errorf("%q: got %s and %s", yaml, cfg.CheckInterval(), cfg.CheckTimeout())
		}
	}
}

func TestEnvironmentVariables(t *testing.T) {
	t.Setenv("RPC_TEST_KEY", "SECRET")
	t.Setenv("RPC_TEST_EMPTY", "")
	cfg, err := Parse([]byte("endpoints: [{name: a, url: 'https://x/v3/${RPC_TEST_KEY}?a=$b'}]"))
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Endpoints[0].URL; got != "https://x/v3/SECRET?a=$b" {
		t.Errorf("url = %q", got)
	}
	_, err = Parse([]byte("endpoints: [{name: a, url: 'https://x/${RPC_TEST_KEY}/${RPC_TEST_EMPTY}'}]"))
	if err == nil || !strings.Contains(err.Error(), "RPC_TEST_EMPTY is not set") || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("unexpected error: %v", err)
	}
}
