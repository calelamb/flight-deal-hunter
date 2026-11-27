// Package config loads flight-hunter configuration.
//
// Precedence (lowest to highest): built-in defaults, JSON config file,
// explicitly-set CLI flags. No package-level mutable state is kept; callers
// own the Config value they load.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

// Config is the complete runtime configuration.
type Config struct {
	Origins                 []string `json:"origins"`
	Destinations            []string `json:"destinations"`
	WindowDays              int      `json:"window_days"`
	MaxQueries              int      `json:"max_queries"`
	StandoutThresholdUSD    float64  `json:"standout_threshold_usd"`
	DBPath                  string   `json:"db_path"`
	ServerAddr              string   `json:"server_addr"`
	ProviderTimeoutSeconds  int      `json:"provider_timeout_seconds"`
	Concurrency             int      `json:"concurrency"`
	Retries                 int      `json:"retries"`
	RequestDelayMillis      int      `json:"request_delay_millis"`
	CircuitFailureThreshold int      `json:"circuit_failure_threshold"`
	CircuitCooldownSeconds  int      `json:"circuit_cooldown_seconds"`
	SidecarPython           string   `json:"sidecar_python"`
	SidecarScript           string   `json:"sidecar_script"`
	LogLevel                string   `json:"log_level"`
}

// Defaults returns the built-in configuration.
func Defaults() Config {
	return Config{
		Origins:                 []string{"PVU", "SLC"},
		Destinations:            []string{"LAS", "AZA", "PHX", "DEN", "LAX", "SFO", "OAK", "SJC", "SNA", "SAN", "PSP", "SMF", "BUR", "LGB", "SEA", "PDX", "EUG", "GEG", "BLI", "BOI", "BOS", "JFK", "LGA", "EWR", "DCA", "IAD", "BWI", "PHL", "RDU", "CLT", "ATL", "BNA", "MCO", "TPA", "MIA", "FLL"},
		WindowDays:              14,
		MaxQueries:              80,
		StandoutThresholdUSD:    120,
		DBPath:                  "data/flight-hunter.db",
		ServerAddr:              ":8420",
		ProviderTimeoutSeconds:  60,
		Concurrency:             4,
		Retries:                 1,
		RequestDelayMillis:      250,
		CircuitFailureThreshold: 3,
		CircuitCooldownSeconds:  90,
		SidecarPython:           "",
		SidecarScript:           "sidecar/fetch.py",
		LogLevel:                "info",
	}
}

// LoadFile overlays a JSON config file (if path is non-empty) onto c.
// A missing file at an explicitly supplied path is an error.
func LoadFile(c *Config, path string) error {
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read config %s: %w", path, err)
	}
	// Decode over the existing values so omitted fields keep their
	// current (default or previously-set) values.
	if err := json.Unmarshal(b, c); err != nil {
		return fmt.Errorf("parse config %s: %w", path, err)
	}
	return nil
}

// Overrides carries values explicitly set via CLI flags. Nil / zero
// sentinel fields mean "not set"; use the Has* booleans for scalars.
type Overrides struct {
	Origins              []string
	Destinations         []string
	WindowDays           int
	HasWindowDays        bool
	MaxQueries           int
	HasMaxQueries        bool
	StandoutThresholdUSD float64
	HasStandout          bool
	DBPath               string
	ServerAddr           string
	LogLevel             string
}

// Apply overlays explicitly-set CLI values onto c.
func (c *Config) Apply(o Overrides) {
	if len(o.Origins) > 0 {
		c.Origins = o.Origins
	}
	if len(o.Destinations) > 0 {
		c.Destinations = o.Destinations
	}
	if o.HasWindowDays {
		c.WindowDays = o.WindowDays
	}
	if o.HasMaxQueries {
		c.MaxQueries = o.MaxQueries
	}
	if o.HasStandout {
		c.StandoutThresholdUSD = o.StandoutThresholdUSD
	}
	if o.DBPath != "" {
		c.DBPath = o.DBPath
	}
	if o.ServerAddr != "" {
		c.ServerAddr = o.ServerAddr
	}
	if o.LogLevel != "" {
		c.LogLevel = o.LogLevel
	}
}

// Validate checks the effective configuration.
func (c Config) Validate() error {
	if len(c.Origins) == 0 {
		return fmt.Errorf("at least one origin is required")
	}
	if len(c.Destinations) == 0 {
		return fmt.Errorf("at least one destination is required")
	}
	if c.WindowDays < 1 || c.WindowDays > 60 {
		return fmt.Errorf("window_days must be between 1 and 60, got %d", c.WindowDays)
	}
	if c.MaxQueries < 0 {
		return fmt.Errorf("max_queries must be >= 0")
	}
	if c.Concurrency < 1 {
		return fmt.Errorf("concurrency must be >= 1")
	}
	if c.ProviderTimeoutSeconds < 1 {
		return fmt.Errorf("provider_timeout_seconds must be >= 1")
	}
	if c.DBPath == "" {
		return fmt.Errorf("db_path must not be empty")
	}
	if c.ServerAddr == "" {
		return fmt.Errorf("server_addr must not be empty")
	}
	return nil
}

// ProviderTimeout is the per-query provider timeout.
func (c Config) ProviderTimeout() time.Duration {
	return time.Duration(c.ProviderTimeoutSeconds) * time.Second
}

// CircuitCooldown is the circuit-breaker cooldown.
func (c Config) CircuitCooldown() time.Duration {
	return time.Duration(c.CircuitCooldownSeconds) * time.Second
}

// RequestDelay is the polite pause between queries per worker.
func (c Config) RequestDelay() time.Duration {
	return time.Duration(c.RequestDelayMillis) * time.Millisecond
}

// ResolveSidecarPython picks the interpreter: explicit config wins, then
// the sidecar virtualenv, then python3 on PATH.
func (c Config) ResolveSidecarPython() string {
	if c.SidecarPython != "" {
		return c.SidecarPython
	}
	if _, err := os.Stat("sidecar/.venv/bin/python"); err == nil {
		return "sidecar/.venv/bin/python"
	}
	return "python3"
}

// SplitList parses a comma-separated airport list, upper-casing codes.
func SplitList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.ToUpper(strings.TrimSpace(p))
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// LogLevelValue maps the configured level name to a slog level value.
func LogLevelValue(name string) (int, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "info":
		return 0, nil // slog.LevelInfo
	case "debug":
		return -4, nil // slog.LevelDebug
	case "warn", "warning":
		return 4, nil // slog.LevelWarn
	case "error":
		return 8, nil // slog.LevelError
	default:
		return 0, fmt.Errorf("unknown log level %q", name)
	}
}
