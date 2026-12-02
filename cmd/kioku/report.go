package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/thisizaro/kioku/internal/config"
	"github.com/thisizaro/kioku/internal/domain"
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

// writeReport prints, per learner, the last days in the learner's time zone. It prints counts
// only: no summaries, words or other text the learner said.
func writeReport(ctx context.Context, db store.DB, now time.Time, days int, out io.Writer) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Kioku report: the last %d days, today included, in each learner's time zone.\n", days)
	err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		e, err := store.AsExporter(tx)
		if err != nil {
			return err
		}
		users, err := e.AllUsers(ctx)
		if err != nil {
			return err
		}
		if len(users) == 0 {
			b.WriteString("\nThere are no learners yet.\n")
		}
		for _, u := range users {
			if err := reportUser(ctx, tx, u, now, days, &b); err != nil {
				return fmt.Errorf("user %s: %w", u.ID, err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	b.WriteString("\nTool error rate and latency are only in the server logs, one tool_call line per call with ok and\n" +
		"duration_ms. In Cloud Logging, filter with:\n" +
		"  jsonPayload.message=\"tool_call\"\n" +
		"and for failed calls only:\n" +
		"  jsonPayload.message=\"tool_call\" AND jsonPayload.ok=false\n")
	_, err = io.WriteString(out, b.String())
	return err
}

func reportUser(ctx context.Context, tx store.Tx, u store.User, now time.Time, days int, b *strings.Builder) error {
	loc, err := domain.Location(u.Timezone)
	if err != nil {
		return err
	}
	today := domain.LocalDate(now, loc)
	from := today.AddDays(1 - days)
	since := from.Start(loc)
	rows, err := tx.SessionRows(ctx, u.ID, from, today)
	if err != nil {
		return err
	}
	saved, auto, minutes := 0, 0, 0
	for _, r := range rows {
		if r.Session.Status == store.SessionClosed {
			saved++
		} else {
			auto++
		}
		minutes += r.Session.Minutes
	}
	reviews, err := tx.ReviewTally(ctx, u.ID, since)
	if err != nil {
		return err
	}
	words, err := tx.WordTally(ctx, u.ID, since, 0)
	if err != nil {
		return err
	}
	open, _, err := tx.MistakeTally(ctx, u.ID, since)
	if err != nil {
		return err
	}
	fmt.Fprintf(b, "\n%s (%s, user %s): %s to %s\n", u.DisplayName, u.Timezone, u.ID, from, today)
	fmt.Fprintf(b, "  lessons finished:       %d\n", len(rows))
	fmt.Fprintf(b, "  saved by end_session:   %s\n", share(saved, len(rows)))
	fmt.Fprintf(b, "  auto-closed:            %d\n", auto)
	fmt.Fprintf(b, "  minutes:                %d\n", minutes)
	fmt.Fprintf(b, "  words added:            %d\n", words.AddedSince)
	fmt.Fprintf(b, "  reviews:                %d\n", reviews.Count)
	fmt.Fprintf(b, "  open mistake patterns:  %d\n", open)
	return nil
}

// share is saved out of total as a percentage rounded down, so 89.6 % never reads as the
// 90 % target.
func share(saved, total int) string {
	if total == 0 {
		return "no finished lessons"
	}
	return fmt.Sprintf("%d of %d (%d%%; the target is %d%% or more)", saved, total, saved*100/total, savedTarget)
}
