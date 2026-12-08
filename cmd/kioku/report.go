package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/thisizaro/kioku/internal/app"
	"github.com/thisizaro/kioku/internal/config"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/postgres"
)

// savedTarget is success metric 2 in the PRD: lessons saved with end_session.
const savedTarget = 90

// openDB opens the database for a maintenance command that needs no token pepper.
func openDB(ctx context.Context, getenv func(string) string) (*postgres.DB, error) {
	cfg, err := config.Load(getenv)
	if err != nil {
		return nil, fmt.Errorf("configuration: %w", err)
	}
	if cfg.DatabaseURL == "" {
		return nil, errors.New("DATABASE_URL must be set")
	}
	return postgres.Open(ctx, cfg.DatabaseURL)
}

// report prints the weekly self-check (ARCHITECTURE 17).
func report(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	flags := flag.NewFlagSet("report", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	days := flags.Int("days", 7, "days to cover, today included")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 || *days < 1 || *days > 365 {
		return errUsage
	}
	db, err := openDB(ctx, getenv)
	if err != nil {
		return err
	}
	defer db.Close()
	return writeReport(ctx, db, time.Now(), *days, out)
}

// writeReport prints, per learner, the last days in the learner's time zone. It prints counts,
// and up to 5 recent answers with Claude's grade so the learner can check the grading (DEC-0048);
// no summaries or other lesson text. The counting is app.WeeklyReport.
func writeReport(ctx context.Context, db store.DB, now time.Time, days int, out io.Writer) error {
	reports, err := app.WeeklyReport(ctx, db, now, days)
	if err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Kioku report: the last %d days, today included, in each learner's time zone.\n", days)
	if len(reports) == 0 {
		b.WriteString("\nThere are no learners yet.\n")
	}
	for _, r := range reports {
		fmt.Fprintf(&b, "\n%s (%s, user %s): %s to %s\n", r.User.DisplayName, r.User.Timezone, r.User.ID, r.From, r.To)
		fmt.Fprintf(&b, "  lessons finished:       %d\n", r.Finished)
		fmt.Fprintf(&b, "  saved by end_session:   %s\n", share(r.Saved, r.Finished))
		fmt.Fprintf(&b, "  auto-closed:            %d\n", r.AutoClosed)
		fmt.Fprintf(&b, "  minutes:                %d\n", r.Minutes)
		fmt.Fprintf(&b, "  words added:            %d\n", r.WordsAdded)
		fmt.Fprintf(&b, "  reviews:                %d\n", r.Reviews)
		fmt.Fprintf(&b, "  answers given:          %d of %d reviews\n", r.Answered, r.Reviews)
		fmt.Fprintf(&b, "  open mistake patterns:  %d\n", r.OpenMistakes)
		if len(r.Answers) > 0 {
			b.WriteString("  answers to check, spread across lessons:\n")
			for _, a := range r.Answers {
				fmt.Fprintf(&b, "    %s: %s (%s)\n", a.Word, a.Answer, a.Result)
			}
		}
	}
	b.WriteString("\nTool error rate and latency are only in the server logs, one tool_call line per call with ok and\n" +
		"duration_ms. In Cloud Logging, filter with:\n" +
		"  jsonPayload.message=\"tool_call\"\n" +
		"and for failed calls only:\n" +
		"  jsonPayload.message=\"tool_call\" AND jsonPayload.ok=false\n")
	_, err = io.WriteString(out, b.String())
	return err
}

// share is saved out of total as a percentage rounded down, so 89.6 % never reads as the
// 90 % target.
func share(saved, total int) string {
	if total == 0 {
		return "no finished lessons"
	}
	return fmt.Sprintf("%d of %d (%d%%; the target is %d%% or more)", saved, total, saved*100/total, savedTarget)
}
