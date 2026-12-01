package logging

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

func TestCloudLoggingKeys(t *testing.T) {
	var b bytes.Buffer
	New(&b, slog.LevelInfo).Warn("hello")
	var m map[string]any
	if err := json.Unmarshal(b.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m["severity"] != "WARNING" || m["message"] != "hello" {
		t.Errorf("got %v", m)
	}
}

func TestRedactsTokenPathEverywhere(t *testing.T) {
	const tok = "s3cret-Token_x"
	path := "/mcp/u/" + tok
	cases := map[string]func(*slog.Logger){
		"message":   func(l *slog.Logger) { l.Info("GET " + path) },
		"attr":      func(l *slog.Logger) { l.Info("x", "path", path) },
		"error":     func(l *slog.Logger) { l.Info("x", "err", errors.New("bad "+path)) },
		"with":      func(l *slog.Logger) { l.With("path", path).Info("x") },
		"group":     func(l *slog.Logger) { l.Info("x", slog.Group("g", "path", path)) },
		"withgroup": func(l *slog.Logger) { l.WithGroup("g").Info("x", "path", path) },
		"any":       func(l *slog.Logger) { l.Info("x", "v", []string{path}) },
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			var b bytes.Buffer
			f(New(&b, slog.LevelDebug))
			if strings.Contains(b.String(), tok) || !strings.Contains(b.String(), "/mcp/u/[redacted]") {
				t.Errorf("not redacted: %s", b.String())
			}
		})
	}
}
