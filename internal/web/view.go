package web

import (
	"fmt"
	"html/template"
	"strings"

	"github.com/thisizaro/kioku/internal/app"
	"github.com/thisizaro/kioku/internal/domain"
)

// Presentation helpers: formatting only, no rules.

// todayPage is the front page: the read model plus the wording that depends on it, so the
// template only prints.
type todayPage struct {
	app.TodayView
	Returning bool   // has finished a lesson
	Greeting  string // the heading
	Note      string // first visit only: what happens next
	SavedLine string // "Last lesson saved ...", empty before the first lesson
}

func todayOf(v app.TodayView) todayPage {
	p := todayPage{TodayView: v, Returning: v.Last != nil, Greeting: "はじめまして", SavedLine: savedLine(v.Saved, v.Date)}
	switch {
	case p.Returning:
		p.Greeting = "おかえり"
	case v.Words == 0:
		p.Note = "Start your first lesson: open Claude and say 'Let's practise Japanese'."
	case v.DueToday == 0:
		p.Note = "Your first words come back tomorrow."
	default:
		p.Note = plural(v.DueToday, "word is", "words are") + " ready to review today."
	}
	return p
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// savedLine says when the latest lesson was saved and what it saved, leaving out counts of
// zero; empty for no lesson. today is the learner's date, so "today" and "yesterday" follow
// their zone, not UTC.
func savedLine(s *app.SavedLesson, today domain.Date) string {
	if s == nil {
		return ""
	}
	day := s.At.Format("Mon")
	switch today.Sub(domain.LocalDate(s.At, s.At.Location())) {
	case 0:
		day = "today"
	case 1:
		day = "yesterday"
	}
	parts := []string{fmt.Sprintf("Last lesson saved %s %s", day, s.At.Format("15:04"))}
	for _, c := range []struct {
		n         int
		one, many string
	}{{s.Words, "word", "words"}, {s.Reviews, "review", "reviews"}, {s.Mistakes, "mistake", "mistakes"}} {
		if c.n > 0 {
			parts = append(parts, plural(c.n, c.one, c.many))
		}
	}
	return strings.Join(parts, " · ")
}

type wordsPage struct {
	app.WordList
	Query, Filter string
	Filters       []string
}

// line is an SVG polyline in a 100 by 20 box; Empty when nothing was reported.
type line struct {
	Points string
	Empty  bool
}

const sparkW, sparkH = 100.0, 20.0

// sparkline plots values oldest first; nil values are gaps that the line skips.
func sparkline(vals []*float64) line {
	lo, hi, n := 0.0, 0.0, 0
	for _, v := range vals {
		if v == nil {
			continue
		}
		if n == 0 || *v < lo {
			lo = *v
		}
		if n == 0 || *v > hi {
			hi = *v
		}
		n++
	}
	if n == 0 {
		return line{Empty: true}
	}
	var pts []string
	for i, v := range vals {
		if v == nil {
			continue
		}
		x := 0.0
		if len(vals) > 1 {
			x = float64(i) * sparkW / float64(len(vals)-1)
		}
		y := sparkH / 2
		if hi > lo {
			y = sparkH - (*v-lo)*sparkH/(hi-lo)
		}
		pts = append(pts, fmt.Sprintf("%g,%g", x, y))
	}
	return line{Points: strings.Join(pts, " ")}
}

type sessionsView struct {
	Rows              []app.SessionLogRow
	Stretch, Switches line
}

func sessionsPage(rows []app.SessionLogRow) sessionsView {
	var stretch, switches []*float64
	for i := len(rows) - 1; i >= 0; i-- { // rows are newest first; the lines run oldest first
		stretch = append(stretch, rows[i].Stretch)
		var sw *float64
		if s := rows[i].Switches; s != nil {
			v := float64(*s)
			sw = &v
		}
		switches = append(switches, sw)
	}
	return sessionsView{Rows: rows, Stretch: sparkline(stretch), Switches: sparkline(switches)}
}

var funcs = template.FuncMap{
	"date": func(d domain.Date) string {
		if d == (domain.Date{}) {
			return ""
		}
		return d.String()
	},
	"pct": func(done, target int) int {
		if target <= 0 {
			return 0
		}
		return min(100, done*100/target)
	},
	"join": strings.Join,
	"minutes": func(f *float64) string {
		if f == nil {
			return "-"
		}
		return fmt.Sprintf("%.1f", *f)
	},
	"count": func(n *int) string {
		if n == nil {
			return "-"
		}
		return fmt.Sprint(*n)
	},
	"ago": func(days int) string {
		switch days {
		case 0:
			return "today"
		case 1:
			return "yesterday"
		}
		return fmt.Sprintf("%d days ago", days)
	},
}

var pageNames = []string{"login", "problem", "today", "words", "mistakes", "plan", "sessions"}

func parsePages() map[string]*template.Template {
	pages := map[string]*template.Template{}
	for _, name := range pageNames {
		pages[name] = template.Must(template.New("").Funcs(funcs).ParseFS(templateFS, "templates/layout.html", "templates/"+name+".html"))
	}
	return pages
}
