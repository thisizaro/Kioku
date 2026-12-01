// Command kioku runs the Kioku MCP server and its maintenance subcommands.
package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
	_ "time/tzdata" // the distroless image has no tz database

	"github.com/thisizaro/kioku/internal/config"
	"github.com/thisizaro/kioku/internal/httpserver"
	"github.com/thisizaro/kioku/internal/logging"
	"github.com/thisizaro/kioku/internal/mcpserver"
)

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Getenv, os.Stderr)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "kioku:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, logs io.Writer) error {
	if len(args) != 1 || args[0] != "serve" {
		return fmt.Errorf("usage: kioku serve")
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	logger := logging.New(logs, cfg.LogLevel)
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", ":"+strconv.Itoa(cfg.Port))
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	logger.InfoContext(ctx, "listening", "port", cfg.Port, "version", version)
	handler := httpserver.New(httpserver.Options{
		AllowedHosts: cfg.AllowedHosts,
		SpikeToken:   cfg.SpikeToken,
		MCP:          mcpserver.New(version, time.Now),
		Logger:       logger,
	})
	return httpserver.Serve(ctx, ln, handler, cfg.ShutdownTimeout)
}
