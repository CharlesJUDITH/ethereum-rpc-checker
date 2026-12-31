// Package config loads and validates the checker's YAML configuration.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the content of the configuration file.
type Config struct {
	Endpoints  []Endpoint `yaml:"endpoints"`
	Interval   int        `yaml:"interval"` // minutes between checks
	Timeout    int        `yaml:"timeout"`  // seconds allowed per check
	Method     string     `yaml:"method"`
	Debug      bool       `yaml:"debug"`
	Prometheus Prometheus `yaml:"prometheus"`
}

// Prometheus configures the metrics server.
type Prometheus struct {
	Address string `yaml:"address"`
}

// Endpoint is one RPC endpoint to monitor.
type Endpoint struct {
	Name string `yaml:"name"`
	URL  string `yaml:"url"`
}

// CheckInterval is the delay between two rounds of checks.
func (c Config) CheckInterval() time.Duration { return time.Duration(c.Interval) * time.Minute }

// CheckTimeout is the time allowed for one endpoint check.
func (c Config) CheckTimeout() time.Duration { return time.Duration(c.Timeout) * time.Second }

// Load reads and validates the configuration file at path.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("reading config file: %w", err)
	}
	return Parse(data)
}

// Parse decodes and validates YAML configuration, applying defaults for
// omitted settings. Unknown fields are rejected.
func Parse(data []byte) (Config, error) {
	cfg := Config{
		Interval:   5,
		Timeout:    30,
		Method:     "eth_blockNumber",
		Prometheus: Prometheus{Address: ":8080"},
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("parsing config file: %w", err)
	}
	if err := cfg.validate(); err != nil {
		return Config{}, fmt.Errorf("invalid config: %w", err)
	}
	return cfg, nil
}

func (c Config) validate() error {
	var errs []error
	if c.Interval <= 0 {
		errs = append(errs, errors.New("interval must be at least 1 minute"))
	}
	if c.Timeout <= 0 {
		errs = append(errs, errors.New("timeout must be at least 1 second"))
	}
	if c.Method == "" {
		errs = append(errs, errors.New("method cannot be empty"))
	}
	if c.Prometheus.Address == "" {
		errs = append(errs, errors.New("prometheus.address cannot be empty"))
	}
	if len(c.Endpoints) == 0 {
		errs = append(errs, errors.New("at least one endpoint is required"))
	}
	seen := make(map[string]bool, len(c.Endpoints))
	for i, e := range c.Endpoints {
		if e.Name == "" {
			errs = append(errs, fmt.Errorf("endpoint #%d: name cannot be empty", i+1))
		} else if seen[e.Name] {
			// The name is the metric label, so duplicates would overwrite each other.
			errs = append(errs, fmt.Errorf("endpoint #%d: duplicate name %q", i+1, e.Name))
		}
		seen[e.Name] = true
		if err := validateURL(e.URL); err != nil {
			errs = append(errs, fmt.Errorf("endpoint #%d: %w", i+1, err))
		}
	}
	return errors.Join(errs...)
}

// validateURL never includes the URL in its errors, as it may hold credentials.
func validateURL(raw string) error {
	if raw == "" {
		return errors.New("url cannot be empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("url is malformed")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("url must start with http:// or https://")
	}
	if u.Hostname() == "" {
		return errors.New("url has no host")
	}
	return nil
}

// MaskURL returns only the scheme and host of raw. Providers put API keys in
// the path, query or user info, so all of those are hidden.
func MaskURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "invalid URL"
	}
	masked := u.Scheme + "://" + u.Host
	if strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.User != nil {
		masked += "/***"
	}
	return masked
}

// String describes the configuration without exposing credentials.
func (c Config) String() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "  Interval: %s\n  Timeout: %s\n  Method: %s\n  Metrics address: %s\n  Endpoints: %d",
		c.CheckInterval(), c.CheckTimeout(), c.Method, c.Prometheus.Address, len(c.Endpoints))
	if c.Debug {
		for _, e := range c.Endpoints {
			fmt.Fprintf(&sb, "\n    - %s: %s", e.Name, MaskURL(e.URL))
		}
	}
	return sb.String()
}
