package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
)

func TestExport(t *testing.T) {
	db := memstore.New()
	u := seed(t, db)
	var out bytes.Buffer
	if err := writeExport(context.Background(), db, u.ID, now, "test", &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "HASH-NEVER-EXPORTED") || strings.Contains(out.String(), "token") {
		t.Error("the export holds token data")
	}
	var doc map[string]any
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc["format"] != "kioku-export" || doc["format_version"] != 1.0 || doc["exported_at"] != "2026-12-02T10:00:00Z" || doc["kioku_version"] != "test" {
		t.Errorf("header %v %v %v %v", doc["format"], doc["format_version"], doc["exported_at"], doc["kioku_version"])
	}
	user := doc["user"].(map[string]any)
	if user["id"] != u.ID.String() || user["display_name"] != "Aranya" || user["timezone"] != "Asia/Kolkata" || user["created_at"] != "2026-11-02T10:00:00Z" {
		t.Errorf("user %v", user)
	}
	profile := doc["profile"].(map[string]any)
	if profile["native_language"] != "English" || profile["goal_deadline"] != nil || profile["onboarded_at"] != nil || profile["romaji"] != true {
		t.Errorf("profile %v", profile)
	}
	counts := map[string]int{"sessions": 4, "words": 2, "cards": 2, "review_logs": 2, "mistake_patterns": 3, "mistake_events": 3, "course_plans": 1}
	for key, n := range counts {
		if list, ok := doc[key].([]any); !ok || len(list) != n {
			t.Errorf("%s: %v, want %d", key, doc[key], n)
		}
	}
	var saved, open map[string]any
	for _, s := range doc["sessions"].([]any) {
		s := s.(map[string]any)
		switch {
		case s["summary"] == secretSummary:
			saved = s
		case s["status"] == "open":
			open = s
		}
	}
	if saved == nil || saved["local_date"] != "2026-12-01" || saved["started_at"] != "2026-12-01T10:00:00Z" || saved["ended_at"] != "2026-12-01T10:20:00Z" ||
		saved["minutes"] != 20.0 || saved["english_switches"] != nil || saved["longest_jp_stretch_min"] != nil || saved["mode"] != "voice" {
		t.Errorf("saved session %v", saved)
	}
	if open == nil || open["ended_at"] != nil || open["minutes"] != nil {
		t.Errorf("open session %v", open)
	}
	word := doc["words"].([]any)[1].(map[string]any)
	if word["surface"] != secretWord || word["first_session_id"] != saved["id"] || word["plan_unit_id"] != nil {
		t.Errorf("word %v", word)
	}
	event := doc["mistake_events"].([]any)[0].(map[string]any)
	if event["wrong"] != "学校に" || event["right"] != "学校で" || event["session_id"] != saved["id"] {
		t.Errorf("event %v", event)
	}
	plan := doc["course_plans"].([]any)[0].(map[string]any)
	units := plan["units"].([]any)
	if plan["start_date"] != "2026-11-30" || len(units) != 1 || units[0].(map[string]any)["completed_at"] != nil {
		t.Errorf("plan %v", plan)
	}
}

func TestExportOfANewLearnerHasEmptyLists(t *testing.T) {
	db := memstore.New()
	u := store.User{ID: uuid.New(), DisplayName: "New", Timezone: "Asia/Tokyo", CreatedAt: now}
	if err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		return tx.CreateProfile(ctx, u.ID)
	}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := writeExport(context.Background(), db, u.ID, now, "test", &out); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"sessions": []`, `"words": []`, `"cards": []`, `"review_logs": []`, `"mistake_patterns": []`, `"mistake_events": []`, `"course_plans": []`, `"interests": []`} {
		if !strings.Contains(out.String(), key) {
			t.Errorf("missing %s in\n%s", key, out.String())
		}
	}
}

func TestExportRefusesAnUnknownUser(t *testing.T) {
	var out bytes.Buffer
	err := writeExport(context.Background(), memstore.New(), uuid.New(), now, "test", &out)
	if !errors.Is(err, store.ErrNotFound) || !strings.Contains(err.Error(), "no user with id") || out.Len() != 0 {
		t.Errorf("err %v, wrote %q", err, out.String())
	}
}

func TestWriteExportFileIsOwnerOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backup.json")
	if err := os.WriteFile(path, []byte("an older, longer document that must not survive"), 0o644); err != nil { //nolint:gosec // the test needs a readable old file
		t.Fatal(err)
	}
	if err := writeExportFile(path, []byte(`{"new":true}`)); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path) //nolint:gosec // a path under t.TempDir()
	st, serr := os.Stat(path)
	if err != nil || serr != nil || string(got) != `{"new":true}` || st.Mode().Perm() != 0o600 {
		t.Errorf("content %q, mode %v, %v %v", got, st.Mode(), err, serr)
	}
}

func TestWriteExportFileErrorHidesThePath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing-dir-7f3a", "backup-7f3a.json")
	err := writeExportFile(path, []byte("{}"))
	if err == nil || strings.Contains(err.Error(), "7f3a") || !strings.Contains(err.Error(), "write export file") {
		t.Errorf("err = %v", err)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the cause is lost: %v", err)
	}
}
