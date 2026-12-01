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
	if c.Env != "development" || c.Port != 8080 || c.LogLevel != slog.LevelInfo || c.ShutdownTimeout != 10*time.Second {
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
