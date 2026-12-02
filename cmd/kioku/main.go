// Command kioku runs the Kioku MCP server and its maintenance subcommands.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // embeds the tz database, so zones load on any base image

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/app"
	"github.com/thisizaro/kioku/internal/auth"
	"github.com/thisizaro/kioku/internal/clock"
	"github.com/thisizaro/kioku/internal/config"
	"github.com/thisizaro/kioku/internal/httpserver"
	"github.com/thisizaro/kioku/internal/logging"
	"github.com/thisizaro/kioku/internal/mcpserver"
	"github.com/thisizaro/kioku/internal/srs"
	"github.com/thisizaro/kioku/internal/store/postgres"
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second signal ends the process at once
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	if errors.Is(err, errUsage) {
		fmt.Fprintln(os.Stderr, err)
	}
	if err != nil {
		os.Exit(1)
	}
}

var errUsage = errors.New(`usage:
  kioku serve
  kioku migrate up | down | status
  kioku user create --name NAME [--tz ZONE]
  kioku token rotate --user ID --label claude-connector|dashboard
  kioku token revoke --user ID --label claude-connector|dashboard`)

// run executes one command. Command output, which can hold new tokens, goes to out; logs go
// to logs, so a token never reaches a log stream. Failures other than usage errors are logged
// as a single JSON line, so a failed deploy shows up in Cloud Logging with ERROR severity.
func run(ctx context.Context, args []string, getenv func(string) string, out, logs io.Writer) error {
	var err error
	switch command := strings.Join(args, " "); command {
	case "serve":
		err = serve(ctx, getenv, logs)
	case "migrate up", "migrate down", "migrate status":
		err = migrate(ctx, strings.TrimPrefix(command, "migrate "), getenv, logs)
	default:
		if len(args) < 2 {
			return errUsage
		}
		switch args[0] + " " + args[1] {
		case "user create", "token rotate", "token revoke":
			err = manage(ctx, args[0]+" "+args[1], args[2:], getenv, out)
		default:
			return errUsage
		}
	}
	if err != nil {
		logging.New(logs, slog.LevelError).ErrorContext(ctx, "kioku stopped with an error", "err", err)
	}
	return err
}

func serve(ctx context.Context, getenv func(string) string, logs io.Writer) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	logger := logging.New(logs, cfg.LogLevel)
	var ready func(context.Context) error
	var tokens httpserver.Resolver
	var mcpOpts []mcpserver.Option
	if cfg.DatabaseURL != "" {
		db, err := postgres.Open(ctx, cfg.DatabaseURL)
		if err != nil {
			return err
		}
		defer closeWithin(time.Second, db.Close, logger)
		ready = db.Ping
		mcpOpts = append(mcpOpts, mcpserver.WithLessons(app.NewLessons(db, clock.Real{}, srs.NewScheduler())))
		if cfg.TokenPepper != "" {
			tokens = (&auth.Service{DB: db, Pepper: cfg.TokenPepper, Clock: clock.Real{}}).ForLabel(auth.LabelConnector)
		}
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", ":"+strconv.Itoa(cfg.Port))
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	if tokens == nil {
		logger.WarnContext(ctx, "DATABASE_URL or TOKEN_PEPPER is not set; the MCP endpoint rejects every request")
	}
	handler := httpserver.New(httpserver.Options{
		AllowedHosts:    cfg.AllowedHosts,
		Tokens:          tokens,
		RateLimitPerMin: cfg.RateLimitPerMin,
		MCP:             mcpserver.New(version, clock.Real{}, logger, mcpOpts...),
		Logger:          logger,
		Clock:           clock.Real{},
		Ready:           ready,
	})
	logger.InfoContext(ctx, "listening", "port", cfg.Port, "version", version, "env", cfg.Env, "allowed_hosts", cfg.AllowedHosts)
	return httpserver.Serve(ctx, ln, handler, cfg.ShutdownTimeout, logger)
}

func migrate(ctx context.Context, command string, getenv func(string) string, logs io.Writer) error {
	url, err := config.MigrationURL(getenv)
	if err != nil {
		return err
	}
	if command == "down" && !config.IsLocal(url) {
		return errors.New("migrate down deletes learner data and runs only on a local database")
	}
	if command != "status" {
		if err := postgres.Migrate(ctx, url, command); err != nil {
			return err
		}
	}
	current, target, err := postgres.Version(ctx, url)
	if err != nil {
		return err
	}
	logging.New(logs, slog.LevelInfo).InfoContext(ctx, "migrate "+command, "version", current, "target", target)
	return nil
}

// closeWithin runs f but waits for it at most d: a connection stuck on the network must not
// keep the process alive past the time the platform allows.
func closeWithin(d time.Duration, f func(), l *slog.Logger) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(d):
		l.Warn("database connections still open at exit")
	}
}

// manage runs the user and token commands, which print new tokens once.
func manage(ctx context.Context, command string, args []string, getenv func(string) string, out io.Writer) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	if cfg.DatabaseURL == "" || cfg.TokenPepper == "" {
		return errors.New("DATABASE_URL and TOKEN_PEPPER must be set")
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	name := flags.String("name", "", "display name")
	tz := flags.String("tz", cfg.DefaultTimezone, "IANA time zone")
	userFlag := flags.String("user", "", "user id")
	label := flags.String("label", "", "token label")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		return errUsage
	}
	db, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()
	svc := &auth.Service{DB: db, Pepper: cfg.TokenPepper, Clock: clock.Real{}}
	connector := func(token string) string { return cfg.PublicBaseURL + "/mcp/u/" + token }
	if command == "user create" {
		id, tokens, err := svc.CreateUser(ctx, *name, *tz)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "user %s created for %s (%s)\nconnector URL (shown once, keep it secret): %s\ndashboard token (shown once): %s\n",
			id, *name, *tz, connector(tokens[auth.LabelConnector]), tokens[auth.LabelDashboard])
		return err
	}
	id, err := uuid.Parse(*userFlag)
	if err != nil {
		return errors.New("--user must be a user id")
	}
	if command == "token revoke" {
		n, err := svc.Revoke(ctx, id, *label)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "revoked %d token(s)\n", n)
		return err
	}
	token, err := svc.Rotate(ctx, id, *label)
	if err != nil {
		return err
	}
	if *label == auth.LabelConnector {
		_, err = fmt.Fprintf(out, "new connector URL (shown once, keep it secret): %s\n", connector(token))
	} else {
		_, err = fmt.Fprintf(out, "new dashboard token (shown once): %s\n", token)
	}
	return err
}
