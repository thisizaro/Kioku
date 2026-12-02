//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/store/postgres"
	"github.com/thisizaro/kioku/internal/store/postgres/pgtest"
)

func TestReportAndExportCommands(t *testing.T) {
	ctx := context.Background()
	url := pgtest.URL(t)
	e := env(map[string]string{"DATABASE_URL": url})
	if err := run(ctx, []string{"migrate", "up"}, e, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	db, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	u := seed(t, db)

	var out, logs bytes.Buffer
	if err := run(ctx, []string{"report", "--days", "365"}, e, &out, &logs); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "user "+u.ID.String()) || !strings.Contains(out.String(), "lessons finished:") ||
		strings.Contains(out.String(), secretSummary) || strings.Contains(out.String(), secretWord) {
		t.Errorf("report:\n%s", out.String())
	}

	file := filepath.Join(t.TempDir(), "export.json")
	out.Reset()
	if err := run(ctx, []string{"export", "--user", u.ID.String(), "--out", file}, e, &out, &logs); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("export file: %v %v", info, err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		User            struct{ ID string }
		Sessions, Words []map[string]any
		Cards           []map[string]any
		ReviewLogs      []map[string]any `json:"review_logs"`
		MistakeEvents   []map[string]any `json:"mistake_events"`
		CoursePlans     []map[string]any `json:"course_plans"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.User.ID != u.ID.String() || len(doc.Sessions) != 4 || len(doc.Words) != 2 || len(doc.Cards) != 2 || len(doc.ReviewLogs) != 2 ||
		len(doc.MistakeEvents) != 3 || len(doc.CoursePlans) != 1 || doc.Cards[0]["suspended"] != false || doc.MistakeEvents[0]["right"] != "学校で" {
		t.Errorf("export: %s", raw)
	}
	if strings.Contains(string(raw), "HASH-NEVER-EXPORTED") {
		t.Error("the export holds a token hash")
	}

	out.Reset()
	if err := run(ctx, []string{"export", "--user", u.ID.String()}, e, &out, io.Discard); err != nil || !json.Valid(out.Bytes()) {
		t.Errorf("export to stdout: %v", err)
	}

	missing := filepath.Join(t.TempDir(), "missing.json")
	err = run(ctx, []string{"export", "--user", uuid.NewString(), "--out", missing}, e, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "no user with id") {
		t.Errorf("unknown user: %v", err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Errorf("a failed export left a file: %v", err)
	}
}
