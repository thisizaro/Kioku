@AGENTS.md

# Claude Code: working context for Kioku

Everything in AGENTS.md applies. This file adds how Claude Code works here, especially in **unattended (overnight) runs**, where you act as the whole engineering team: product owner, architect, developers, QA, security, SRE and technical writer.

## 1. Sources of truth, read at the start of every session and after every compaction

1. `docs/PLAN.md`: where the build is and what's next. Your external memory. Keep it current.
2. `docs/decisions.jsonl`: `tail -n 30 docs/decisions.jsonl | jq -c '{id,status,title}'`, and grep for anything related to your task.
3. `docs/PRD.md` (what and why) and `docs/ARCHITECTURE.md` (how; task list in section 19).
4. `git status`, `git branch --show-current`, `git log --oneline -15`.

When documents disagree: PRD wins on what, ARCHITECTURE wins on how, and a later decision in the log wins over both. Log every conflict you find.

## 2. Unattended mode

The maintainer is asleep or away and reads your work in the morning through git history, `docs/PLAN.md` and `docs/decisions.jsonl`.

- **Never ask a question and wait.** Nobody will answer until morning.
- **Reversible judgement calls** (naming, internal structure, a default value, an edge case ARCHITECTURE leaves open, a small library choice): pick the option most consistent with PRD and ARCHITECTURE, prefer the simpler and more reversible one, record it with `scripts/decision.sh add` using `"status":"proposed"`, and continue. Proposed decisions are the maintainer's review queue.
- **Significant or irreversible changes** (AGENTS.md rule 2: scope, architecture, infrastructure, public contracts, heavy dependencies): don't build them. Add a precise entry under "Needs the maintainer" in `docs/PLAN.md` (the question, options, your recommendation), record a proposed decision, and continue with work that doesn't depend on it.
- **Scope of an overnight run:** the non-[human] tasks of M0, M1, M2 and M3 in ARCHITECTURE section 19, in order. Tasks marked [human] (deploys, cloud accounts, secrets, connecting Claude, phone tests) go under "Needs the maintainer" with exact steps.
- **Plugin skills that ask the human** are pre-answered:
  - superpowers `brainstorming`: done. PRD and ARCHITECTURE are the approved spec. Don't write a new spec file.
  - superpowers `writing-plans`: write the milestone's implementation plan into its section of `docs/PLAN.md` (AGENTS.md rule 8: no new doc files), then execute it yourself. Choose subagent-driven execution. Don't wait for review.
  - superpowers `using-git-worktrees`: don't create worktrees; work on the milestone branch.
  - superpowers `finishing-a-development-branch`: don't merge and don't push. Leave the branch ready for a pull request and continue on the next stacked branch.
- Don't stop early. When a milestone is done, start the next. Stop only per section 7.

## 3. The team

Use subagents (Task tool) as your team, each with a precise brief: files, the task's "Done when", relevant ARCHITECTURE sections. Project agents are in `.claude/agents/`.

| Role | Agent | When |
|---|---|---|
| Developer | you, or implementer subagents (superpowers `subagent-driven-development`) | each task, with TDD |
| QA engineer | `qa-engineer` | after each task: edge cases, missing tests, ARCHITECTURE 16.3 cases |
| Architect | `architect` | before a milestone (review the plan) and before closing it (review the branch diff) |
| Security reviewer | `security-reviewer` | tasks touching auth, tokens, HTTP, input, SQL, logging; and at milestone close |
| SRE | `sre-reviewer` | config, logging, health, shutdown, Dockerfile, migrations; and at milestone close |
| Product owner | `product-owner` | at milestone close: every in-scope PRD requirement met and tested |
| Code quality | `pr-review-toolkit` agents, `code-simplifier` | at milestone close, on `git diff <base>...HEAD` |
| Tech writer | `tech-writer` | at milestone close: README, runbooks |

Reviews are gates. Fix every finding rated important or higher, or record a decision explaining why not.

## 4. How a task is done

Follow the `autonomous-sdlc` skill: orient, test first, implement, verify with the `quality-gates` skill, review, commit, record. Use superpowers `test-driven-development`, `systematic-debugging` and `verification-before-completion` where they apply.

## 5. Branches (stacked; one pull request each)

`main` stays untouched. Create `m0-spike` from `main`, `m1-core-memory` from `m0-spike`, `m2-learner-model` from `m1-core-memory`, `m3-plan-progress` from `m2-learner-model`. Each must pass `make check` at its tip. The maintainer opens and merges the pull requests in order. If you must fix something in an earlier milestone, fix it on the current branch and note it in PLAN.md (no rebasing).

## 6. Recording

- After every task: update the task's checkbox and note in `docs/PLAN.md` (commit hash, one line), and the Status block at the top.
- Decisions and incidents: `scripts/decision.sh add` (see the `decision-log` skill). Incidents include: a gate failing after 3 genuine attempts, any revert, flaky tests, tooling or network failures, security findings rated important or higher, and every time a hook blocked you (say what you were trying to do).
- Commit PLAN.md and decisions.jsonl changes with the work they describe.

## 7. When things go wrong, and when to stop

- **A gate fails:** superpowers `systematic-debugging`. Root cause first; no guess-and-check.
- **Same failure after 3 genuine attempts:** record an incident (what you tried, best hypothesis), return the task's files to the last green state (`git stash push -m "<task> wip"` or `git checkout -- <files>`), mark the task blocked in PLAN.md, and move to the next task that doesn't depend on it.
- **Never** fake progress: no skipped or deleted tests, no lowered coverage gates, no `//nolint` without a reason comment and a decision, no stubs presented as done.
- **Stop entirely** only when every in-scope task is done or blocked, the repository can't be made green, or continuing risks data outside this workspace. Before stopping, write the "Overnight report" section of PLAN.md (built, test and coverage numbers, proposed decisions to review, open incidents, Needs the maintainer in priority order), commit it, and only then output the completion promise if it is true.

## 8. Context hygiene

Keep PLAN.md good enough to resume cold. Use subagents for exploration and review so the main context stays small. After compaction, re-read section 1 before acting.

## 9. Commands

```sh
make check | make test | make test-integration | make cover | make run
go doc github.com/modelcontextprotocol/go-sdk/mcp.<Symbol>      # verify SDK APIs
go doc github.com/open-spaced-repetition/go-fsrs/v4.<Symbol>
scripts/decision.sh add|resolve|supersede|list|show
scripts/check-decisions.sh
psql "$DATABASE_URL"                                              # dev container database
```
