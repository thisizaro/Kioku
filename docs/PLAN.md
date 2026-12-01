# Kioku: Plan

Live checklist. Agents update the Status block and tick tasks as they finish them (commit hash and one line). Task details and "Done when" criteria are in [ARCHITECTURE.md](ARCHITECTURE.md) section 19.

## Status

| | |
|---|---|
| Current milestone | M0 Spike (code done, reviews running) |
| Current task | M0 close: apply review findings, README, pull request description |
| Current branch | `m0-spike` |
| Last green `make check` | 2026-12-02 04:54 IST at 16e162c (measured; replaces an estimated time) |
| Last updated | 2026-12-02, M0 reviews started |

## Needs the maintainer

Steps only the maintainer can do, and questions an agent parked instead of deciding. Newest last. Each entry: what, why, exact commands, how to verify.

1. **[M0, T0.4] Deploy the spike and test it in Claude.** Follow ARCHITECTURE section 15.2 to 15.5 with the `m0-spike` branch. Test web text, mobile text and mobile voice; set the tools to Always allow; note tool latency here under "Acceptance runs".
2. **Review proposed decisions** each morning: `scripts/decision.sh list proposed`, then `scripts/decision.sh accept DEC-NNNN` or supersede with a new decision.
3. **Open the stacked pull requests in order** (`m0-spike` into `main`, then `m1-core-memory`, and so on), using the "Pull request description" blocks below.
4. **Decide whether and how to push.** You named github.com/thisizaro/Kioku for pushes, but AGENTS.md rule 4 and guard-bash.sh forbid agent pushes, and the repository is public while the setup guide recommends private. Commits carry your Gmail address and the PRD has personal details. Recommendation: make it private (`gh repo edit thisizaro/Kioku --visibility private --accept-visibility-change-consequences`), then `git remote add origin https://github.com/thisizaro/Kioku.git` and `git push -u origin main m0-spike`. Verify: the branches show on GitHub.
5. **Check `/healthz` on Cloud Run when deploying.** Unverified: Google's frontend may reserve some paths ending in `z` on run.app hosts. If it returns a Google 404, use another health path. The container itself answers `/healthz` correctly.
6. **Remove the overnight wake-up** when finished, from Windows PowerShell: `Unregister-ScheduledTask -TaskName KiokuOvernight -Confirm:$false`. Verify: `Get-ScheduledTask KiokuOvernight` finds nothing.

## Overnight report

(Written by the agent at the end of an unattended run: what was built per milestone, test counts and coverage, proposed decisions to review, open incidents, and the Needs the maintainer items in priority order.)

## M0 Spike (branch `m0-spike` from `main`)

Plan (covers FR-1, NFR-9, NFR-10; written after the code, see INC-0004):

- T0.1: `internal/config` (joined errors), `internal/logging` (Cloud Logging keys, redaction), `internal/httpserver` (health, host check, graceful stop), `cmd/kioku serve`.
- T0.2: `internal/mcpserver` with `ping` at `/mcp/u/{token}`, constant-time `SPIKE_TOKEN` check, 256 KB body limit, Go MCP client test.
- T0.3: distroless image, built and probed locally; local Postgres for M1 on 127.0.0.1:55432.

- [x] T0.1 Scaffold: d2e5bf1, tests checked by mutation
- [x] T0.2 Hello MCP: d2e5bf1, real MCP client test; mounted behind host and token checks
- [x] T0.3 Dockerfile: 67cb145, image built and probed (health, 401, ping, clean exit)
- [ ] T0.4 [human] Deploy and test in Claude

Pull request description: (agent writes at milestone close)

## M1 Core memory (branch `m1-core-memory` from `m0-spike`)

Plan:

- [ ] T1.1 Clock, errors, logging details
- [ ] T1.2 Database (migration 00001, goose, pgx pool, store interfaces, integration harness)
- [ ] T1.3 Tokens and users
- [ ] T1.4 Time and normalisation
- [ ] T1.5 SRS core
- [ ] T1.6 Sessions and streaks
- [ ] T1.7 Words and reviews
- [ ] T1.8 Context bundle and formatting
- [ ] T1.9 MCP tools (start_session, add_words, record_reviews, search_words, end_session)
- [ ] T1.10 Instructions v1 and contract golden
- [ ] T1.11 [human] Deploy and acceptance (A1 to A4, A6), then a week of daily use

Pull request description:

## M2 Learner model (branch `m2-learner-model` from `m1-core-memory`)

Plan:

- [ ] T2.1 Migration 00002 and the mistake state machine
- [ ] T2.2 log_mistakes, mistakes in end_session, focus mistakes in start_session
- [ ] T2.3 update_profile, profile updates in end_session, onboarding flag
- [ ] T2.4 Instructions: mistakes, notes, quirks, onboarding
- [ ] T2.5 [human] Acceptance A1 to A6 and 10 days of use

Pull request description:

## M3 Plan, progress, dashboard (branch `m3-plan-progress` from `m2-learner-model`)

Plan:

- [ ] T3.1 Course plan (migration 00003, rules, set_course_plan, course in start_session, unit_completed)
- [ ] T3.2 Progress (app service and get_progress)
- [ ] T3.3 Dashboard shell (login, layout, Today page)
- [ ] T3.4 Dashboard pages (words, mistakes, plan, sessions)
- [ ] T3.5 report and export commands; runbooks
- [ ] T3.6 Instructions: course plan and progress
- [ ] T3.7 [human] Acceptance A7 and A8; create the real 12-week plan

Pull request description:

## M4 OAuth and friends (later, not in the overnight scope)

- [ ] T4.1 Spike and decision: self-hosted authorization server vs hosted provider
- [ ] T4.2 OAuth implementation
- [ ] T4.3 Allowlist, onboarding for a second user, isolation tests, Google login on the dashboard
- [ ] T4.4 [human] Test with Claude web, mobile and Claude Code

## Acceptance runs

| Date | Script | Client and model | Result | Notes |
|---|---|---|---|---|
