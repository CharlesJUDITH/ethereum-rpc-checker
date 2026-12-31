// Package config loads and validates the checker's YAML configuration.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the content of the configuration file.
type Config struct {
	Endpoints []Endpoint `yaml:"endpoints"`
	Interval  Interval   `yaml:"interval"`
	Timeout   Timeout    `yaml:"timeout"`
	Method    string     `yaml:"method"`
	// MaxBlockAge is the age from which the latest block means that the
	// endpoint is stuck. 0 means that the age is not checked. Endpoints can
	// override it, so read it with BlockAgeLimit.
	MaxBlockAge time.Duration `yaml:"max_block_age"`
	Debug       bool          `yaml:"debug"`
	Prometheus  Prometheus    `yaml:"prometheus"`
}

// Prometheus configures the metrics server.
type Prometheus struct {
	Address string `yaml:"address"`
}

// Endpoint is one RPC endpoint to monitor.
type Endpoint struct {
	Name    string `yaml:"name"`
	URL     string `yaml:"url"`
	ChainID uint64 `yaml:"chain_id"` // 0 means that the chain is not verified
	// MaxBlockAge overrides Config.MaxBlockAge. It is a pointer because 0 turns
	// the check off for this endpoint, while nil inherits the global setting.
	MaxBlockAge *time.Duration `yaml:"max_block_age"`
}

// Interval is a duration written as "15s", or as a plain number of minutes.
type Interval time.Duration

// UnmarshalYAML implements yaml.Unmarshaler.
func (i *Interval) UnmarshalYAML(node *yaml.Node) error {
	d, err := parseDuration(node, time.Minute)
	*i = Interval(d)
	return err
}

// Timeout is a duration written as "10s", or as a plain number of seconds.
type Timeout time.Duration

// UnmarshalYAML implements yaml.Unmarshaler.
func (t *Timeout) UnmarshalYAML(node *yaml.Node) error {
	d, err := parseDuration(node, time.Second)
	*t = Timeout(d)
	return err
}

func parseDuration(node *yaml.Node, unit time.Duration) (time.Duration, error) {
	if n, err := strconv.ParseInt(node.Value, 10, 32); err == nil {
		return time.Duration(n) * unit, nil
	}
	d, err := time.ParseDuration(node.Value)
	if err != nil {
		return 0, fmt.Errorf("line %d: %q is not a duration such as 15s or 5m", node.Line, node.Value)
	}
	return d, nil
}

const (
	defaultTimeout = 30 * time.Second
	timeoutNotSet  = Timeout(-1)
)

// CheckInterval is the delay between two rounds of checks.
func (c Config) CheckInterval() time.Duration { return time.Duration(c.Interval) }

// CheckTimeout is the time allowed for one endpoint check.
func (c Config) CheckTimeout() time.Duration { return time.Duration(c.Timeout) }

// BlockAgeLimit is the maximum block age of e, or 0 if its age is not checked.
func (c Config) BlockAgeLimit(e Endpoint) time.Duration {
	if e.MaxBlockAge != nil {
		return *e.MaxBlockAge
	}
	return c.MaxBlockAge
}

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
		Interval:   Interval(5 * time.Minute),
		Timeout:    timeoutNotSet,
		Method:     "eth_blockNumber",
		Prometheus: Prometheus{Address: ":8080"},
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("parsing config file: %w", err)
	}
	if cfg.Timeout == timeoutNotSet {
		// A slow endpoint must not delay the next round of checks by default.
		cfg.Timeout = Timeout(min(defaultTimeout, max(cfg.CheckInterval(), time.Second)))
	}
	if err := cfg.expandEnv(); err != nil {
		return Config{}, fmt.Errorf("invalid config: %w", err)
	}
	if err := cfg.validate(); err != nil {
		return Config{}, fmt.Errorf("invalid config: %w", err)
	}
	return cfg, nil
}

var envVar = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// expandEnv replaces ${NAME} in endpoint URLs with environment variables. It
// runs after YAML parsing, so values cannot change the structure of the file.
func (c Config) expandEnv() error {
	var errs []error
	for i := range c.Endpoints {
		e := &c.Endpoints[i]
		if strings.Contains(envVar.ReplaceAllString(e.URL, ""), "${") {
			errs = append(errs, fmt.Errorf("endpoint #%d: url has an invalid variable, use ${NAME}", i+1))
			continue
		}
		e.URL = envVar.ReplaceAllStringFunc(e.URL, func(match string) string {
			name := envVar.FindStringSubmatch(match)[1]
			value := os.Getenv(name)
			if value == "" {
				errs = append(errs, fmt.Errorf("endpoint #%d: environment variable %s is not set", i+1, name))
			}
			return value
		})
	}
	return errors.Join(errs...)
}

func (c Config) validate() error {
	var errs []error
	if c.CheckInterval() < time.Second {
		errs = append(errs, errors.New("interval must be at least 1 second"))
	}
	if c.CheckTimeout() < time.Second {
		errs = append(errs, errors.New("timeout must be at least 1 second"))
	}
	if c.MaxBlockAge < 0 {
		errs = append(errs, errors.New("max_block_age cannot be negative"))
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
		if e.MaxBlockAge != nil && *e.MaxBlockAge < 0 {
			errs = append(errs, fmt.Errorf("endpoint #%d: max_block_age cannot be negative", i+1))
		}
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
	if c.MaxBlockAge > 0 {
		fmt.Fprintf(&sb, "\n  Max block age: %s", c.MaxBlockAge)
	}
	if c.Debug {
		for _, e := range c.Endpoints {
			fmt.Fprintf(&sb, "\n    - %s: %s", e.Name, MaskURL(e.URL))
			if e.MaxBlockAge != nil {
				fmt.Fprintf(&sb, " (max block age: %s)", *e.MaxBlockAge)
			}
		}
	}
	return sb.String()
}
