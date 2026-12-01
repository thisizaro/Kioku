// Package logging builds the JSON logger, with Cloud Logging field names and token redaction.
package logging

import (
	"io"
	"log/slog"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

var tokenPath = regexp.MustCompile(`/mcp/u/[^\s"/?\\]+`)

// redactor masks connector tokens in the encoded log line. Working on the output covers
// messages, attributes, groups, errors and nested values alike.
type redactor struct{ w io.Writer }

func (r redactor) Write(p []byte) (int, error) {
	if _, err := r.w.Write(tokenPath.ReplaceAll(p, []byte("/mcp/u/[redacted]"))); err != nil {
		return 0, err
	}
	return len(p), nil
}

// PanicStack lists the calling functions with file and line. Unlike debug.Stack it has no
// panic value and no arguments, so it cannot carry learner text or tokens.
func PanicStack() string {
	pcs := make([]uintptr, 32)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	var b strings.Builder
	for {
		f, more := frames.Next()
		b.WriteString(f.Function + " " + f.File + ":" + strconv.Itoa(f.Line) + "; ")
		if !more {
			return b.String()
		}
	}
}

// New returns a JSON logger writing to w.
func New(w io.Writer, level slog.Level) *slog.Logger {
	return slog.New(slog.NewJSONHandler(redactor{w}, &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) > 0 {
				return a
			}
			switch a.Key {
			case slog.LevelKey:
				a.Key = "severity"
				if l, ok := a.Value.Any().(slog.Level); ok && l == slog.LevelWarn {
					a.Value = slog.StringValue("WARNING")
				}
			case slog.MessageKey:
				a.Key = "message"
			}
			return a
		},
	}))
}
