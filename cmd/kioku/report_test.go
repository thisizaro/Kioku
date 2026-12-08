package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
)

// now is 15:30 on 2 December in India.
var now = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

// Learner text that must never reach the report.
const secretSummary, secretWord, secretSentence = "SECRET-SUMMARY", "秘密", "SECRET-SENTENCE"

// seed gives the learner, in Asia/Kolkata, lessons inside and outside a 7-day window, words,
// a review, mistakes and a plan. It returns the learner and the store.
func seed(t *testing.T, db store.DB) store.User {
	t.Helper()
	u := store.User{ID: uuid.New(), DisplayName: "Aranya", Timezone: "Asia/Kolkata", CreatedAt: now.Add(-30 * 24 * time.Hour)}
	ist, _ := domain.Location(u.Timezone)
	session := func(status string, start time.Time, minutes int) store.Session {
		return store.Session{ID: uuid.New(), UserID: u.ID, Status: status, Mode: "voice", StartedAt: start, LastActivityAt: start,
			LocalDate: domain.LocalDate(start, ist), Minutes: minutes}
	}
	saved := session(store.SessionClosed, now.Add(-24*time.Hour), 20)
	lessons := []store.Session{
		saved,
		session(store.SessionAutoClosed, now.Add(-48*time.Hour), 5),
		session(store.SessionClosed, now.Add(-12*24*time.Hour), 40), // before the window
		session(store.SessionOpen, now.Add(-time.Hour), 0),          // still open
	}
	// 2026-11-25 23:00 in India: one hour before a 7-day window opens.
	before := time.Date(2026, 11, 25, 17, 30, 0, 0, time.UTC)
	err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		if err := tx.CreateProfile(ctx, u.ID); err != nil {
			return err
		}
		if err := tx.CreateToken(ctx, store.Token{ID: uuid.New(), UserID: u.ID, Label: "dashboard", Hash: "HASH-NEVER-EXPORTED", CreatedAt: now}); err != nil {
			return err
		}
		for _, s := range lessons {
			ended, status := s.StartedAt.Add(time.Duration(s.Minutes)*time.Minute), s.Status
			s.Status = store.SessionOpen
			if err := tx.CreateSession(ctx, s); err != nil {
				return err
			}
			if status != store.SessionOpen {
				if err := tx.EndSession(ctx, s.ID, status, ended, s.Minutes); err != nil {
					return err
				}
			}
		}
		if err := tx.SetSessionNotes(ctx, saved.ID, store.SessionNotes{Summary: secretSummary, GoodSentences: []string{secretSentence}, EnglishSwitches: -1}); err != nil {
			return err
		}
		for _, w := range []struct {
			surface string
			at      time.Time
		}{{secretWord, now.Add(-24 * time.Hour)}, {"古い", before}} {
			word := store.Word{ID: uuid.New(), UserID: u.ID, Surface: w.surface, SurfaceNorm: w.surface, Reading: "ひみつ", ReadingNorm: "ひみつ",
				Meaning: "secret", Source: "conversation", Encounters: 1, FirstSessionID: saved.ID, CreatedAt: w.at, UpdatedAt: w.at}
			if _, _, err := tx.UpsertWord(ctx, word, w.at); err != nil {
				return err
			}
			card := store.Card{ID: uuid.New(), UserID: u.ID, WordID: word.ID, Due: now, State: 2, Stability: 3, LastReview: w.at}
			if err := tx.CreateCard(ctx, card); err != nil {
				return err
			}
			if err := tx.CreateReviewLog(ctx, store.ReviewLog{ID: uuid.New(), UserID: u.ID, CardID: card.ID, SessionID: saved.ID,
				Result: "recalled", Mode: "production", Rating: 3, ReviewedAt: w.at, State: 2, Due: now, Stability: 3}); err != nil {
				return err
			}
		}
		for i, status := range []string{"active", "improving", "fixed"} {
			p := store.MistakePattern{ID: uuid.New(), UserID: u.ID, Key: "pattern-" + status, Category: "particle", Description: "d",
				ExampleWrong: "学校に勉強", Errors: 1, Status: status, FirstSeenAt: now.Add(-time.Duration(i) * time.Hour), LastSeenAt: now}
			if err := tx.SaveMistakePattern(ctx, p); err != nil {
				return err
			}
			if err := tx.CreateMistakeEvent(ctx, store.MistakeEvent{ID: uuid.New(), PatternID: p.ID, SessionID: saved.ID, Kind: "error",
				Wrong: "学校に", Right: "学校で", CreatedAt: now}); err != nil {
				return err
			}
		}
		plan := store.Plan{ID: uuid.New(), UserID: u.ID, Title: "3 months", Goal: "basic conversation",
			StartDate: domain.Date{Year: 2026, Month: 11, Day: 30}, Status: "active", CreatedAt: now}
		return tx.CreatePlan(ctx, plan, []store.Unit{{ID: uuid.New(), PlanID: plan.ID, Week: 1, Situation: "Ordering food",
			GrammarPoints: []string{"を"}, TargetWords: 20, CanDo: "I can order", Status: "current"}})
	})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestReport(t *testing.T) {
	db := memstore.New()
	u := seed(t, db)
	quiet := store.User{ID: uuid.New(), DisplayName: "Quiet", Timezone: "America/New_York", CreatedAt: now}
	if err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error { return tx.CreateUser(ctx, quiet) }); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := writeReport(context.Background(), db, now, 7, &out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"last 7 days",
		"Aranya (Asia/Kolkata, user " + u.ID.String() + "): 2026-11-26 to 2026-12-02",
		"lessons finished:       2\n",
		"saved by end_session:   1 of 2 (50%; the target is 90% or more)\n",
		"auto-closed:            1\n",
		"minutes:                25\n",
		"words added:            1\n",
		"reviews:                1\n",
		"open mistake patterns:  2\n",
		"Quiet (America/New_York, user " + quiet.ID.String() + "): 2026-11-26 to 2026-12-02",
		"saved by end_session:   no finished lessons\n",
		"only in the server logs",
		`jsonPayload.message="tool_call"`,
		`jsonPayload.message="tool_call" AND jsonPayload.ok=false`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("report lacks %q:\n%s", want, got)
		}
	}
	for _, secret := range []string{secretSummary, secretWord, secretSentence, "学校"} {
		if strings.Contains(got, secret) {
			t.Errorf("report shows learner text %q", secret)
		}
	}
}

// The learner can check Claude's grades: the newest answers appear as "word: answer (grade)".
func TestReportShowsAnswers(t *testing.T) {
	ctx := context.Background()
	db := memstore.New()
	u := store.User{ID: uuid.New(), DisplayName: "Aranya", Timezone: "Asia/Kolkata", CreatedAt: now.Add(-30 * 24 * time.Hour)}
	ist, _ := domain.Location(u.Timezone)
	s := store.Session{ID: uuid.New(), UserID: u.ID, Status: store.SessionOpen, Mode: "text", StartedAt: now.Add(-3 * time.Hour),
		LastActivityAt: now.Add(-3 * time.Hour), LocalDate: domain.LocalDate(now, ist)}
	err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		if err := tx.CreateSession(ctx, s); err != nil {
			return err
		}
		for i, r := range []struct{ word, answer, result string }{{"探す", "さがす", "recalled"}, {"便利", "べんり", "failed"}, {"毎日", "", "recalled"}} {
			at := now.Add(-time.Duration(3-i) * time.Hour)
			w := store.Word{ID: uuid.New(), UserID: u.ID, Surface: r.word, SurfaceNorm: r.word, Reading: "r", ReadingNorm: "r", Meaning: "m",
				Source: "conversation", Encounters: 1, FirstSessionID: s.ID, CreatedAt: at, UpdatedAt: at}
			if _, _, err := tx.UpsertWord(ctx, w, at); err != nil {
				return err
			}
			c := store.Card{ID: uuid.New(), UserID: u.ID, WordID: w.ID, Due: now, State: 2, Stability: 3, LastReview: at}
			if err := tx.CreateCard(ctx, c); err != nil {
				return err
			}
			if err := tx.CreateReviewLog(ctx, store.ReviewLog{ID: uuid.New(), UserID: u.ID, CardID: c.ID, Result: r.result, Mode: "production",
				Rating: 3, Answer: r.answer, ReviewedAt: at, State: 2, Due: now, Stability: 3}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := writeReport(ctx, db, now, 7, &out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	want := "  answers to check, spread across lessons:\n    便利: べんり (failed)\n    探す: さがす (recalled)\n"
	if !strings.Contains(got, want) {
		t.Errorf("report lacks %q:\n%s", want, got)
	}
	if !strings.Contains(got, "  answers given:          2 of 3 reviews\n") {
		t.Errorf("report lacks the answer coverage line:\n%s", got)
	}
	if strings.Contains(got, "毎日") {
		t.Errorf("a review without an answer is listed:\n%s", got)
	}
	// Without any answer there is no section.
	var quiet bytes.Buffer
	if err := writeReport(ctx, memstore.New(), now, 7, &quiet); err != nil || strings.Contains(quiet.String(), "answers to check") {
		t.Errorf("%v\n%s", err, quiet.String())
	}
}

func TestReportShareRoundsDown(t *testing.T) {
	// 89.6 % must not read as the 90 % target.
	if got := share(43, 48); got != "43 of 48 (89%; the target is 90% or more)" {
		t.Errorf("share = %q", got)
	}
}

func TestReportOneDayIsToday(t *testing.T) {
	db := memstore.New()
	seed(t, db)
	var out bytes.Buffer
	if err := writeReport(context.Background(), db, now, 1, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "2026-12-02 to 2026-12-02") || !strings.Contains(out.String(), "lessons finished:       0\n") {
		t.Errorf("one day:\n%s", out.String())
	}
}

func TestReportWithoutUsers(t *testing.T) {
	var out bytes.Buffer
	if err := writeReport(context.Background(), memstore.New(), now, 7, &out); err != nil || !strings.Contains(out.String(), "no learners yet") {
		t.Errorf("%v %q", err, out.String())
	}
}

func TestReportAndExportFlags(t *testing.T) {
	e := func(string) string { return "" }
	for _, args := range [][]string{
		{"report", "--days", "0"}, {"report", "--days", "366"}, {"report", "--days", "x"}, {"report", "extra"},
		{"export"}, {"export", "--user", "not-a-uuid"}, {"export", "--user", uuid.NewString(), "extra"},
	} {
		if err := run(context.Background(), args, e, io.Discard, io.Discard); !errors.Is(err, errUsage) {
			t.Errorf("%v: err = %v, want usage", args, err)
		}
	}
	for _, args := range [][]string{{"report"}, {"export", "--user", uuid.NewString()}} {
		err := run(context.Background(), args, e, io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
			t.Errorf("%v without a database: %v", args, err)
		}
	}
}
