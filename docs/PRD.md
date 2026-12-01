# Kioku: Product Requirements

| | |
|---|---|
| **Product** | Kioku (記憶, "memory"): long-term memory for learning Japanese with Claude |
| **Owner** | Aranya Dutta (maintainer and first user) |
| **Status** | Approved for build, 2 December 2026 |
| **Related** | [ARCHITECTURE.md](ARCHITECTURE.md) (how), [PLAN.md](PLAN.md) (status), [decisions.jsonl](decisions.jsonl) (why) |

## 1. Problem

Speaking Japanese with Claude works: real conversation, gentle correction, new words in context. It doesn't last. A new chat, especially a voice chat on a phone, starts with no memory of what was taught. Words are never brought back at the right time, so they are forgotten. There is no plan from "I want basic conversation in 3 months" to weekly goals, no record of recurring mistakes, no notes on how this learner learns best, and no progress to look at.

Existing workarounds fall short. A Claude Code skill that keeps progress in a local markdown file only works on one computer and does its own scheduling arithmetic. An artifact notebook stores data but can't be read by a fresh chat at the start of a lesson. Anki schedules well but is separate from conversation.

## 2. Vision

> **Claude teaches. Kioku remembers.**

The learner opens any Claude chat on any device, in text or voice, says "Let's practise Japanese", and Claude already knows their level, goal, interests, how to pitch questions, which words are due today, which mistakes keep recurring, and what the last lesson planned. At the end, everything learned is saved and scheduled without the learner doing anything.

## 3. Users

- **Primary (now):** the maintainer. Beginner to early intermediate, in India (IST), goal of basic conversation in about 3 months, practises mostly by voice on the phone and sometimes by text on a laptop. Interests include anime (Black Clover, Naruto, Attack on Titan, Dr. Stone), coding and an internship in Bhubaneswar. Also wants to learn MCP by building this.
- **Later (M4):** a few friends, each with their own Claude account and their own data.

## 4. Goals and non-goals

**Goals**
- G1 Continuity in every chat, on every device, in text and voice, from one tool call.
- G2 Spaced repetition (FSRS) of words learned in conversation, reviewed mainly by production.
- G3 A learner model: teaching notes, interests, transcription quirks, recurring mistakes.
- G4 A course plan with weekly units, can-do statements and checkpoint conversations.
- G5 Progress visibility: streak, words, mistakes, plan, speaking metrics.
- G6 Zero AI cost: no LLM calls from the server.
- G7 Learning MCP properly.

**Non-goals (for now):** a standalone tutor app or chat UI; storing audio or doing speech recognition or text-to-speech; a public launch, billing or app stores; kanji stroke order or handwriting; a native mobile app.

## 5. User stories and acceptance criteria

Each story names its milestone. Acceptance criteria are what the product owner checks (tests or, where marked, the maintainer's acceptance runs in ARCHITECTURE section 16.5).

### US-1 Start a lesson anywhere (M1)
*As the learner, I want any new Claude chat to know where I left off, so I don't have to explain my progress.*
- AC-1.1 One tool call returns: profile, streak, last lesson summary and next plan, due words (capped), and stats.
- AC-1.2 Calling it again within 90 minutes resumes the same lesson instead of creating a new one.
- AC-1.3 "Today", "due today" and streaks follow the learner's time zone (IST): 23:50 and 00:10 local are different days.
- AC-1.4 [maintainer] In a new web chat and in mobile voice mode, Claude calls it before its first teaching reply (A1, A3).

### US-2 Review words at the right time (M1)
*As the learner, I want words I learned to come back just before I'd forget them, mostly as "how do you say...?" questions.*
- AC-2.1 Words due today are returned ordered by lowest retrievability first, capped (10 in voice, 15 in text by default), with the total due count.
- AC-2.2 A word introduced today is first due tomorrow.
- AC-2.3 Results recalled, recalled with a hint and failed reschedule the word with FSRS as Good, Hard and Again; Easy is never used.
- AC-2.4 Reviewing the same word twice in one lesson counts once.
- AC-2.5 Mature words are suggested for weaving into conversation instead of direct quizzing.

### US-3 Save new words without thinking about it (M1)
*As the learner, I want words taught in conversation to be saved and scheduled automatically.*
- AC-3.1 Saving a word that already exists doesn't duplicate it or reset its schedule; it counts another encounter.
- AC-3.2 Variants such as 「探す。」 and 探す are the same word.

### US-4 Finish a lesson in one step (M1)
*As the learner, I want everything from a lesson saved when I say goodbye, even in voice mode.*
- AC-4.1 One call saves summary, new words, reviews, mistakes (M2), next plan, good sentences, speaking metrics and profile updates (M2), atomically.
- AC-4.2 Calling it twice for the same lesson doesn't duplicate anything.
- AC-4.3 It works even if the lesson was never explicitly started.
- AC-4.4 A lesson abandoned without saving is closed automatically later and still counts toward the streak if it qualifies.

### US-5 Check whether I know a word (M1)
- AC-5.1 Search accepts kanji, kana (hiragana or katakana), romaji or English, and ranks exact matches first.

### US-6 Onboarding (M2)
*As a new learner, I want a short first conversation that sets my level, goal, deadline, interests and romaji preference.*
- AC-6.1 The context bundle says when onboarding is needed; one tool call saves the answers; an invalid time zone is rejected.

### US-7 Lessons adapt to me (M2)
*As the learner, I want Claude to remember how to teach me and what speech recognition gets wrong.*
- AC-7.1 Teaching notes, interests and transcription quirks are returned at lesson start and can be updated during or at the end of a lesson.
- AC-7.2 Teaching notes are capped at 2,000 characters; appends beyond that ask for a concise rewrite.

### US-8 Fix recurring mistakes (M2)
*As the learner, I want my recurring mistakes tracked until I've fixed them.*
- AC-8.1 Mistakes are patterns with a stable key, category, my own wrong sentence and the correction, and a count.
- AC-8.2 Three correct uses in a row mark a pattern fixed; a new error after that reopens it.
- AC-8.3 The top 3 active patterns are returned at lesson start.
- AC-8.4 [maintainer] The same particle mistake made twice in a lesson is logged once with count 2, and the next lesson targets it (A5).

### US-9 Follow a course plan (M3)
*As the learner, I want "basic conversation in 3 months" turned into weekly goals I can track.*
- AC-9.1 A plan of weekly units (situation, grammar points, target words, can-do statement, checkpoint) can be saved; replacing an existing plan requires explicit confirmation.
- AC-9.2 Lesson start includes the current unit, word progress for it, and pace (on track, ahead, behind).
- AC-9.3 A unit is completed only when the learner passes its checkpoint conversation.

### US-10 See my progress (M3)
- AC-10.1 Claude can answer "how am I doing?" with real numbers: practice days, minutes, words (total, mature, due), review pass rate, mistakes fixed, speaking metrics by week, plan progress.
- AC-10.2 A mobile-friendly dashboard shows today, words, mistakes, plan and lesson history, behind a login.

### US-11 Friends can use it (M4)
- AC-11.1 Sign in with Google through OAuth; only allowlisted emails; each user sees only their own data.

## 6. Functional requirements

| ID | Requirement | Milestone |
|---|---|---|
| FR-1 | Remote MCP server reachable over HTTPS, usable as a Claude custom connector, stateless Streamable HTTP | M0 |
| FR-2 | Server instructions that teach Claude the lesson protocol and grading rules | M1 |
| FR-3 | `start_session`, `add_words`, `record_reviews`, `search_words`, `end_session` per ARCHITECTURE section 8 | M1 |
| FR-4 | FSRS scheduling with day-level intervals, retention 0.9, maximum interval 365 days | M1 |
| FR-5 | Lesson sessions: resume within 90 minutes, implicit start, auto-close after 3 idle hours | M1 |
| FR-6 | Streaks per learner-local day with a practice threshold | M1 |
| FR-7 | Secret-URL token authentication; token creation and rotation commands | M1 |
| FR-8 | `log_mistakes` and the mistake state machine | M2 |
| FR-9 | `update_profile`, onboarding flag, teaching notes, interests, transcription quirks | M2 |
| FR-10 | `set_course_plan`, current unit and pace in the context bundle, unit completion | M3 |
| FR-11 | `get_progress` | M3 |
| FR-12 | Server-rendered dashboard with login | M3 |
| FR-13 | Data export and a weekly self-check report command | M3 |
| FR-14 | OAuth 2.1 (PKCE, DCR, CIMD) with Google sign-in and an email allowlist | M4 |

## 7. Non-functional requirements

| ID | Requirement |
|---|---|
| NFR-1 Cost | $0 per month beyond free tiers and existing GCP credits at personal-use volume. No LLM API calls. |
| NFR-2 Latency | Tool calls should feel instant in voice mode. Target and measured values are recorded only after M0 measurements (AGENTS.md rule 7). |
| NFR-3 Reliability | Every write tool is idempotent; `end_session` is atomic; abandoned lessons don't lose saved data. |
| NFR-4 Correctness of time | All day-based logic uses the learner's time zone. |
| NFR-5 Security | Tokens stored only as HMAC hashes; every query scoped to the authenticated user; input limits; host validation; rate limiting; no secrets or learner text in logs. |
| NFR-6 Privacy | Learner data is visible only to that learner. Export available. No third-party analytics. |
| NFR-7 Context economy | The lesson-start text stays compact (about 1,500 characters for a typical learner) so it doesn't crowd the conversation. |
| NFR-8 Maintainability | Layered Go code (handlers, app services, store interfaces), coverage gates (85 % on core packages, 75 % overall), lint clean, documented decisions. |
| NFR-9 Portability | One static binary in a container plus standard Postgres; moving hosts is a configuration change. |
| NFR-10 Operability | Structured logs with one line per tool call, health and readiness endpoints, graceful shutdown, config validated at startup. |

## 8. Success metrics (after 4 weeks of use)

| Metric | Target |
|---|---|
| Lessons where Claude called `start_session` first | 90 % or more |
| Lessons saved with `end_session` | 90 % or more |
| Review pass rate (recalled or with hint) | 80 to 90 % |
| Longest Japanese-only stretch per lesson | rising week over week |
| English switches per lesson | falling week over week |
| Practice days per week | 5 or more |

## 9. Release plan

| Release | Contents |
|---|---|
| M0 Spike | Hello-world MCP server on Cloud Run; verify custom connector, mobile and voice mode tool calls, latency |
| M1 Core memory | US-1 to US-5 |
| M2 Learner model | US-6 to US-8 |
| M3 Plan and progress | US-9, US-10 |
| M4 Friends | US-11 |
| M5 Extras | MCP App flashcards in chat, Anki export for kanji, kanji tracking, other languages |

## 10. Risks and assumptions

- Voice mode can use connected tools; custom connectors are assumed to work the same way. M0 verifies this first; the fallback is saving the lesson in text after a voice session.
- Claude may forget to call `end_session`; the one-call design, instructions, implicit sessions and auto-close reduce the impact, and the weekly report measures it.
- Claude's grading may be inconsistent; three-way grading and FSRS's tolerance for noise reduce the impact.
- Free-tier terms (Cloud Run, Neon) may change; the design stays portable.

## 11. Out of scope decisions already made

- Anki is not used for conversational vocabulary; it may be used later for kanji via an export (DEC-0015).
- No server-side LLM (DEC-0001).
