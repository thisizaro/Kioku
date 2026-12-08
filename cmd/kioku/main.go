// Command kioku runs the Kioku MCP server and its maintenance subcommands.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"slices"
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
	"github.com/thisizaro/kioku/internal/web"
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
  kioku token revoke --user ID --label claude-connector|dashboard
  kioku report [--days N]           (N from 1 to 365, default 7)
  kioku export --user ID [--out FILE]
  kioku doctor [--url URL]          (checks your setup; URL defaults to PUBLIC_BASE_URL)`)

// run executes one command. Command output, which can hold new tokens, goes to out; logs go
// to logs, so a token never reaches a log stream. Failures other than usage errors are logged
// as a single JSON line, so a failed deploy shows up in Cloud Logging with ERROR severity.
func run(ctx context.Context, args []string, getenv func(string) string, out, logs io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	var err error
	switch command := strings.Join(args, " "); {
	case command == "serve":
		err = serve(ctx, getenv, logs)
	case command == "migrate up" || command == "migrate down" || command == "migrate status":
		err = migrate(ctx, strings.TrimPrefix(command, "migrate "), getenv, logs)
	case args[0] == "report":
		err = report(ctx, args[1:], getenv, out)
	case args[0] == "doctor":
		err = runDoctor(ctx, args[1:], getenv, out)
	case args[0] == "export":
		err = export(ctx, args[1:], getenv, out)
	case len(args) >= 2 && slices.Contains([]string{"user create", "token rotate", "token revoke"}, args[0]+" "+args[1]):
		err = manage(ctx, args[0]+" "+args[1], args[2:], getenv, out)
	default:
		return errUsage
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
	var dashboard http.Handler
	if cfg.DatabaseURL != "" {
		db, err := postgres.Open(ctx, cfg.DatabaseURL)
		if err != nil {
			return err
		}
		defer closeWithin(time.Second, db.Close, logger)
		ready = db.Ping
		lessons := app.NewLessons(db, clock.Real{}, srs.NewScheduler())
		mcpOpts = append(mcpOpts, mcpserver.WithLessons(lessons))
		if cfg.TokenPepper != "" {
			svc := &auth.Service{DB: db, Pepper: cfg.TokenPepper, Clock: clock.Real{}}
			tokens = svc.ForLabel(auth.LabelConnector)
			secret, err := sessionSecret(ctx, cfg, logger)
			if err != nil {
				return err
			}
			dashboard = web.New(web.Options{Lessons: lessons,
				Tokens: svc.ForLabel(auth.LabelDashboard), Secret: secret, Secure: strings.HasPrefix(cfg.PublicBaseURL, "https://"),
				Clock: clock.Real{}, Logger: logger})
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
		Dashboard:       dashboard,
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

// sessionSecret is SESSION_SECRET, which production requires. Elsewhere a missing secret is
// replaced by a random one, so dashboard sign-ins last until the server restarts.
func sessionSecret(ctx context.Context, cfg config.Config, logger *slog.Logger) ([]byte, error) {
	if cfg.SessionSecret != "" {
		return []byte(cfg.SessionSecret), nil
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("session secret: %w", err)
	}
	logger.WarnContext(ctx, "SESSION_SECRET is not set; dashboard sign-ins end when the server restarts")
	return b, nil
}
