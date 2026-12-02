// Package config loads and validates the server's settings from the environment.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/thisizaro/kioku/internal/domain"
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
	DatabaseURL     string // pooled connection string
	TokenPepper     string // HMAC key for stored tokens
	SessionSecret   string // HMAC key for dashboard cookies
	PublicBaseURL   string // printed in connector URLs, without a trailing slash
	DefaultTimezone string // for new learners
	RateLimitPerMin int    // tool calls per learner per minute
}

// Load reads settings through getenv and reports every problem at once, so a misconfigured
// deploy fails with one complete message. Errors never include secret values.
func Load(getenv func(string) string) (Config, error) {
	c := Config{
		Env:             "development",
		Port:            8080,
		ShutdownTimeout: 8 * time.Second,
		TokenPepper:     getenv("TOKEN_PEPPER"),
		SessionSecret:   getenv("SESSION_SECRET"),
		PublicBaseURL:   "http://localhost:8080",
		DefaultTimezone: "Asia/Kolkata",
		RateLimitPerMin: 60,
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
	if t := c.TokenPepper; t != "" && (len(t) < minSecretLen || strings.Trim(t, tokenAlphabet) != "") {
		errs = append(errs, fmt.Errorf("TOKEN_PEPPER needs at least %d characters from A-Z a-z 0-9 - _ (check for a trailing newline)", minSecretLen))
	}
	if t := c.SessionSecret; t != "" && (len(t) < minSecretLen || strings.Trim(t, tokenAlphabet) != "") {
		errs = append(errs, fmt.Errorf("SESSION_SECRET needs at least %d characters from A-Z a-z 0-9 - _ (check for a trailing newline)", minSecretLen))
	}
	if v := getenv("RATE_LIMIT_PER_MIN"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 10000 {
			errs = append(errs, fmt.Errorf("RATE_LIMIT_PER_MIN must be a number from 1 to 10000, got %q", v))
		}
		c.RateLimitPerMin = n
	}
	if v := getenv("DEFAULT_TIMEZONE"); v != "" {
		if _, err := domain.Location(v); err != nil {
			errs = append(errs, fmt.Errorf("DEFAULT_TIMEZONE: %w", err))
		}
		c.DefaultTimezone = v
	}
	if v := getenv("PUBLIC_BASE_URL"); v != "" {
		u, err := url.Parse(strings.TrimSuffix(v, "/"))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(v, "#") {
			errs = append(errs, fmt.Errorf("PUBLIC_BASE_URL must look like https://kioku.example.com, got %q", v))
		} else {
			c.PublicBaseURL = u.String()
		}
	}
	c.DatabaseURL = getenv("DATABASE_URL")
	for _, name := range []string{"DATABASE_URL", "DATABASE_URL_DIRECT"} {
		if v := getenv(name); v != "" {
			if _, _, err := parseDatabaseURL(name, v); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if c.Env == "production" {
		if len(c.AllowedHosts) == 0 {
			errs = append(errs, errors.New("ALLOWED_HOSTS is required in production"))
		}
		if c.DatabaseURL == "" {
			errs = append(errs, errors.New("DATABASE_URL is required in production"))
		}
		if c.TokenPepper == "" {
			errs = append(errs, errors.New("TOKEN_PEPPER is required in production"))
		}
		if c.SessionSecret == "" {
			errs = append(errs, errors.New("SESSION_SECRET is required in production"))
		}
		if !strings.HasPrefix(c.PublicBaseURL, "https://") {
			errs = append(errs, errors.New("PUBLIC_BASE_URL must be an https URL in production"))
		}
	} else if len(c.AllowedHosts) == 0 {
		c.AllowedHosts = []string{"localhost", "127.0.0.1"}
	}
	return c, errors.Join(errs...)
}

// MigrationURL is the database URL for migrations: the direct one if set. A pooled endpoint
// is refused because the migration lock needs a real session. Nothing else is required.
func MigrationURL(getenv func(string) string) (string, error) {
	for _, name := range []string{"DATABASE_URL_DIRECT", "DATABASE_URL"} {
		v := getenv(name)
		if v == "" {
			continue
		}
		host, _, err := parseDatabaseURL(name, v)
		if err != nil {
			return "", err
		}
		if first, _, _ := strings.Cut(host, "."); strings.HasSuffix(first, "-pooler") {
			return "", errors.New("migrations need the direct connection string: set DATABASE_URL_DIRECT")
		}
		return v, nil
	}
	return "", errors.New("DATABASE_URL is not set")
}

// IsLocal reports whether a database URL names this machine or a container beside it.
func IsLocal(databaseURL string) bool {
	_, local, err := parseDatabaseURL("", databaseURL)
	return err == nil && local
}

// parseDatabaseURL checks a connection string without ever quoting it. Remote databases need
// TLS; a host without a dot is a container or machine on the local network.
func parseDatabaseURL(name, v string) (host string, local bool, err error) {
	u, parseErr := url.Parse(v)
	if parseErr != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Hostname() == "" {
		return "", false, fmt.Errorf("%s must look like postgres://user:password@host/database", name)
	}
	q := u.Query()
	if strings.ContainsAny(u.Host, ",") || strings.Count(u.Path, "/") > 1 || strings.Contains(u.Path, "@") || q.Has("host") || q.Has("hostaddr") {
		return "", false, fmt.Errorf("%s must name one host, with special characters in the password percent-encoded", name)
	}
	host = u.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		local = ip.IsLoopback()
	} else {
		local = !strings.Contains(host, ".")
	}
	switch q.Get("sslmode") {
	case "require", "verify-ca", "verify-full":
	default:
		if !local {
			return "", false, fmt.Errorf("%s needs sslmode=require or stronger for a remote database", name)
		}
	}
	return host, local, nil
}
