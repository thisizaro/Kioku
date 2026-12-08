package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
)

// exportFormat names the document; exportVersion grows when a field changes meaning or goes
// away. New fields may appear without a new version.
const (
	exportFormat  = "kioku-export"
	exportVersion = 1
)

// export writes one learner's data as JSON to stdout or a file (ARCHITECTURE 17, backups).
func export(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	flags := flag.NewFlagSet("export", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	userFlag := flags.String("user", "", "user id")
	file := flags.String("out", "", "file to write instead of stdout")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		return errUsage
	}
	id, err := uuid.Parse(*userFlag)
	if err != nil {
		return errUsage
	}
	db, err := openDB(ctx, getenv)
	if err != nil {
		return err
	}
	defer db.Close()
	if *file == "" {
		return writeExport(ctx, db, id, time.Now(), version, out)
	}
	// The whole document is built before the file is created, so a failed export leaves no
	// partial file. The file holds learner data: only its owner may read it.
	var doc bytes.Buffer
	if err := writeExport(ctx, db, id, time.Now(), version, &doc); err != nil {
		return err
	}
	if err := writeExportFile(*file, doc.Bytes()); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "wrote %s\n", *file)
	return err
}

// writeExportFile writes the export so that only its owner can read it, also when the file
// existed with a looser mode: os.WriteFile would keep that mode. Errors leave out the path,
// because main logs them and the path can name the learner or the backup location.
func writeExportFile(path string, data []byte) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) //nolint:gosec // G304: the path is the operator's --out flag
	if err != nil {
		return pathless(err)
	}
	defer func() {
		if cerr := f.Close(); err == nil && cerr != nil {
			err = pathless(cerr)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		return pathless(err)
	}
	if _, err := f.Write(data); err != nil {
		return pathless(err)
	}
	return nil
}

// pathless wraps a file error without the *fs.PathError's path, keeping the cause.
func pathless(err error) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		err = pe.Err
	}
	return fmt.Errorf("write export file: %w", err)
}

// writeExport reads everything about the user in one transaction and writes it as one JSON
// document. Tokens and their hashes are left out.
func writeExport(ctx context.Context, db store.DB, userID uuid.UUID, now time.Time, kiokuVersion string, out io.Writer) error {
	doc := exportDoc{Format: exportFormat, FormatVersion: exportVersion, ExportedAt: stamp(now), KiokuVersion: kiokuVersion}
	err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		e, err := store.AsExporter(tx)
		if err != nil {
			return err
		}
		u, err := e.ExportUser(ctx, userID)
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("no user with id %s: %w", userID, store.ErrNotFound)
		}
		if err != nil {
			return err
		}
		doc.User = exportUser{ID: u.ID.String(), DisplayName: u.DisplayName, Timezone: u.Timezone, CreatedAt: stamp(u.CreatedAt)}
		p, err := tx.Profile(ctx, userID)
		if err != nil {
			return err
		}
		doc.Profile = profileOut(p)
		return fillExport(ctx, e, userID, &doc)
	})
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}

func fillExport(ctx context.Context, e store.Exporter, userID uuid.UUID, doc *exportDoc) error {
	sessions, err := e.ExportSessions(ctx, userID)
	if err != nil {
		return err
	}
	words, err := e.ExportWords(ctx, userID)
	if err != nil {
		return err
	}
	cards, err := e.ExportCards(ctx, userID)
	if err != nil {
		return err
	}
	logs, err := e.ExportReviewLogs(ctx, userID)
	if err != nil {
		return err
	}
	patterns, err := e.ExportMistakePatterns(ctx, userID)
	if err != nil {
		return err
	}
	events, err := e.ExportMistakeEvents(ctx, userID)
	if err != nil {
		return err
	}
	plans, err := e.ExportPlans(ctx, userID)
	if err != nil {
		return err
	}
	doc.Sessions = mapAll(sessions, sessionOut)
	doc.Words = mapAll(words, wordOut)
	doc.Cards = mapAll(cards, cardOut)
	doc.ReviewLogs = mapAll(logs, reviewOut)
	doc.MistakePatterns = mapAll(patterns, patternOut)
	doc.MistakeEvents = mapAll(events, eventOut)
	doc.CoursePlans = mapAll(plans, planOut)
	return nil
}

// mapAll converts a list and never returns nil, so empty lists are [] in the JSON.
func mapAll[T, U any](in []T, f func(T) U) []U {
	out := make([]U, 0, len(in))
	for _, x := range in {
		out = append(out, f(x))
	}
	return out
}

// stamp is an instant in RFC 3339, UTC; nil for the zero time, which means "not set".
func stamp(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := t.UTC().Format(time.RFC3339Nano)
	return &s
}

// day is a local date as YYYY-MM-DD; nil for the zero date.
func day(d domain.Date) *string {
	if d == (domain.Date{}) {
		return nil
	}
	s := d.String()
	return &s
}

func id(u uuid.UUID) *string {
	if u == uuid.Nil {
		return nil
	}
	s := u.String()
	return &s
}

func strs(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// The document. Field names are the database column names; these are a public format, so
// rename nothing without raising exportVersion.
type exportDoc struct {
	Format          string           `json:"format"`
	FormatVersion   int              `json:"format_version"`
	ExportedAt      *string          `json:"exported_at"`
	KiokuVersion    string           `json:"kioku_version"`
	User            exportUser       `json:"user"`
	Profile         exportProfile    `json:"profile"`
	Sessions        []exportSession  `json:"sessions"`
	Words           []exportWord     `json:"words"`
	Cards           []exportCard     `json:"cards"`
	ReviewLogs      []exportReview   `json:"review_logs"`
	MistakePatterns []exportPattern  `json:"mistake_patterns"`
	MistakeEvents   []exportEvent    `json:"mistake_events"`
	CoursePlans     []exportPlanBody `json:"course_plans"`
}

type exportUser struct {
	ID          string  `json:"id"`
	DisplayName string  `json:"display_name"`
	Timezone    string  `json:"timezone"`
	CreatedAt   *string `json:"created_at"`
}

type exportProfile struct {
	NativeLanguage      string   `json:"native_language"`
	Level               string   `json:"level"`
	Goal                string   `json:"goal"`
	GoalDeadline        *string  `json:"goal_deadline"`
	Romaji              bool     `json:"romaji"`
	TeachingNotes       string   `json:"teaching_notes"`
	Interests           []string `json:"interests"`
	TranscriptionQuirks []string `json:"transcription_quirks"`
	ReviewCapText       int      `json:"review_cap_text"`
	ReviewCapVoice      int      `json:"review_cap_voice"`
	OnboardedAt         *string  `json:"onboarded_at"`
}

func profileOut(p store.Profile) exportProfile {
	return exportProfile{NativeLanguage: p.NativeLanguage, Level: p.Level, Goal: p.Goal, GoalDeadline: day(p.GoalDeadline),
		Romaji: p.Romaji, TeachingNotes: p.TeachingNotes, Interests: strs(p.Interests), TranscriptionQuirks: strs(p.Quirks),
		ReviewCapText: p.ReviewCapText, ReviewCapVoice: p.ReviewCapVoice, OnboardedAt: stamp(p.OnboardedAt)}
}

type exportSession struct {
	ID                  string   `json:"id"`
	Status              string   `json:"status"`
	Mode                string   `json:"mode"`
	StartedAt           *string  `json:"started_at"`
	LastActivityAt      *string  `json:"last_activity_at"`
	EndedAt             *string  `json:"ended_at"`
	LocalDate           *string  `json:"local_date"`
	Minutes             *int     `json:"minutes"`
	Summary             string   `json:"summary"`
	NextPlan            string   `json:"next_plan"`
	GoodSentences       []string `json:"good_sentences"`
	LongestJPStretchMin *float64 `json:"longest_jp_stretch_min"`
	EnglishSwitches     *int     `json:"english_switches"`
}

func sessionOut(r store.SessionRow) exportSession {
	s, n := r.Session, r.Notes
	out := exportSession{ID: s.ID.String(), Status: s.Status, Mode: s.Mode, StartedAt: stamp(s.StartedAt),
		LastActivityAt: stamp(s.LastActivityAt), EndedAt: stamp(s.EndedAt), LocalDate: day(s.LocalDate),
		Summary: n.Summary, NextPlan: n.NextPlan, GoodSentences: strs(n.GoodSentences)}
	if s.Status != store.SessionOpen {
		out.Minutes = &s.Minutes
	}
	if n.LongestJPStretchMin > 0 {
		out.LongestJPStretchMin = &n.LongestJPStretchMin
	}
	if n.EnglishSwitches >= 0 {
		out.EnglishSwitches = &n.EnglishSwitches
	}
	return out
}

type exportWord struct {
	ID             string   `json:"id"`
	Surface        string   `json:"surface"`
	SurfaceNorm    string   `json:"surface_norm"`
	Reading        string   `json:"reading"`
	ReadingNorm    string   `json:"reading_norm"`
	Meaning        string   `json:"meaning"`
	PartOfSpeech   string   `json:"part_of_speech"`
	ExampleJA      string   `json:"example_ja"`
	ExampleEN      string   `json:"example_en"`
	Tags           []string `json:"tags"`
	Source         string   `json:"source"`
	Encounters     int      `json:"encounters"`
	FirstSessionID *string  `json:"first_session_id"`
	PlanUnitID     *string  `json:"plan_unit_id"`
	CreatedAt      *string  `json:"created_at"`
	UpdatedAt      *string  `json:"updated_at"`
}

func wordOut(w store.Word) exportWord {
	return exportWord{ID: w.ID.String(), Surface: w.Surface, SurfaceNorm: w.SurfaceNorm, Reading: w.Reading, ReadingNorm: w.ReadingNorm,
		Meaning: w.Meaning, PartOfSpeech: w.PartOfSpeech, ExampleJA: w.ExampleJA, ExampleEN: w.ExampleEN, Tags: strs(w.Tags),
		Source: w.Source, Encounters: w.Encounters, FirstSessionID: id(w.FirstSessionID), PlanUnitID: id(w.PlanUnitID),
		CreatedAt: stamp(w.CreatedAt), UpdatedAt: stamp(w.UpdatedAt)}
}

type exportCard struct {
	ID             string  `json:"id"`
	WordID         string  `json:"word_id"`
	Due            *string `json:"due"`
	Stability      float64 `json:"stability"`
	Difficulty     float64 `json:"difficulty"`
	ScheduledDays  uint64  `json:"scheduled_days"`
	Reps           uint64  `json:"reps"`
	Lapses         uint64  `json:"lapses"`
	State          int8    `json:"state"`
	LastReview     *string `json:"last_review"`
	RemainingSteps int     `json:"remaining_steps"`
	Suspended      bool    `json:"suspended"`
}

func cardOut(c store.ExportCard) exportCard {
	return exportCard{ID: c.Card.ID.String(), WordID: c.Card.WordID.String(), Due: stamp(c.Card.Due), Stability: c.Card.Stability,
		Difficulty: c.Card.Difficulty, ScheduledDays: c.Card.ScheduledDays, Reps: c.Card.Reps, Lapses: c.Card.Lapses,
		State: c.Card.State, LastReview: stamp(c.Card.LastReview), RemainingSteps: c.Card.RemainingSteps, Suspended: c.Suspended}
}

type exportReview struct {
	ID             string  `json:"id"`
	CardID         string  `json:"card_id"`
	SessionID      *string `json:"session_id"`
	Result         string  `json:"result"`
	Mode           string  `json:"mode"`
	Rating         int     `json:"rating"`
	Note           string  `json:"note"`
	Answer         string  `json:"answer"`
	ReviewedAt     *string `json:"reviewed_at"`
	State          int8    `json:"state"`
	Due            *string `json:"due"`
	Stability      float64 `json:"stability"`
	Difficulty     float64 `json:"difficulty"`
	ScheduledDays  uint64  `json:"scheduled_days"`
	RemainingSteps int     `json:"remaining_steps"`
}

func reviewOut(l store.ReviewLog) exportReview {
	return exportReview{ID: l.ID.String(), CardID: l.CardID.String(), SessionID: id(l.SessionID), Result: l.Result, Mode: l.Mode,
		Rating: l.Rating, Note: l.Note, Answer: l.Answer, ReviewedAt: stamp(l.ReviewedAt), State: l.State, Due: stamp(l.Due), Stability: l.Stability,
		Difficulty: l.Difficulty, ScheduledDays: l.ScheduledDays, RemainingSteps: l.RemainingSteps}
}

type exportPattern struct {
	ID            string  `json:"id"`
	PatternKey    string  `json:"pattern_key"`
	Category      string  `json:"category"`
	Description   string  `json:"description"`
	ExampleWrong  string  `json:"example_wrong"`
	ExampleRight  string  `json:"example_right"`
	ErrorCount    int     `json:"error_count"`
	CorrectStreak int     `json:"correct_streak"`
	Relapses      int     `json:"relapses"`
	Status        string  `json:"status"`
	FirstSeenAt   *string `json:"first_seen_at"`
	LastSeenAt    *string `json:"last_seen_at"`
}

func patternOut(p store.MistakePattern) exportPattern {
	return exportPattern{ID: p.ID.String(), PatternKey: p.Key, Category: p.Category, Description: p.Description,
		ExampleWrong: p.ExampleWrong, ExampleRight: p.ExampleRight, ErrorCount: p.Errors, CorrectStreak: p.Streak,
		Relapses: p.Relapses, Status: p.Status, FirstSeenAt: stamp(p.FirstSeenAt), LastSeenAt: stamp(p.LastSeenAt)}
}

type exportEvent struct {
	ID        string  `json:"id"`
	PatternID string  `json:"pattern_id"`
	SessionID *string `json:"session_id"`
	Kind      string  `json:"kind"`
	Wrong     string  `json:"wrong"`
	Right     string  `json:"right"`
	CreatedAt *string `json:"created_at"`
}

func eventOut(e store.MistakeEvent) exportEvent {
	return exportEvent{ID: e.ID.String(), PatternID: e.PatternID.String(), SessionID: id(e.SessionID), Kind: e.Kind,
		Wrong: e.Wrong, Right: e.Right, CreatedAt: stamp(e.CreatedAt)}
}

type exportPlanBody struct {
	ID        string       `json:"id"`
	Title     string       `json:"title"`
	Goal      string       `json:"goal"`
	StartDate *string      `json:"start_date"`
	Status    string       `json:"status"`
	CreatedAt *string      `json:"created_at"`
	Units     []exportUnit `json:"units"`
}

type exportUnit struct {
	ID            string   `json:"id"`
	Week          int      `json:"week"`
	Situation     string   `json:"situation"`
	GrammarPoints []string `json:"grammar_points"`
	TargetWords   int      `json:"target_words"`
	CanDo         string   `json:"can_do"`
	Checkpoint    string   `json:"checkpoint"`
	Status        string   `json:"status"`
	CompletedAt   *string  `json:"completed_at"`
}

func planOut(p store.ExportPlan) exportPlanBody {
	return exportPlanBody{ID: p.Plan.ID.String(), Title: p.Plan.Title, Goal: p.Plan.Goal, StartDate: day(p.Plan.StartDate),
		Status: p.Plan.Status, CreatedAt: stamp(p.Plan.CreatedAt), Units: mapAll(p.Units, func(u store.Unit) exportUnit {
			return exportUnit{ID: u.ID.String(), Week: u.Week, Situation: u.Situation, GrammarPoints: strs(u.GrammarPoints),
				TargetWords: u.TargetWords, CanDo: u.CanDo, Checkpoint: u.Checkpoint, Status: u.Status, CompletedAt: stamp(u.CompletedAt)}
		})}
}
