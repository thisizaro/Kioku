package app

// QA probes for T1.7 (words and reviews). wordsProbeSuite runs on memstore here and on Postgres in
// probe_words_integration_test.go.

import (
	"context"
	"errors"
	"slices"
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

func wordsProbeSuite(t *testing.T, open func(*testing.T) store.DB) {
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
		"ist midnight add":                  probeISTMidnight,
		"duplicate then later word":         probeDuplicateThenLater,
		"encounters over three lessons":     probeEncounters,
		"invalid word rolls back":           probeAddAtomic,
		"overlapping adds reverse order":    probeConcurrentAdds,
		"same word twice keeps details":     probeTwiceKeepsDetails,
		"search ranking romaji vs english":  probeRanking,
		"nul byte is a kioku error":         probeNul,
		"review word empty after norm":      probeEmptyReview,
		"latin surface word is findable":    probeLatinSurface,
		"first seen and state after review": probeSeenAndState,
	} {
		t.Run(name, func(t *testing.T) { f(t, setup(t)) })
	}
}

func TestProbeWords(t *testing.T) {
	wordsProbeSuite(t, func(*testing.T) store.DB { return memstore.New() })
}

// 23:59:59 IST and 00:00:00 IST give different first review and first seen dates.
func probeISTMidnight(t *testing.T, e *wordsEnv) {
	e.clock.set("2026-12-09T23:59:59")
	a := add(t, e, "", WordInput{Word: "一", Reading: "いち", Meaning: "one"})
	if a.New[0].FirstReview.String() != "2026-12-10" {
		t.Errorf("23:59:59: %v", a.New[0].FirstReview)
	}
	e.clock.add(time.Second)
	b := add(t, e, a.SessionID.String(), WordInput{Word: "二", Reading: "に", Meaning: "two"},
		WordInput{Word: "一", Reading: "いち", Meaning: "one"})
	if b.New[0].FirstReview.String() != "2026-12-11" || b.Known[0].FirstSeen.String() != "2026-12-09" {
		t.Errorf("00:00:00: %+v", b)
	}
	got, err := e.words.Search(context.Background(), e.user.ID, "二", 8)
	if err != nil || len(got.Results) != 1 || got.Results[0].FirstSeen.String() != "2026-12-10" ||
		got.Results[0].NextReview.String() != "2026-12-11" {
		t.Errorf("search: %+v %v", got, err)
	}
}

// A duplicate found by the unique index rolls back its savepoint and the call goes on.
func probeDuplicateThenLater(t *testing.T, e *wordsEnv) {
	add(t, e, "", sagasu, WordInput{Word: "食べる", Reading: "たべる", Meaning: "to eat"})
	e.clock.add(24 * time.Hour)
	first := record(t, e, "", ReviewInput{Word: "探す", Result: "recalled"})
	second := record(t, e, first.SessionID.String(), ReviewInput{Word: "食べる", Result: "failed"},
		ReviewInput{Word: "探す", Result: "failed", Note: "x"})
	if !slices.Equal(second.Duplicates, []string{"探す"}) || len(second.Done) != 1 || second.Done[0].Word != "食べる" {
		t.Fatalf("%+v", second)
	}
	_ = e.db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		s, _ := tx.WordCard(ctx, e.user.ID, "探す")
		f, _ := tx.WordCard(ctx, e.user.ID, "食べる")
		if s.Card.Reps != 1 || s.Card.Lapses != 0 || f.Card.Reps != 1 {
			t.Errorf("探す %+v 食べる %+v", s.Card, f.Card)
		}
		if r, _ := tx.LastResults(ctx, []uuid.UUID{f.Card.ID}); r[f.Card.ID] != "failed" {
			t.Errorf("食べる last result %q", r)
		}
		return nil
	})
}

// Encounters: +1 once per later lesson, never within a lesson.
func probeEncounters(t *testing.T, e *wordsEnv) {
	a := add(t, e, "", sagasu)
	_, _ = e.s.End(context.Background(), e.user.ID, a.SessionID.String(), nil)
	for day, want := range []int{2, 3} {
		e.clock.add(24 * time.Hour)
		b := add(t, e, "", sagasu, WordInput{Word: "探す", Reading: "さがす", Meaning: "x"})
		b2 := add(t, e, b.SessionID.String(), WordInput{Word: "探す。", Reading: "さがす", Meaning: "x"})
		if b.Known[0].Encounters != want || b2.Known[0].Encounters != want {
			t.Errorf("lesson %d: %d then %d, want %d", day+2, b.Known[0].Encounters, b2.Known[0].Encounters, want)
		}
		_, _ = e.s.End(context.Background(), e.user.ID, b.SessionID.String(), nil)
	}
}

// An invalid word anywhere in the call saves nothing.
func probeAddAtomic(t *testing.T, e *wordsEnv) {
	_, err := e.words.Add(context.Background(), e.user.ID, "", []WordInput{sagasu, {Word: "「」", Reading: "x", Meaning: "x"}})
	var k *domain.KiokuError
	if !errors.As(err, &k) || k.Field != "words[1]" {
		t.Fatalf("%v", err)
	}
	got, _ := e.words.Search(context.Background(), e.user.ID, "探す", 8)
	if got.TotalWords != 0 {
		t.Errorf("word saved by a failed call: %+v", got)
	}
}

// Architect note: overlapping lists in reverse order do not deadlock, one card per word.
func probeConcurrentAdds(t *testing.T, e *wordsEnv) {
	ses := start(t, e.env, "text")
	list := []WordInput{sagasu, {Word: "食べる", Reading: "たべる", Meaning: "eat"}, {Word: "便利", Reading: "べんり", Meaning: "handy"}}
	var wg sync.WaitGroup
	var mu sync.Mutex
	added := 0
	for i := range 8 {
		wg.Go(func() {
			in := slices.Clone(list)
			if i%2 == 1 {
				slices.Reverse(in)
			}
			got, err := e.words.Add(context.Background(), e.user.ID, ses.Session.ID.String(), in)
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			added += len(got.New)
			mu.Unlock()
		})
	}
	wg.Wait()
	got, _ := e.words.Search(context.Background(), e.user.ID, "eat", 8)
	if added != 3 || got.TotalWords != 3 {
		t.Errorf("new %d, total %d", added, got.TotalWords)
	}
}

// The same word twice in one call: details of the second copy fill what the first lacks.
func probeTwiceKeepsDetails(t *testing.T, e *wordsEnv) {
	add(t, e, "", WordInput{Word: "探す", Reading: "さがす", Meaning: "to look for"},
		WordInput{Word: "「探す」", Reading: "さがす", Meaning: "to look for", ExampleJA: "鍵を探す。", PartOfSpeech: "verb"})
	_ = e.db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		wc, _ := tx.WordCard(ctx, e.user.ID, "探す")
		if wc.Word.ExampleJA == "" || wc.Word.PartOfSpeech == "" {
			t.Errorf("details of the second copy lost: %+v", wc.Word)
		}
		return nil
	})
}

// Exact romaji reading first, then English substring matches.
func probeRanking(t *testing.T, e *wordsEnv) {
	add(t, e, "", WordInput{Word: "酒", Reading: "さけ", Meaning: "alcohol"},
		WordInput{Word: "ため", Reading: "ため", Meaning: "for the sake of"},
		WordInput{Word: "鮭", Reading: "サケ", Meaning: "salmon"})
	got, err := e.words.Search(context.Background(), e.user.ID, "sake", 8)
	var names []string
	for _, r := range got.Results {
		names = append(names, r.Word)
	}
	if err != nil || !slices.Equal(names, []string{"酒", "鮭", "ため"}) {
		t.Errorf("%v %v", names, err)
	}
	got, _ = e.words.Search(context.Background(), e.user.ID, "sake", 1)
	if len(got.Results) != 1 || got.Results[0].Word != "酒" {
		t.Errorf("limit 1: %+v", got.Results)
	}
}

// A NUL byte is either matched as text or rejected as the caller's mistake, never an internal error.
func probeNul(t *testing.T, e *wordsEnv) {
	var k *domain.KiokuError
	if _, err := e.words.Search(context.Background(), e.user.ID, "a\x00b", 8); err != nil && !errors.As(err, &k) {
		t.Errorf("search: internal error %v", err)
	}
	if _, err := e.words.Add(context.Background(), e.user.ID, "", []WordInput{{Word: "探\x00す", Reading: "さがす", Meaning: "x"}}); err != nil && !errors.As(err, &k) {
		t.Errorf("add: internal error %v", err)
	}
}

// A review word that normalises to nothing.
func probeEmptyReview(t *testing.T, e *wordsEnv) {
	got, err := e.reviews.Record(context.Background(), e.user.ID, "", []ReviewInput{{Word: "「」", Result: "recalled"}})
	var k *domain.KiokuError
	if err == nil && slices.Contains(got.Unknown, "") {
		t.Errorf("empty word reported as unknown: %+v", got)
	} else if err != nil && !errors.As(err, &k) {
		t.Errorf("%v", err)
	}
}

// A word written in Latin letters (OK, CD) is found by its written form.
func probeLatinSurface(t *testing.T, e *wordsEnv) {
	add(t, e, "", WordInput{Word: "OK", Reading: "オーケー", Meaning: "all right"})
	got, err := e.words.Search(context.Background(), e.user.ID, "OK", 8)
	if err != nil || len(got.Results) != 1 {
		t.Errorf("%+v %v", got, err)
	}
}

// Known words report the day first seen, and search reports the state and lapses after reviews.
func probeSeenAndState(t *testing.T, e *wordsEnv) {
	add(t, e, "", sagasu)
	e.clock.add(48 * time.Hour)
	if got := add(t, e, "", sagasu); got.Known[0].FirstSeen.String() != "2026-12-09" {
		t.Errorf("first seen %v", got.Known[0].FirstSeen)
	}
	record(t, e, "", ReviewInput{Word: "探す", Result: "failed"})
	got, err := e.words.Search(context.Background(), e.user.ID, "sagasu", 8)
	if err != nil || len(got.Results) != 1 || got.Results[0].State == "new" || got.Results[0].Lapses != 0 ||
		got.Results[0].FirstSeen.String() != "2026-12-09" {
		t.Errorf("%+v %v", got, err)
	}
}
