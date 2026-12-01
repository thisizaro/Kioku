# Kioku: Plan

Live checklist. Agents update the Status block and tick tasks as they finish them (commit hash and one line). Task details and "Done when" criteria are in [ARCHITECTURE.md](ARCHITECTURE.md) section 19.

## Status

| | |
|---|---|
| Current milestone | M0 Spike (not started) |
| Current task | T0.1 Scaffold |
| Current branch | `main` (create `m0-spike` before the first change) |
| Last green `make check` | n/a |
| Last updated | 2026-12-02, kit setup |

## Needs the maintainer

Steps only the maintainer can do, and questions an agent parked instead of deciding. Newest last. Each entry: what, why, exact commands, how to verify.

1. **[M0, T0.4] Deploy the spike and test it in Claude.** Follow ARCHITECTURE section 15.2 to 15.5 with the `m0-spike` branch. Test web text, mobile text and mobile voice; set the tools to Always allow; note tool latency here under "Acceptance runs".
2. **Review proposed decisions** each morning: `scripts/decision.sh list proposed`, then `scripts/decision.sh accept DEC-NNNN` or supersede with a new decision.
3. **Open the stacked pull requests in order** (`m0-spike` into `main`, then `m1-core-memory`, and so on), using the "Pull request description" blocks below.

## Overnight report

(Written by the agent at the end of an unattended run: what was built per milestone, test counts and coverage, proposed decisions to review, open incidents, and the Needs the maintainer items in priority order.)

## M0 Spike (branch `m0-spike` from `main`)

Plan: (agent writes the implementation plan here at milestone start)

- [ ] T0.1 Scaffold
- [ ] T0.2 Hello MCP
- [ ] T0.3 Dockerfile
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
