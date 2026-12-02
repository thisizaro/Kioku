package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
)

func progressSuite(t *testing.T, open func(*testing.T) store.DB) {
	for name, f := range map[string]func(*testing.T, store.DB){
		"report":  progressReport,
		"range":   progressRange,
		"empty":   progressEmpty,
		"rejects": progressRejects,
	} {
		t.Run(name, func(t *testing.T) { f(t, open(t)) })
	}
}

func TestProgress(t *testing.T) {
	progressSuite(t, func(*testing.T) store.DB { return memstore.New() })
}

func progressReport(t *testing.T, db store.DB) {
	l, clk, u := seededLearner(t, db)
	if _, err := l.LogMistakes(context.Background(), u.ID, "", []MistakeInput{{PatternKey: "particle-ga-suki", Category: "particle",
		Description: "が with 好き", Wrong: "ナルトを好き", Right: "ナルトが好き"}}); err != nil {
		t.Fatal(err)
	}
	clk.add(20 * time.Minute)
	if _, err := l.End(context.Background(), u.ID, lessonInput("")); err != nil {
		t.Fatal(err)
	}
	p, err := l.Progress(context.Background(), u.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if p.From.String() != "2026-11-10" || p.To.String() != "2026-12-09" {
		t.Errorf("range %s %s", p.From, p.To)
	}
	if p.DaysPractised != 3 || p.Sessions != 3 || p.Streak.Current != 3 || p.Minutes < 20+25+20 {
		t.Errorf("practice %+v", p)
	}
	if p.Words.Total != 5 || p.Words.AddedSince != 5 || p.DueToday < 1 {
		t.Errorf("words %+v due %d", p.Words, p.DueToday)
	}
	// seed: 探す failed, 便利 recalled; lessonInput: 探す recalled, 便利 failed (知らない is unknown)
	if p.Reviews != 4 || p.PassRate != 0.5 || p.HintRate != 0 {
		t.Errorf("reviews %d %v %v", p.Reviews, p.PassRate, p.HintRate)
	}
	if len(p.Speaking) != 5 || p.Speaking[0].WeekStart != p.From || p.Speaking[4].AvgJPStretchMin == nil || *p.Speaking[4].AvgJPStretchMin != 4 {
		t.Errorf("speaking %+v", p.Speaking)
	}
	if p.Speaking[0].AvgJPStretchMin != nil || p.Speaking[0].AvgEnglishSwitches != nil {
		t.Errorf("a week without lessons has averages: %+v", p.Speaking[0])
	}
	if p.MistakesActive != 1 || len(p.TopMistakes) != 1 || p.TopMistakes[0].Key != "particle-ga-suki" || p.TopMistakes[0].Errors != 1 {
		t.Errorf("mistakes %+v", p)
	}
	if p.Course != nil {
		t.Errorf("course %+v", p.Course)
	}
	setPlan(t, l, u, twelveWeeks())
	if p, _ := l.Progress(context.Background(), u.ID, 0); p.Course == nil || p.Course.Week != 1 {
		t.Errorf("course with a plan %+v", p.Course)
	}
}

func progressRange(t *testing.T, db store.DB) {
	l, _, u := seededLearner(t, db)
	p, err := l.Progress(context.Background(), u.ID, 7)
	if err != nil || p.From.String() != "2026-12-03" || p.DaysPractised != 2 || p.Sessions != 2 || len(p.Speaking) != 1 {
		t.Errorf("%+v %v", p, err)
	}
}

func progressEmpty(t *testing.T, db store.DB) {
	l, _, u := seededLearner(t, db)
	p, err := l.Progress(context.Background(), u.ID, 365)
	if err != nil || p.PassRate != 0.5 || len(p.Speaking) != 53 || p.TopMistakes == nil {
		t.Errorf("%+v %v", p, err)
	}
}

func progressRejects(t *testing.T, db store.DB) {
	l, _, u := seededLearner(t, db)
	for _, d := range []int{-1, 6, 366} {
		_, err := l.Progress(context.Background(), u.ID, d)
		var k *domain.KiokuError
		if !errors.As(err, &k) {
			t.Errorf("days %d: %v", d, err)
		}
	}
}
