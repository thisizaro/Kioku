// Package store defines how Kioku reads and writes its data. Business logic depends on these
// interfaces; only store/postgres knows the database driver.
package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
)

var (
	// ErrNotFound means the row does not exist or belongs to another user.
	ErrNotFound = errors.New("not found")
	// ErrDuplicate means a unique key is already taken.
	ErrDuplicate = errors.New("duplicate")
	// ErrInvalidText means a string holds a NUL character, which Postgres text cannot store.
	ErrInvalidText = errors.New("text contains a NUL character")
)

// User is a learner.
type User struct {
	ID          uuid.UUID
	DisplayName string
	Timezone    string // IANA name
	CreatedAt   time.Time
}

// Token is an access token. Only its HMAC hash is stored.
type Token struct {
	ID         uuid.UUID
	UserID     uuid.UUID
	Label      string // "claude-connector" or "dashboard"
	Hash       string // hex HMAC-SHA256 of the token
	CreatedAt  time.Time
	LastUsedAt time.Time // zero if never used
	RevokedAt  time.Time // zero if valid
}

// Session statuses.
const (
	SessionOpen       = "open"
	SessionClosed     = "closed"
	SessionAutoClosed = "auto_closed"
)

// Thresholds for a practice day (ARCHITECTURE 9.6): any one of them is enough.
const (
	PracticeMinutes = 5
	PracticeReviews = 3
	PracticeWords   = 1
)

// Session is one lesson. LocalDate is the learner's day when it started.
type Session struct {
	ID             uuid.UUID
	UserID         uuid.UUID
	Status         string
	Mode           string // text, voice or mixed
	StartedAt      time.Time
	LastActivityAt time.Time
	EndedAt        time.Time // zero while open
	LocalDate      domain.Date
	Minutes        int       // 0 while open
	PlanUnitID     uuid.UUID // the course unit current when the lesson started; written, not read back
}

// Plan is a multi-week course plan.
type Plan struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	Title     string
	Goal      string
	StartDate domain.Date
	Status    string // active or archived
	CreatedAt time.Time
}

// Unit is one week of a plan.
type Unit struct {
	ID            uuid.UUID
	PlanID        uuid.UUID
	Week          int
	Situation     string
	GrammarPoints []string
	TargetWords   int
	CanDo         string
	Checkpoint    string
	Status        string // upcoming, current or done
	CompletedAt   time.Time
}

// SessionRow is a finished lesson with its notes.
type SessionRow struct {
	Session Session
	Notes   SessionNotes
}

// ReviewTally counts graded reviews.
// Answered counts those that kept the learner's answer.
type ReviewTally struct{ Count, Recalled, Hinted, Answered int }

// SessionActivity counts what one lesson saved: words first met in it, reviews graded in it
// and mistakes (errors, not correct uses) logged in it.
type SessionActivity struct{ Words, Reviews, Mistakes int }

// WordTally counts words.
type WordTally struct{ Total, AddedSince, Mature, Learning int }

// SessionNotes is what end_session records about a lesson.
type SessionNotes struct {
	Summary             string
	NextPlan            string
	GoodSentences       []string
	LongestJPStretchMin float64 // 0 if not given
	EnglishSwitches     int     // -1 if not given
}

// Profile is how to teach a learner.
type Profile struct {
	UserID         uuid.UUID
	NativeLanguage string
	Level          string
	Goal           string
	GoalDeadline   domain.Date // zero if none
	Romaji         bool
	TeachingNotes  string
	Interests      []string
	Quirks         []string // transcription quirks
	ReviewCapText  int
	ReviewCapVoice int
	OnboardedAt    time.Time // zero until onboarding is done
}

// Stats are a learner's totals.
type Stats struct {
	Words        int
	MatureWords  int // in review with stability of at least the given threshold
	Sessions     int // closed or auto-closed
	MinutesSince int // minutes of every finished session started since the given instant
}

// MistakePattern is a recurring error, keyed by (UserID, Key).
type MistakePattern struct {
	ID           uuid.UUID
	UserID       uuid.UUID
	Key          string // kebab-case, e.g. particle-ni-vs-de
	Category     string
	Description  string
	ExampleWrong string
	ExampleRight string
	Errors       int
	Streak       int
	Relapses     int
	Status       string
	FirstSeenAt  time.Time
	LastSeenAt   time.Time

	// LastCorrectAt and LastCorrectSessionID mark the latest correct use that counted toward
	// fixing the pattern (zero when none has since the last error). They let the "three
	// different days, once per lesson" rule be applied without scanning events.
	LastCorrectAt        time.Time
	LastCorrectSessionID uuid.UUID
}

// MistakeEvent is one observation of a pattern.
type MistakeEvent struct {
	ID        uuid.UUID
	PatternID uuid.UUID
	SessionID uuid.UUID
	Kind      string // error or correct_use
	Wrong     string
	Right     string
	CreatedAt time.Time
}

// Word is a learned word, keyed by (UserID, SurfaceNorm).
type Word struct {
	ID             uuid.UUID
	UserID         uuid.UUID
	Surface        string
	SurfaceNorm    string
	Reading        string
	ReadingNorm    string
	Meaning        string
	PartOfSpeech   string
	ExampleJA      string
	ExampleEN      string
	Tags           []string
	Source         string
	Encounters     int
	FirstSessionID uuid.UUID
	PlanUnitID     uuid.UUID // written, not read back
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Card is a word's review schedule, in go-fsrs terms. State: 0 new, 1 learning, 2 review,
// 3 relearning.
type Card struct {
	ID             uuid.UUID
	UserID         uuid.UUID
	WordID         uuid.UUID
	Due            time.Time
	Stability      float64
	Difficulty     float64
	ScheduledDays  uint64
	Reps           uint64
	Lapses         uint64
	State          int8
	LastReview     time.Time
	RemainingSteps int
}

// ReviewLog is one graded review with the card's state after it.
type ReviewLog struct {
	ID             uuid.UUID
	UserID         uuid.UUID
	CardID         uuid.UUID
	SessionID      uuid.UUID
	Result         string
	Mode           string
	Rating         int
	Note           string
	Answer         string // the learner's words as Claude heard or read them, the evidence for the grade; may be empty
	ReviewedAt     time.Time
	State          int8
	Due            time.Time
	Stability      float64
	Difficulty     float64
	ScheduledDays  uint64
	RemainingSteps int
}

// AnsweredReview is a graded review that kept the learner's answer, with the word it was about.
type AnsweredReview struct {
	Word, Answer, Result string
	ReviewedAt           time.Time
	SessionID            uuid.UUID // the lesson it was graded in
}

// HasNUL reports whether any of the strings holds a NUL character.
func HasNUL(s ...string) bool {
	for _, x := range s {
		if strings.ContainsRune(x, 0) {
			return true
		}
	}
	return false
}

// WordCard is a word with its card.
type WordCard struct {
	Word Word
	Card Card
}

// WordQuery finds words by any of its fields; empty fields are not used.
type WordQuery struct {
	Surface  string   // exact normalised surface
	Readings []string // exact normalised readings
	Meaning  string   // substring of the meaning, case-insensitive
}

// WordFilter narrows the dashboard's word list. Kind is "", due, learning, mature or lapsed.
type WordFilter struct {
	Kind            string
	DueBefore       time.Time // for due
	MatureStability float64   // for mature
}

// DB opens transactions.
type DB interface {
	// InTx runs f in one transaction, which is rolled back if f fails or panics.
	InTx(ctx context.Context, f func(ctx context.Context, tx Tx) error) error
	// Ping reports whether the database answers.
	Ping(ctx context.Context) error
}

// Tx is a running transaction.
type Tx interface {
	// Savepoint runs f so that its failure undoes only its own work.
	Savepoint(ctx context.Context, f func(tx Tx) error) error
	CreateUser(ctx context.Context, u User) error
	// LockUser reads the user and makes other writers of the same user wait. Every write
	// transaction calls it first, which gives all of them one lock order.
	LockUser(ctx context.Context, id uuid.UUID) (User, error)
	// CreateProfile adds the learner profile with its defaults.
	CreateProfile(ctx context.Context, userID uuid.UUID) error
	CreateToken(ctx context.Context, t Token) error
	// TokenByHash finds a token by its hash, including revoked ones.
	TokenByHash(ctx context.Context, hash string) (Token, error)
	// TouchToken sets last_used_at to at if it is unset or at least every before at.
	TouchToken(ctx context.Context, id uuid.UUID, at time.Time, every time.Duration) error
	// RevokeTokens revokes the user's valid tokens with the label and returns how many.
	RevokeTokens(ctx context.Context, userID uuid.UUID, label string, at time.Time) (int, error)

	CreateSession(ctx context.Context, s Session) error
	// Session returns the user's session with the id; another user's session is ErrNotFound.
	Session(ctx context.Context, userID, id uuid.UUID) (Session, error)
	// LatestSession returns the user's most recent session with the status, by last activity.
	LatestSession(ctx context.Context, userID uuid.UUID, status string) (Session, error)
	// LatestClosedSession returns the user's closed session that ended last.
	LatestClosedSession(ctx context.Context, userID uuid.UUID) (Session, error)
	// TouchSession records activity in an open session.
	TouchSession(ctx context.Context, id uuid.UUID, at time.Time) error
	// SetSessionMode changes the mode of a session.
	SetSessionMode(ctx context.Context, id uuid.UUID, mode string) error
	// EndSession sets status, end time and minutes.
	EndSession(ctx context.Context, id uuid.UUID, status string, endedAt time.Time, minutes int) error
	// OpenSessionsIdleSince lists the user's open sessions with no activity since before.
	OpenSessionsIdleSince(ctx context.Context, userID uuid.UUID, before time.Time) ([]Session, error)
	// PracticeDays lists the user's distinct local dates with a session that counts toward a
	// streak (ARCHITECTURE 9.6), oldest first.
	PracticeDays(ctx context.Context, userID uuid.UUID) ([]domain.Date, error)

	// UpsertWord inserts w, or updates the word with the same normalised surface: missing
	// details are filled, and encounters grow by one if the word was last saved before
	// lessonStart in another session. It returns the stored word and whether it was new.
	UpsertWord(ctx context.Context, w Word, lessonStart time.Time) (Word, bool, error)
	CreateCard(ctx context.Context, c Card) error
	// WordCard finds the user's word by normalised surface and locks its card.
	WordCard(ctx context.Context, userID uuid.UUID, surfaceNorm string) (WordCard, error)
	UpdateCard(ctx context.Context, c Card) error
	// CreateReviewLog fails with ErrDuplicate if the card was already graded in the session.
	CreateReviewLog(ctx context.Context, l ReviewLog) error
	// LastResults returns each card's latest review result, in one query. Cards never
	// reviewed are left out.
	LastResults(ctx context.Context, cardIDs []uuid.UUID) (map[uuid.UUID]string, error)
	// SearchWords returns at most limit matches, exact surface or reading matches first, then
	// by surface in byte order, and how many words the user has in total.
	SearchWords(ctx context.Context, userID uuid.UUID, q WordQuery, limit int) ([]WordCard, int, error)

	Profile(ctx context.Context, userID uuid.UUID) (Profile, error)
	// SaveProfile writes every profile field and updated_at.
	SaveProfile(ctx context.Context, p Profile, at time.Time) error
	// UpdateUser writes the user's display name and time zone.
	UpdateUser(ctx context.Context, u User) error
	// SetSessionNotes stores the notes it is given and keeps the rest: an empty string or
	// list, a 0 stretch and -1 switches mean "not given".
	SetSessionNotes(ctx context.Context, id uuid.UUID, n SessionNotes) error
	// LastFinishedSession is the user's closed or auto-closed session that ended last,
	// leaving out except.
	LastFinishedSession(ctx context.Context, userID, except uuid.UUID) (Session, SessionNotes, error)
	// DueCards returns up to limit cards due before the instant, earliest first, and how many
	// are due in all.
	DueCards(ctx context.Context, userID uuid.UUID, before time.Time, limit int) ([]WordCard, int, error)
	Stats(ctx context.Context, userID uuid.UUID, matureStability float64, since time.Time) (Stats, error)

	// MistakePattern finds the user's pattern by key.
	MistakePattern(ctx context.Context, userID uuid.UUID, key string) (MistakePattern, error)
	// SaveMistakePattern inserts the pattern or updates the one with its id.
	SaveMistakePattern(ctx context.Context, p MistakePattern) error
	CreateMistakeEvent(ctx context.Context, e MistakeEvent) error
	// SessionErrorWrongs returns the wrong sentences of the error events one lesson recorded for a
	// pattern, so a repeated error can be told from a new one.
	SessionErrorWrongs(ctx context.Context, sessionID, patternID uuid.UUID) ([]string, error)
	// FocusMistakes returns up to limit active or improving patterns: active first, then the
	// most recently seen, then the most errors (ARCHITECTURE 9.5).
	FocusMistakes(ctx context.Context, userID uuid.UUID, limit int) ([]MistakePattern, error)
	// PatternKeys returns up to limit pattern keys: open ones first, then fixed ones (so a
	// relapse reuses the key), each most recently seen first.
	PatternKeys(ctx context.Context, userID uuid.UUID, limit int) ([]string, error)

	// ListWords returns up to limit of the user's words matching f, and how many match: due
	// words by due time, the others newest first.
	ListWords(ctx context.Context, userID uuid.UUID, f WordFilter, limit int) ([]WordCard, int, error)
	// ListMistakes returns up to limit patterns: active, improving, then fixed, each most
	// recently seen first.
	ListMistakes(ctx context.Context, userID uuid.UUID, limit int) ([]MistakePattern, error)

	// ActivePlan returns the user's active plan and its units, by week.
	ActivePlan(ctx context.Context, userID uuid.UUID) (Plan, []Unit, error)
	// CreatePlan inserts a plan with its units; ErrDuplicate if the user already has an active one.
	CreatePlan(ctx context.Context, p Plan, units []Unit) error
	ArchivePlan(ctx context.Context, userID, planID uuid.UUID) error
	SetUnitStatus(ctx context.Context, unitID uuid.UUID, status string, completedAt time.Time) error
	// UnitWords counts the words introduced while the unit was current.
	UnitWords(ctx context.Context, unitID uuid.UUID) (int, error)
	// SessionRows returns the user's finished sessions with local dates from..to, oldest first.
	SessionRows(ctx context.Context, userID uuid.UUID, from, to domain.Date) ([]SessionRow, error)
	ReviewTally(ctx context.Context, userID uuid.UUID, since time.Time) (ReviewTally, error)
	// AnsweredReviews returns up to limit reviews since the given time that kept an answer, newest first.
	AnsweredReviews(ctx context.Context, userID uuid.UUID, since time.Time, limit int) ([]AnsweredReview, error)
	// SessionActivity counts what the session saved; a session with nothing is all zeros.
	SessionActivity(ctx context.Context, sessionID uuid.UUID) (SessionActivity, error)
	WordTally(ctx context.Context, userID uuid.UUID, since time.Time, matureStability float64) (WordTally, error)
	// MistakeTally counts active or improving patterns, and patterns fixed and last seen since.
	MistakeTally(ctx context.Context, userID uuid.UUID, since time.Time) (open, fixedSince int, err error)
}
