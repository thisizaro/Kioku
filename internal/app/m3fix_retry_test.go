package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
)

// DEC-0044 treats any end_session that resolves to a lesson not open as a retry, on the
// grounds that "a closed lesson can only be reached again through the 10-minute retry window
// after a successful end_session". That is not true: Resolve accepts an explicit session_id of
// an auto_closed lesson, and the lesson is closed automatically when it idles for 3 hours or
// when a later start_session finds it outside the 90-minute resume window. The first and only
// end_session for that lesson then drops its mistakes (reported as "already saved", which is
// false) and its teaching_notes_append.
func TestM3Fix_EndOnAutoClosedLessonDropsMistakesAndNotes(t *testing.T) {
	defectAutoClosedIsNotARetry(t, func(*testing.T) store.DB { return memstore.New() })
}

// The Postgres run is in defect_m3_retry_integration_test.go.
func defectAutoClosedIsNotARetry(t *testing.T, open func(*testing.T) store.DB) {
	for name, closeIt := range map[string]func(t *testing.T, l *Lessons, clk *clockAt, u store.User){
		"idle for 3 hours": func(t *testing.T, _ *Lessons, clk *clockAt, _ store.User) { clk.add(3*time.Hour + time.Minute) },
		"a new start_session after 90 minutes": func(t *testing.T, l *Lessons, clk *clockAt, u store.User) {
			clk.add(95 * time.Minute)
			if _, err := l.Start(context.Background(), u.ID, "voice", nil); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			l, clk, u := seededLearner(t, open(t))
			b, err := l.Start(ctx, u.ID, "text", nil)
			if err != nil {
				t.Fatal(err)
			}
			closeIt(t, l, clk, u)
			in := lessonInput(b.SessionID.String())
			in.Mistakes = []MistakeInput{niDe}
			in.Profile = &ProfilePatch{TeachingNotesAppend: str("Keep questions short.")}
			got, err := l.End(ctx, u.ID, in)
			if err != nil {
				t.Fatal(err)
			}
			if got.SessionID != b.SessionID {
				t.Fatalf("ended another lesson")
			}
			if len(got.Mistakes) != 1 || got.Mistakes[0].Changed != "new" || got.Saved.Mistakes != 1 {
				t.Errorf("first end_session of the lesson did not save its mistake: %+v saved %+v", got.Mistakes, got.Saved)
			}
			clk.add(time.Minute)
			next, err := l.Start(ctx, u.ID, "text", nil)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(next.Learner.TeachingNotes, "Keep questions short.") {
				t.Errorf("teaching note dropped: %q", next.Learner.TeachingNotes)
			}
			if len(next.FocusMistakes) != 1 {
				t.Errorf("mistake pattern not saved: %+v", next.FocusMistakes)
			}
		})
	}
}

// DEC-0043: "A lesson completes at most one unit ... so a retry does not skip a week". The
// guard looks only at the active plan, so a retry (inside the 10-minute window) after the
// learner replaced the plan completes week 1 of the new plan as well.
func TestM3Fix_RetryAfterPlanReplacementCompletesNewWeek1(t *testing.T) {
	defectRetryAfterPlanReplacement(t, memstore.New())
}

func defectRetryAfterPlanReplacement(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := seededLearner(t, db)
	setPlan(t, l, u, twelveWeeks())
	if _, err := l.Start(ctx, u.ID, "text", nil); err != nil {
		t.Fatal(err)
	}
	clk.add(30 * time.Minute)
	end := lessonInput("")
	end.UnitCompleted = true
	if _, err := l.End(ctx, u.ID, end); err != nil {
		t.Fatal(err)
	}
	clk.add(time.Minute)
	repl := twelveWeeks()
	repl.Title, repl.ReplaceExisting = "New plan", true
	setPlan(t, l, u, repl)
	clk.add(time.Minute) // still inside the retry window: the same lesson
	again, err := l.End(ctx, u.ID, end)
	if err != nil {
		t.Fatal(err)
	}
	clk.add(time.Minute)
	b, err := l.Start(ctx, u.ID, "text", nil)
	if err != nil {
		t.Fatal(err)
	}
	if b.Course == nil || b.Course.Week != 1 {
		t.Errorf("a retried end_session completed week 1 of the new plan: course %+v, retry said %+v", b.Course, again.Course)
	}
}

// set_course_plan accepts any start_date time.Parse accepts. Year 0000 passes the app check
// and fails in Postgres with SQLSTATE 22008, which reaches Claude as an internal error instead
// of a start_date field error; memstore saves it.
func TestM3Fix_StartDateYearZeroIsNotAFieldError(t *testing.T) {
	defectStartDateYearZero(t, memstore.New())
}

func defectStartDateYearZero(t *testing.T, db store.DB) {
	l, _, u := freshLearner(t, db)
	in := twelveWeeks()
	in.StartDate = "0000-01-01"
	_, err := l.SetCoursePlan(context.Background(), u.ID, in)
	if k := kerr(err); k == nil || k.Field != "start_date" {
		t.Errorf("want a start_date field error, got %v", err)
	}
}
