package config

import (
	"strings"
	"testing"
)

func TestParseDefaults(t *testing.T) {
	cfg, err := Parse([]byte("endpoints: [{name: a, url: 'http://localhost:8545'}]"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Interval != 5 || cfg.Timeout != 30 || cfg.Method != "eth_blockNumber" || cfg.Prometheus.Address != ":8080" {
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
