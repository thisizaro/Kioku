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
	_, err := Load(env(map[string]string{"KIOKU_ENV": "production", "TOKEN_PEPPER": "hunter2"}))
	if err == nil || !strings.Contains(err.Error(), "ALLOWED_HOSTS") || !strings.Contains(err.Error(), "TOKEN_PEPPER") || !strings.Contains(err.Error(), "DATABASE_URL") {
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
		"TOKEN_PEPPER newline":    {"TOKEN_PEPPER": good + "\n"},
		"TOKEN_PEPPER slash":      {"TOKEN_PEPPER": good + "/x"},
		"TOKEN_PEPPER short":      {"TOKEN_PEPPER": "abc"},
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
	if _, err := Load(env(map[string]string{"TOKEN_PEPPER": good})); err != nil {
		t.Errorf("valid token refused: %v", err)
	}
}

func TestBoundaries(t *testing.T) {
	prod := func(n int) map[string]string {
		return map[string]string{"KIOKU_ENV": "production", "ALLOWED_HOSTS": "a.example", "TOKEN_PEPPER": strings.Repeat("a", n), "SESSION_SECRET": strings.Repeat("s", 32), "DATABASE_URL": "postgres://h/d", "PUBLIC_BASE_URL": "https://a.example"}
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

func TestDatabaseURLs(t *testing.T) {
	const pooled, direct = "postgres://u:hunter2@pooled/db", "postgres://u:hunter2@direct/db"
	for _, c := range []struct {
		vars map[string]string
		want string
	}{
		{map[string]string{"DATABASE_URL": pooled}, pooled},
		{map[string]string{"DATABASE_URL": pooled, "DATABASE_URL_DIRECT": direct}, direct},
		{map[string]string{"DATABASE_URL": "mysql://u:hunter2@h/db"}, ""},
		{nil, ""},
	} {
		got, err := MigrationURL(env(c.vars))
		if got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("%v: %q %v", c.vars, got, err)
		}
		if err != nil && (strings.Contains(err.Error(), "hunter2") || !strings.Contains(err.Error(), "DATABASE_URL")) {
			t.Errorf("err = %v", err)
		}
	}
	prod := map[string]string{"KIOKU_ENV": "production", "ALLOWED_HOSTS": "a.example", "TOKEN_PEPPER": strings.Repeat("a", 32), "SESSION_SECRET": strings.Repeat("s", 32), "PUBLIC_BASE_URL": "https://a.example"}
	if _, err := Load(env(prod)); err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Errorf("production without a database: %v", err)
	}
	prod["DATABASE_URL"] = pooled
	if c, err := Load(env(prod)); err != nil || c.DatabaseURL != pooled {
		t.Errorf("%v", err)
	}
}

func TestDatabaseURLRules(t *testing.T) {
	for url, ok := range map[string]bool{
		"postgres://u:p@h.neon.tech/db?sslmode=require":                   true,
		"postgresql://u:p@h.neon.tech/db?sslmode=verify-full":             true,
		"postgres://u:p@h.neon.tech/db":                                   false,
		"postgres://u:p@h.neon.tech/db?sslmode=prefer":                    false,
		"postgres://u:p@h.neon.tech/db?sslmode=disable":                   false,
		"postgres://u:p@127.0.0.1:5432/db?sslmode=disable":                true,
		"postgres://u:p@db:5432/db":                                       true,
		"postgres://u:p@db/db?host=evil.example":                          false,
		"postgres://u:p@db/db?hostaddr=203.0.113.5":                       false,
		"postgres://u:p@203.0.113.5/db":                                   false,
		"postgres://u:p@[2001:db8::1]/db":                                 false,
		"postgres://u:p@a,b.example/db":                                   false,
		"postgres:///db":                                                  false,
		"postgres://u:p@x.neon.tech/se@cond.neon.tech/db?sslmode=require": false,
		"postgres://u:%zz@db/db":                                          false,
		"postgres://u:p@x.neon.tech/se@db?sslmode=require":                false,
	} {
		_, err := MigrationURL(env(map[string]string{"DATABASE_URL": url}))
		if (err == nil) != ok {
			t.Errorf("%s: %v", url, err)
		}
		if _, loadErr := Load(env(map[string]string{"DATABASE_URL": url})); (loadErr == nil) != ok {
			t.Errorf("Load %s: %v", url, loadErr)
		}
		if _, loadErr := Load(env(map[string]string{"DATABASE_URL_DIRECT": url})); (loadErr == nil) != ok {
			t.Errorf("Load direct %s: %v", url, loadErr)
		}
	}
	if _, err := MigrationURL(env(map[string]string{"DATABASE_URL": "postgres://u:p@ep-x-pooler.neon.tech/db?sslmode=require"})); err == nil {
		t.Error("a pooled endpoint was accepted for migrations")
	}
	if !IsLocal("postgres://u:p@db/db") || IsLocal("postgres://u:p@h.neon.tech/db?sslmode=require") {
		t.Error("IsLocal is wrong")
	}
}

func TestTokenSettings(t *testing.T) {
	c, err := Load(env(nil))
	if err != nil || c.DefaultTimezone != "Asia/Kolkata" || c.RateLimitPerMin != 60 || c.PublicBaseURL != "http://localhost:8080" {
		t.Errorf("%+v %v", c, err)
	}
	for vars, ok := range map[[2]string]bool{
		{"RATE_LIMIT_PER_MIN", "0"}: false, {"RATE_LIMIT_PER_MIN", "x"}: false, {"RATE_LIMIT_PER_MIN", "120"}: true,
		{"DEFAULT_TIMEZONE", "Mars/Olympus"}: false, {"DEFAULT_TIMEZONE", "Local"}: false, {"DEFAULT_TIMEZONE", "Europe/Berlin"}: true,
		{"PUBLIC_BASE_URL", "kioku.example"}: false, {"PUBLIC_BASE_URL", "https://kioku.example/"}: true,
		{"PUBLIC_BASE_URL", "https://kioku.example/x"}: false, {"PUBLIC_BASE_URL", "https://u:p@kioku.example"}: false,
	} {
		if _, err := Load(env(map[string]string{vars[0]: vars[1]})); (err == nil) != ok {
			t.Errorf("%s=%s: %v", vars[0], vars[1], err)
		}
	}
	if c, _ := Load(env(map[string]string{"PUBLIC_BASE_URL": "https://kioku.example/"})); c.PublicBaseURL != "https://kioku.example" {
		t.Errorf("trailing slash kept: %q", c.PublicBaseURL)
	}
	if _, err := Load(env(map[string]string{"KIOKU_ENV": "production", "PUBLIC_BASE_URL": "http://kioku.example"})); err == nil || !strings.Contains(err.Error(), "https") {
		t.Errorf("plain http accepted in production: %v", err)
	}
}

func TestSessionSecret(t *testing.T) {
	good := strings.Repeat("s", 32)
	for name, c := range map[string]struct {
		vars map[string]string
		ok   bool
	}{
		"unset in development": {map[string]string{}, true},
		"good":                 {map[string]string{"SESSION_SECRET": good}, true},
		"short":                {map[string]string{"SESSION_SECRET": good[:31]}, false},
		"newline":              {map[string]string{"SESSION_SECRET": good + "\n"}, false},
		"unset in production": {map[string]string{"KIOKU_ENV": "production", "ALLOWED_HOSTS": "a.example", "TOKEN_PEPPER": good,
			"DATABASE_URL": "postgres://h/d", "PUBLIC_BASE_URL": "https://a.example"}, false},
	} {
		c2, err := Load(env(c.vars))
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && (strings.Contains(err.Error(), good[:31]) || !strings.Contains(err.Error(), "SESSION_SECRET")) {
			t.Errorf("%s: %v", name, err)
		}
		if name == "good" && c2.SessionSecret != good {
			t.Errorf("not read: %q", c2.SessionSecret)
		}
	}
}
