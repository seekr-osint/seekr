// Package config loads seekr's TOML configuration and resolves the
// directories seekr stores its config and data in.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

// Config is the on-disk configuration (config.toml).
type Config struct {
	Server  Server  `toml:"server" json:"server"`
	General General `toml:"general" json:"general"`
	Auth    Auth    `toml:"auth" json:"auth"`
	Scan    Scan    `toml:"scan" json:"scan"`
	Capture Capture `toml:"capture" json:"capture"`
}

type Server struct {
	// Listen address, e.g. "127.0.0.1:8569". Binding to anything other than
	// loopback without auth enabled prints a warning.
	Listen string `toml:"listen" json:"listen"`
}

type General struct {
	// Open the web interface in the default browser on start.
	Browser bool `toml:"browser" json:"browser"`
	// Directory holding the database. Defaults to the OS data directory.
	DataDir string `toml:"data_dir" json:"data_dir"`
}

type Auth struct {
	// Require a login. When enabled and no user exists yet, the web
	// interface asks to create the first account.
	Enabled bool `toml:"enabled" json:"enabled"`
}

type Scan struct {
	// Concurrent requests during account scans.
	Workers int `toml:"workers" json:"workers"`
	// Per-request timeout in seconds.
	TimeoutSeconds int `toml:"timeout_seconds" json:"timeout_seconds"`
	// Optional HTTP(S) or SOCKS5 proxy URL used for all outgoing lookups.
	Proxy string `toml:"proxy" json:"proxy"`
	// User agent sent with outgoing lookups.
	UserAgent string `toml:"user_agent" json:"user_agent"`
	// JitterMS adds a random delay of up to this many milliseconds before
	// each outgoing request, so lookups look less like a burst.
	JitterMS int `toml:"jitter_ms" json:"jitter_ms"`
}

type Capture struct {
	// BrowserPath is a Chromium/Chrome binary used for evidence screenshots
	// and PDF reports. Empty means search the usual locations.
	BrowserPath string `toml:"browser_path" json:"browser_path"`
}

// Default returns the default configuration.
func Default() Config {
	return Config{
		Server:  Server{Listen: "127.0.0.1:8569"},
		General: General{Browser: true},
		Scan: Scan{
			Workers:        16,
			TimeoutSeconds: 12,
			UserAgent:      "Mozilla/5.0 (X11; Linux x86_64; rv:128.0) Gecko/20100101 Firefox/128.0",
		},
	}
}

// Dir returns the directory seekr reads config.toml and services.json from.
// SEEKR_CONFIG_DIR overrides the OS default.
func Dir() (string, error) {
	if d := os.Getenv("SEEKR_CONFIG_DIR"); d != "" {
		return d, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate config dir: %w", err)
	}
	return filepath.Join(base, "seekr"), nil
}

// DefaultDataDir returns the directory the database lives in when the config
// does not set one. SEEKR_DATA_DIR overrides it.
func DefaultDataDir() (string, error) {
	if d := os.Getenv("SEEKR_DATA_DIR"); d != "" {
		return d, nil
	}
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "seekr"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		// Fall back to the config dir (e.g. %AppData% on Windows).
		return Dir()
	}
	if os.PathSeparator == '\\' {
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return filepath.Join(d, "seekr"), nil
		}
	}
	return filepath.Join(home, ".local", "share", "seekr"), nil
}

// Path returns the full path of config.toml.
func Path() (string, error) {
	d, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "config.toml"), nil
}

// Load reads config.toml, returning the defaults when it does not exist.
func Load() (Config, error) {
	cfg := Default()
	p, err := Path()
	if err != nil {
		return cfg, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("read %s: %w", p, err)
	}
	if err := toml.Unmarshal(b, &cfg); err != nil {
		return Default(), fmt.Errorf("parse %s: %w", p, err)
	}
	cfg.normalize()
	return cfg, nil
}

func (c *Config) normalize() {
	d := Default()
	if c.Server.Listen == "" {
		c.Server.Listen = d.Server.Listen
	}
	if c.Scan.Workers <= 0 {
		c.Scan.Workers = d.Scan.Workers
	}
	if c.Scan.TimeoutSeconds <= 0 {
		c.Scan.TimeoutSeconds = d.Scan.TimeoutSeconds
	}
	if c.Scan.UserAgent == "" {
		c.Scan.UserAgent = d.Scan.UserAgent
	}
}

// Save writes the configuration to config.toml.
func (c Config) Save() error {
	p, err := Path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := toml.Marshal(c)
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o644)
}

// ResolvedDataDir returns the configured data dir or the OS default.
func (c Config) ResolvedDataDir() (string, error) {
	if c.General.DataDir != "" {
		return c.General.DataDir, nil
	}
	return DefaultDataDir()
}
