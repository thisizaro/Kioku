package app

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/srs"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
)

func endSuite(t *testing.T, open func(*testing.T) store.DB) {
	for name, f := range map[string]func(*testing.T, store.DB){
		"saves a whole lesson": endSavesALesson,
		"retry is idempotent":  endRetryIsIdempotent,
		"implicit lesson":      endImplicitLesson,
		"atomic":               endIsAtomic,
		"invalid input":        endRejects,
	} {
		t.Run(name, func(t *testing.T) { f(t, open(t)) })
	}
}

func TestEndLesson(t *testing.T) {
	endSuite(t, func(*testing.T) store.DB { return memstore.New() })
}

func lessonInput(session string) EndInput {
	stretch, switches := 4.5, 2
	return EndInput{
		SessionID: session, Summary: "Talked about Naruto.", NextPlan: "Practise 好き/嫌い.",
		NewWords:      []WordInput{{Word: "理由", Reading: "りゆう", Meaning: "reason"}, {Word: "毎日", Reading: "まいにち", Meaning: "again"}},
		Reviews:       []ReviewInput{{Word: "探す", Result: "recalled"}, {Word: "便利", Result: "failed"}, {Word: "知らない", Result: "recalled"}},
		GoodSentences: []string{"ナルトが好きです。"}, LongestJPStretchMin: &stretch, EnglishSwitches: &switches,
	}
}

func endSavesALesson(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := seededLearner(t, db)
	b, err := l.Start(ctx, u.ID, "voice", nil)
	if err != nil {
		t.Fatal(err)
	}
	clk.add(18 * time.Minute)
	got, err := l.End(ctx, u.ID, lessonInput(b.SessionID.String()))
	if err != nil {
		t.Fatal(err)
	}
	want := Saved{WordsAdded: 1, WordsKnown: 1, Reviews: 2}
	if got.Saved != want || !slices.Equal(got.Unknown, []string{"知らない"}) || got.SessionID != b.SessionID {
		t.Errorf("saved %+v unknown %v", got.Saved, got.Unknown)
	}
	if got.Minutes != 18 || got.LocalDate.String() != "2026-12-09" || got.Streak.Current != 3 || !got.Streak.PracticedToday {
		t.Errorf("%+v", got)
	}
	if got.DueTomorrow < 1 {
		t.Errorf("due tomorrow %d", got.DueTomorrow)
	}
	next, err := l.Start(ctx, u.ID, "text", nil)
	if err != nil || next.LastSession == nil || next.LastSession.Summary != "Talked about Naruto." || next.LastSession.EnglishSwitches != 2 {
		t.Errorf("next lesson sees %+v %v", next.LastSession, err)
	}
}

func endRetryIsIdempotent(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := seededLearner(t, db)
	clk.add(20 * time.Minute)
	first, err := l.End(ctx, u.ID, lessonInput(""))
	if err != nil {
		t.Fatal(err)
	}
	clk.add(2 * time.Minute)
	in := lessonInput("") // no session id: a retry after a lost reply
	in.Summary = "Talked about Naruto, longer."
	again, err := l.End(ctx, u.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if again.SessionID != first.SessionID || again.Saved.WordsAdded != 0 || again.Saved.Reviews != 0 || again.Saved.Duplicates != 2 {
		t.Errorf("retry saved again: %+v", again)
	}
	if again.Minutes != first.Minutes {
		t.Errorf("minutes changed from %d to %d", first.Minutes, again.Minutes)
	}
	b, _ := l.Start(ctx, u.ID, "text", nil)
	if b.LastSession == nil || b.LastSession.Summary != "Talked about Naruto, longer." {
		t.Errorf("summary not updated: %+v", b.LastSession)
	}
}

func endImplicitLesson(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, _, u := seededLearner(t, db)
	got, err := l.End(ctx, u.ID, EndInput{Summary: "Short chat."})
	if err != nil || got.SessionID == uuid.Nil || got.Minutes != 0 {
		t.Errorf("%+v %v", got, err)
	}
}

func endIsAtomic(t *testing.T, db store.DB) {
	ctx := context.Background()
	for _, step := range []string{"UpsertWord", "CreateReviewLog", "SetSessionNotes", "EndSession"} {
		l, clk, u := seededLearner(t, db)
		clk.add(10 * time.Minute)
		bad := NewLessons(&faultyDB{DB: l.DB, fail: step}, clk, srs.NewScheduler())
		if _, err := bad.End(ctx, u.ID, lessonInput("")); !errors.Is(err, errInjected) {
			t.Fatalf("%s: %v", step, err)
		}
		found, err := l.Words.Search(ctx, u.ID, "理由", 8)
		if err != nil || len(found.Results) != 0 {
			t.Errorf("%s: a word was kept: %+v %v", step, found, err)
		}
		b, err := l.Start(ctx, u.ID, "text", nil)
		if err != nil || b.LastSession == nil || b.LastSession.Summary == "Talked about Naruto." {
			t.Errorf("%s: the lesson was kept: %+v %v", step, b.LastSession, err)
		}
	}
}

func endRejects(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, _, u := seededLearner(t, db)
	bad := 0
	for _, in := range []EndInput{{Summary: ""}, {Summary: "  "}, {Summary: "a", Minutes: &bad}, {Summary: "a", Mode: "telepathy"}} {
		if _, err := l.End(ctx, u.ID, in); err == nil {
			t.Errorf("%+v accepted", in)
		}
	}
}
