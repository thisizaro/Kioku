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
	"syscall"
	_ "time/tzdata" // embeds the tz database, so zones load on any base image

	"github.com/thisizaro/kioku/internal/clock"
	"github.com/thisizaro/kioku/internal/config"
	"github.com/thisizaro/kioku/internal/httpserver"
	"github.com/thisizaro/kioku/internal/logging"
	"github.com/thisizaro/kioku/internal/mcpserver"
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

var errUsage = errors.New("usage: kioku serve")

// run executes one command. Failures other than usage errors are logged here as a single
// JSON line, so a failed deploy shows up in Cloud Logging with ERROR severity.
func run(ctx context.Context, args []string, getenv func(string) string, logs io.Writer) error {
	if len(args) != 1 || args[0] != "serve" {
		return errUsage
	}
	err := serve(ctx, getenv, logs)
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
	})
	logger.InfoContext(ctx, "listening", "port", cfg.Port, "version", version, "env", cfg.Env, "allowed_hosts", cfg.AllowedHosts)
	return httpserver.Serve(ctx, ln, handler, cfg.ShutdownTimeout, logger)
}
