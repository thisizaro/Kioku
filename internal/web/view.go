package web

import (
	"fmt"
	"html/template"
	"strings"

	"github.com/thisizaro/kioku/internal/app"
	"github.com/thisizaro/kioku/internal/domain"
)

// Presentation helpers: formatting only, no rules.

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
