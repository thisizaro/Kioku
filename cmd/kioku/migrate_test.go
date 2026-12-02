package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/logging"
)

func TestMigrateNeedsOnlyADatabaseURL(t *testing.T) {
	var out bytes.Buffer
	none := func(string) string { return "" }
	err := run(context.Background(), []string{"migrate", "up"}, none, io.Discard, &out)
	if err == nil || !strings.Contains(out.String(), "DATABASE_URL is not set") || strings.Contains(out.String(), "TOKEN") {
		t.Errorf("err %v out %q", err, out.String())
	}
}

func TestMigrateUsage(t *testing.T) {
	for _, args := range [][]string{{"migrate"}, {"migrate", "sideways"}, {"migrate", "up", "x"}} {
		if err := run(context.Background(), args, func(string) string { return "" }, io.Discard, &bytes.Buffer{}); !errors.Is(err, errUsage) {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func TestMigrateDownRefusesARemoteDatabase(t *testing.T) {
	var out bytes.Buffer
	url := func(k string) string {
		return map[string]string{"DATABASE_URL": "postgres://u:p@h.invalid/db?sslmode=require"}[k]
	}
	err := run(context.Background(), []string{"migrate", "down"}, url, io.Discard, &out)
	if err == nil || !strings.Contains(out.String(), "only on a local database") {
		t.Errorf("err %v out %s", err, out.String())
	}
}

func TestCloseIsBounded(t *testing.T) {
	var out bytes.Buffer
	release := make(chan struct{})
	defer close(release)
	start := time.Now()
	closeWithin(20*time.Millisecond, func() { <-release }, logging.New(&out, slog.LevelInfo))
	if time.Since(start) > 150*time.Millisecond || !strings.Contains(out.String(), "still open") {
		t.Errorf("took %v, logs %s", time.Since(start), out.String())
	}
	out.Reset()
	closed := false
	closeWithin(time.Second, func() { closed = true }, logging.New(&out, slog.LevelInfo))
	if !closed || out.Len() != 0 {
		t.Errorf("closed %v logs %s", closed, out.String())
	}
}
