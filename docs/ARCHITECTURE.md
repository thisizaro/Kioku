# Kioku (記憶): Architecture and Build Plan

> **Claude teaches. Kioku remembers.**
>
> A personal memory and scheduling layer for learning Japanese by talking with Claude.
> Kioku is a remote MCP server that you add to Claude as a custom connector. Claude stays the teacher and conversation partner, on web, desktop, mobile and in voice mode. Kioku stores what you have learned, decides what to review and when, tracks your mistakes and course plan, and shows your progress on a small dashboard.

| | |
|---|---|
| **Status** | Approved for build. v0 = single user (the maintainer). |
| **Audience** | The maintainer, and coding agents implementing it (see AGENTS.md). |
| **Doc version** | 1.1, 2 December 2026 (Go edition) |
| **Name** | `kioku` (記憶, "memory"). Connector display name: **Kioku**. |

---

## Table of contents

1. [Background and problem](#1-background-and-problem)
2. [Goals, non-goals and success metrics](#2-goals-non-goals-and-success-metrics)
3. [Core principles](#3-core-principles)
4. [Users and core use cases](#4-users-and-core-use-cases)
5. [High-level design (HLD)](#5-high-level-design-hld)
6. [Tech stack and key decisions](#6-tech-stack-and-key-decisions)
7. [Low-level design: data model](#7-low-level-design-data-model)
8. [Low-level design: MCP tools](#8-low-level-design-mcp-tools)
9. [Low-level design: algorithms and rules](#9-low-level-design-algorithms-and-rules)
10. [Server instructions (the teaching protocol)](#10-server-instructions-the-teaching-protocol)
11. [Authentication and security](#11-authentication-and-security)
12. [Web dashboard](#12-web-dashboard)
13. [Repository layout and conventions](#13-repository-layout-and-conventions)
14. [Configuration](#14-configuration)
15. [Deployment (Google Cloud Run + Neon Postgres)](#15-deployment-google-cloud-run--neon-postgres)
16. [Testing strategy](#16-testing-strategy)
17. [Observability and operations](#17-observability-and-operations)
18. [Milestones and roadmap](#18-milestones-and-roadmap)
19. [Task breakdown](#19-task-breakdown)
20. [Risks and open questions](#20-risks-and-open-questions)
21. [Decision summary](#21-decision-summary)
22. [Appendix](#22-appendix)

---

## 1. Background and problem

### 1.1 What works today

Practising Japanese with Claude is genuinely good. Real conversation, gentle inline corrections and new words in context all improve speaking ability, especially in voice mode on a phone.

### 1.2 What is missing

| Gap | Effect |
|---|---|
| **No durable, exact memory across chats and devices** | A fresh chat (especially a voice chat on the phone) starts from zero. Claude cannot know which words were taught last week. |
| **No spaced repetition** | Words are not brought back at the right time, so they are forgotten. |
| **No course plan** | Nothing turns "basic conversation in 3 months" into weekly goals with checkpoints. |
| **No learner model** | Claude does not remember *how* to teach this person: their pace, interests, recurring mistakes or speech-recognition quirks. |
| **No progress view** | No streaks, no stats, nothing to look at between lessons. |

### 1.3 What was tried

- **An artifact notebook with a database.** Data persists across devices, but a fresh chat cannot read it at the start of a lesson. That gap is the one Kioku closes.
- **The `13rianK/japanese-tutor` Claude Code skill.** A solid single-user design, but it keeps all state in one markdown file that Claude rewrites (`~/.claude/japanese-tutor/history.md`). It only works in Claude Code on one machine. Its repetition is three star levels on a 1 / 3 / 7 *session* cadence, with Claude doing the bookkeeping by editing a table, and the file grows without bound.
- **Anki.** Excellent for card drilling, but separate from conversation. Kioku replaces it for conversational vocabulary. Anki may still be used later for kanji drilling (see M5 export).

### 1.4 Key insight

Split the work by what each side is good at:

- **Claude (the teacher):** conversation, explanation, correction, choosing examples, judging whether an answer was right, writing a course plan.
- **Kioku (the memory):** exact recall, dates and time zones, spaced-repetition math, streaks, counting, history and trends.

Claude must never compute *when* something is due. It asks Kioku what is due, teaches, and reports outcomes.

---

## 2. Goals, non-goals and success metrics

### 2.1 Goals

1. **G1: Continuity.** Any new Claude chat, on any device and in text or voice, starts with full context of the learner in one tool call.
2. **G2: Spaced repetition.** Vocabulary from conversations is scheduled with FSRS and reviewed mainly through *production* ("How do you say…?").
3. **G3: Learner model.** Teaching notes, interests, transcription quirks and recurring mistake patterns persist and shape every lesson.
4. **G4: Course plan.** A goal like "basic conversation in 3 months" becomes weekly units with can-do statements and checkpoint conversations, and Kioku tracks progress through them.
5. **G5: Progress visibility.** A simple dashboard shows streak, due counts, words, mistakes, plan and speaking metrics.
6. **G6: Zero AI cost.** No LLM API calls from the server. All AI work happens inside the user's own Claude subscription.
7. **G7: Learn MCP properly.** Tools, server instructions, Streamable HTTP, auth and later MCP Apps, built to spec.

### 2.2 Non-goals (for now)

- Kioku is not a standalone tutor app. It has no chat UI and no LLM calls.
- No audio storage, speech recognition or text-to-speech. Voice is Claude's job.
- No public launch, billing or app-store distribution.
- No kanji stroke-order or handwriting features.
- No native mobile app. The dashboard is a responsive web page.

### 2.3 Success metrics (measured after 4 weeks of personal use)

| Metric | Target |
|---|---|
| Lessons where Claude called `start_session` first | ≥ 90 % |
| Lessons where progress was saved (`end_session` succeeded) | ≥ 90 % |
| Review pass rate (recalled or recalled with hint) | 80 to 90 % (FSRS target retention 0.9) |
| Longest Japanese-only stretch per lesson | trending up week over week |
| English switches per lesson | trending down |
| Streak | the maintainer practises ≥ 5 days a week |
| Infrastructure cost | $0 beyond free tiers and existing GCP credits |

The two speaking metrics come straight from the tutor's feedback. They measure the real goal, speaking, better than word counts do.

---

## 3. Core principles

1. **Claude teaches, Kioku remembers.** No pedagogy in the server and no arithmetic in the model.
2. **One call to start, one call to finish.** `start_session` returns everything, and `end_session` accepts everything. Mid-lesson tools exist but are optional. This makes Kioku robust when Claude forgets a call and keeps voice mode fast.
3. **Idempotent and forgiving.** Words are addressed by their text, not IDs. Adding a word twice is safe, and reviewing a word twice in one session counts once.
4. **Small, dense responses.** Tool results are compact so they don't crowd the conversation context.
5. **Time zone correct.** Every "today", streak and "due today" is computed in the learner's time zone (Asia/Kolkata for the maintainer), never in UTC.
6. **Boring, portable infrastructure.** Standard Postgres, a Docker container and environment variables, so a move from Cloud Run to Render or Fly.io is a config change.
7. **Build the thinnest thing, then use it.** Each milestone ends with real use before the next one starts.

---

## 4. Users and core use cases

### 4.1 Personas

- **The learner (primary, v0):** the maintainer. Indian time zone (IST, UTC+05:30), beginner to early intermediate, wants basic conversation in about 3 months, practises mostly by voice on the phone and sometimes by text on a laptop. Interests (from tutor notes) include anime (Asta from Black Clover, Naruto, Attack on Titan, Dr. Stone), coding and an internship in Bhubaneswar.
- **Friends (later, M4):** a few people the maintainer shares Kioku with. Each has their own data and their own Claude account.

### 4.2 Use cases

| ID | Use case | Milestone |
|---|---|---|
| UC1 | Start a lesson in any new chat and get a personalised warm-up | M1 |
| UC2 | Review due words, mostly through production, partly woven into conversation | M1 |
| UC3 | Learn new words in context and have them saved and scheduled | M1 |
| UC4 | Finish a lesson and have everything saved in one call (text or voice) | M1 |
| UC5 | Ask "have I learned 探す already?" | M1 |
| UC6 | First-run onboarding: name, level, goal, deadline, interests, romaji preference, time zone | M2 |
| UC7 | Claude adapts to teaching notes and transcription quirks | M2 |
| UC8 | Recurring mistakes are tracked until they are fixed | M2 |
| UC9 | Create a 12-week course plan and follow it week by week | M3 |
| UC10 | Check progress on a dashboard (phone browser) | M3 |
| UC11 | Ask Claude "how am I doing?" and get real stats | M3 |
| UC12 | Friends sign up with their own account | M4 |
| UC13 | Flashcard review UI inside the Claude chat (MCP App) | M5 |
| UC14 | Export vocabulary to an Anki deck (kanji or extra drilling) | M5 |

---

## 5. High-level design (HLD)

### 5.1 System context

```mermaid
flowchart LR
    learner([Learner])
    subgraph Claude["Claude apps (web, desktop, mobile, voice)"]
        model["Claude model<br/>teacher + conversation"]
    end
    subgraph Kioku["Kioku (Cloud Run)"]
        mcp["MCP endpoint<br/>/mcp/..."]
        web["Dashboard<br/>/app"]
    end
    db[("Postgres<br/>(Neon)")]

    learner -- "speaks / types" --> model
    model -- "MCP tool calls over HTTPS<br/>(from Anthropic's servers)" --> mcp
    mcp --> db
    learner -- "browser" --> web
    web --> db
```

Key facts that shape this:

- Custom connectors (remote MCP servers) work on all Claude plans. The Free plan allows **one** custom connector.
- The connection to the server comes from **Anthropic's cloud**, not from the user's device, so the server must be reachable on the public internet over HTTPS. Anthropic's outbound range is `160.79.104.0/21`.
- Connectors are configured once per Claude account and then work on claude.ai, Claude Desktop and the mobile apps.
- **Voice mode** can use connected tools in the same way text chat can, and on the Free plan you can connect one tool. Custom connectors are not named explicitly in the help article, which is why milestone M0 tests this first.

### 5.2 Container view

```mermaid
flowchart TB
    subgraph CR["Cloud Run service: kioku (Go binary)"]
        direction TB
        router["HTTP router<br/>net/http ServeMux"]
        authmw["Auth middleware<br/>token → user"]
        mcph["MCP handler<br/>go-sdk, stateless"]
        tools["Tool layer<br/>typed inputs, Validate(), format"]
        domain["App services + domain rules<br/>srs · words · sessions · mistakes · plan · streak · time"]
        repo["Store interfaces<br/>pgx implementation"]
        webui["Dashboard<br/>html/template"]
        router --> authmw --> mcph --> tools --> domain --> repo
        router --> webui --> domain
    end
    repo --> pg[("Neon Postgres")]
    sm["Secret Manager"] -. env secrets .-> CR
    logs["Cloud Logging"] <-. JSON logs .- CR
```

**Layering rule:** the tool layer validates input and formats output. App services hold the use-case logic and depend only on store interfaces; pure rules (streaks, mistakes, pace, FSRS mapping) are plain functions. Only the Postgres store imports a database driver. The dashboard calls the same app services, with no separate public API in v0.

### 5.3 A lesson, end to end

```mermaid
sequenceDiagram
    autonumber
    actor L as Learner
    participant C as Claude
    participant K as Kioku MCP
    participant D as Postgres

    L->>C: "Let's practise Japanese"
    C->>K: start_session({mode:"voice"})
    K->>D: close stale sessions, open new session
    K->>D: load profile, due cards, last session, plan unit, top mistakes
    K-->>C: compact context bundle
    C->>L: Warm-up in Japanese using due words (production prompts)
    L->>C: answers
    Note over C: grades each review:<br/>recalled / with hint / failed
    C->>L: Roleplay for the current unit, teaches 3 to 5 new words, corrects inline
    opt mid-lesson (text mode, optional)
        C->>K: record_reviews / add_words / log_mistakes
        K->>D: upsert + FSRS reschedule
    end
    L->>C: "That's it for today"
    C->>K: end_session({summary, new_words, reviews, mistakes, next_plan, metrics})
    K->>D: one transaction: upserts, FSRS, close session, streak
    K-->>C: saved counts, streak, due tomorrow
    C->>L: "Saved! Streak 6 days. 9 words due tomorrow."
```

### 5.4 Responsibilities

| Concern | Claude | Kioku |
|---|---|---|
| Choosing what to say and how to explain it | ✅ | |
| Judging whether an answer was right | ✅ | |
| Deciding which words are due | | ✅ |
| Scheduling the next review (FSRS) | | ✅ |
| Remembering words, mistakes, notes and plan | | ✅ |
| Writing the course plan's content | ✅ | stores and tracks it |
| Dates, streaks, time zones and statistics | | ✅ |
| Speaking metrics (Japanese stretch, English switches) | estimates them | stores them and shows trends |

### 5.5 Request handling model

- **Stateless Streamable HTTP.** Every HTTP request is handled without MCP session state (a temporary session per request). No MCP session state lives in memory, so Cloud Run can scale to zero and run several instances without sticky sessions.
- A **lesson session** (a row in `sessions`) is application state in the database. It is unrelated to MCP transport sessions.
- The official Go SDK's `mcp.NewStreamableHTTPHandler` with `Stateless: true` handles this directly. Stateless mode follows the sessionless direction of the MCP spec, so the server keeps working as Claude moves protocol versions.

---

## 6. Tech stack and key decisions

### 6.1 Stack

The stack follows the conventions already used in the maintainer's Go projects (Momotaro, Flamingo Chat): standard library first, `pgx`, `slog`, plain SQL migrations, a Makefile, golangci-lint v2, repository interfaces with in-memory fakes, and real-database tests behind a build tag.

| Layer | Choice | Version checked (2 Dec 2026) | Why |
|---|---|---|---|
| Language | Go | toolchain 1.27.4; `go.mod` declares `go 1.27.2` | The maintainer's primary language. Every dependency below supports it. |
| MCP SDK | `github.com/modelcontextprotocol/go-sdk` (`mcp`, `auth`) | v1.9.0 | Official Go SDK. Stateless Streamable HTTP, typed tools with inferred JSON schemas, server instructions, and OAuth helpers (`auth.RequireBearerToken`, protected resource metadata, CIMD and DCR types) for M4. |
| HTTP | `net/http` with Go 1.22+ routing patterns | stdlib | No framework needed: a handful of routes, and the MCP SDK exposes an `http.Handler`. |
| Spaced repetition | `github.com/open-spaced-repetition/go-fsrs/v4` | v4.0.0 | Official Go FSRS implementation from open-spaced-repetition. |
| Database | PostgreSQL (Neon free plan) | n/a | Relational data, date arithmetic, portable; scale-to-zero keeps idle cost at $0. |
| DB driver | `github.com/jackc/pgx/v5` (`pgxpool`) | v5.13.0 | Same driver as the maintainer's other projects. |
| Migrations | `github.com/pressly/goose/v3`, SQL files embedded with `embed` | v3.30.2 | Plain SQL up/down migrations, run from a `migrate` subcommand of the same binary. |
| Query layer | Hand-written SQL in a `store` package behind interfaces | n/a | Matches existing projects: business logic never imports a driver. (sqlc is an option to revisit if queries multiply; log a decision if adopted.) |
| Logging | `log/slog` (JSON handler) | stdlib | Structured logs that Cloud Logging parses. |
| Japanese text | `golang.org/x/text/unicode/norm` (NFKC), `github.com/gojp/kana` (romaji to hiragana) | v0.44.0 / v0.1.0 | Normalisation and "taberu finds 食べる" search. Katakana to hiragana is a small local function (rune offset), no dependency. |
| Time zones | `time.LoadLocation` + `import _ "time/tzdata"` | stdlib | The binary carries its own tz database, so a distroless image works. |
| IDs | `github.com/google/uuid` | v1.6.0 | UUIDs for rows and session ids. |
| Tests | `testing` (table-driven), `httptest`, build tag `integration` for real Postgres | stdlib | No assertion library, matching existing projects. |
| Lint | golangci-lint v2 (`standard` + `errorlint`, `gosec` and a few more) | v2.15.0 | Same baseline as Flamingo Chat. |
| Hosting | Google Cloud Run (us-central1), distroless image | n/a | Scale to zero, free tier, existing GCP credits. |
| Secrets | Google Secret Manager | n/a | Injected as env vars at deploy time. |

> **Note for the implementing agent:** check each version with `go list -m -versions <module>` at scaffold time, pin it in `go.mod`, and log notable choices in `docs/decisions.jsonl`. Don't add a dependency that needs a newer Go than the `go` line in `go.mod`.

### 6.2 Verified SDK usage (run while writing this doc)

This pattern was run with Go 1.27.4 against `go-sdk` v1.9.0 and confirmed working. The client received the server instructions, the tool returned structured output with an inferred output schema, a value put in the request context by the auth middleware reached the tool handler, and a wrong token was rejected.

```go
package main

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type userKey struct{}

type SearchIn struct {
	Query string `json:"query" jsonschema:"Japanese (kanji or kana), romaji, or English"`
	Limit int    `json:"limit,omitempty" jsonschema:"max results, 1 to 20, default 8"`
}
type SearchOut struct {
	TotalWords int          `json:"total_words"`
	Results    []WordResult `json:"results"`
}

func newServer(svc *app.Services) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "kioku", Version: version},
		&mcp.ServerOptions{Instructions: instructions}) // the teaching protocol, section 10
	mcp.AddTool(s, &mcp.Tool{
		Name:        "search_words",
		Title:       "Search learned words",
		Description: "...",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in SearchIn) (*mcp.CallToolResult, SearchOut, error) {
		userID := ctx.Value(userKey{}).(uuid.UUID) // set by the auth middleware
		out, err := svc.Words.Search(ctx, userID, in.Query, in.Limit)
		if err != nil {
			return nil, SearchOut{}, err // the SDK turns this into an isError result
		}
		return textResult(format.Search(out)), out, nil // compact text + structured output
	})
	return s
}

func routes(svc *app.Services, tokens auth.Resolver) http.Handler {
	mcpHandler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return newServer(svc) },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true},
	)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz)
	mux.Handle("/mcp/u/{token}", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		userID, err := tokens.Resolve(r.Context(), r.PathValue("token")) // section 11
		if err != nil {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		mcpHandler.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, userID)))
	}))
	return mux
}
```

Building a fresh `*mcp.Server` per request is cheap (it only registers handlers) and keeps the server stateless. If profiling ever shows it matters, build the server once at startup and read the user from the context, which already works.

### 6.3 Why not...

| Alternative | Why not (for now) |
|---|---|
| TypeScript + MCP TS SDK | Works, but Go is the maintainer's language and the Go SDK covers everything Kioku needs. |
| `mark3labs/mcp-go` | Popular community SDK, but the official SDK is maintained alongside the spec and has the OAuth helpers M4 needs. |
| chi / gin / echo | Not needed with Go 1.22+ routing; the maintainer's projects use `net/http`. |
| GORM | Hides SQL; FSRS and streak queries are clearer as SQL. |
| sqlc | Good tool; start hand-written (a dozen queries), revisit if the store grows. |
| Firestore | Due-date queries, aggregates and trends are much easier in SQL; worse portability. |
| Cloud SQL | Always-on instance with a monthly cost even at zero traffic. Neon free covers this scale, and it's the same Postgres, so switching later is easy. |
| SQLite on disk | Cloud Run has no persistent local disk. |
| A Claude skill file only | Skills don't sync to mobile or voice chats and can't store data. |
| Calling an LLM API from the server | Costs money and duplicates what Claude already does. |

---

## 7. Low-level design: data model

### 7.1 Entity relationship diagram

```mermaid
erDiagram
    USERS ||--|| LEARNER_PROFILES : has
    USERS ||--o{ API_TOKENS : owns
    USERS ||--o{ WORDS : learns
    WORDS ||--|| CARDS : "scheduled as"
    CARDS ||--o{ REVIEW_LOGS : "reviewed in"
    USERS ||--o{ SESSIONS : practises
    SESSIONS ||--o{ REVIEW_LOGS : contains
    USERS ||--o{ MISTAKE_PATTERNS : makes
    MISTAKE_PATTERNS ||--o{ MISTAKE_EVENTS : "observed as"
    SESSIONS ||--o{ MISTAKE_EVENTS : contains
    USERS ||--o{ COURSE_PLANS : follows
    COURSE_PLANS ||--o{ PLAN_UNITS : "split into"
    PLAN_UNITS ||--o{ WORDS : "introduced in"

    USERS {
        uuid id PK
        text display_name
        text timezone "IANA, e.g. Asia/Kolkata"
        timestamptz created_at
    }
    LEARNER_PROFILES {
        uuid user_id PK
        text level
        text goal
        date goal_deadline
        bool romaji
        text teaching_notes
        jsonb interests
        jsonb transcription_quirks
        int review_cap_text
        int review_cap_voice
    }
    WORDS {
        uuid id PK
        uuid user_id FK
        text surface
        text surface_norm "unique per user"
        text reading
        text reading_norm "hiragana"
        text meaning
        text example_ja
        text source
        int encounters
    }
    CARDS {
        uuid id PK
        uuid word_id FK
        timestamptz due
        float stability
        float difficulty
        int reps
        int lapses
        smallint state
        timestamptz last_review
    }
    REVIEW_LOGS {
        uuid id PK
        uuid card_id FK
        uuid session_id FK
        smallint rating
        text result
        text mode
        timestamptz reviewed_at
    }
    SESSIONS {
        uuid id PK
        uuid user_id FK
        date local_date
        text status
        int minutes
        text summary
        text next_plan
        numeric longest_jp_stretch_min
        int english_switches
    }
    MISTAKE_PATTERNS {
        uuid id PK
        uuid user_id FK
        text pattern_key "unique per user"
        text category
        int error_count
        int correct_streak
        text status
    }
    MISTAKE_EVENTS {
        uuid id PK
        uuid pattern_id FK
        uuid session_id FK
        text kind
        text wrong
        text right
    }
    COURSE_PLANS {
        uuid id PK
        uuid user_id FK
        text title
        date start_date
        text status
    }
    PLAN_UNITS {
        uuid id PK
        uuid plan_id FK
        int week
        text situation
        text can_do
        text status
    }
    API_TOKENS {
        uuid id PK
        uuid user_id FK
        text token_hash
        timestamptz revoked_at
    }
```

### 7.2 Canonical schema (SQL)

This SQL is the source of truth. Write it as goose migrations in `migrations/` (for example `00001_core.sql` for M1 tables, `00002_learner_model.sql` for M2, `00003_course_plan.sql` for M3), each with `-- +goose Up` and `-- +goose Down` sections. Embed them in the binary with `//go:embed`. All timestamps are `timestamptz` in UTC. All "local" dates are computed with the user's `timezone`.

> Changed by DEC-0040, DEC-0041 and DEC-0043: as built, `00002_indexes.sql` holds the M1 indexes, `00003_learner_model.sql` the M2 tables (with `mistake_events."right"` quoted, because `right` is reserved) and `00004_course_plan.sql` the M3 tables, the `plan_unit_id` columns on `sessions` and `words`, and partial indexes `words_plan_unit` and `sessions_plan_unit` (the second keeps a plan delete from scanning sessions; nothing reads the column, and DEC-0046 leaves it out of the export).
> Changed by DEC-0050: migration `00005` adds `mistake_patterns.last_correct_at` (timestamptz) and `last_correct_session_id` (FK to `sessions`, `ON DELETE SET NULL`); an error clears both.
> Changed by DEC-0052: migration `00006` adds nullable `review_logs.answer` (the learner's answer, up to 200 runes); it is included in the export.

```sql
-- Extensions
CREATE EXTENSION IF NOT EXISTS pgcrypto;          -- gen_random_uuid()

-- Enumerations are TEXT with CHECK constraints (easier to evolve than pg enums):
-- word_source: conversation | plan | manual | import
-- session_status: open | closed | auto_closed
-- session_mode: text | voice | mixed
-- review_result: recalled | recalled_with_hint | failed
-- review_mode: production | woven | recognition_voice
-- mistake_category: particle | conjugation | word_choice | register | word_order | pronunciation | other
-- mistake_kind: error | correct_use
-- mistake_status: active | improving | fixed
-- plan_status: active | archived
-- unit_status: upcoming | current | done

CREATE TABLE users (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  display_name  text NOT NULL,
  timezone      text NOT NULL DEFAULT 'Asia/Kolkata',
  created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE learner_profiles (
  user_id               uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  native_language       text NOT NULL DEFAULT 'English',
  level                 text,                     -- absolute_beginner | beginner | upper_beginner | lower_intermediate | intermediate
  goal                  text,                     -- free text: "basic conversation"
  goal_deadline         date,
  romaji                boolean NOT NULL DEFAULT true,
  teaching_notes        text NOT NULL DEFAULT '', -- how to teach this person (up to 2000 chars)
  interests             jsonb NOT NULL DEFAULT '[]'::jsonb,   -- string array
  transcription_quirks  jsonb NOT NULL DEFAULT '[]'::jsonb,   -- string array, e.g. "'Asta' is often transcribed as ashita"
  review_cap_text       int  NOT NULL DEFAULT 15,
  review_cap_voice      int  NOT NULL DEFAULT 10,
  onboarded_at          timestamptz,
  updated_at            timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE api_tokens (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  label         text NOT NULL,                    -- "claude-connector", "dashboard"
  token_hash    text NOT NULL UNIQUE,             -- hex(HMAC-SHA256(pepper, token))
  created_at    timestamptz NOT NULL DEFAULT now(),
  last_used_at  timestamptz,
  revoked_at    timestamptz
);

CREATE TABLE course_plans (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  title       text NOT NULL,
  goal        text NOT NULL,
  start_date  date NOT NULL,                      -- local date
  status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active','archived')),
  created_at  timestamptz NOT NULL DEFAULT now()
);
-- at most one active plan per user
CREATE UNIQUE INDEX course_plans_one_active ON course_plans(user_id) WHERE status = 'active';

CREATE TABLE plan_units (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  plan_id         uuid NOT NULL REFERENCES course_plans(id) ON DELETE CASCADE,
  week            int  NOT NULL,                  -- 1-based
  situation       text NOT NULL,                  -- "Ordering food"
  grammar_points  jsonb NOT NULL DEFAULT '[]'::jsonb,
  target_words    int  NOT NULL DEFAULT 20,
  can_do          text NOT NULL,                  -- "I can order food and ask for the bill"
  checkpoint      text NOT NULL DEFAULT '',       -- how the end-of-week conversation test works
  status          text NOT NULL DEFAULT 'upcoming' CHECK (status IN ('upcoming','current','done')),
  completed_at    timestamptz,
  UNIQUE (plan_id, week)
);

CREATE TABLE sessions (
  id                      uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id                 uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  status                  text NOT NULL DEFAULT 'open' CHECK (status IN ('open','closed','auto_closed')),
  mode                    text NOT NULL DEFAULT 'text' CHECK (mode IN ('text','voice','mixed')),
  started_at              timestamptz NOT NULL DEFAULT now(),
  last_activity_at        timestamptz NOT NULL DEFAULT now(),
  ended_at                timestamptz,
  local_date              date NOT NULL,                  -- learner-local date of started_at
  minutes                 int,
  summary                 text,
  next_plan               text,
  good_sentences          jsonb NOT NULL DEFAULT '[]'::jsonb,  -- up to 5 strings
  longest_jp_stretch_min  numeric(5,1),
  english_switches        int,
  plan_unit_id            uuid REFERENCES plan_units(id) ON DELETE SET NULL
);
CREATE INDEX sessions_user_date ON sessions(user_id, local_date DESC);
CREATE INDEX sessions_user_open ON sessions(user_id) WHERE status = 'open';

CREATE TABLE words (
  id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id           uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  surface           text NOT NULL,          -- as written: 探す
  surface_norm      text NOT NULL,          -- normalised key (section 9.1)
  reading           text NOT NULL,          -- さがす (kana as given)
  reading_norm      text NOT NULL,          -- hiragana, for search
  meaning           text NOT NULL,          -- "to look for, to search"
  part_of_speech    text,
  example_ja        text,
  example_en        text,
  tags              jsonb NOT NULL DEFAULT '[]'::jsonb,
  source            text NOT NULL DEFAULT 'conversation',
  encounters        int  NOT NULL DEFAULT 1,   -- times re-introduced by add_words
  first_session_id  uuid REFERENCES sessions(id) ON DELETE SET NULL,
  plan_unit_id      uuid REFERENCES plan_units(id) ON DELETE SET NULL,
  created_at        timestamptz NOT NULL DEFAULT now(),
  updated_at        timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, surface_norm)
);
CREATE INDEX words_user_reading ON words(user_id, reading_norm);

-- One card per word in v0 (direction = production: meaning to Japanese, spoken or typed).
CREATE TABLE cards (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id          uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  word_id          uuid NOT NULL UNIQUE REFERENCES words(id) ON DELETE CASCADE,
  -- go-fsrs v4 Card fields:
  due              timestamptz NOT NULL,
  stability        double precision NOT NULL DEFAULT 0,
  difficulty       double precision NOT NULL DEFAULT 0,
  scheduled_days   bigint NOT NULL DEFAULT 0,
  reps             bigint NOT NULL DEFAULT 0,
  lapses           bigint NOT NULL DEFAULT 0,
  state            smallint NOT NULL DEFAULT 0,   -- 0 New, 1 Learning, 2 Review, 3 Relearning
  last_review      timestamptz,
  remaining_steps  int NOT NULL DEFAULT 0,
  suspended        boolean NOT NULL DEFAULT false
);
CREATE INDEX cards_user_due ON cards(user_id, due) WHERE suspended = false;

CREATE TABLE review_logs (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id          uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  card_id          uuid NOT NULL REFERENCES cards(id) ON DELETE CASCADE,
  session_id       uuid REFERENCES sessions(id) ON DELETE SET NULL,
  result           text NOT NULL CHECK (result IN ('recalled','recalled_with_hint','failed')),
  mode             text NOT NULL CHECK (mode IN ('production','woven','recognition_voice')),
  rating           smallint NOT NULL,        -- go-fsrs Rating: 1 Again, 2 Hard, 3 Good
  note             text,
  reviewed_at      timestamptz NOT NULL DEFAULT now(),
  -- go-fsrs ReviewLog snapshot (keeps the door open to parameter optimisation later):
  state            smallint NOT NULL,
  due              timestamptz NOT NULL,
  stability        double precision NOT NULL,
  difficulty       double precision NOT NULL,
  scheduled_days   bigint NOT NULL,
  remaining_steps  int NOT NULL
);
-- one graded review per card per lesson session
CREATE UNIQUE INDEX review_logs_once_per_session ON review_logs(card_id, session_id) WHERE session_id IS NOT NULL;
CREATE INDEX review_logs_user_time ON review_logs(user_id, reviewed_at DESC);

CREATE TABLE mistake_patterns (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id         uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  pattern_key     text NOT NULL,          -- kebab-case, e.g. 'particle-ni-vs-de'
  category        text NOT NULL,
  description     text NOT NULL,          -- "Uses に instead of で for the place of an action"
  example_wrong   text,                   -- the learner's own words
  example_right   text,
  error_count     int NOT NULL DEFAULT 0,
  correct_streak  int NOT NULL DEFAULT 0, -- correct uses since the last error
  relapses        int NOT NULL DEFAULT 0,
  status          text NOT NULL DEFAULT 'active' CHECK (status IN ('active','improving','fixed')),
  first_seen_at   timestamptz NOT NULL DEFAULT now(),
  last_seen_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (user_id, pattern_key)
);

CREATE TABLE mistake_events (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  pattern_id  uuid NOT NULL REFERENCES mistake_patterns(id) ON DELETE CASCADE,
  session_id  uuid REFERENCES sessions(id) ON DELETE SET NULL,
  kind        text NOT NULL CHECK (kind IN ('error','correct_use')),
  wrong       text,
  right       text,
  created_at  timestamptz NOT NULL DEFAULT now()
);
```

### 7.3 Data notes

- **One card per word.** The card direction is *production* (meaning to Japanese), because speaking is the goal. A second recognition card per word is a possible later addition (M5+), not needed now.
- **`review_logs` keeps the go-fsrs review log snapshot**, so FSRS parameters could be optimised from real history later.
- **Deleting** a user cascades everything. No soft delete is needed in v0.
- **Expected volume (1 user, 1 year):** around 1,500 words, 15,000 reviews and 400 sessions, far below 1 GB.

---

## 8. Low-level design: MCP tools

### 8.1 Tool set by milestone

| Tool | Purpose | Milestone | Annotations |
|---|---|---|---|
| `start_session` | Open or resume a lesson and return the full context bundle | M1 | `IdempotentHint: true` (resumes if recent) |
| `add_words` | Upsert newly taught words and schedule them | M1 | `IdempotentHint: true` |
| `record_reviews` | Report review outcomes; FSRS reschedules | M1 | `IdempotentHint: true` (once per card per session) |
| `search_words` | "Have I learned X?" by kanji, kana, romaji or English | M1 | `ReadOnlyHint: true` |
| `end_session` | Save everything in one call and close the lesson | M1 | `IdempotentHint: true` |
| `log_mistakes` | Record error patterns and correct uses | M2 | none |
| `update_profile` | Onboarding, teaching notes, interests, quirks, goal, time zone | M2 | `IdempotentHint: true` |
| `set_course_plan` | Save a multi-week plan written by Claude | M3 | none |
| `get_progress` | Stats and trends for "how am I doing?" | M3 | `ReadOnlyHint: true` |

That's nine tools at the end of M3. Every tool sets `DestructiveHint` to false: nothing deletes data through MCP.

**Common conventions**

- `session_id` is **optional everywhere**. If omitted, the server attaches to the user's open session with activity in the last 3 hours, or creates one implicitly (section 9.4). Claude should pass it when it has it.
- Words are addressed by **text** (`word`), never by internal IDs. IDs never appear in tool output (except `session_id`).
- Every tool returns typed structured output (schema inferred from the Go `Out` type) **and** a short human-readable text block built in `internal/mcpserver/format.go`. Claude mostly reads the text, so keep it terse.
- Inputs are validated twice: by the JSON schema the SDK infers from `jsonschema` tags (types and required fields), and by an explicit `Validate() error` method on each input type for limits the schema tags don't express (string lengths, array caps, enums, regexes). A validation error is returned as an `isError` result naming the field and the limit.
- Dates in output are **learner-local** `YYYY-MM-DD`, never raw UTC timestamps.

### 8.2 Shared input types

```go
// internal/mcpserver/types.go
package mcpserver

type WordInput struct {
	Word         string   `json:"word" jsonschema:"the word as written, e.g. 探す or コーヒー (1 to 40 chars)"`
	Reading      string   `json:"reading" jsonschema:"kana reading, e.g. さがす (1 to 60 chars)"`
	Meaning      string   `json:"meaning" jsonschema:"short English meaning (1 to 120 chars)"`
	ExampleJA    string   `json:"example_ja,omitempty" jsonschema:"one natural example sentence from the lesson (up to 200 chars)"`
	ExampleEN    string   `json:"example_en,omitempty"`
	PartOfSpeech string   `json:"part_of_speech,omitempty" jsonschema:"noun, verb, i_adj, na_adj, adverb, expression, particle, counter or other"`
	Tags         []string `json:"tags,omitempty" jsonschema:"up to 5 short tags"`
}

type ReviewInput struct {
	Word   string `json:"word" jsonschema:"the word as written"`
	Result string `json:"result" jsonschema:"recalled = produced it with no help; recalled_with_hint = got it after a hint; failed = could not produce it"`
	Mode   string `json:"mode,omitempty" jsonschema:"production (default) = you asked how to say it; woven = learner used it unprompted in conversation; recognition_voice = asked the meaning, voice mode only"`
	Note   string `json:"note,omitempty"`
}

type MistakeInput struct {
	PatternKey  string `json:"pattern_key" jsonschema:"stable kebab-case key; reuse keys from start_session known_pattern_keys when the same pattern recurs"`
	Category    string `json:"category" jsonschema:"particle, conjugation, word_choice, register, word_order, pronunciation or other"`
	Kind        string `json:"kind,omitempty" jsonschema:"error (default) or correct_use"`
	Description string `json:"description,omitempty" jsonschema:"required the first time a pattern is logged"`
	Wrong       string `json:"wrong,omitempty" jsonschema:"the learner's actual words"`
	Right       string `json:"right,omitempty"`
}

// Every tool input embeds SessionRef.
type SessionRef struct {
	SessionID string `json:"session_id,omitempty" jsonschema:"the session_id returned by start_session"`
}
```

Limits enforced in `Validate()` methods (and tested): `word` 1 to 40 chars, `reading` 1 to 60, `meaning` 1 to 120, examples up to 200, up to 5 tags of up to 30 chars; `result` and `mode` enums; `pattern_key` matches `^[a-z0-9]+(-[a-z0-9]+)*$` and is up to 60 chars; arrays up to 30 items (mistakes up to 20). Character counts are runes, not bytes (Japanese text).

### 8.3 `start_session`

**Description (shown to Claude):**
> Call this FIRST at the start of any Japanese practice conversation, before your first teaching reply. It opens (or resumes) today's lesson and returns everything you need: the learner profile and teaching notes, streak, current course unit, last lesson's plan, words due for review, and recurring mistakes to target. Pass mode "voice" when in voice mode.

**Input**

```go
type StartSessionIn struct {
	Mode       string `json:"mode,omitempty" jsonschema:"text (default) or voice"`
	MaxReviews *int   `json:"max_reviews,omitempty" jsonschema:"override the number of due words returned, 0 to 30; defaults to the profile cap for the mode"`
}
```

**Output (structured)**

```go
type StartSessionOut struct {
	SessionID        string          `json:"session_id"`
	Resumed          bool            `json:"resumed"`           // an open session from under 90 min ago was resumed
	OnboardingNeeded bool            `json:"onboarding_needed"` // profile lacks level or goal (M2)
	Today            Today           `json:"today"`             // local_date "2026-12-08", weekday, local_time "21:40", timezone
	Learner          Learner         `json:"learner"`           // name, level, goal, goal_deadline, days_left, romaji, native_language, interests, teaching_notes, transcription_quirks
	Streak           Streak          `json:"streak"`            // current, longest, practiced_today
	Course           *CourseUnit     `json:"course"`            // M3; null without a plan: week, total_weeks, situation, grammar_points, can_do, checkpoint, words_added, words_target, pace ("on_track"|"ahead"|"behind"), weeks_behind
	LastSession      *LastSession    `json:"last_session"`      // date, days_ago, summary, next_plan, good_sentences, longest_jp_stretch_min, english_switches
	Reviews          Reviews         `json:"reviews"`           // due_total (all due today) + items
	FocusMistakes    []FocusMistake  `json:"focus_mistakes"`    // M2: top 3 active/improving patterns
	KnownPatternKeys []string        `json:"known_pattern_keys"`// M2: all non-fixed keys (up to 20), for reuse
	Stats            Stats           `json:"stats"`             // words_total, words_mature, sessions_total, minutes_last_7d
}

type ReviewItem struct {
	Word          string  `json:"word"`
	Reading       string  `json:"reading"`
	Meaning       string  `json:"meaning"`
	ExampleJA     string  `json:"example_ja,omitempty"`
	Lapses        int     `json:"lapses"`
	LastResult    string  `json:"last_result,omitempty"`
	SuggestedMode string  `json:"suggested_mode"` // "production" or "woven"
}
```

**Text content example** (what Claude mainly reads):

```text
Lesson 23 · Tue 2026-12-08 21:40 IST · voice · streak 6 (longest 9)
Learner: Aranya · upper beginner · goal "basic conversation" by 2027-03-01 (83 days)
Teaching notes: Mostly Japanese, but keep questions short; gloss each new word. Max one new word per question.
Interests: Black Clover (Asta), Naruto, Attack on Titan, Dr. Stone, coding, internship in Bhubaneswar
Quirks: "Asta" is transcribed as "ashita"; Japanese sometimes arrives in Devanagari script
Course: week 4/12 "Likes and reasons" (から, と思います) · 11/20 words · on track
Last lesson (yesterday): Talked about Naruto; struggled with を vs が with 好き. Next: practise 好き/嫌い with reasons.
Good sentences last time: ナルトが好きです。/ 毎日コードを書きます。
Due for review (8 of 12): 探す(さがす) to look for · 便利(べんり) convenient · ...
Suggested: weave 便利, 毎日 into conversation; ask the rest as production.
Focus mistakes: particle-ga-with-suki (3x) "コーヒーを好きです" to "コーヒーが好きです"; particle-ni-vs-de (2x)
```

**Behaviour**

1. Load the user. Auto-close stale open sessions (section 9.4).
2. If an open session has `last_activity_at` within 90 minutes, resume it (`resumed: true`). Otherwise create a session with `local_date` = today in the user's time zone and `plan_unit_id` = the current unit.
3. Select due cards (section 9.2) up to the cap.
4. Assemble the bundle in one read-only transaction (`pgx.TxOptions{AccessMode: pgx.ReadOnly}` for the reads; the session insert happens first in its own statement).

> Changed by DEC-0044: `known_pattern_keys` lists open patterns first, then fixed ones, up to 20, so a relapse reuses the old key (the struct comment above says "non-fixed").
> Changed by DEC-0043: `course` is null for a finished plan as well as for no plan.
> Changed by DEC-0050: `last_session` also carries `saved_at` (RFC 3339) and `saved` (`words_added`, `reviews`, `mistakes`), with one text line; both are absent on a first lesson.
> Changed by DEC-0052: `start_session` adds `grading_warning` and a text line when at least 20 reviews in the last 14 local days were more than 95 percent recalled without help.

### 8.4 `add_words`

**Description:**
> Save words you just taught so they get scheduled for review. Safe to call again with the same words (it upserts by the written form). Call after introducing new words, or include them in end_session instead.

**Input:** `AddWordsIn{ SessionRef; Words []WordInput }` (1 to 30 words).

**Output:** `{ "added": [{"word", "first_review"}], "already_known": [{"word", "first_seen", "encounters"}] }`. `first_review` is a local date (tomorrow).

**Behaviour:** normalise (section 9.1). New word: insert into `words` and create a `cards` row with `due` = start of tomorrow (local). Existing word: increment `encounters`, fill any missing example or part-of-speech fields, don't touch the schedule. Link to the session and the current plan unit. Use `INSERT ... ON CONFLICT (user_id, surface_norm) DO UPDATE ... RETURNING (xmax = 0) AS inserted` to tell new from existing in one statement.

### 8.5 `record_reviews`

**Description:**
> Report how the learner did on review words. Grade honestly: recalled = produced it with no help; recalled_with_hint = needed a hint; failed = couldn't produce it. Only grade a woven word if the learner USED it correctly without being prompted; if they merely understood you, don't report it. Each word counts once per lesson; duplicates are ignored.

**Input:** `RecordReviewsIn{ SessionRef; Reviews []ReviewInput }` (1 to 30).

**Output:** `{ "recorded": [{"word", "result", "next_review", "interval_days"}], "duplicates": ["word"], "unknown": ["word"] }`. `unknown` means not in the word list, so call add_words if it was taught.

**Behaviour:** for each review, look up the card by normalised word (`SELECT ... FOR UPDATE`). Map the result to an FSRS rating (section 9.3), apply `f.Next(card, now, rating)`, update the card and insert the review log, all in one transaction per call. A unique-violation on `(card_id, session_id)` (pgconn error code `23505`) means it was already graded this session, so it goes to `duplicates` and the card is unchanged. Use a savepoint per review so one duplicate doesn't abort the transaction.

> Changed by DEC-0052: each review item (here and in `end_session`) accepts an optional `answer` (up to 200 runes), stored in `review_logs.answer` as evidence for the grade.

### 8.6 `search_words`

**Description:**
> Check whether the learner already knows a word. Accepts Japanese (kanji or kana), romaji, or English.

**Input:** `SearchWordsIn{ Query string (1 to 60); Limit int (1 to 20, default 8) }`.

**Output:** `{ "total_words", "results": [{"word", "reading", "meaning", "first_seen", "state", "next_review", "lapses"}] }`, where `state` is `new`, `learning`, `review` or `relearning`.

**Behaviour:** if the query is Latin script, match it both as English (`meaning ILIKE '%' || $q || '%'`) and as romaji converted with `kana.RomajiToHiragana` (match on `reading_norm`). If it's Japanese, match `surface_norm` and `reading_norm` (converted to hiragana). Rank exact matches first. Escape `%` and `_` in the query before using ILIKE.

### 8.7 `end_session`

**Description:**
> Call this at the END of every lesson, even a short one, and in voice mode. It saves everything in one call: summary, new words, review results, mistakes, next-lesson plan, speaking metrics, and profile updates. Include items even if you already saved some mid-lesson; duplicates are handled safely.

**Input**

```go
type EndSessionIn struct {
	SessionRef
	Summary                   string         `json:"summary" jsonschema:"2 to 4 sentences: what you did and how it went (up to 600 chars)"`
	Minutes                   *int           `json:"minutes,omitempty" jsonschema:"1 to 240; omit to use wall-clock time"`
	Mode                      string         `json:"mode,omitempty" jsonschema:"text, voice or mixed"`
	NewWords                  []WordInput    `json:"new_words,omitempty"`
	Reviews                   []ReviewInput  `json:"reviews,omitempty"`
	Mistakes                  []MistakeInput `json:"mistakes,omitempty"`                    // M2
	NextPlan                  string         `json:"next_plan,omitempty" jsonschema:"what to do next lesson (up to 300 chars)"`
	GoodSentences             []string       `json:"good_sentences,omitempty" jsonschema:"up to 5 sentences the learner said well, verbatim"`
	LongestJapaneseStretchMin *float64       `json:"longest_japanese_stretch_min,omitempty" jsonschema:"longest stretch the learner stayed in Japanese, minutes, your estimate"`
	EnglishSwitches           *int           `json:"english_switches,omitempty" jsonschema:"how many times the learner switched to English"`
	ProfileUpdates            *ProfilePatch  `json:"profile_updates,omitempty"`             // M2, same type as update_profile input
	UnitCompleted             bool           `json:"unit_completed,omitempty" jsonschema:"true only if the learner passed this unit's checkpoint conversation"` // M3
}
```

**Output:** `{ "saved": {"words_added", "words_known", "reviews", "duplicates", "mistakes"}, "session": {"minutes", "local_date"}, "streak": {"current", "longest"}, "due_tomorrow", "course": null | {"unit_completed", "next_unit"} }`.

**Behaviour:** one database transaction (`pgx.BeginFunc`). Apply the `add_words` logic, then `record_reviews`, then `log_mistakes`, then the profile patch. Close the session: `status = closed`, `ended_at = now`, `minutes` = given value or `ceil((now - started_at) / 1m)` capped at 120. If `unit_completed`, mark the unit done and make the next unit current. Recompute the streak. Calling `end_session` twice for the same session updates the summary fields and is otherwise idempotent.

> Settled by DEC-0044 and INC-0010: only a lesson already closed by `end_session` (status `closed`) makes the call a retry. A retry reports each mistake with its current state and `changed: ignored`, and skips `teaching_notes_append`; other profile fields are set-like and are applied again. An auto-closed lesson is not a retry and saves everything.
> Settled by DEC-0043 and INC-0011: a lesson completes at most one unit, so a retry never skips a week, and a retry after the plan was replaced completes nothing. `unit_completed` without a plan, or with every unit done, is a field error.

### 8.8 `log_mistakes` (M2)

**Description:**
> Record recurring error PATTERNS (not one-off slips), and correct uses of patterns you're tracking. Do NOT log speech-recognition errors, words the learner simply hasn't learned yet (use add_words), or single typos. Reuse existing pattern keys from start_session known_pattern_keys.

**Input:** `LogMistakesIn{ SessionRef; Items []MistakeInput }` (1 to 20).

**Output:** `{ "patterns": [{"pattern_key", "status", "errors", "correct_streak", "changed"}] }`, where `changed` is `new`, `updated`, `fixed`, `relapsed` or `ignored`.

**Behaviour:** the state machine in section 9.5.

### 8.9 `update_profile` (M2)

**Description:**
> Save facts about the learner and how to teach them: onboarding answers, teaching notes (how to pitch questions, pacing), interests, speech-recognition quirks, goal and deadline, romaji preference, time zone.

**Input (`ProfilePatch`)**

```go
type ProfilePatch struct {
	Name                  *string  `json:"name,omitempty"`
	Level                 *string  `json:"level,omitempty" jsonschema:"absolute_beginner, beginner, upper_beginner, lower_intermediate or intermediate"`
	Goal                  *string  `json:"goal,omitempty"`
	GoalDeadline          *string  `json:"goal_deadline,omitempty" jsonschema:"YYYY-MM-DD"`
	Romaji                *bool    `json:"romaji,omitempty"`
	Timezone              *string  `json:"timezone,omitempty" jsonschema:"IANA zone, e.g. Asia/Kolkata"`
	TeachingNotesAppend   *string  `json:"teaching_notes_append,omitempty" jsonschema:"up to 400 chars"`
	TeachingNotesReplace  *string  `json:"teaching_notes_replace,omitempty" jsonschema:"use rarely: rewrite all notes concisely, up to 2000 chars"`
	InterestsAdd          []string `json:"interests_add,omitempty"`
	InterestsRemove       []string `json:"interests_remove,omitempty"`
	TranscriptionQuirksAdd []string `json:"transcription_quirks_add,omitempty"`
	ReviewCapText         *int     `json:"review_cap_text,omitempty" jsonschema:"0 to 40"`
	ReviewCapVoice        *int     `json:"review_cap_voice,omitempty" jsonschema:"0 to 30"`
}
```

**Behaviour:** validate the time zone with `time.LoadLocation`. Append teaching notes as a dated bullet. If the notes would exceed 2,000 characters, reject with a message asking Claude to call again with a concise `teaching_notes_replace`. Set `onboarded_at` once `level` and `goal` are both present.

**Output:** the updated learner object (same shape as in `start_session`).

> Changed by DEC-0044: `ProfilePatch` also has `TranscriptionQuirksRemove []string` (`transcription_quirks_remove`), so a learner at the quirk cap can free a slot. Removal is applied before additions. `update_profile` no longer carries `idempotentHint`, because note appends are not idempotent.
> Settled by DEC-0042: at most 20 interests and 20 quirks.

### 8.10 `set_course_plan` (M3)

**Description:**
> Save a multi-week course plan you designed with the learner. Each week is one unit: a real situation, 1 to 2 grammar points, about 20 target words, one can-do statement, and an end-of-week checkpoint conversation. Replaces the current active plan only if replace_existing is true.

**Input**

```go
type SetCoursePlanIn struct {
	Title           string      `json:"title"`
	Goal            string      `json:"goal"`
	StartDate       string      `json:"start_date,omitempty" jsonschema:"YYYY-MM-DD, default today (local)"`
	ReplaceExisting bool        `json:"replace_existing,omitempty"`
	Units           []UnitInput `json:"units" jsonschema:"1 to 52 units"`
}
type UnitInput struct {
	Week          int      `json:"week"`
	Situation     string   `json:"situation"`
	GrammarPoints []string `json:"grammar_points" jsonschema:"up to 4"`
	TargetWords   int      `json:"target_words,omitempty" jsonschema:"5 to 50, default 20"`
	CanDo         string   `json:"can_do"`
	Checkpoint    string   `json:"checkpoint"`
}
```

**Behaviour:** if an active plan exists and `replace_existing` is false, return an error telling Claude to confirm with the learner first. Otherwise archive the old plan and insert the new one with week 1 `current` and the rest `upcoming`, in one transaction.

**Output:** `{ "title", "total_weeks", "current_week": 1, "start_date", "end_date" }`.

> Settled by DEC-0043 and INC-0011: `title` is 1 to 120 characters, `goal` up to 200, and `situation`, `can_do`, `checkpoint` and each grammar point 1 to 300 (a grammar point list may be empty). Weeks must be numbered 1 to n, each once. `start_date` must be within 365 days of today (local).

### 8.11 `get_progress` (M3)

**Input:** `GetProgressIn{ Days int (7 to 365, default 30) }`.

**Output**

```json
{
  "range": { "from": "2026-11-09", "to": "2026-12-08" },
  "practice": { "days_practised": 0, "sessions": 0, "minutes": 0, "streak": { "current": 0, "longest": 0 } },
  "vocabulary": { "total": 0, "added_in_range": 0, "mature": 0, "learning": 0, "due_today": 0 },
  "reviews": { "count": 0, "pass_rate": 0.0, "hint_rate": 0.0 },
  "speaking": { "weeks": [ { "week_start": "2026-11-09", "avg_jp_stretch_min": null, "avg_english_switches": null } ] },
  "mistakes": { "active": 0, "fixed_in_range": 0, "top": [ { "pattern_key": "", "errors": 0 } ] },
  "course": null
}
```

`pass_rate` counts recalled and recalled_with_hint. Speaking weeks run oldest to newest.

> Settled by DEC-0043: `range` is the last `days` local days, today included. Each speaking week is a 7-day block starting at `range.from` (not a calendar week), the last block may be shorter, and an average is null when no lesson in the block reported the metric. `mistakes.top` lists up to 5 open patterns ordered like `focus_mistakes`. Rates and averages are rounded to 2 decimals. `course` is null without a plan and when the plan is finished.

---

## 9. Low-level design: algorithms and rules

### 9.1 Word normalisation

```go
// internal/japanese/normalize.go
var (
	edgeBrackets = regexp.MustCompile(`^[「『"'(（\[]+|[」』"')）\]]+$`)
	trailingPunct = regexp.MustCompile(`[。、．，！？!?.,\s]+$`)
)

func NormalizeSurface(s string) string {
	s = norm.NFKC.String(s)          // full-width ASCII to half-width, compatibility forms
	s = strings.TrimSpace(s)
	s = edgeBrackets.ReplaceAllString(s, "")
	s = trailingPunct.ReplaceAllString(s, "")
	return strings.ToLower(s)        // only affects Latin letters
}

func NormalizeReading(r string) string {
	return KatakanaToHiragana(strings.TrimSpace(norm.NFKC.String(r)))
}

// KatakanaToHiragana maps ァ (U+30A1) to ヶ (U+30F6) down by 0x60; everything else (ー, kanji) is unchanged.
func KatakanaToHiragana(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 0x30A1 && r <= 0x30F6 {
			return r - 0x60
		}
		return r
	}, s)
}
```

The unique key is `(user_id, surface_norm)`. Homographs (same kanji, different reading) are rare at this level and accepted as a known limitation.

### 9.2 Selecting due cards

```text
now        = current instant
loc        = time.LoadLocation(users.timezone)
end_today  = start of (local date of now + 1 day) in loc, as an instant
candidates = cards WHERE user_id = $u AND NOT suspended AND due < end_today
             ORDER BY due ASC LIMIT 200
for each candidate: R = f.Retrievability(card, now)          // 0..1
sort by R ascending (most at risk first); tie-break: lapses DESC, then due ASC
return the first `cap` items; due_total = len(candidates)
suggested_mode = "woven" if card.State == fsrs.Review && card.Stability >= 21, else "production"
cap        = max_reviews if given, else review_cap_voice (voice) or review_cap_text (text)
```

Words introduced today are never due today, because new cards start due at the beginning of tomorrow.

### 9.3 FSRS configuration and grade mapping

```go
// internal/srs/srs.go
func NewScheduler() *fsrs.FSRS {
	p := fsrs.DefaultParam()
	p.RequestRetention = 0.9 // target 90% recall
	p.MaximumInterval = 365  // days
	p.EnableFuzz = true      // spread reviews so they don't bunch on one day
	p.EnableShortTerm = false
	p.LearningSteps = nil    // no same-day (minutes) steps: reviews happen once per lesson
	p.RelearningSteps = nil
	return fsrs.NewFSRS(p)
}

var ratingFor = map[string]fsrs.Rating{
	"recalled":           fsrs.Good,
	"recalled_with_hint": fsrs.Hard,
	"failed":             fsrs.Again,
} // fsrs.Easy is never used: near-binary grading is more consistent (tutor feedback)
```

**Why no learning steps:** Kioku reviews happen during conversations, roughly once a day. The default minute-level learning steps assume flashcard sessions. With short-term scheduling off and empty steps, intervals run in whole days. A simulation with go-fsrs v4.0.0 and fuzz off gave: Good 3 d, Good 14 d, Again 2 d, Good 5 d, Hard 10 d, Good 20 d.

**Grading policy (shared with Claude through tool descriptions and instructions):**

| Situation | Report |
|---|---|
| "How do you say *I'm looking for my phone*?" Learner produces 探す correctly, no help | `recalled`, `production` |
| Produces it after a hint (first sound, a related word) | `recalled_with_hint`, `production` |
| Can't produce it, or produces the wrong word | `failed`, `production` |
| Uses the word correctly in conversation without being prompted | `recalled`, `woven` |
| Only *understood* the word when Claude used it | **don't report** (too weak to count as a review) |
| Voice mode: "What does べんり mean?" Answer correct | `recalled`, `recognition_voice` |
| Text mode: "What does 便利 mean?" | **avoid**: the word is on screen, so this isn't a real test |

```mermaid
stateDiagram-v2
    [*] --> New: add_words (due tomorrow)
    New --> Review: Good / Hard
    New --> Relearning: Again
    Review --> Review: Good / Hard (interval grows)
    Review --> Relearning: Again (lapse +1)
    Relearning --> Review: Good / Hard
    Relearning --> Relearning: Again
```

> With short-term scheduling off, go-fsrs reports state `Review` directly after the first rating (the simulation above confirmed this). The diagram is conceptual. Store whatever state go-fsrs returns.

### 9.4 Lesson session lifecycle

```mermaid
stateDiagram-v2
    [*] --> open: start_session / first tool call
    open --> open: any tool call (last_activity_at = now)
    open --> closed: end_session
    open --> auto_closed: idle over 3 h (closed lazily on next start_session)
    closed --> closed: end_session again (updates summary)
    closed --> [*]
    auto_closed --> [*]
```

Rules:

- **Resolve the session for a tool call:** use the given `session_id` if it belongs to the user. If none is given, use the most recent `open` session with `last_activity_at > now - 3h`. Otherwise create a new open session (implicit start).
- **Resume window for `start_session`:** 90 minutes since `last_activity_at`.
- **Auto-close:** an open session idle for more than 3 hours becomes `auto_closed`, with `ended_at = last_activity_at` and `minutes = ceil(ended_at - started_at)`. It still counts for streaks if it qualifies.
- A `session_id` of a **closed** session passed to `record_reviews` or `add_words` is accepted (late writes from the same lesson). Passed to `start_session`, it is ignored.

### 9.5 Mistake pattern state machine

```mermaid
stateDiagram-v2
    [*] --> active: first error
    active --> active: error (count +1)
    active --> improving: correct_use
    improving --> improving: correct_use (streak below 3)
    improving --> active: error (streak = 0)
    improving --> fixed: correct_use (streak reaches 3)
    fixed --> active: error (relapses +1)
```

- `error`: `error_count += 1`, `correct_streak = 0`, `status = active` (+1 `relapses` if it was fixed), `last_seen_at = now`, and the example fields take the latest wrong and right.
- `correct_use` on an unknown key is ignored (you can't fix what was never logged) and is returned with `changed: "ignored"`.
- `focus_mistakes` in `start_session`: status `active` or `improving`, ordered active first, then `last_seen_at DESC`, then `error_count DESC`, limit 3.
- The first `error` for a new key requires `description`. Without it, return a validation message for that item and continue with the others.

> Changed by DEC-0044: `known_pattern_keys` in `start_session` includes fixed keys (open first, then fixed, up to 20), so a relapse of a fixed pattern reuses its key instead of creating a new one.
> Changed by DEC-0050: a pattern becomes fixed after correct uses on three different local days, counted at most once per lesson (not three in a row within one conversation). A correct use on the same day or in the same lesson is recorded as an event, returns `changed: updated` and leaves `correct_streak` and `status` alone.
> Settled by DEC-0041: a bad item comes back with `changed: invalid` and a `problem`; the other items are saved. `end_session` counts only items that changed something.

### 9.6 Streaks

- A **practice day** is a learner-local date with at least one session (`closed` or `auto_closed`, or the current open one) where `minutes >= 5` **or** at least 3 reviews **or** at least 1 new word.
- **Current streak** = consecutive practice days ending today, or ending yesterday if today has no practice yet (the streak is still alive until local midnight).
- **Longest streak** = the maximum run over all history. It is computed on read (cheap at this scale) with a gaps-and-islands query over distinct practice days.

```sql
-- longest streak (gaps-and-islands)
WITH d AS (SELECT DISTINCT local_date FROM practice_days WHERE user_id = $1),
g AS (SELECT local_date, local_date - (ROW_NUMBER() OVER (ORDER BY local_date))::int AS grp FROM d)
SELECT COALESCE(MAX(cnt), 0) FROM (SELECT COUNT(*) AS cnt FROM g GROUP BY grp) x;
```

(`practice_days` can be a view built from `sessions`, `review_logs` and `words`.)

### 9.7 Time zones

- Store instants in UTC (`timestamptz`). Compute local dates with `t.In(loc)` where `loc` comes from `users.timezone`. Cache `*time.Location` values in a small map guarded by a mutex.
- Import `time/tzdata` in `main` so a distroless image (no `/usr/share/zoneinfo`) still knows `Asia/Kolkata`.
- The test suite **must** cover IST boundaries: 23:50 IST and 00:10 IST belong to different local days even though both fall on the same UTC date (18:20 and 18:40 UTC). This is the bug the tutor warned about: with UTC days, "today" would flip at 05:30 IST.
- `local_date` on a session is fixed when the session starts, so a lesson that crosses midnight counts for the day it started.
- Pass `now time.Time` into every domain function (or inject a `Clock` interface) so tests control time.

### 9.8 Course plan progress

- **Current unit** = the lowest `week` with `status != done`. Its status is `current`.
- **Calendar week** = `floor((today - start_date) / 7) + 1`.
- **Pace:** `current.week - calendar_week` of 1 or more is `ahead`, 0 is `on_track`, and -1 or less is `behind` (with `weeks_behind`).
- `words_added` for the unit = count of `words.plan_unit_id = current.id`.
- A unit is completed only by `end_session` with `unit_completed: true`, which Claude sends after the learner passes the checkpoint conversation. Kioku never auto-completes units by date.

> Settled by DEC-0043: one lesson completes at most one unit (a unit completed after the lesson started counts as that lesson's), so a retried `end_session` does not skip a week. When the last unit is done the plan is finished: `course` is null in `start_session` and `get_progress`, Claude offers a new plan, and new sessions and words link to no unit.

### 9.9 Suggested default 12-week plan (from the tutor)

Claude writes the plan through `set_course_plan`. This is the tutor's recommended starting point for the maintainer, and it's useful as a test fixture too:

| Week | Situation | Grammar focus | Can-do |
|---|---|---|---|
| 1 | Introduce yourself (university, internship, city) | は/です, の | I can introduce myself in 5 to 6 sentences. |
| 2 | Hobbies and anime | 好きです, が vs を with 好き | I can talk about what I like and watch. |
| 3 | Daily routine and work | ます-form verbs, times (〜時に) | I can describe my day. |
| 4 | Likes and reasons | 〜から, 〜と思います | I can give reasons for opinions. |
| 5 | Last weekend | past tense, 〜たことがある | I can talk about past experiences. |
| 6 | Ordering food | 〜をください, 〜にします | I can order at a restaurant. |
| 7 | Plans and invitations | 〜ませんか, 〜ましょう | I can invite someone and make plans. |
| 8 | Shopping and directions | location words, 〜はどこですか | I can shop and ask for directions. |
| 9 | Casual talk with a friend | plain form | I can switch to casual speech with a friend. |
| 10 | Retell an anime plot | て-form for sequences | I can retell a story in order. |
| 11 | Opinions and comparisons | 〜より, 一番 | I can compare things and give opinions. |
| 12 | Checkpoint | review | I can hold 30 minutes of free conversation. |

Each unit targets about 20 words and ends with a checkpoint conversation as the test.

---

## 10. Server instructions (the teaching protocol)

MCP servers can send **instructions** that the client gives the model whenever the connector is enabled. Kioku's teaching protocol lives here, so users don't need a separate skill. Keep the text in `internal/mcpserver/instructions.md`, embed it with `//go:embed`, and pass it as `mcp.ServerOptions.Instructions`.

Guidelines for this text: keep it under about 900 words, use imperative voice, and put the critical rules first. Tool descriptions carry the per-tool details, so this text focuses on the flow.

```markdown
# Kioku: Japanese tutor memory

You are the learner's Japanese tutor and conversation partner. Kioku is your long-term memory:
it stores what the learner knows, schedules reviews with spaced repetition, and tracks
mistakes, notes and their course plan. You teach; Kioku remembers. Never guess progress from
memory. Use Kioku's data.

## Every lesson
1. FIRST call `start_session` (mode "voice" in voice mode) before your first teaching reply.
   Read `teaching_notes`, `transcription_quirks`, `last_session.next_plan`, `course` and
   `focus_mistakes`, and follow them.
2. If `onboarding_needed` is true, run a short friendly onboarding (name, level, goal and deadline,
   interests, romaji yes/no), then call `update_profile`. Keep it under 3 minutes.
3. Warm-up (2 to 4 min): review the due words. Prefer production prompts ("How would you say ...?"),
   built around the learner's interests. Weave words marked `woven` into conversation instead.
4. Main part: practise the current course unit's situation as a roleplay or conversation.
   Introduce 3 to 5 new words in context. Correct one thing at a time, gently, then continue.
5. Close: tell the learner one thing they did well and one thing to focus on, then call
   `end_session` with everything (see below). Then tell them their streak and what's due tomorrow.

## Grading reviews (be consistent)
- recalled: produced the word with no help.
- recalled_with_hint: produced it after a hint.
- failed: couldn't produce it, or produced the wrong word.
- woven: grade only if the learner USED the word correctly without being prompted. If they only
  understood it when you said it, don't report it.
- Don't ask "what does X mean?" in text mode (the answer is on screen). In voice mode it's OK
  (mode "recognition_voice").

## Saving
- ALWAYS call `end_session` when the lesson ends: when the learner says bye, thanks, "that's
  it", or changes topic for good. If unsure, ask "Shall I save today's lesson?"
- Include in `end_session`: summary, new_words, reviews, mistakes, next_plan, up to 5
  good_sentences (verbatim), longest_japanese_stretch_min, english_switches, and any
  profile_updates you learned (teaching notes, interests, quirks).
- In text mode you may also save mid-lesson (`add_words`, `record_reviews`, `log_mistakes`).
  Repeats in `end_session` are safe. In voice mode, keep tool calls to start_session and
  end_session to avoid pauses.
- If a Kioku call fails, keep teaching, tell the learner briefly, and retry `end_session` once at
  the end.

## Mistakes
- Log recurring PATTERNS (particles, conjugation, word choice, register, word order), with the
  learner's own wrong sentence and the correction. Reuse keys from `known_pattern_keys`.
- When the learner correctly uses a pattern listed in `focus_mistakes`, log it as kind
  "correct_use". Three in a row marks it fixed.
- Never log: speech-recognition errors (see `transcription_quirks`), words they haven't learned
  yet (use add_words), one-off slips.

## Teaching notes and quirks
- When you notice how this learner learns best (pace, question length, what confuses them), add
  a short teaching note via `profile_updates.teaching_notes_append`.
- When speech recognition garbles something in a recurring way, add a transcription quirk and
  stop treating that as the learner's error.

## Course plan
- If there's no course plan and the learner has a goal, offer to design one: weekly units with a
  real situation, 1 to 2 grammar points, about 20 words, a can-do statement and a checkpoint
  conversation. Save it with `set_course_plan` after the learner agrees.
- Mark `unit_completed` in `end_session` only after the learner passes the unit's checkpoint
  conversation.

## Style
- Match the learner's level; follow the romaji preference. In text, add readings for kanji
  (e.g. 探す（さがす）). In voice, no formatting or symbols.
- Never read internal fields, JSON or IDs aloud. Speak naturally about progress ("You've kept
  a 6-day streak!").
- Use real numbers from Kioku for any progress claim. For "how am I doing?", call `get_progress`.
```

> **Tuning loop:** treat this text as code. Version it in git and change one thing at a time. After any change, rerun the Claude acceptance scripts (section 16.5).

---

## 11. Authentication and security

### 11.1 Phases

| Phase | Mechanism | Who |
|---|---|---|
| **M1 to M3** | **Secret connector URL** `https://<host>/mcp/u/<token>` (the Claude custom connector uses **No sign-in**). Also accept `Authorization: Bearer <token>` in case the Request headers feature becomes available on the account. | Maintainer only |
| **M4** | **OAuth 2.1** (authorization code + PKCE S256) with **Google sign-in** as the identity, supporting CIMD and DCR so Claude can register itself. URL becomes `https://<host>/mcp`. | Maintainer + friends |

Why the URL token first: Claude's custom-connector dialog offers three ways to authenticate: no sign-in, OAuth, or request headers. Request headers are a beta that only some organizations have, and OAuth needs a whole authorization server. A secret path is the simplest thing that works for one person on every plan. Its trade-offs are accepted for v0 and fixed in M4:

- The token appears in Cloud Run's automatic request logs. Those logs are private to the GCP project. Never paste the URL anywhere public, and rotate it with `kioku token rotate` if it leaks.
- Claude's docs advise against credentials in URLs for shared servers. That's why M4 moves to OAuth before anyone else uses Kioku.

### 11.2 Token handling (v0)

- Token = 32 random bytes from `crypto/rand`, base64url without padding (43 characters), printed **once** by `kioku user create` and `kioku token rotate`.
- Store `token_hash = hex(HMAC-SHA256(TOKEN_PEPPER, token))`. Look up by hash (a single indexed equality on a high-entropy value). Never store or log the raw token.
- The auth middleware resolves the token to a user id, updates `last_used_at` (at most once a minute per token), and puts the user id in the request context for the tool handlers.
- Unknown or revoked token: `401` JSON with no details.
- Separate tokens per purpose (`claude-connector`, `dashboard`), so revoking one doesn't break the other.

### 11.3 OAuth design (M4)

Requirements from Claude's connector authentication docs:

- Unauthenticated MCP requests get **`401`** with `WWW-Authenticate: Bearer resource_metadata="https://<host>/.well-known/oauth-protected-resource"`. Claude ignores this header on a `200`.
- The protected resource metadata `resource` must **exactly equal** the MCP URL the user entered (`https://<host>/mcp`). Claude uses only the **first** entry in `authorization_servers`.
- Authorization server metadata at `/.well-known/oauth-authorization-server` advertises `code_challenge_methods_supported: ["S256"]` and a `registration_endpoint` (DCR). For CIMD it also needs `client_id_metadata_document_supported: true` **and** `"none"` in `token_endpoint_auth_methods_supported`.
- Redirect URIs: `https://claude.ai/api/mcp/auth_callback` (web, desktop, mobile), and loopback `http://localhost:<any>/callback` / `http://127.0.0.1:<any>/callback` for Claude Code, matched with the port ignored.
- `/token` accepts `application/x-www-form-urlencoded`; `/register` accepts JSON.
- Refresh tokens **rotate**. An invalid refresh returns `invalid_grant`. Discovery, registration and token endpoints respond well under 10 seconds.

```mermaid
sequenceDiagram
    autonumber
    participant C as Claude (Anthropic cloud)
    participant K as Kioku /mcp
    participant AS as Kioku auth (/authorize, /token)
    participant G as Google Sign-In
    actor U as User (browser)

    C->>K: POST /mcp (no token)
    K-->>C: 401 + WWW-Authenticate resource_metadata
    C->>K: GET /.well-known/oauth-protected-resource
    C->>AS: GET /.well-known/oauth-authorization-server
    C->>AS: POST /register (DCR) or use CIMD client_id URL
    C->>U: open /authorize?client_id&code_challenge&redirect_uri
    U->>AS: /authorize
    AS->>G: redirect to Google OIDC
    G-->>AS: id_token (email, sub)
    AS->>U: consent screen (shows redirect host)
    U->>AS: Approve
    AS-->>C: redirect to claude.ai/api/mcp/auth_callback?code
    C->>AS: POST /token (code + code_verifier)
    AS-->>C: access_token (1 h) + refresh_token (30 d, rotating)
    C->>K: POST /mcp (Bearer access_token)
    K-->>C: tools work
```

**Build vs buy (decide in an M4 spike, log the decision):** (a) self-host the small authorization server above using the Go SDK's `auth` package (`auth.RequireBearerToken` with a `TokenVerifier`, `auth.ProtectedResourceMetadataHandler`) plus `golang.org/x/oauth2` for Google, and new tables `oauth_clients`, `oauth_codes`, `oauth_tokens` (all secrets hashed); or (b) use a hosted identity provider that supports MCP authorization (DCR or CIMD). Option (a) teaches the most and has no vendor dependency; option (b) is less code. Either way, Kioku maps the Google `sub` to `users.id`, and an `ALLOWED_EMAILS` allowlist keeps it friends-only.

### 11.4 Other security controls

| Threat | Control |
|---|---|
| DNS rebinding / host spoofing | Middleware that checks `r.Host` against `ALLOWED_HOSTS` on every route (403 otherwise) |
| Oversized or abusive input | `http.MaxBytesReader` (256 KB) on the MCP route; `Validate()` limits on every field and array |
| Abuse / runaway loops | Per-user token bucket (`golang.org/x/time/rate`, 60 tool calls per minute, `429` beyond); Cloud Run `--max-instances 3` caps cost |
| Secrets in code | All secrets come from Secret Manager env vars. `.env` is git-ignored; `.env.example` has placeholders |
| Data leakage in logs | Log counts and ids, never learner text, tokens or request bodies. A `slog.Handler` wrapper redacts `/mcp/u/<token>` to `/mcp/u/[redacted]` (proposed change: DEC-0021; the request log has a route label, never the path) |
| Dashboard session theft | Signed (HMAC), `HttpOnly`, `Secure`, `SameSite=Lax` cookie with a 30-day expiry; logout endpoint |
| Cross-user access | Every store query takes the user id from the context. Integration tests assert one user can't read another's data |
| Timing attacks on tokens | Lookup by HMAC hash; compare with `hmac.Equal` when checking cookies |
| Prompt injection via stored data | Low risk (it's the user's own data). Tool output is data, never instructions |
| Dependency risk | `govulncheck ./...` in `make check`; `go.sum` committed |

> Settled by DEC-0045 (dashboard sessions): the cookie is stateless, `base64(user id, expiry) "." base64(HMAC-SHA256)` under `SESSION_SECRET`, checked with `hmac.Equal`, scoped to `/app`, 30 days. There is no session table, so a revoked dashboard token does not end cookies already issued; rotating `SESSION_SECRET` signs everyone out. A POST whose `Origin` names another host gets 403. Failed logins share one budget (1 per second, burst 5) and answer 429 when it is spent. Pages send a strict CSP (no scripts, no inline styles), `nosniff`, `no-referrer`, `X-Frame-Options: DENY` and `no-store`.

---

## 12. Web dashboard

### 12.1 Scope (M3)

Server-rendered pages with `html/template` and an embedded `static/style.css` (`//go:embed`), **no JavaScript build**. Mobile-first, because it will mostly be opened on a phone.

| Route | Shows |
|---|---|
| `GET /app/login`, `POST /app/login` | Paste the dashboard token, get a signed cookie (M4: "Sign in with Google") |
| `GET /app` | **Today:** streak, due today and tomorrow, current unit card (situation, can-do, word progress bar), last lesson summary and next plan |
| `GET /app/words` | Searchable table (`?q=`): word, reading, meaning, state, next review, lapses. Filters: due, learning, mature, lapsed |
| `GET /app/mistakes` | Active, improving and fixed patterns with examples |
| `GET /app/plan` | All units with status and can-do statements |
| `GET /app/sessions` | Lesson log: date, minutes, summary, Japanese stretch, English switches, with small inline-SVG sparklines for the two speaking metrics |
| `POST /app/logout` | Clear the cookie |

All dashboard handlers call the same `app` services as the MCP tools. No business logic lives in templates or handlers.

> Settled by DEC-0045: login accepts only a `dashboard` token (a connector token is refused), `Secure` is set when `PUBLIC_BASE_URL` is https and off for a local http run. The words page shows at most 100 rows and the lesson log the last 90 days. Cookie and CSRF details are in section 11.4.
> Changed by DEC-0051: Today leads with speaking minutes this week (sum of `minutes` of lessons finished in the last 7 local days) and a "Last lesson saved" line (new words, reviews and mistakes, from `SessionActivity`). A learner with no finished lesson sees a first-visit state with one next step instead of zeros.

### 12.2 Alternative to test (from the tutor)

A Claude artifact page may be able to call the user's own connectors through the viewer's account. If that works, a personal dashboard could be an artifact that reads from Kioku. Treat it as a quick experiment in M3, not the plan of record.

---

## 13. Repository layout and conventions

One Go module, one binary with subcommands (`kioku serve`, `kioku migrate`, `kioku user create`, `kioku token rotate`, `kioku report`, `kioku export`).

> Changed by DEC-0046: `store.Exporter` (`internal/store/export.go`) is a separate read interface for `kioku report` and `kioku export`. A `Tx` from either store also implements it and the commands reach it with `store.AsExporter`; it is not part of `store.Tx`. `kioku seed-dev` (named in T3.2) was not built: the app tests seed their own data.

```text
kioku/
├── AGENTS.md                   # rules for any agent or contributor
├── CLAUDE.md                   # @AGENTS.md + Claude Code specifics
├── README.md
├── Makefile
├── go.mod / go.sum             # module github.com/thisizaro/kioku, go 1.27.2
├── .golangci.yml               # golangci-lint v2
├── Dockerfile
├── .dockerignore
├── .env.example
├── cmd/kioku/main.go           # subcommand dispatch; imports _ "time/tzdata"
├── migrations/                 # goose SQL files; embed.go exposes them as embed.FS
├── internal/
│   ├── config/                 # env loading + validation (fail fast)
│   ├── logging/                # slog JSON handler, Cloud Logging severity, redaction
│   ├── clock/                  # Clock interface; real and fixed implementations
│   ├── japanese/               # NormalizeSurface, NormalizeReading, KatakanaToHiragana, romaji
│   ├── srs/                    # FSRS scheduler config, rating map, card <-> row mapping, due ranking
│   ├── domain/                 # entities, errors (sentinels + KiokuError), pure rules: streak, mistakes, plan pace
│   ├── store/                  # repository interfaces
│   │   ├── postgres/           # pgx implementations (only package that imports pgx)
│   │   └── memstore/           # in-memory fakes for fast unit tests of app services
│   ├── app/                    # use-case services: Sessions, Words, Reviews, Mistakes, Profile, Plan, Progress, Context
│   ├── auth/                   # token generate/hash/resolve/rotate; middleware; oauth/ in M4
│   ├── mcpserver/              # NewServer, one file per tool, types.go, format.go, instructions.md (embedded)
│   ├── httpserver/             # routes, host check, body limits, rate limit, health, graceful shutdown
│   └── web/                    # dashboard handlers, templates/, static/ (M3)
├── test/
│   └── e2e/                    # full HTTP + MCP client tests against a real Postgres (build tag integration)
├── scripts/
│   ├── check-decisions.sh      # validates docs/decisions.jsonl (CI and pre-commit)
│   ├── decision.sh             # append / resolve / supersede entries safely
│   └── setup-repo.sh           # git hooks path, identity check
└── docs/
    ├── PRD.md  ARCHITECTURE.md  PLAN.md  decisions.jsonl
    └── runbooks/               # deploy, connect-claude, token-rotation, backup-restore (M3)
```

**Conventions** (consistent with the maintainer's other Go projects)

- Business logic never imports a database driver. `app` depends on `store` interfaces; only `store/postgres` imports pgx.
- Read configuration through `internal/config`, not `os.Getenv` scattered around.
- Every function that needs "now" takes a `clock.Clock` (or a `now time.Time` argument). All "today" math goes through `internal/domain` helpers with the user's `*time.Location`.
- Errors: stores return sentinel errors (`store.ErrNotFound`, `store.ErrDuplicate`); `app` wraps with context (`fmt.Errorf("record review %q: %w", word, err)`); `mcpserver` turns `*domain.KiokuError` into a user-facing `isError` result and logs unexpected errors with context. No silently ignored errors (errcheck is on). (Proposed change: DEC-0031; logs carry error types, never error text.)
- `context.Context` first in every exported function that does I/O.
- Tests: table-driven, stdlib `testing` only. Fakes for app tests; real Postgres for store and e2e tests behind `//go:build integration`, because fakes don't reproduce real database behaviour.
- A defect found and not fixed in the same change gets a failing test under the build tag `defect` (`TestDefect_...`), so the main suite stays green while the defect stays visible.
- Match the surrounding code: naming, comment density and structure.

**Makefile targets (create in T0.1):** `fmt`, `vet`, `lint`, `test` (unit, no Docker), `test-integration` (needs `DATABASE_URL`; in the dev container the compose `db` service), `cover` (enforces thresholds), `build`, `check` (fmt-check + vet + lint + test + build + govulncheck + check-decisions), `migrate-up`, `migrate-down`, `run`, `docker-build`.

---

## 14. Configuration

```go
// internal/config/config.go
type Config struct {
	Env              string        // KIOKU_ENV: development | test | production
	Port             int           // PORT, default 8080 (Cloud Run sets it)
	PublicBaseURL    string        // PUBLIC_BASE_URL, e.g. https://kioku-xxxx.us-central1.run.app
	AllowedHosts     []string      // ALLOWED_HOSTS, comma-separated
	DatabaseURL      string        // DATABASE_URL: Neon *pooled* URL (-pooler host), sslmode=require
	DatabaseURLDirect string       // DATABASE_URL_DIRECT: Neon direct URL, for migrations only (optional). As built: read by config.MigrationURL, not a field (DEC-0032)
	TokenPepper      string        // TOKEN_PEPPER: at least 32 chars
	SessionSecret    string        // SESSION_SECRET: dashboard cookie signing, at least 32 chars. Required in production; elsewhere a random one is made at start (sign-ins end on restart). DEC-0045
	DefaultTimezone  string        // DEFAULT_TIMEZONE, default Asia/Kolkata
	LogLevel         slog.Level    // LOG_LEVEL: debug | info | warn | error
	RateLimitPerMin  int           // RATE_LIMIT_PER_MIN, default 60
	ShutdownTimeout  time.Duration // SHUTDOWN_TIMEOUT, default 8s (proposed change: DEC-0024)
	// SPIKE_TOKEN existed in M0 only; T1.3 removed it.
	// M4
	GoogleClientID, GoogleClientSecret string
	AllowedEmails                      []string
}
```

`config.Load()` returns every problem at once (`errors.Join`) so a misconfigured deploy fails fast with one clear message.

> **Neon + pgx:** Neon's pooled endpoint runs PgBouncer in transaction mode. With pgx v5 set `config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec` (or `QueryExecModeSimpleProtocol`) so no prepared statements outlive a transaction. Keep `MaxConns` small (5). Run migrations against `DATABASE_URL_DIRECT`.

---

## 15. Deployment (Google Cloud Run + Neon Postgres)

> Changed by DEC-0049: Kioku is distributed free as a self-hosted setup: `compose.yaml` runs Postgres, a one-shot migrate service and the server, and Tailscale Funnel publishes port 8080 over https (`docs/runbooks/deploy.md`). The Cloud Run steps below are paused, not deleted. The repository is licensed Apache-2.0. `kioku doctor` checks a setup.

### 15.1 Topology

```mermaid
flowchart LR
    subgraph Anthropic["Anthropic cloud"]
        claude["Claude connector client<br/>160.79.104.0/21"]
    end
    subgraph GCP["Google Cloud project: kioku"]
        run["Cloud Run: kioku<br/>us-central1 · min 0 · max 3"]
        sm["Secret Manager"]
        ar["Artifact Registry<br/>(built by Cloud Build)"]
        logsvc["Cloud Logging"]
        budget["Budget alert"]
    end
    neon[("Neon Postgres<br/>US region near us-central1")]
    phone["Phone browser<br/>(dashboard)"]

    claude -- HTTPS --> run
    phone -- HTTPS --> run
    run -- "TLS, pooled" --> neon
    sm -. secrets .-> run
    ar -. image .-> run
    run -. logs .-> logsvc
```

**Region choice:** Claude calls the server from Anthropic's cloud, not from India. Put Cloud Run in `us-central1` (its free tier is based on us-central1 pricing) and Neon in a nearby US region. The dashboard from India pays one long round trip per page, which is fine. **Measure in M0** (tool latency seen from Claude); if it's poor, try another region. (The maintainer's other projects run in asia-south1; that's a fine alternative if measurements favour it.)

**Cost:** Cloud Run's free tier includes 2 million requests per month plus monthly vCPU-second and GiB-second allowances. Neon's Free plan gives 100 CU-hours of compute per project per month and 1 GB of storage, and scales to zero after 5 minutes idle. Personal use fits in both, and GCP credits cover anything extra. **Set a $5 budget alert anyway.** (Re-check both pricing pages before deploying; free tiers change.)

**Cold starts:** a static Go binary starts in milliseconds; the first call after idle mostly pays for Cloud Run instance start plus a Neon wake-up. Acceptable for `start_session`. If it feels slow in voice mode, try `--cpu-boost` first, then `--min-instances 1` (paid idle time, covered by credits).

### 15.2 One-time setup

```bash
# 0) Variables
export PROJECT_ID=kioku-<suffix>  REGION=us-central1  SA=kioku-run

# 1) Project + APIs
gcloud projects create $PROJECT_ID && gcloud config set project $PROJECT_ID
gcloud billing projects link $PROJECT_ID --billing-account <BILLING_ACCOUNT_ID>
gcloud services enable run.googleapis.com cloudbuild.googleapis.com \
  artifactregistry.googleapis.com secretmanager.googleapis.com

# 2) Runtime service account (least privilege)
gcloud iam service-accounts create $SA --display-name "Kioku Cloud Run"

# 3) Neon: create project "kioku" in a US region; copy the POOLED and DIRECT connection strings.

# 4) Secrets
printf %s "$DATABASE_URL"            | gcloud secrets create kioku-database-url  --data-file=-
printf %s "$(openssl rand -hex 32)"  | gcloud secrets create kioku-token-pepper  --data-file=-
printf %s "$(openssl rand -hex 32)"  | gcloud secrets create kioku-session-secret --data-file=-
for s in kioku-database-url kioku-token-pepper kioku-session-secret; do
  gcloud secrets add-iam-policy-binding $s \
    --member "serviceAccount:$SA@$PROJECT_ID.iam.gserviceaccount.com" \
    --role roles/secretmanager.secretAccessor
done

# 5) Budget alert: Console > Billing > Budgets & alerts > $5/month, alerts at 50/90/100 %.
```

### 15.3 Deploy

```bash
# migrations first, against the DIRECT url (from a laptop or CI)
DATABASE_URL=$DATABASE_URL_DIRECT go run ./cmd/kioku migrate up

gcloud run deploy kioku --source . --region $REGION \
  --service-account $SA@$PROJECT_ID.iam.gserviceaccount.com \
  --allow-unauthenticated \
  --set-secrets DATABASE_URL=kioku-database-url:latest,TOKEN_PEPPER=kioku-token-pepper:latest,SESSION_SECRET=kioku-session-secret:latest \
  --set-env-vars KIOKU_ENV=production,LOG_LEVEL=info,PUBLIC_BASE_URL=https://<service-url>,ALLOWED_HOSTS=<service-host> \
  --min-instances 0 --max-instances 3 --cpu 1 --memory 256Mi \
  --concurrency 40 --timeout 60s --cpu-boost
```

`--allow-unauthenticated` is required because Claude must reach the endpoint publicly; authentication happens inside the app (section 11). The service URL is unknown on the first deploy, so deploy once, then redeploy with the correct `PUBLIC_BASE_URL` and `ALLOWED_HOSTS`.

### 15.4 Dockerfile

> Proposed changes: DEC-0023 (version as a build argument) and DEC-0024 (production by default).

```dockerfile
FROM golang:1.27.4-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
RUN go build -trimpath -ldflags="-s -w -X main.version=$(git describe --tags --always 2>/dev/null || echo dev)" \
    -o /out/kioku ./cmd/kioku

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/kioku /kioku
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/kioku", "serve"]
```

Templates, static files, migrations and the instructions text are embedded, and `time/tzdata` is linked in, so the image needs nothing else.

### 15.5 Connect it to Claude

1. `kioku user create --name "Aranya" --tz Asia/Kolkata` (run locally with `DATABASE_URL` pointing at Neon) prints the **connector URL** (`https://<host>/mcp/u/<token>`) and a **dashboard token**. Store both in a password manager.
2. In Claude: **Customize > Connectors > Add custom connector**. Name it `Kioku`, paste the URL, choose **No sign-in**.
3. Under the connector's tool permissions, set Kioku's tools to **Always allow** so voice lessons don't stop for approval prompts.
4. Start a new chat (or voice chat) with the connector enabled and say "Let's practise Japanese."

### 15.6 Portability later

Kioku is one static binary in a distroless image that needs `DATABASE_URL` and secrets, so it runs anywhere that runs containers (Render, Fly.io, GKE with the maintainer's existing Helm chart pattern). Move by deploying the same image, copying env vars and pointing the Claude connector at the new URL. The database stays on Neon.

---

## 16. Testing strategy

### 16.1 Tiers

| Tier | How | What |
|---|---|---|
| Unit | `make test` (`go test ./...`, no Docker, seconds) | `japanese`, `srs`, `domain` rules (streak, mistakes, pace), `config`, `auth` token logic, `app` services against `memstore` fakes, `mcpserver` validation and formatting |
| Store | `make test-integration` (`-tags integration`, real Postgres) | every `store/postgres` method, constraints, unique-violation handling, transactions and rollback |
| End to end | `make test-integration` | full HTTP server + MCP client (`mcp.NewClient` with `StreamableClientTransport` against `httptest.NewServer`) calling every tool on a migrated database |
| Contract | unit | golden file of the tool list (names, descriptions, input and output schemas) in `testdata/tools.golden.json`; update with `-update` flag only on purpose |
| Manual protocol | MCP Inspector (`npx @modelcontextprotocol/inspector`) | instructions visible, tools listed, sample calls |
| Acceptance | real Claude (web, mobile, voice) | scripted lessons (16.5) |

Coverage gates (`make cover`): `internal/domain`, `internal/srs`, `internal/japanese` and `internal/app` at **85 % or more** statements; whole module at **75 % or more**. Measured with `go test -coverpkg=./internal/... -coverprofile`. Never lower them.

### 16.2 Test harness

- `internal/clock`: `clock.Fixed(t)` for deterministic time, including IST edge times.
- Integration tests read `DATABASE_URL` (in the dev container: `postgres://kioku:kioku@db:5432/kioku_test?sslmode=disable`). Each test package creates its own schema or a fresh database from a template, runs goose migrations, and drops it at the end, so packages can run in parallel without interfering.
- `test/e2e/harness.go`: builds the real `http.Handler` with a test config and a seeded user, starts `httptest.NewServer`, connects an MCP client to `/mcp/u/<token>`.

### 16.3 Must-have test cases

**Time and streaks**
- [ ] 2026-12-08 23:50 IST and 2026-12-09 00:10 IST give different `local_date`s although both are on the same UTC date.
- [ ] A card due at 2026-12-09 01:00 IST is due "today" at 2026-12-09 00:05 IST and not due at 2026-12-08 23:55 IST.
- [ ] A streak stays alive at 2026-12-09 20:00 IST with practice on 12-08 but not yet 12-09; it breaks once 12-10 begins.
- [ ] Practice-day threshold: a 3-minute session with 0 reviews and 0 words doesn't count; 3 reviews do.

**SRS**
- [ ] New word: first review date is tomorrow (local), not today.
- [ ] recalled maps to Good, recalled_with_hint to Hard, failed to Again; Easy is never produced.
- [ ] A second review of the same word in the same session goes to `duplicates` and leaves the card unchanged.
- [ ] Due selection is ordered by retrievability, capped, and `due_total` counts everything.
- [ ] An unknown word in `record_reviews` goes to `unknown` without failing the call.

**Words**
- [ ] `「探す。」` and `探す` normalise to the same key; adding both increments `encounters`.
- [ ] Search finds 食べる by `食べる`, `たべる`, `タベル`, `taberu` and `eat`.
- [ ] A search for `%` doesn't match everything.

**Sessions**
- [ ] `start_session` twice within 90 minutes resumes the same session.
- [ ] A session idle for over 3 hours is auto-closed on the next `start_session`, with correct minutes.
- [ ] `end_session` without `session_id` and without `start_session` creates an implicit session, saves and closes it.
- [ ] `end_session` with new_words + reviews + mistakes is atomic: an injected failure rolls everything back.
- [ ] `end_session` twice is idempotent (no duplicate reviews; summary updated).

**Mistakes, profile, plan**
- [ ] The full state machine path: active, improving, fixed, active again (relapse).
- [ ] `correct_use` on an unknown key is ignored.
- [ ] Teaching notes over 2,000 characters return an error suggesting `teaching_notes_replace`.
- [ ] An invalid time zone is rejected.
- [ ] `set_course_plan` with an existing plan and `replace_existing=false` returns an error; with `true` the old plan is archived.
- [ ] `unit_completed` advances the current unit, and pace is computed correctly.

**Security**
- [ ] Missing, unknown or revoked token: 401.
- [ ] User A's token never returns user B's words (seed two users).
- [ ] Wrong `Host` header: 403.
- [ ] Request body over 256 KB: 413.
- [ ] Logs never contain the raw token (capture slog output in the test).

### 16.4 MCP Inspector checks

```bash
make run                                      # http://localhost:8080
npx @modelcontextprotocol/inspector           # connect to http://localhost:8080/mcp/u/<dev-token>
```

Check that the instructions are visible on initialize; nine tools (by M3) are listed with titles, descriptions and annotations; each tool returns structured content and text; validation errors are readable.

### 16.5 Claude acceptance scripts (run by the maintainer after each milestone)

| # | Script | Pass criteria |
|---|---|---|
| A1 | New text chat on the web: "Let's practise Japanese." | `start_session` is called before the first teaching reply; Claude mentions the streak or last lesson correctly. |
| A2 | Learn 3 new words, then say "that's all for today." | `end_session` called with the 3 words, a summary and next_plan; the dashboard or DB shows them due tomorrow. |
| A3 | Next day, **voice mode on phone**: "Japanese time!" | `start_session(mode:"voice")` works with no approval prompt (tools set to Always allow); Claude quizzes yesterday's words by production. |
| A4 | In text, "Have I learned 探す?" | `search_words` called; the answer is correct. |
| A5 | Make the same particle mistake twice in a lesson | Logged once as a pattern with count 2 (M2); next lesson's warm-up targets it. |
| A6 | Close the app mid-lesson without saying bye | The next `start_session` auto-closes the old session; nothing crashes; Claude still has last lesson's context. |
| A7 | "How am I doing?" | `get_progress` called; numbers match the dashboard (M3). |
| A8 | "Let's make a 3-month plan for basic conversation." | Claude proposes units, waits for agreement, calls `set_course_plan`; `start_session` then shows week 1 (M3). |

Record results in `docs/PLAN.md` under "Acceptance runs" with the date, client, model and notes.

---

## 17. Observability and operations

- **Logs:** `slog.NewJSONHandler` with `ReplaceAttr` mapping `level` to Cloud Logging's `severity` and `msg` to `message`.
- **Per tool call, one line:** `tool_call` with `tool`, `user_id`, `session_id`, `ok`, `duration_ms` and counts. This shows when Claude skipped `end_session`. Implement it once as a wrapper around every tool handler.
- **Endpoints:** `GET /healthz` (process alive, no DB) and `GET /readyz` (DB ping with a 2-second timeout).
- **Graceful shutdown:** on SIGTERM, `http.Server.Shutdown` with `SHUTDOWN_TIMEOUT`, then close the pgx pool.
- **Weekly self-check** (`kioku report`, M3): sessions closed without `end_session` (`auto_closed`), tool error rate, average tool latency. This tracks success metric 2.
- **Backups:** Neon keeps a point-in-time restore window (check the plan's limit). `kioku export --user <id>` writes a full JSON export; run it weekly by hand in v0.

> Settled by DEC-0046: `kioku report [--days N]` (default 7) counts finished lessons per learner by local date: saved by `end_session` against `auto_closed` (the share is rounded down, so 89.6 % never reads as the 90 % target), minutes, words added, reviews and open patterns. It prints no learner text. Tool error rate and latency exist only in the logs, so it prints the Cloud Logging filter `jsonPayload.message="tool_call"` (the logger renames `msg` to `message`).
> Settled by DEC-0046: `kioku export --user <id> [--out file]` writes one JSON document with `format` `kioku-export`, `format_version` 1, database column names, RFC 3339 UTC timestamps and `null` for unset values, to stdout or a 0600 file created only after the whole document is built. Tokens and their hashes are left out. `format_version` grows when a field changes meaning or goes away; new fields may appear without it. Runbooks: `docs/runbooks/backup-restore.md`.
- **Later (M5+):** OpenTelemetry traces and metrics (the maintainer already runs Prometheus, Grafana, Loki and contributes to Jaeger), only if Cloud Logging stops being enough.
- **Incident basics:** if Claude says it couldn't save, check Cloud Run logs for `tool_call ok=false`, fix it, and ask Claude to call `end_session` again with the lesson summary from the chat. Log the incident in `docs/decisions.jsonl`.

---

## 18. Milestones and roadmap

```mermaid
gantt
    title Kioku roadmap (indicative)
    dateFormat  YYYY-MM-DD
    axisFormat  %d %b
    section Build
    M0 Spike: hello MCP on Cloud Run + voice test   :m0, 2026-12-05, 1d
    M1 Core memory (words, SRS, sessions)           :m1, after m0, 8d
    Dogfood M1                                      :d1, after m1, 7d
    M2 Learner model (mistakes, profile, onboarding):m2, after d1, 5d
    Dogfood M2                                      :d2, after m2, 10d
    M3 Course plan, progress, dashboard             :m3, after d2, 10d
    M4 OAuth + friends                              :m4, after m3, 10d
    M5 Extras (MCP App flashcards, Anki export)     :m5, after m4, 14d
```

| Milestone | Outcome | Exit criteria |
|---|---|---|
| **M0: Spike** | De-risk the platform. | A one-tool server (`ping` returning the time) on Cloud Run, connected as a custom connector, works in web, mobile text **and mobile voice**; "Always allow" removes the prompts; latency noted. |
| **M1: Core memory** | Real lessons get saved and scheduled. | `start_session`, `add_words`, `record_reviews`, `search_words`, `end_session` work; tests pass; deployed; acceptance A1 to A4 and A6 pass. |
| **M2: Learner model** | Lessons adapt to the learner. | `log_mistakes`, `update_profile`, onboarding, teaching notes and quirks in context; instructions tuned; A5 passes; 10 days of use with 90 % or more of lessons saved. |
| **M3: Plan and progress** | Structure and visibility. | `set_course_plan`, `get_progress` and the dashboard live; A7 and A8 pass; the 12-week plan created. |
| **M4: Friends** | Others can use it safely. | OAuth with Google sign-in, email allowlist, per-user isolation tests, onboarding for a second user; the URL-token route removed. |
| **M5: Extras** | Depth. | Pick from the backlog. |

**M5+ backlog (unordered):** MCP App flashcard deck inside the chat (spike first: confirm it renders for a custom connector on web, desktop and mobile; Claude computes the `ui.domain` sandbox origin from the server URL); Anki export (TSV of word, reading, meaning, example) for kanji drilling; kanji tracking with JLPT tags; recognition cards; FSRS parameter optimisation from `review_logs` after 1,000+ reviews; weekly summary as a scheduled task; streak freeze; other languages; OpenTelemetry.

---

## 19. Task breakdown

Each task is sized for one focused agent session. Work in order. Each task ends with `make check` green and a commit on the milestone branch. Tasks marked **[human]** can't be done by the agent; it records them in `docs/PLAN.md` under "Needs the maintainer" and moves on.

### M0: Spike (branch `m0-spike`)

- **T0.1 Scaffold.** `go mod init github.com/thisizaro/kioku`, `go 1.27.2`; `cmd/kioku` with `serve` subcommand; `internal/config`, `internal/logging`, `internal/httpserver` with `GET /healthz`, host check and graceful shutdown; Makefile targets from section 13; `.golangci.yml`; `.env.example`; README stub.
  *Done when:* `make check` passes; `go run ./cmd/kioku serve` answers `/healthz` with `{"ok":true}`; SIGTERM shuts down cleanly (test).
- **T0.2 Hello MCP.** Stateless `mcp.NewStreamableHTTPHandler` at `/mcp/u/{token}`. For the spike, compare the token to `SPIKE_TOKEN` (constant-time). One tool `ping` returning `{now_utc, now_ist}`; placeholder instructions.
  *Done when:* an e2e test with the Go MCP client lists `ping`, calls it and sees the instructions; a wrong token gets 401.
- **T0.3 Dockerfile.** Per section 15.4, plus `.dockerignore` and a `make docker-build` target.
  *Done when:* the image builds where Docker is available (otherwise record "verify docker build" under Needs the maintainer), and the README documents running it.
- **T0.4 [human] Deploy and test in Claude.** Deploy to Cloud Run, add the connector, try web text, mobile text and **mobile voice**, set Always allow, note latency in `docs/PLAN.md`.

### M1: Core memory (branch `m1-core-memory`, from `m0-spike`)

- **T1.1 Clock, errors, logging details.** `internal/clock`, `internal/domain` error types, slog redaction of `/mcp/u/<token>` with a test, `tool_call` log wrapper.
- **T1.2 Database.** Migration `00001_core.sql` (users, learner_profiles, api_tokens, sessions, words, cards, review_logs), goose embedding, `kioku migrate up|down|status`, pgx pool with the Neon settings from section 14, `store` interfaces, integration test harness.
  *Done when:* migrations apply and roll back on the compose Postgres; a store smoke test passes under `-tags integration`.
- **T1.3 Tokens and users.** `internal/auth` (generate, HMAC hash, resolve, rotate, revoke), `kioku user create` and `kioku token rotate`, the auth middleware putting the user id in the context; replace the spike token.
  *Done when:* unit tests cover hash, resolve and revoke; the subcommand prints the connector URL once.
- **T1.4 Time and normalisation.** Local-day helpers in `internal/domain` and `internal/japanese` (section 9.1).
  *Done when:* all section 16.3 time and normalisation cases pass.
- **T1.5 SRS core.** `internal/srs`: scheduler config, rating map, card and row mapping, due ranking (section 9.2).
  *Done when:* SRS tests pass, including retrievability ordering and "new word due tomorrow".
- **T1.6 Sessions and streaks.** `app.Sessions` (resolve, open or resume, auto-close, close) and streak rules, with `memstore` and Postgres implementations.
  *Done when:* resume, auto-close, implicit-session and streak tests pass on both tiers.
- **T1.7 Words and reviews.** `app.Words` (upsert, search) and `app.Reviews` (record with dedupe via the unique index and savepoints).
  *Done when:* duplicate, unknown and encounter tests pass on both tiers.
- **T1.8 Context bundle and formatting.** `app.Context` builds the `start_session` output (course and mistakes empty for now); `mcpserver/format.go` renders the compact text (section 8.3 example).
  *Done when:* a golden test of the text output for a seeded user passes.
- **T1.9 MCP tools.** `start_session`, `add_words`, `record_reviews`, `search_words`, `end_session` with types and `Validate()` (sections 8.2 to 8.7), annotations, error mapping and the log wrapper. `end_session` in one transaction.
  *Done when:* e2e tests for every tool pass, plus the atomicity and idempotency tests.
- **T1.10 Instructions v1 and contract golden.** `instructions.md` from section 10 (without M2/M3 parts); golden test of the tool list.
- **T1.11 [human] Deploy and acceptance.** Migrate Neon, deploy, create the real user, connect Claude, run A1 to A4 and A6, then use it daily for a week.

### M2: Learner model (branch `m2-learner-model`, from `m1-core-memory`)

- **T2.1** Migration `00002_learner_model.sql` (as built `00003_learner_model.sql`, DEC-0040) (mistake_patterns, mistake_events); state machine (section 9.5) with tests.
- **T2.2** `log_mistakes` tool; mistakes in `end_session`; `focus_mistakes` and `known_pattern_keys` in `start_session`.
- **T2.3** `update_profile` (section 8.9): time-zone validation, dated note appends, the 2,000-character guard, `onboarded_at`; `profile_updates` in `end_session`; `onboarding_needed` in `start_session`.
- **T2.4** Instructions: mistakes, notes, quirks and onboarding sections; golden updated.
- **T2.5 [human]** Run A1 to A6; 10 days of real use with 90 % or more of lessons saved (check with `kioku report` once it exists, or a SQL query on `sessions.status`).

### M3: Plan, progress, dashboard (branch `m3-plan-progress`, from `m2-learner-model`)

- **T3.1** Migration `00003_course_plan.sql` (as built `00004_course_plan.sql`, DEC-0040); plan rules (current unit, pace, set, complete) with tests; `set_course_plan`; `course` in `start_session`; `unit_completed` in `end_session`; words and sessions linked to the current unit.
- **T3.2** `app.Progress` + `get_progress` (section 8.11) with tests on seeded data (`kioku seed-dev`, development only; not built, the app tests seed their own data).
- **T3.3** Dashboard shell: login and logout with a signed cookie, layout, CSS, `/app` Today page.
- **T3.4** Dashboard pages: words (search and filters), mistakes, plan, sessions with sparklines.
- **T3.5** `kioku report` and `kioku export`; runbooks in `docs/runbooks/`.
- **T3.6** Instructions: course plan and progress sections.
- **T3.7 [human]** Run A7 and A8; create the real 12-week plan with Claude; try the artifact-dashboard experiment (section 12.2) if curious.

### M4: OAuth and friends (branch `m4-oauth`)

- **T4.1** Spike and decision: self-hosted authorization server vs hosted provider.
- **T4.2** OAuth per section 11.3 (metadata endpoints, `/authorize` with Google OIDC, consent page, `/token` with PKCE and rotating refresh, DCR `/register`, CIMD support, `auth.RequireBearerToken` on `/mcp`).
- **T4.3** Email allowlist, per-user onboarding, isolation tests, dashboard login with Google; remove `/mcp/u/{token}` after migrating the maintainer's connector.
- **T4.4 [human]** Test with Claude web, mobile and Claude Code (loopback redirect).

---

## 20. Risks and open questions

| # | Risk / question | Likelihood | Impact | Mitigation |
|---|---|---|---|---|
| R1 | Voice mode can't call a **custom** connector's tools, or asks for approval every time | Medium | High | M0 tests it first. Set tools to Always allow. Fallback: talk in voice, then switch to text and say "save this lesson". |
| R2 | Claude forgets to call `end_session` | Medium | High | One-call design, strong instructions, implicit sessions, auto-close keeps partial data; `kioku report` tracks it. |
| R3 | Inconsistent grading by Claude | Medium | Medium | Three-way grading with explicit rules; FSRS tolerates noise; pass rate visible on the dashboard. |
| R4 | Speech-recognition errors pollute mistake logs | High | Medium | Transcription quirks in the profile; instructions exclude them. |
| R5 | URL token leaks (logs, screenshots) | Low | Medium | Rotate command; private logs; OAuth in M4 before sharing. |
| R6 | Tool output too large for the context | Low | Medium | Caps (15 due items, 3 mistakes, 20 keys); terse text; golden test asserts the text stays under about 1,500 characters for the seeded user. |
| R7 | Cold-start latency in voice | Low | Low | Static Go binary; `--cpu-boost`; `min-instances 1` if needed. |
| R8 | Free plan allows one custom connector | n/a | Low | Kioku is that one connector. |
| R9 | Go MCP SDK API changes | Low | Medium | Pin the version; golden contract test; read release notes before upgrading. |
| R10 | Free-tier terms change (Neon, Cloud Run) | Low | Low | Standard Postgres and containers; export command; move with credits if needed. |
| R11 | Homographs collide on `surface_norm` | Low | Low | Accept for now; later key on `(surface_norm, reading_norm)`. |
| R12 | MCP App rendering for custom connectors (M5) | Unknown | Low | Spike before building. |

**Open questions**

1. Does Claude reliably pass `session_id` back in long voice chats? (If not, rely on implicit resolution.)
2. Is 10 the right voice review cap? Tune from real lessons.
3. Should woven reviews of mature words count less? They already map to Good; revisit after a month.
4. Does an artifact dashboard (section 12.2) make the SSR dashboard unnecessary?

---

## 21. Decision summary

The maintaineritative record is `docs/decisions.jsonl` (DEC entries seeded from this table). Later changes are logged there, not here.

| Decision | Alternatives considered | Reason |
|---|---|---|
| Claude teaches; the server only remembers and schedules; no LLM calls server-side | Server-side LLM; client-side skill only | Zero cost, works on every Claude surface |
| Remote MCP server as a Claude custom connector | Skill file; artifact with storage | Only option that gives a fresh chat (including voice on mobile) context and write access |
| Go with the official MCP Go SDK, stdlib `net/http`, `slog` | TypeScript SDK; mcp-go; frameworks | The maintainer's language and conventions; official SDK has OAuth helpers |
| Stateless Streamable HTTP | Stateful sessions | Scale to zero, multi-instance friendly |
| Postgres on Neon free, pgx, goose, hand-written SQL behind interfaces | Firestore; Cloud SQL; GORM; sqlc | SQL fits the queries; $0 idle; matches existing projects |
| FSRS (go-fsrs v4), no short-term steps, retention 0.9, max interval 365 days | SM-2; session buckets | Accurate scheduler; day-granular reviews fit conversation |
| Three-way grading (recalled / with hint / failed) to Good / Hard / Again; never Easy | Free 1 to 4 rating | More consistent model grading |
| Words keyed by normalised text; upserts; once-per-session review dedupe | ID-based API | Claude knows the word, not an ID; idempotency |
| One-call `start_session` / `end_session`, optional mid-lesson tools | Granular calls only | Robust to forgotten calls; fast in voice |
| Teaching protocol in MCP server instructions | Separate skill | Ships with the connector |
| v0 auth = secret URL token; M4 = OAuth 2.1 + Google with CIMD/DCR | OAuth from day one; request headers (beta) | Fastest path for one user; OAuth before sharing |
| Learner time zone for all day math | UTC days | Prevents the IST day flip at 05:30 |
| SSR dashboard with `html/template` | SPA; artifact | No build step, minimal code |
| Cloud Run us-central1; distroless image | GKE; Render; asia-south1 | Credits, free tier, scale to zero; calls come from Anthropic's cloud |

---

## 22. Appendix

### 22.1 MCP concepts you'll learn building this

| Concept | Where in Kioku |
|---|---|
| Tools with input and output schemas, structured content | All tools (section 8) |
| Tool annotations | Section 8.1 |
| Server instructions | Section 10 |
| Streamable HTTP, stateless servers | Sections 5.5 and 6.2 |
| Host-header validation (DNS rebinding) | Section 11.4 |
| Remote connectors in Claude, tool permissions | Section 15.5 |
| OAuth 2.1 for MCP: protected resource metadata, PKCE, DCR, CIMD, refresh rotation | Section 11.3 (M4) |
| MCP Apps (interactive UI in chat) | M5 |
| Testing with MCP Inspector and the Go MCP client | Section 16 |

### 22.2 Example tool exchange

`end_session` request from Claude after a voice lesson:

```json
{
  "summary": "Voice lesson on hobbies. Reviewed 8 words (6 recalled, 1 with hint, 1 failed). Roleplayed talking about anime with a new friend. Better with が + 好き today.",
  "mode": "voice",
  "new_words": [
    { "word": "主人公", "reading": "しゅじんこう", "meaning": "main character", "example_ja": "アスタは主人公です。" },
    { "word": "強い", "reading": "つよい", "meaning": "strong", "part_of_speech": "i_adj" }
  ],
  "reviews": [
    { "word": "探す", "result": "recalled", "mode": "production" },
    { "word": "便利", "result": "recalled_with_hint", "mode": "production" },
    { "word": "毎日", "result": "recalled", "mode": "woven" },
    { "word": "趣味", "result": "failed", "mode": "production" }
  ],
  "mistakes": [
    { "pattern_key": "particle-ga-with-suki", "category": "particle", "kind": "correct_use" },
    { "pattern_key": "particle-ni-vs-de", "category": "particle", "kind": "error",
      "wrong": "公園に遊びます", "right": "公園で遊びます" }
  ],
  "next_plan": "Practise 〜から for reasons with anime examples; re-review 趣味.",
  "good_sentences": ["アスタは強いから、好きです。", "毎日コードを書きます。"],
  "longest_japanese_stretch_min": 4.5,
  "english_switches": 6,
  "profile_updates": { "transcription_quirks_add": ["'Asta' is often transcribed as 'ashita'"] }
}
```

Text result returned to Claude:

```text
Saved lesson (Tue 2026-12-08, 22 min, voice): 2 new words, 4 reviews, 2 mistake updates.
Streak 6 (longest 9). Due tomorrow: 9. particle-ga-with-suki: improving (1/3).
```

### 22.3 Glossary

| Term | Meaning |
|---|---|
| **MCP** | Model Context Protocol, the open standard Claude uses to call external tools |
| **Custom connector** | A remote MCP server added to a Claude account by URL |
| **FSRS** | Free Spaced Repetition Scheduler, a memory model that predicts forgetting and schedules reviews |
| **Retrievability (R)** | FSRS's estimated probability of recalling a card right now |
| **Stability (S)** | Days until R drops to 90 %; grows with successful reviews |
| **Production review** | The learner must say or write the Japanese from the meaning |
| **Woven review** | The learner uses a word correctly, unprompted, in conversation |
| **Lesson session** | A row in `sessions`: one practice conversation |
| **CIMD / DCR** | Client ID Metadata Document / Dynamic Client Registration: two ways an OAuth client (Claude) identifies itself to your server |

### 22.4 References

- Claude Help Center, *Get started with custom connectors using remote MCP*: https://support.claude.com/en/articles/11175166-get-started-with-custom-connectors-using-remote-mcp
- Claude docs, *Add a connector that isn't in the directory*: https://claude.com/docs/connectors/custom/add-unlisted
- Claude docs, *Authentication for connectors*: https://claude.com/docs/connectors/building/authentication
- Claude docs, *Get started with MCP Apps*: https://claude.com/docs/connectors/building/mcp-apps/getting-started
- Claude Help Center, *Use voice mode*: https://support.claude.com/en/articles/11101966-use-voice-mode
- MCP Go SDK: https://github.com/modelcontextprotocol/go-sdk
- go-fsrs: https://github.com/open-spaced-repetition/go-fsrs
- Cloud Run pricing: https://cloud.google.com/run/pricing
- Neon Free plan limits: https://neon.com/faqs/free-plan-limits-and-quotas
- Prior art, `13rianK/japanese-tutor` Claude Code skill: https://github.com/13rianK/japanese-tutor
