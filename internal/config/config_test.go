package config

import (
	"log/slog"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestDefaults(t *testing.T) {
	c, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.Env != "development" || c.Port != 8080 || c.LogLevel != slog.LevelInfo || c.ShutdownTimeout != 8*time.Second {
		t.Errorf("unexpected defaults: %+v", c)
	}
	if strings.Join(c.AllowedHosts, ",") != "localhost,127.0.0.1" {
		t.Errorf("AllowedHosts = %v", c.AllowedHosts)
	}
}

func TestReportsEveryProblemAtOnce(t *testing.T) {
	_, err := Load(env(map[string]string{
		"KIOKU_ENV": "staging", "PORT": "99999", "LOG_LEVEL": "loud", "SHUTDOWN_TIMEOUT": "soon",
	}))
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, name := range []string{"KIOKU_ENV", "PORT", "LOG_LEVEL", "SHUTDOWN_TIMEOUT"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not mention %s: %v", name, err)
		}
	}
}

func TestProductionRequirements(t *testing.T) {
	_, err := Load(env(map[string]string{"KIOKU_ENV": "production", "SPIKE_TOKEN": "hunter2"}))
	if err == nil || !strings.Contains(err.Error(), "ALLOWED_HOSTS") || !strings.Contains(err.Error(), "SPIKE_TOKEN") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Error("error leaks the token value")
	}
}

func TestAllowedHostsAreTrimmed(t *testing.T) {
	c, err := Load(env(map[string]string{"ALLOWED_HOSTS": " a.example , b.example,"}))
	if err != nil || strings.Join(c.AllowedHosts, "|") != "a.example|b.example" {
		t.Fatalf("hosts %v err %v", c.AllowedHosts, err)
	}
}

func TestRejectsUnusableValues(t *testing.T) {
	good := strings.Repeat("a", 32)
	cases := map[string]map[string]string{
		"SPIKE_TOKEN newline":     {"SPIKE_TOKEN": good + "\n"},
		"SPIKE_TOKEN slash":       {"SPIKE_TOKEN": good + "/x"},
		"SPIKE_TOKEN short":       {"SPIKE_TOKEN": "abc"},
		"ALLOWED_HOSTS scheme":    {"ALLOWED_HOSTS": "https://localhost"},
		"ALLOWED_HOSTS path":      {"ALLOWED_HOSTS": "localhost/x"},
		"ALLOWED_HOSTS with port": {"ALLOWED_HOSTS": "localhost:8080"},
	}
	for name, vars := range cases {
		_, err := Load(env(vars))
		if err == nil || !strings.Contains(err.Error(), strings.Fields(name)[0]) {
			t.Errorf("%s: err = %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), good) {
			t.Errorf("%s: error leaks the token", name)
		}
	}
	if _, err := Load(env(map[string]string{"SPIKE_TOKEN": good})); err != nil {
		t.Errorf("valid token refused: %v", err)
	}
}

func TestBoundaries(t *testing.T) {
	prod := func(n int) map[string]string {
		return map[string]string{"KIOKU_ENV": "production", "ALLOWED_HOSTS": "a.example", "SPIKE_TOKEN": strings.Repeat("a", n)}
	}
	for _, c := range []struct {
		vars map[string]string
		ok   bool
	}{
		{prod(31), false}, {prod(32), true},
		{map[string]string{"PORT": "0"}, false}, {map[string]string{"PORT": "-1"}, false},
		{map[string]string{"PORT": "65536"}, false}, {map[string]string{"PORT": "1"}, true}, {map[string]string{"PORT": "65535"}, true},
		{map[string]string{"SHUTDOWN_TIMEOUT": "0s"}, false}, {map[string]string{"SHUTDOWN_TIMEOUT": "61s"}, false},
		{map[string]string{"SHUTDOWN_TIMEOUT": "60s"}, true},
		{map[string]string{"LOG_LEVEL": "info+2"}, false}, {map[string]string{"LOG_LEVEL": "error+100"}, false},
		{map[string]string{"LOG_LEVEL": "warn"}, true},
		{map[string]string{"ALLOWED_HOSTS": "*"}, false}, {map[string]string{"ALLOWED_HOSTS": "<service-host>"}, false},
	} {
		if _, err := Load(env(c.vars)); (err == nil) != c.ok {
			t.Errorf("%v: err = %v, want ok %v", c.vars, err, c.ok)
		}
	}
}
