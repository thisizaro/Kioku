package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/srs"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
	"github.com/thisizaro/kioku/internal/store/storetest"
)

type wordsEnv struct {
	*env
	words   *Words
	reviews *Reviews
}

func wordsSuite(t *testing.T, open func(*testing.T) store.DB) {
	setup := func(t *testing.T) *wordsEnv {
		e := &env{db: open(t), clock: &clockAt{}, user: storetest.NewUser("a")}
		e.clock.set("2026-12-09T20:00:00")
		if err := e.db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error { return tx.CreateUser(ctx, e.user) }); err != nil {
			t.Fatal(err)
		}
		e.s = &Sessions{DB: e.db, Clock: e.clock}
		return &wordsEnv{env: e, words: &Words{DB: e.db, Clock: e.clock, Sessions: e.s},
			reviews: &Reviews{DB: e.db, Clock: e.clock, Sessions: e.s, Scheduler: srs.NewScheduler()}}
	}
	for name, f := range map[string]func(*testing.T, *wordsEnv){
		"add new and known":       addNewAndKnown,
		"add rejects empty":       addRejectsEmpty,
		"reviews":                 recordReviews,
		"review rules":            reviewRules,
		"review answers":          reviewAnswers,
		"concurrent reviews":      concurrentReviews,
		"other users are unknown": otherUsers,
		"search":                  searchWords,
	} {
		t.Run(name, func(t *testing.T) { f(t, setup(t)) })
	}
}

func TestWords(t *testing.T) {
	wordsSuite(t, func(*testing.T) store.DB { return memstore.New() })
}

var sagasu = WordInput{Word: "「探す。」", Reading: "サガス", Meaning: "to look for"}

func add(t *testing.T, e *wordsEnv, session string, in ...WordInput) Added {
	t.Helper()
	got, err := e.words.Add(context.Background(), e.user.ID, session, in)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func addNewAndKnown(t *testing.T, e *wordsEnv) {
	first := add(t, e, "", sagasu, WordInput{Word: "探す", Reading: "さがす", Meaning: "dup in one call"})
	if len(first.New) != 1 || first.New[0].Word != "探す" || first.New[0].FirstReview.String() != "2026-12-10" || len(first.Known) != 0 {
		t.Fatalf("%+v", first)
	}
	again := add(t, e, first.SessionID.String(), WordInput{Word: "探す", Reading: "さがす", Meaning: "x", ExampleJA: "鍵を探す。"})
	if len(again.Known) != 1 || again.Known[0].Encounters != 1 || again.Known[0].FirstSeen.String() != "2026-12-09" {
		t.Errorf("same lesson: %+v", again)
	}
	e.clock.add(24 * time.Hour)
	next := add(t, e, "", sagasu)
	if next.SessionID == first.SessionID || len(next.Known) != 1 || next.Known[0].Encounters != 2 {
		t.Errorf("next day: %+v", next)
	}
	var wc store.WordCard
	_ = e.db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		var err error
		wc, err = tx.WordCard(ctx, e.user.ID, "探す")
		return err
	})
	if wc.Word.ReadingNorm != "さがす" || wc.Word.ExampleJA != "鍵を探す。" || !wc.Card.Due.Equal(ist("2026-12-10T00:00:00")) {
		t.Errorf("schedule or details lost: %+v", wc)
	}
}

func addRejectsEmpty(t *testing.T, e *wordsEnv) {
	for _, in := range []WordInput{{Word: "「」", Reading: "a", Meaning: "a"}, {Word: "a", Reading: "。", Meaning: "a"}} {
		_, err := e.words.Add(context.Background(), e.user.ID, "", []WordInput{in})
		var k *domain.KiokuError
		if !errors.As(err, &k) {
			t.Errorf("%+v: %v", in, err)
		}
	}
}

func record(t *testing.T, e *wordsEnv, session string, in ...ReviewInput) Recorded {
	t.Helper()
	got, err := e.reviews.Record(context.Background(), e.user.ID, session, in)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func recordReviews(t *testing.T, e *wordsEnv) {
	add(t, e, "", sagasu, WordInput{Word: "便利", Reading: "べんり", Meaning: "convenient"})
	e.clock.add(24 * time.Hour)
	got := record(t, e, "",
		ReviewInput{Word: "探す。", Result: "recalled"},
		ReviewInput{Word: "便利", Result: "failed", Mode: "woven"},
		ReviewInput{Word: "探す", Result: "failed"},
		ReviewInput{Word: "未知", Result: "recalled"})
	if len(got.Done) != 2 || !slices.Equal(got.Duplicates, []string{"探す"}) || !slices.Equal(got.Unknown, []string{"未知"}) {
		t.Fatalf("%+v", got)
	}
	for _, d := range got.Done {
		if d.Word == "探す" && (d.IntervalDays != 3 || d.NextReview.String() != "2026-12-13" || d.Result != "recalled") {
			t.Errorf("%+v", d)
		}
		if d.Word == "便利" && d.Result != "failed" {
			t.Errorf("%+v", d)
		}
	}
	again := record(t, e, got.SessionID.String(), ReviewInput{Word: "探す", Result: "failed"})
	if len(again.Done) != 0 || !slices.Equal(again.Duplicates, []string{"探す"}) {
		t.Errorf("second review in the lesson: %+v", again)
	}
	_ = e.db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		wc, err := tx.WordCard(ctx, e.user.ID, "探す")
		if err != nil || wc.Card.Reps != 1 || wc.Card.Lapses != 0 {
			t.Errorf("card changed by a duplicate: %+v %v", wc.Card, err)
		}
		r, _ := tx.LastResults(ctx, []uuid.UUID{wc.Card.ID})
		if r[wc.Card.ID] != "recalled" {
			t.Errorf("last result %v", r)
		}
		return nil
	})
}

// The learner's answer is kept with the review as evidence for the grade.
func reviewAnswers(t *testing.T, e *wordsEnv) {
	add(t, e, "", sagasu, WordInput{Word: "便利", Reading: "べんり", Meaning: "convenient"})
	e.clock.add(24 * time.Hour)
	record(t, e, "", ReviewInput{Word: "探す", Result: "recalled", Answer: "さがす"}, ReviewInput{Word: "便利", Result: "failed"})
	_ = e.db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		got, err := tx.AnsweredReviews(ctx, e.user.ID, ist("2026-12-01T00:00:00"), 5)
		if err != nil || len(got) != 1 || got[0].Word != sagasu.Word || got[0].Answer != "さがす" || got[0].Result != "recalled" {
			t.Errorf("answered reviews: %+v %v", got, err)
		}
		return nil
	})
	_, err := e.reviews.Record(context.Background(), e.user.ID, "", []ReviewInput{{Word: "探す", Result: "recalled", Answer: "a\x00b"}})
	var k *domain.KiokuError
	if !errors.As(err, &k) || k.Field != "reviews[0].answer" || !strings.Contains(k.Message, "NUL") {
		t.Errorf("NUL in answer: %v", err)
	}
}

func reviewRules(t *testing.T, e *wordsEnv) {
	taught := add(t, e, "", sagasu)
	got := record(t, e, taught.SessionID.String(), ReviewInput{Word: "探す", Result: "recalled"})
	if len(got.Done) != 0 || !slices.Equal(got.Duplicates, []string{"探す"}) {
		t.Errorf("a word taught in this lesson was graded: %+v", got)
	}
	for _, bad := range []ReviewInput{{Word: "探す", Result: "easy"}, {Word: "探す", Result: "recalled", Mode: "flashcard"}} {
		_, err := e.reviews.Record(context.Background(), e.user.ID, "", []ReviewInput{bad})
		var k *domain.KiokuError
		if !errors.As(err, &k) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

func concurrentReviews(t *testing.T, e *wordsEnv) {
	add(t, e, "", sagasu, WordInput{Word: "便利", Reading: "べんり", Meaning: "convenient"})
	e.clock.add(24 * time.Hour)
	ses := start(t, e.env, "text")
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := 0
	for i := range 6 {
		wg.Go(func() {
			in := []ReviewInput{{Word: "探す", Result: "recalled"}, {Word: "便利", Result: "recalled"}}
			if i%2 == 1 {
				slices.Reverse(in) // opposite order must not deadlock
			}
			got, err := e.reviews.Record(context.Background(), e.user.ID, ses.Session.ID.String(), in)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			done += len(got.Done)
			mu.Unlock()
		})
	}
	wg.Wait()
	if done != 2 {
		t.Errorf("%d reviews recorded, want 2", done)
	}
}

func otherUsers(t *testing.T, e *wordsEnv) {
	add(t, e, "", sagasu)
	other := storetest.NewUser("b")
	if err := e.db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error { return tx.CreateUser(ctx, other) }); err != nil {
		t.Fatal(err)
	}
	e.clock.add(24 * time.Hour)
	got, err := e.reviews.Record(context.Background(), other.ID, "", []ReviewInput{{Word: "探す", Result: "recalled"}})
	if err != nil || !slices.Equal(got.Unknown, []string{"探す"}) {
		t.Errorf("%+v %v", got, err)
	}
	found, err := e.words.Search(context.Background(), other.ID, "探す", 8)
	if err != nil || len(found.Results) != 0 || found.TotalWords != 0 {
		t.Errorf("%+v %v", found, err)
	}
}

func searchWords(t *testing.T, e *wordsEnv) {
	add(t, e, "", WordInput{Word: "食べる", Reading: "たべる", Meaning: "to eat"},
		WordInput{Word: "食べ物", Reading: "たべもの", Meaning: "food, something to eat"},
		WordInput{Word: "コーヒー", Reading: "コーヒー", Meaning: "coffee"}, sagasu)
	for q, want := range map[string][]string{
		"食べる": {"食べる"}, "たべる": {"食べる"}, "タベル": {"食べる"}, "taberu": {"食べる"}, " Taberu ": {"食べる"},
		"eat": {"食べる", "食べ物"}, "ko-hi-": {"コーヒー"}, "%": nil, "_": nil, "「探す」": {"探す"},
	} {
		got, err := e.words.Search(context.Background(), e.user.ID, q, 8)
		var names []string
		for _, r := range got.Results {
			names = append(names, r.Word)
		}
		if err != nil || !slices.Equal(names, want) || got.TotalWords != 4 {
			t.Errorf("%q: %v (total %d) %v, want %v", q, names, got.TotalWords, err, want)
		}
	}
	got, _ := e.words.Search(context.Background(), e.user.ID, "taberu", 8)
	if r := got.Results[0]; r.State != "new" || r.NextReview.String() != "2026-12-10" || r.FirstSeen.String() != "2026-12-09" {
		t.Errorf("%+v", r)
	}
	for _, bad := range []struct {
		q     string
		limit int
	}{{"", 8}, {"   ", 8}, {"a", 21}, {"a", -1}} {
		if _, err := e.words.Search(context.Background(), e.user.ID, bad.q, bad.limit); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	if got, err := e.words.Search(context.Background(), e.user.ID, "eat", 0); err != nil || len(got.Results) != 2 {
		t.Errorf("limit 0 is the default: %+v %v", got, err)
	}
	_ = uuid.Nil
}
