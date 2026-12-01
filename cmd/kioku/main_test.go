package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain lets the test binary act as the real program, so signals are tested on a process.
func TestMain(m *testing.M) {
	if os.Getenv("KIOKU_TEST_MAIN") == "1" {
		os.Args = []string{"kioku", "serve"}
		main()
		return
	}
	os.Exit(m.Run())
}

func TestRunRejectsUnknownCommand(t *testing.T) {
	for _, args := range [][]string{nil, {"dance"}, {"serve", "extra"}} {
		if err := run(context.Background(), args, func(string) string { return "" }, io.Discard); err == nil {
			t.Errorf("args %v accepted", args)
		}
	}
}

func TestRunReportsBadConfig(t *testing.T) {
	err := run(context.Background(), []string{"serve"}, func(string) string { return "bad" }, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "PORT") {
		t.Fatalf("err = %v", err)
	}
}

func TestSIGTERMStopsCleanly(t *testing.T) {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	_ = ln.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0])
	cmd.Env = append(os.Environ(), "KIOKU_TEST_MAIN=1", "PORT="+port, "KIOKU_ENV=test", "ALLOWED_HOSTS=")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	body := ""
	for range 100 {
		req, _ := http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1:"+port+"/healthz", nil)
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			body = string(b)
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if body != `{"ok":true}` {
		t.Errorf("healthz body %q", body)
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("exit: %v", err)
	}
}

func TestFatalConfigErrorIsOneJSONErrorLine(t *testing.T) {
	var logs bytes.Buffer
	err := run(context.Background(), []string{"serve"}, func(string) string { return "bad" }, &logs)
	if err == nil || strings.Count(logs.String(), "\n") != 1 || !strings.Contains(logs.String(), `"severity":"ERROR"`) {
		t.Errorf("err %v logs %q", err, logs.String())
	}
}

func TestUnsetTokenIsAnnounced(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var logs bytes.Buffer
	w := writerFunc(func(p []byte) (int, error) {
		n, err := logs.Write(p)
		if strings.Contains(string(p), "listening") {
			cancel()
		}
		return n, err
	})
	err := run(ctx, []string{"serve"}, func(k string) string { return map[string]string{"PORT": freePort(t)}[k] }, w)
	if err != nil || !strings.Contains(logs.String(), "SPIKE_TOKEN is not set") {
		t.Errorf("err %v logs %q", err, logs.String())
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
}
