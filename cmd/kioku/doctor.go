package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/thisizaro/kioku/internal/config"
	"github.com/thisizaro/kioku/internal/store/postgres"
)

const doctorHealthTimeout = 10 * time.Second

// doctorVersion reads the migration version without writing anything.
type doctorVersion func(ctx context.Context, url string) (current, target int64, err error)

// doctor checks a self-hosted setup, one line per check, and says what to do about each
// problem. It never prints a setting's value, so its output is safe to paste into a bug report.
func doctor(ctx context.Context, args []string, getenv func(string) string, out io.Writer, version doctorVersion, client *http.Client) error {
	flags := flag.NewFlagSet("doctor", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	urlFlag := flags.String("url", "", "address to probe, default PUBLIC_BASE_URL")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		return errUsage
	}
	var b strings.Builder
	failed := false
	report := func(ok bool, name, text, next string) {
		status := "ok      "
		if !ok {
			status, failed = "problem ", true
		}
		fmt.Fprintf(&b, "%s %s: %s\n", status, name, text)
		if !ok {
			fmt.Fprintf(&b, "         Next: %s\n", next)
		}
	}

	cfg, err := config.Load(getenv)
	if err != nil {
		report(false, "configuration", strings.ReplaceAll(err.Error(), "\n", "; "),
			"fix the settings listed (usually in your .env file) and run doctor again; setting values are never printed")
	} else {
		report(true, "configuration", "settings load for KIOKU_ENV="+cfg.Env, "")
	}

	switch u, perr := url.Parse(cfg.PublicBaseURL); {
	case err != nil && getenv("PUBLIC_BASE_URL") == "":
		report(false, "public address", "PUBLIC_BASE_URL is not set", "set PUBLIC_BASE_URL to your https address, such as https://kioku.example.com")
	case err != nil && !strings.Contains(err.Error(), "PUBLIC_BASE_URL"):
		// The settings did not load for another reason, so cfg may be partial; judging the address
		// from it would print a misleading problem.
		fmt.Fprintf(&b, "skipped  public address: skipped: fix the configuration first\n")
	case perr != nil || u.Scheme != "https":
		report(false, "public address", "PUBLIC_BASE_URL is not an https address", "set PUBLIC_BASE_URL to the https address Claude will use; Claude refuses plain http")
	case !slices.Contains(cfg.AllowedHosts, u.Hostname()):
		report(false, "public address", "the host of PUBLIC_BASE_URL is not in ALLOWED_HOSTS", "add the host name of PUBLIC_BASE_URL to ALLOWED_HOSTS, or the server answers every request with an error")
	default:
		report(true, "public address", "https, and the host is allowed", "")
	}

	dbURL, merr := config.MigrationURL(getenv)
	if merr != nil {
		report(false, "database", merr.Error(), "set DATABASE_URL (or DATABASE_URL_DIRECT) to your Postgres connection string")
	} else if current, target, verr := version(ctx, dbURL); verr != nil {
		report(false, "database", "the database did not answer", "check that Postgres is running and DATABASE_URL is right, for example with docker compose ps")
	} else if current < target {
		report(false, "database", fmt.Sprintf("migrations are behind (at %d, need %d)", current, target), "run kioku migrate up (with Docker: docker compose up -d --build --wait, which migrates first)")
	} else {
		report(true, "database", fmt.Sprintf("answers, migrations are current (version %d)", current), "")
	}

	target := strings.TrimSuffix(*urlFlag, "/")
	if target == "" {
		target = cfg.PublicBaseURL
	}
	if err := probeHealth(ctx, client, target+"/healthz"); err != nil {
		report(false, "server", err.Error(), "start the server (docker compose up -d --wait), check Tailscale Funnel with tailscale funnel status, or pass --url with the address to test")
	} else {
		report(true, "server", target+"/healthz answers ok", "")
	}

	if _, err := io.WriteString(out, b.String()); err != nil {
		return err
	}
	if failed {
		return errors.New("doctor found problems")
	}
	return nil
}

func probeHealth(ctx context.Context, client *http.Client, healthURL string) error {
	ctx, cancel := context.WithTimeout(ctx, doctorHealthTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
	if err != nil {
		return errors.New("the address to test is not a valid URL")
	}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("no answer within 10 seconds")
	}
	defer func() { _ = resp.Body.Close() }()
	var body struct {
		OK bool `json:"ok"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<10)).Decode(&body) != nil || !body.OK {
		return fmt.Errorf("answered, but not with {\"ok\":true} (status %d)", resp.StatusCode)
	}
	return nil
}

func runDoctor(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	return doctor(ctx, args, getenv, out, func(ctx context.Context, u string) (int64, int64, error) {
		return postgres.Version(ctx, u)
	}, http.DefaultClient)
}
