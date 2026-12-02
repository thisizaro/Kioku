// Command kioku runs the Kioku MCP server and its maintenance subcommands.
package main

import (
	"context"
	"errors"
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

	"github.com/thisizaro/kioku/internal/clock"
	"github.com/thisizaro/kioku/internal/config"
	"github.com/thisizaro/kioku/internal/httpserver"
	"github.com/thisizaro/kioku/internal/logging"
	"github.com/thisizaro/kioku/internal/mcpserver"
	"github.com/thisizaro/kioku/internal/store/postgres"
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second signal ends the process at once
	err := run(ctx, os.Args[1:], os.Getenv, os.Stderr)
	stop()
	if errors.Is(err, errUsage) {
		fmt.Fprintln(os.Stderr, err)
	}
	if err != nil {
		os.Exit(1)
	}
}

var errUsage = errors.New("usage: kioku serve | migrate up | migrate down | migrate status")

// run executes one command. Failures other than usage errors are logged here as a single
// JSON line, so a failed deploy shows up in Cloud Logging with ERROR severity.
func run(ctx context.Context, args []string, getenv func(string) string, logs io.Writer) error {
	var err error
	switch command := strings.Join(args, " "); command {
	case "serve":
		err = serve(ctx, getenv, logs)
	case "migrate up", "migrate down", "migrate status":
		err = migrate(ctx, strings.TrimPrefix(command, "migrate "), getenv, logs)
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
	if cfg.DatabaseURL != "" {
		db, err := postgres.Open(ctx, cfg.DatabaseURL)
		if err != nil {
			return err
		}
		defer closeWithin(time.Second, db.Close, logger)
		ready = db.Ping
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", ":"+strconv.Itoa(cfg.Port))
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	if cfg.SpikeToken == "" {
		logger.WarnContext(ctx, "SPIKE_TOKEN is not set; the MCP endpoint rejects every request")
	}
	handler := httpserver.New(httpserver.Options{
		AllowedHosts: cfg.AllowedHosts,
		SpikeToken:   cfg.SpikeToken,
		MCP:          mcpserver.New(version, clock.Real{}, logger),
		Logger:       logger,
		Clock:        clock.Real{},
		Ready:        ready,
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
