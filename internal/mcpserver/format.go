package mcpserver

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/thisizaro/kioku/internal/app"
)

// What the text shows of learner data. The structured result always carries everything; the
// text says so whenever it shortens something (DEC-0038).
const (
	maxNotesRunes = 600
	maxLineRunes  = 300
	maxNameRunes  = 60
	maxGoalRunes  = 120
	textBudget    = 3000 // runes; a typical learner needs about 1,000
)

// StartText is the compact text Claude reads at the start of a lesson (ARCHITECTURE 8.3).
// It drops review meanings, then shortens long lines, to stay within the budget.
func StartText(b app.Bundle) string {
	for _, f := range []textFormat{{meanings: true}, {meanings: false}, {meanings: false, tight: true}} {
		if text := f.render(b); utf8.RuneCountInString(text) <= textBudget || f.tight {
			return text
		}
	}
	return "" // unreachable: the last format always returns
}

type textFormat struct {
	meanings bool // show each due word's meaning
	tight    bool // shorten every line to a third and list due words alone
}

func (f textFormat) render(b app.Bundle) string {
	var w strings.Builder
	shortened := false
	line := func(format string, args ...any) { w.WriteString(fmt.Sprintf(format, args...) + "\n") }
	cutm := func(s string, n int) string {
		if f.tight {
			n = max(n/3, 20)
		}
		out := cut(one(s), n)
		if out != one(s) {
			shortened = true
		}
		return out
	}

	lesson := fmt.Sprintf("Lesson %d", b.Stats.SessionsTotal+1)
	if b.Resumed {
		lesson += " (resumed)"
	}
	line("%s · %s %s %s %s · %s · streak %d (longest %d)%s", lesson, b.Today.Weekday, b.Today.Date, b.Today.Time,
		b.Today.Zone, b.Mode, b.Streak.Current, b.Streak.Longest, practised(b.Streak.PracticedToday))

	l := b.Learner
	who := "Learner: " + cutm(l.Name, maxNameRunes)
	if l.Level != "" {
		who += " · " + cutm(strings.ReplaceAll(l.Level, "_", " "), maxNameRunes)
	}
	if l.Goal != "" {
		who += fmt.Sprintf(" · goal %q", cutm(l.Goal, maxGoalRunes))
		if l.GoalDeadline.Year != 0 {
			if l.DaysLeft >= 0 {
				who += fmt.Sprintf(" by %s (%d days)", l.GoalDeadline, l.DaysLeft)
			} else {
				who += fmt.Sprintf(" by %s (deadline passed)", l.GoalDeadline)
			}
		}
	}
	if !l.Romaji {
		who += " · no romaji"
	}
	line("%s", who)
	if b.OnboardingNeeded {
		line("Profile incomplete: level or goal not set yet.")
	}
	if l.TeachingNotes != "" {
		line("Teaching notes: %s", cutm(l.TeachingNotes, maxNotesRunes))
	}
	if len(l.Interests) > 0 {
		line("Interests: %s", cutm(strings.Join(l.Interests, ", "), maxLineRunes))
	}
	if len(l.Quirks) > 0 {
		line("Quirks: %s", cutm(strings.Join(l.Quirks, "; "), maxLineRunes))
	}

	if s := b.LastSession; s != nil {
		text := fmt.Sprintf("Last lesson (%s):", ago(s.DaysAgo, s.Date))
		if s.Summary != "" { // in full: it carries the lesson over (tool limit 600)
			text += " " + one(s.Summary)
		}
		if s.NextPlan != "" {
			text += " Next: " + one(s.NextPlan)
		}
		line("%s", text)
		if len(s.GoodSentences) > 0 {
			line("Good sentences last time: %s", cutm(strings.Join(s.GoodSentences, " / "), maxLineRunes))
		}
		if sv := b.LastSaved; sv != nil {
			line("%s", savedText(sv))
		}
	} else {
		line("First lesson: no history yet.")
	}

	if b.GradingWarning != "" {
		line("%s", b.GradingWarning)
	}
	if b.EvidenceWarning != "" {
		line("%s", b.EvidenceWarning)
	}

	r := b.Reviews
	if len(r.Items) == 0 {
		line("Due for review: none (%d due in total).", r.DueTotal)
	} else {
		var items, woven []string
		for _, it := range r.Items {
			item := fmt.Sprintf("%s(%s)", cutm(it.Word, 40), cutm(it.Reading, 60))
			if f.tight { // the last resort: the word alone
				item, shortened = cutm(it.Word, 40), true
			}
			if f.meanings {
				item += " " + cutm(it.Meaning, 40)
			} else {
				shortened = true
			}
			items = append(items, item)
			if it.SuggestedMode == "woven" {
				woven = append(woven, cutm(it.Word, 40))
			}
		}
		line("Due for review (%d of %d): %s", len(r.Items), r.DueTotal, strings.Join(items, " · "))
		switch {
		case len(woven) > 0 && f.tight:
			line("Suggested: weave the %d mature words into conversation; ask the rest as production.", len(woven))
		case len(woven) > 0:
			line("Suggested: weave %s into conversation; ask the rest as production.", strings.Join(woven, ", "))
		}
	}
	if c := courseOut(b.Course); c != nil {
		line("%s Can-do: %s Checkpoint: %s", courseLine(c), cutm(c.CanDo, maxLineRunes), cutm(c.Checkpoint, maxLineRunes))
	}
	if len(b.FocusMistakes) > 0 {
		var fm []string
		for _, m := range b.FocusMistakes {
			item := fmt.Sprintf("%s (%dx)", m.Key, m.Errors)
			if m.ExampleWrong != "" && m.ExampleRight != "" {
				item += fmt.Sprintf(" %q to %q", cutm(m.ExampleWrong, 60), cutm(m.ExampleRight, 60))
			}
			fm = append(fm, item)
		}
		line("Focus mistakes: %s", strings.Join(fm, "; "))
	}
	line("Words: %d (%d mature) · %d minutes in the last 7 days", b.Stats.WordsTotal, b.Stats.WordsMature, b.Stats.MinutesLast7d)
	if shortened {
		line("Some fields are shortened here; the structured result has them in full.")
	}
	return strings.TrimSuffix(w.String(), "\n")
}

func practised(today bool) string {
	if today {
		return " · practised today"
	}
	return ""
}

// ago says when the last lesson was. A date after today, possible after a time zone change,
// is given as the date.
func ago(days int, date fmt.Stringer) string {
	switch {
	case days == 0:
		return "today"
	case days == 1:
		return "yesterday"
	case days < 0:
		return "on " + date.String()
	}
	return fmt.Sprintf("%d days ago", days)
}

// savedText says when the last lesson was saved and what it saved, in the learner's zone, so
// the learner can trust that the memory is current.
func savedText(s *app.SavedLesson) string {
	what := "nothing was saved"
	if s.Words+s.Reviews+s.Mistakes > 0 {
		what = fmt.Sprintf("%s, %s, %s", plural(s.Words, "new word"), plural(s.Reviews, "review"), plural(s.Mistakes, "mistake"))
	}
	return fmt.Sprintf("Last saved: %s %s (%s).", s.At.Format("Mon 2006-01-02 15:04"), s.At.Format("MST"), what)
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// one keeps learner text on one line.
func one(s string) string { return strings.Join(strings.Fields(s), " ") }

// cut shortens s to n characters.
func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
