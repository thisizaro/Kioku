// Package config loads and validates the server's settings from the environment.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

const (
	minSecretLen  = 32
	tokenAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
)

// Config holds every setting the server reads. Nothing else reads the environment.
type Config struct {
	Env             string
	Port            int
	AllowedHosts    []string
	LogLevel        slog.Level
	ShutdownTimeout time.Duration
	// SpikeToken guards the M0 endpoint. Per-user tokens replace it in T1.3.
	SpikeToken string
}

// Load reads settings through getenv and reports every problem at once, so a misconfigured
// deploy fails with one complete message. Errors never include secret values.
func Load(getenv func(string) string) (Config, error) {
	c := Config{
		Env:             "development",
		Port:            8080,
		ShutdownTimeout: 8 * time.Second,
		SpikeToken:      getenv("SPIKE_TOKEN"),
	}
	var errs []error

	if v := getenv("KIOKU_ENV"); v != "" {
		c.Env = v
	}
	switch c.Env {
	case "development", "test", "production":
	default:
		errs = append(errs, fmt.Errorf("KIOKU_ENV must be development, test or production, got %q", c.Env))
	}
	if v := getenv("PORT"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p < 1 || p > 65535 {
			errs = append(errs, fmt.Errorf("PORT must be a number from 1 to 65535, got %q", v))
		}
		c.Port = p
	}
	if v := getenv("LOG_LEVEL"); v != "" {
		// slog also accepts offsets such as info+2, which Cloud Logging does not know.
		level, ok := map[string]slog.Level{
			"debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError,
		}[strings.ToLower(v)]
		c.LogLevel = level
		if !ok {
			errs = append(errs, fmt.Errorf("LOG_LEVEL must be debug, info, warn or error, got %q", v))
		}
	}
	if v := getenv("SHUTDOWN_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 || d > time.Minute {
			errs = append(errs, fmt.Errorf("SHUTDOWN_TIMEOUT must be a duration up to 60s, such as 8s, got %q", v))
		}
		c.ShutdownTimeout = d
	}
	for h := range strings.SplitSeq(getenv("ALLOWED_HOSTS"), ",") {
		if h = strings.TrimSpace(h); h != "" {
			if strings.ContainsAny(h, "/:*<> \t") {
				errs = append(errs, fmt.Errorf("ALLOWED_HOSTS takes host names without scheme, port or path, got %q", h))
			}
			c.AllowedHosts = append(c.AllowedHosts, h)
		}
	}
	if t := c.SpikeToken; t != "" && (len(t) < minSecretLen || strings.Trim(t, tokenAlphabet) != "") {
		errs = append(errs, fmt.Errorf("SPIKE_TOKEN needs at least %d characters from A-Z a-z 0-9 - _ (check for a trailing newline)", minSecretLen))
	}
	if c.Env == "production" {
		if len(c.AllowedHosts) == 0 {
			errs = append(errs, errors.New("ALLOWED_HOSTS is required in production"))
		}
		if c.SpikeToken == "" {
			errs = append(errs, errors.New("SPIKE_TOKEN is required in production"))
		}
	} else if len(c.AllowedHosts) == 0 {
		c.AllowedHosts = []string{"localhost", "127.0.0.1"}
	}
	return c, errors.Join(errs...)
}
