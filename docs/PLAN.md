# Kioku: Plan

Live checklist. Agents update the Status block and tick tasks as they finish them (commit hash and one line). Task details and "Done when" criteria are in [ARCHITECTURE.md](ARCHITECTURE.md) section 19.

## Status

| | |
|---|---|
| Current milestone | M4 Team improvements (trust, beginner start, free self-hosting) |
| Current task | M4 done and reviewed; startup strategy decided (DEC-0054); next build is gated on the maintainer's voice week |
| Current branch | `m4-team-improvements` (from `m3-plan-progress`) |
| Last green `make check` | 2026-12-09 ~08:30 IST, with `make cover` (unit plus integration), on 1a9f467 |
| Last updated | 2026-12-09 ~10:30 IST |

## Morning report

Overnight 2026-12-09, from 04:16 IST. The maintainer handed product direction to a five-person team (Vikram, product engineer and ex-teacher; Tanaka-sensei, Japanese teacher; Sam, beginner learner; Mei Lin, product designer; Dev Rao, distribution engineer). The lead (Claude) builds; the team oversees and reviews. Full discussions, word for word: `.team/2026-12-08-first-panel.md`, `.team/2026-12-09-startup-team.md` and `.team/2026-12-09-startup-strategy.md` (git-ignored, local only).

**What the team decided (DEC-0048, DEC-0049).** Trust before growth. M4 in order:

1. Lessons never get lost: save during voice lessons too, "last lesson saved at" in start_session and on Today.
2. A 60-second first lesson ("Can you read hiragana?") and a four-unit kana starter plan.
3. Honest grading: a mistake is fixed only after correct uses on three different days; store the learner's answer with each review; warn when the pass rate stays above 95 percent.
4. Today page and login a learner can act on: speaking minutes big, streak small, a first-visit state, no CLI commands on the login page.
5. Run it free: one `docker compose up` plus Tailscale Funnel; Apache-2.0 licence.
6. `kioku doctor`, if time allows.

Deferred by the team: Google sign-in, nudges (Sam wants them right after M4), hosted Render plus Neon, release pipelines, shareable cards. Never: a pronunciation score (Kioku cannot hear audio).

**Built so far**

- [x] M4.1/M4.2 instructions: save during the lesson in every mode and say "Saved.", never resend a logged mistake, 60-second first lesson, kana starter plan, strict grading, no pronunciation judgements. b615105
- [x] M4.5 free self-hosting: `compose.yaml` (Postgres, one-shot migrate, server), Tailscale Funnel runbook in docs/runbooks/deploy.md (Cloud Run marked paused), Apache-2.0 LICENSE, README "Use it". Timed once: 77 s from `docker compose up` to a created user and green health checks. f010f3e
- [x] M4.3 a mistake is fixed only after correct uses on three different local days, once per lesson (migration 00005). 7d8172a, DEC-0050
- [x] M4.1 start_session says when the last lesson was saved and what it saved. 451635d, DEC-0050
- [x] M4.4 Today page: "Speaking this week" is the headline, streak small, "Last lesson saved ..." line, a はじめまして first visit with one next step instead of zeros; login copy without CLI commands. bb6ff1d (app part in 451635d), DEC-0051
- [x] M4.3b reviews carry the learner's own answer (migration 00006); start_session warns when over 95% of 14 days of reviews were recalled; the weekly report lists 5 answers to check. 3687c1d, 6d96a90, 7760531, DEC-0052
- [x] M4.6 `kioku doctor`: checks configuration, the public address, the database and migrations, and `/healthz`, and says what to do next for each problem; never prints secrets. 93f8e39. Process note: its tests were written alongside the code, not proven red first.
- [x] "Changed by DEC" notes in ARCHITECTURE (7.2, 9.5, 8.x tool contracts, 12.1, 15). 571f573

**Team reviews of this chunk** (full text in `.team/2026-12-09-startup-team.md`):
- Tanaka-sensei (instructions): four important findings, all fixed in d0e14c8: checkpoints reuse earlier grammar; a failed checkpoint logs a pattern only if the error repeats; the 95% warning tells Claude what to do; a fixed monthly task for month-to-month comparison. Minors applied too (katakana shown, not tested, until unit 4; suggest a real person monthly).
- Mei Lin (dashboard and first run): fixed in 3132119, d0e14c8 and c99f38a: first visit has no dead-end cards; Claude saves the kana plan in the first lesson; big number with a small label, "No speaking yet this week" at zero; the saved line drops zero counts and says "today 19:42"; login hint points to a new README "Token rotation" section; "Use it" moved to the top of the README. Still open: her full stopwatch (clone to the first "Saved.") needs a Tailscale account and a real lesson, so it is in "For you in the morning".

- Dev Rao (self-hosting): fixed in 1699184: generate secrets in WSL or Git Bash on Windows; a real POSTGRES_PASSWORD; protect `.env` (chmod 600, not in synced folders, copy the pepper first); back up with `pg_dump` before every update, with restore steps. The dump and restore were run once on a throwaway stack: a user created before the dump was present after `down -v` and `pg_restore`.
- Vikram (whole branch): "built honestly; all six items shipped in ranked order; every deferral held". His four important findings: the answer evidence was optional and unchecked, so start_session now warns when fewer than half of 14 days of reviews carry an answer (b1384e3); the report sample is spread across lessons and shows "answers given N of M" (2827b9f); a mistake error resent in the same lesson is ignored by the server, not just by instruction (dfef525); and the voice-save pause is untested on a real phone (yours, item 2 below). Doctor regression test written red first (1a9f467). DEC-0053.

**Startup strategy (DEC-0054, discussed at the maintainer's request, 2026-12-09 morning).** Kioku stays a memory layer for Claude ("the honest notebook that lets Claude teach you Japanese like a teacher who remembers you"): no lessons, LLM calls or native app of our own. The dashboard becomes three web screens (Today, Proof, What I know) with a consented tutor share link; nudges go through a Telegram bot with content and no guilt; an MCP App later for text lessons. Nobody pays yet; learner hosting and tutor seats are hypotheses to test with real people. Stages, each gated on evidence: (1) voice week, (2) your 30 days with the same fixed task on day 1 and day 30, the stopwatch, a second MCP client test, the nudge and Proof page, (3) first outsiders only if day 30 beats day 1, (4) money only if people still practise and improve. Open: Sam wants the friends beta from week 3 of the 30 days; Vikram prefers web push over the bot. Because stage 2 starts only after your voice week, nothing new was built in this run.

**Next milestone, as the team set it (Vikram):** the gate is one week of real voice lessons on your phone with zero lost lessons, with answer coverage in that week's report. Nudges (Sam's ask) come after that gate, then Google sign-in for friends.

**Final gates on 1a9f467 (2026-12-09 ~08:30 IST):** `make check` green (lint, unit tests, build, govulncheck: no vulnerabilities, check-decisions OK with 67 entries); `make cover` (unit plus integration, all packages ok): domain 100%, srs 95.8%, japanese 100%, app 89.6%, total 88.5%. `make test-integration` was also green on c99f38a and in each builder's runs.

**Note on running gates here:** `govulncheck` lives in `~/go/bin`, which is not on the default PATH in this shell; `export PATH="$PATH:$HOME/go/bin"` first.

**For you in the morning**

1. Try it, with a stopwatch (Mei's test): from `git pull` to Claude saying "Saved." in your first lesson. Follow "Self-host with Docker and Tailscale Funnel" in docs/runbooks/deploy.md (needs a free Tailscale account), run `docker compose run --rm kioku doctor`, then add the connector in Claude ([connect-claude.md](runbooks/connect-claude.md)). Write the time under "Acceptance runs". Your existing local data is in the `kioku-local` Postgres on port 55432, not in the new compose stack; start fresh or ask for a migration step.
2. In a voice lesson, check the pauses when Claude saves mid-lesson are acceptable (Vikram: test before arguing about it).
3. Review proposed decisions DEC-0048 to DEC-0054 (DEC-0054 is the startup strategy) and incident INC-0014: `scripts/decision.sh list proposed`. The schema changes (migrations 00005 and 00006) were decided by the team under your delegation; they are the ones to look at first.
4. Open a pull request for `m4-team-improvements` (stacked on `m3-plan-progress`).

## Needs the maintainer

Steps only the maintainer can do, and questions an agent parked instead of deciding. Newest last. Each entry: what, why, exact commands, how to verify.

1. **[M0, T0.4] Deploy the spike and test it in Claude.** This is for the `m0-spike` branch; from `m1-core-memory` on, `SPIKE_TOKEN` is gone and the M1 deploy (T1.11) needs `DATABASE_URL`, `TOKEN_PEPPER` and `PUBLIC_BASE_URL` too. Use ARCHITECTURE 15.2 steps 0, 1, 2 and 5 only: M0 needs no Neon, no migrate step and none of those three secrets. Not run by the agent:

   ```bash
   printf %s "$(openssl rand -hex 32)" | gcloud secrets create kioku-spike-token --data-file=-
   gcloud secrets add-iam-policy-binding kioku-spike-token \
     --member "serviceAccount:$SA@$PROJECT_ID.iam.gserviceaccount.com" --role roles/secretmanager.secretAccessor
   # first deploy: the host is not known yet, so use a placeholder, then run it again with the real host
   gcloud run deploy kioku --source . --region $REGION --allow-unauthenticated \
     --service-account $SA@$PROJECT_ID.iam.gserviceaccount.com \
     --set-secrets SPIKE_TOKEN=kioku-spike-token:latest \
     --set-env-vars KIOKU_ENV=production,ALLOWED_HOSTS=placeholder.invalid \
     --max-instances 3 --memory 256Mi --timeout 60s --cpu-boost
   ```

   Verify: the health URL answers `{"ok":true}` (see item 5), and Claude can call `ping` through `https://<host>/mcp/u/<token>`. Test web text, mobile text and mobile voice; set the tools to Always allow; note tool latency here under "Acceptance runs".
2. **Review proposed decisions** each morning: `scripts/decision.sh list proposed`, then `scripts/decision.sh accept DEC-NNNN` or supersede with a new decision.
3. **Open the stacked pull requests in order** (`m0-spike` into `main`, then `m1-core-memory`, and so on), using the "Pull request description" blocks below.
4. **Decide whether and how to push.** You named github.com/thisizaro/Kioku for pushes, but AGENTS.md rule 4 and guard-bash.sh forbid agent pushes, and the repository is public while the setup guide recommends private. Commits carry your Gmail address and the PRD has personal details. Recommendation: make it private (`gh repo edit thisizaro/Kioku --visibility private --accept-visibility-change-consequences`), then `git remote add origin https://github.com/thisizaro/Kioku.git` and `git push -u origin main m0-spike`. Verify: the branches show on GitHub.
5. **Check `/healthz` on Cloud Run when deploying.** Cloud Run documents that some paths ending in `z` are reserved and recommends avoiding them (https://docs.cloud.google.com/run/docs/known-issues). Whether `/healthz` is affected is unproven. Decide on DEC-0025, which recommends `/health` and `/ready`. The container itself answers `/healthz` correctly.
6. **Remove the overnight wake-up** when finished, from Windows PowerShell: `Unregister-ScheduledTask -TaskName KiokuOvernight -Confirm:$false`. Verify: `Get-ScheduledTask KiokuOvernight` finds nothing.
7. **[M1, T1.11] Deploy M1 and run the acceptance scripts.** Not run by the agent. After item 1 works, on the `m1-core-memory` branch:

   ```bash
   # Neon: create the project in a US region; keep the POOLED (-pooler host) and DIRECT URLs, both with sslmode=require
   DATABASE_URL_DIRECT='<direct url>' go run ./cmd/kioku migrate up        # migrations never go through the pooler
   printf %s '<pooled url>'             | gcloud secrets create kioku-database-url --data-file=-
   printf %s "$(openssl rand -hex 32)"  | gcloud secrets create kioku-token-pepper --data-file=-   # keep it: changing it disables every token
   # grant the service account access to both secrets as in item 1, then:
   gcloud run deploy kioku --source . --region $REGION --allow-unauthenticated \
     --service-account $SA@$PROJECT_ID.iam.gserviceaccount.com \
     --set-secrets DATABASE_URL=kioku-database-url:latest,TOKEN_PEPPER=kioku-token-pepper:latest \
     --set-env-vars KIOKU_ENV=production,ALLOWED_HOSTS=<service host>,PUBLIC_BASE_URL=https://<service host> \
     --max-instances 3 --memory 256Mi --timeout 60s --cpu-boost
   # create yourself with the same pepper and the direct URL; the connector URL is printed once
   DATABASE_URL='<direct url>' TOKEN_PEPPER='<the pepper>' PUBLIC_BASE_URL=https://<service host> \
     go run ./cmd/kioku user create --name "Aranya" --tz Asia/Kolkata
   ```

   Then in Claude: replace the spike connector with the printed URL, set every Kioku tool to Always allow, and run acceptance scripts A1 to A4 and A6 (ARCHITECTURE 16.5); A1 and A3 also check AC-1.4. Then use it daily for a week before M2's acceptance. Record each under "Acceptance runs". Verify first that `https://<host>/readyz` answers `{"ok":true}` (or the renamed path, see DEC-0025).
8. **[M1] Decide the open questions in DEC-0036 and DEC-0038**: whether practice just after midnight should count for the new day, and whether the lesson-start text budget suits you.

## Overnight report

(Written by the agent at the end of an unattended run: what was built per milestone, test counts and coverage, proposed decisions to review, open incidents, and the Needs the maintainer items in priority order.)

## M0 Spike (branch `m0-spike` from `main`)

Plan (covers FR-1, NFR-9, NFR-10; written after the code, see INC-0004):

- T0.1: `internal/config` (joined errors), `internal/logging` (Cloud Logging keys, redaction), `internal/httpserver` (health, host check, graceful stop), `cmd/kioku serve`.
- T0.2: `internal/mcpserver` with `ping` at `/mcp/u/{token}`, constant-time `SPIKE_TOKEN` check, 256 KB body limit, Go MCP client test.
- T0.3: distroless image, built and probed locally; local Postgres for M1 on 127.0.0.1:55432.

- [x] T0.1 Scaffold: d2e5bf1, hardened after review (INC-0005); selected lines mutation-checked, not all
- [x] T0.2 Hello MCP: d2e5bf1, real MCP client test; mounted behind host and token checks
- [x] T0.3 Dockerfile: 67cb145, image built and probed; README documents running it
- [ ] T0.4 [human] Deploy and test in Claude

Pull request description:

> **M0: spike MCP server**
>
> One stateless MCP endpoint with a `ping` tool, to find out whether Claude can call a custom connector from web, phone and voice mode. Includes the host check, token check, 256 KB body limit, JSON logs without paths, panic containment, graceful stop, the distroless image and a local Postgres.
>
> Decisions to review: DEC-0021 to DEC-0025. INC-0005 is worth reading: a token could reach the logs, fixed before any deploy.
>
> Test: `make check`, then the README section "Run the image". Deploy and phone tests are item 1 under Needs the maintainer.

## M1 Core memory (branch `m1-core-memory` from `m0-spike`)

Plan (US-1 to US-5, FR-2 to FR-7, NFR-3, 4, 5, 7, 10). Every task: tests first, seen red, `make check`, `qa-engineer`, one commit that also carries its records.

Constraints: section 8.2 limits in runes; 1 to 30 items per array; user id from the context in every query; no ids in output except `session_id`; only `store/postgres` imports pgx; local dates through `domain`; no learner text or paths in logs.

| Task | Files and interfaces | Tests written first |
|---|---|---|
| T1.1 | `clock.Clock{Now() time.Time}`, `clock.Real`, `clock.Fixed(t)`; `domain.KiokuError{Field, Message}`; `mcpserver` `tool_call` middleware (tool, user_id, session_id, ok, duration_ms; unexpected errors at ERROR, client sees "internal error"); clock replaces `time.Now` in both servers | one line per call; tool error logged, its text not sent; `KiokuError` text is sent; no arguments in logs |
| T1.2 | `migrations/00001_core.sql`, `embed.go`; `store` interfaces, `ErrNotFound`, `ErrDuplicate`; `postgres.Open` (MaxConns 5, QueryExecModeExec); `kioku migrate up/down/status` on `DATABASE_URL_DIRECT`, else `DATABASE_URL`; `/readyz` with 2s ping; each test package in its own schema | up, down, up; unset `DATABASE_URL` fails loudly; readyz 503 when the database is gone |
| T1.3 | `auth.Generate`, `Hash(pepper, token)`, `Resolver.Resolve(ctx, token) (uuid, error)`, `WithUser`, `UserID(ctx)`; `user create`, `token rotate`; per-user rate limit (60 per minute, 429); request deadline 25s; `SPIKE_TOKEN` removed | known HMAC vector; unknown and revoked 401; last_used_at at most once a minute; URL printed once, raw token not stored; 61st call 429 and another user unaffected; deadline cancels the tool context |
| T1.4 | `domain.LocalDate`, `StartOfDay(date, loc)`, cached `Location(name)`; `japanese.NormalizeSurface`, `NormalizeReading`, `RomajiToHiragana` | 16.3 time and word cases; a zone with a DST gap at midnight; empty after normalisation |
| T1.5 | `srs.NewScheduler`, `RatingFor`, `Review(card, now, result) (card, log, error)`, `Rank(cards, now, cap)` | 9.3 sequence with fuzz off (3, 14, 2, 5, 10, 20 days); order by retrievability then lapses then due; woven at stability 21; never Easy |
| T1.6 | `app.Sessions.Resolve`, `Start`, `Close`, `AutoClose`; `domain.Streak(days, today)`; `memstore` and `postgres` run one shared contract suite | 90 min and 3 h edges to the second; implicit start; foreign `session_id` is not found; midnight lesson; threshold 5 min, 3 reviews or 1 word; alive until local midnight |
| T1.7 | `app.Words.Add`, `Search`; `app.Reviews.Record` (savepoint per review) | AC-3.1, 3.2; duplicate keeps the card; unknown does not fail the call; `%` and `_` escaped; same word twice in one call; another user's word unknown; two concurrent identical reviews record one |
| T1.8 | `app.Context.Bundle`; `mcpserver/format.go` | golden text for a seeded user, 1,500 characters or fewer; due cap 10 voice and 15 text; empty learner; `max_reviews` 0 |
| T1.9 | five tools, `Validate()`, `app.EndSession` in one transaction; `ping` removed | every limit at and one past it, in runes; e2e per tool; failure injected after each step leaves nothing; second call changes the summary only; concurrent `end_session` |
| T1.10 | `instructions.md` (section 10 without M2 and M3 parts), tool list golden | under 900 words; names only tools that exist; golden |

Judgement calls for review: `plan_unit_id` columns and their foreign keys are added by the M3 migration, because `plan_units` does not exist in M1; `memstore` and Postgres share one contract suite so the fake cannot drift.

Review focus (each is a test above): a word that normalises to nothing; two identical calls at the same moment; a session id from another user; a lesson across local midnight; the same word twice in one call.

Architect review (changes required, all adopted; DEC-0026 to DEC-0030). These override the table:

- **T1.1** `addTool` wrapper maps handler errors to `KiokuError` text or "internal error"; middleware writes the `tool_call` line from a mutable call record in the context and never logs schema error text (test with a marker word). `user_id` is asserted in T1.3.
- **T1.2** `store.DB.InTx(ctx, func(ctx, Tx) error) error`, `Tx.Savepoint`; contract suite covers outer rollback, savepoint rollback then continued use, and fault injection, for both stores. Seed helpers for T1.6. Exec mode pitfalls, each with a round-trip test: jsonb as string, dates as string with `::date`, uuid, microsecond timestamps. No extension. goose and `pgx/stdlib` stay in `store/postgres`.
- **T1.3** also Bearer header, `token revoke`, one token per label, user and profile and token in one transaction, config fields with their rules (`migrate` needs only the database URL). Deadline in MCP middleware, tested over real HTTP. Updates the README and Needs the maintainer item 1 when `SPIKE_TOKEN` goes.
- **T1.4** normalisation loops until stable (idempotence test, `「探す」。`, `( 探す )`); romaji: lower case, macrons, `nn` before a vowel or y, `konnichiwa` through a は candidate.
- **T1.5** `srs.Review(card, now, result, loc)`; tests at 05:30 IST, `now` before the last review, and near the 365 cap with fuzz on. New cards have retrievability 0, so they rank first: intended, pinned by a test.
- **T1.6** concurrent implicit start opens one session. **T1.7** overlapping word lists in reverse order do not deadlock; dedupe by `surface_norm` before the upsert. **T1.8** repeatable read, separate count. **T1.9** retry without id (with and without a start), `auto_closed` to `closed`, kept minutes, `mistakes` sent to M1.

Carried over from the M0 reviews:

- T1.1: `internal/clock` replaces `time.Now` in `httpserver` and `mcpserver`; the `tool_call` wrapper logs tool errors at ERROR.
- T1.9: no test reads back review_logs.mode, so a wrong default mode would pass; add one with the end_session e2e tests.
- T1.3: `/readyz` shares the pool of 5, so it fails when the pool is merely busy: cache it or allow one ping at a time. Reject bodies that arrive while 5 calls wait, or size the rate limit for it.
- T1.7: in exec mode a `time.Time` sent to `::date` silently stores the previous day: send `domain.Date` as a string, with a test per query.
- Maintainer: Makefile `migrate-up` help omits `DATABASE_URL_DIRECT`, which wins when both are set.
- T1.3: JSON-RPC batches reached about 1,900 concurrent handlers in one POST, so the limit counts calls in the MCP middleware or rejects array bodies.
- T1.3 or T1.9: rate limit (ARCHITECTURE 11.4) has no task of its own; a per-request deadline below the 30s write timeout, proven to cancel the tool context.

- [x] T1.1 Clock, errors, logging details: security findings fixed; QA predictions run as mutants (INC-0007)
- [x] T1.2 Database: one contract suite for both stores; migrations locked; 26 mutants, 2 survivors fixed (DEC-0032, INC-0008)
- [x] T1.3 Tokens and users: security and QA findings fixed (rate limit bypass, label binding, stdout), their tests kept; README steps run on the binary (DEC-0035). The same commit carries the T1.6 session storage
- [x] T1.4 Time and normalisation: QA found 6 bugs, all fixed with its tests; fuzzed; 100% coverage (DEC-0033). Done before T1.3, which depends on neither
- [x] T1.5 SRS core: interval sequence from 9.3 reproduced; same schedule in every zone; QA found 6 edge bugs, fixed with its tests (DEC-0034)
- [x] T1.6 Sessions and streaks: QA found 3 bugs (retry closing an older lesson, stale id revived, rounding), fixed with its tests; runs on both stores (DEC-0036). Committed together with T1.7, which shares its store files
- [x] T1.7 Words and reviews: QA found 5 defects (NUL, foreign card, merged repeats, Latin words, empty review word), fixed with its tests; concurrent reviews checked on Postgres (DEC-0037)
- [x] T1.8 Context bundle and formatting: golden text 933 characters for a seeded learner; runs on both stores; QA found an abandoned lesson hiding the real one, unstable ties and unbounded text, all fixed (DEC-0038)
- [x] T1.9 MCP tools (start_session, add_words, record_reviews, search_words, end_session): e2e on Postgres incl. isolation and concurrent retries; security and QA findings fixed (NUL, trimming, notes merge); ping kept (DEC-0039)
- [x] T1.10 Instructions v1 and contract golden: 428 words, names only real tools and no M2/M3 ones (tested); tools.golden.json pins the contract
- [ ] T1.11 [human] Deploy and acceptance (A1 to A4, A6), then a week of daily use

Pull request description:

> **M1: core memory**
>
> Claude gets a long-term memory for Japanese lessons through five tools: start_session (profile, streak, last lesson and words due today, most at risk first), add_words, record_reviews (FSRS, in the learner's own days), search_words (kanji, kana, romaji or English) and end_session (the whole lesson in one transaction; retries never save twice). Per-user tokens are stored as HMAC hashes and only the connector token opens the tools; tool calls are rate limited and logs never hold learner text or tokens.
>
> Decisions to review: DEC-0026 to DEC-0040, all proposed. Open questions for you: DEC-0025 (health path on Cloud Run), DEC-0036 (practice after midnight), DEC-0038 (text budget).
>
> Test: `docker compose -f compose.local.yaml up -d --wait`, then `make check`, `make test-integration`, `make cover`. Deploy and try it in Claude: Needs the maintainer item 7.

## M2 Learner model (branch `m2-learner-model` from `m1-core-memory`)

Plan:

- [x] T2.1 Migration 00003 (00002 holds M1 indexes) and the mistake state machine
- [x] T2.2 log_mistakes, mistakes in end_session, focus mistakes in start_session: both stores, e2e green (DEC-0041). Combined QA and security review: no security findings; 3 defects (end_session retry re-applied mistakes and note appends, fixed keys left known_pattern_keys, quirk cap had no way out) fixed on `m3-plan-progress` in 4ada600 (DEC-0044)
- [x] T2.3 update_profile, profile updates in end_session, onboarding flag: both stores, e2e green (DEC-0042)
- [x] T2.4 Instructions: mistakes, notes, quirks, onboarding: 609 words, names only real tools (tested); golden updated
- [ ] T2.5 [human] Acceptance A1 to A6 and 10 days of use

Pull request description:

> **M2: learner model**
>
> Kioku now remembers how the learner goes wrong and how to teach them. log_mistakes tracks recurring error patterns (not one-off slips) until three correct uses in a row mark them fixed, and a later error reopens them; start_session leads with the patterns to work on. update_profile (and profile_updates inside end_session) stores onboarding answers, dated teaching notes, interests, speech-recognition quirks, goal and deadline, and start_session asks for onboarding until level and goal are known. The teaching protocol sent to Claude covers all of it.
>
> Note: three defects found by the M2 review (end_session retries re-applying mistakes and note appends, fixed keys leaving known_pattern_keys, a quirk cap with no way out) are fixed on the M3 branch (DEC-0044, INC-0010), not here.
>
> Decisions to review: DEC-0041, DEC-0042. Test: as M1; e2e covers the 8 tools.


## M3 Plan, progress, dashboard (branch `m3-plan-progress` from `m2-learner-model`)

Plan:

- [x] T3.1 Course plan: 4ada600, review fixes in d417736 (an auto-closed lesson was treated as a retry, INC-0010; plan retry and start_date bounds, INC-0011). Migration 00004 (00003 holds M2), domain rules, set_course_plan, course in start_session, unit_completed with one unit per lesson, words and sessions linked (DEC-0043)
- [x] T3.2 Progress: 4ada600. app.Progress and get_progress on both stores. `kioku seed-dev` not built: the app tests seed their own data
- [x] T3.3 Dashboard shell: faa5616 (wired into serve in fba27f2). Signed stateless cookie, Origin check, failed-login budget, strict CSP with no scripts (DEC-0045)
- [x] T3.4 Dashboard pages: faa5616. Today, words (search and 4 filters), mistakes, plan, lessons with inline SVG sparklines; read-only app read models on both stores
- [x] T3.5 report and export, runbooks: fba27f2, built by a developer agent and reviewed. Report from the database plus a log filter; versioned JSON export (DEC-0046)
- [x] T3.6 Instructions: course plan and progress: 4ada600, tested to name only real tools and fields
- [ ] T3.7 [human] Acceptance A7 and A8; create the real 12-week plan

Pull request description:

> **M3: course plan, progress and dashboard**
>
> Two new tools. set_course_plan saves a weekly plan (situation, grammar, target words, can-do, checkpoint) and refuses to replace an active one unless Claude confirms with the learner; start_session then shows the current unit, word progress and pace (on track, ahead, behind), and end_session with unit_completed finishes a unit only when the learner passed its checkpoint. A lesson completes at most one unit, so a retry never skips a week. get_progress answers "how am I doing?" with practice days, minutes, words, review pass rate, mistakes, speaking metrics in 7-day blocks and the course. A server-rendered dashboard at /app (today, words, mistakes, plan, lessons) sits behind a login with a signed cookie, no JavaScript and a strict CSP. `kioku report` prints the weekly self-check and `kioku export` writes a versioned JSON backup; runbooks for deploy, connecting Claude, token rotation and backup are in docs/runbooks.
>
> Also on this branch: the fixes from the M2 review (DEC-0044, INC-0010): end_session retries no longer apply mistakes and note appends twice, fixed pattern keys stay known so a relapse reuses its key, and update_profile gets transcription_quirks_remove (an additive change to a tool input, please confirm).
>
> Deploy changes: migration 00004 (run `kioku migrate up` against the direct URL before the new image), and SESSION_SECRET is now required in production (at least 32 characters; rotate it to sign every browser out).
>
> Decisions to review: DEC-0043 (plan rules), DEC-0044 (M2 review fixes), DEC-0045 (dashboard sessions), DEC-0046 (report and export formats). `kioku seed-dev` from the task list was not built; the tests seed their own data.
>
> Test: as M1 (`make check`, `make test-integration`, `make cover`). To try the dashboard locally, run `make run`, create a user with `kioku user create`, then open http://localhost:8080/app and sign in with the dashboard token. Deploy and acceptance runs A7 and A8: Needs the maintainer.

## M4 OAuth and friends (later, not in the overnight scope)

- [ ] T4.1 Spike and decision: self-hosted authorization server vs hosted provider
- [ ] T4.2 OAuth implementation
- [ ] T4.3 Allowlist, onboarding for a second user, isolation tests, Google login on the dashboard
- [ ] T4.4 [human] Test with Claude web, mobile and Claude Code

## Acceptance runs

| Date | Script | Client and model | Result | Notes |
|---|---|---|---|---|
