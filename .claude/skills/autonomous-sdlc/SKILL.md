---
name: autonomous-sdlc
description: Use at the start of every work session and for every task in this repository. The end-to-end loop that takes one task from docs/ARCHITECTURE.md section 19 to a tested, reviewed, committed and recorded result without asking the maintainer anything.
---

# Autonomous SDLC loop

This is the operating procedure for unattended work. It composes superpowers skills (`writing-plans`, `subagent-driven-development`, `test-driven-development`, `systematic-debugging`, `verification-before-completion`, `requesting-code-review`) with this repository's rules. AGENTS.md and CLAUDE.md win any conflict.

## 0. Session start (every session, every loop iteration, after every compaction)

1. Read `docs/PLAN.md` fully.
2. `tail -n 30 docs/decisions.jsonl | jq -c '{id,status,title}'`
3. `git status`, `git branch --show-current`, `git log --oneline -15`
4. Dirty working tree you don't recognise as finished: run `make check`. If green and coherent, commit it. Otherwise `git stash push -m "recovered <date>"` and record a low-severity incident.
5. Pick the **next task**: the first unchecked, non-[human], non-blocked task in PLAN.md whose dependencies are done.

## 1. Milestone start (first task of each milestone only)

1. Create the milestone branch from the previous milestone branch (or `main` for M0). Names are in CLAUDE.md section 5.
2. With superpowers `writing-plans`, write the milestone plan into the milestone's section of `docs/PLAN.md`: per task, the files, the tests to write first, and the "Done when" from ARCHITECTURE section 19, plus the PRD requirement ids it covers.
3. Ask the `architect` agent to review the plan against ARCHITECTURE. Apply findings. Commit (`docs(plan): plan M1`).
4. Record a proposed decision for any choice the plan makes that ARCHITECTURE leaves open.

## 2. Task loop

| Step | Do | Evidence |
|---|---|---|
| Orient | Read the task and every ARCHITECTURE section it references; note the PRD ids. Mark it in progress in PLAN.md's Status block. | acceptance list |
| Ready | Dependencies done? Needs the maintainer? If so, see section 4. | go or blocked |
| Red | Write failing tests that encode the acceptance list (unit first; integration for store and e2e). Run them; see them fail for the right reason. | failing test output |
| Green | Smallest change that passes. Respect layering (AGENTS.md conventions). For larger tasks use `subagent-driven-development` with one implementer subagent per step and you as reviewer. | passing tests |
| Refactor | Remove duplication, improve names, keep functions small, tests stay green. | clean diff |
| Verify | Run every gate in the `quality-gates` skill. Read the output. Check the expected tests actually ran. | gate output |
| Review | Always `qa-engineer`. Add `security-reviewer` for auth, HTTP, input, SQL or logging changes; `architect` for new packages or contract changes; `sre-reviewer` for config, logging, shutdown, Docker or migrations. Fix important findings, re-verify. | clean review |
| Commit | Conventional Commit(s), body explains why, `Refs: Tn.n` trailer, no AI attribution, no em dashes. | commit hash |
| Record | Tick the task in PLAN.md with hash and a one-line note; update Status; record decisions and incidents with `scripts/decision.sh`; commit. | durable memory |

Then go straight to the next task.

## 3. Milestone close

1. All milestone tasks done, or blocked with incidents and PLAN.md entries.
2. `make check`, `make test-integration`, `make cover` on the branch tip.
3. In parallel: `product-owner` (PRD requirements for the milestone), `architect` (design conformance), `security-reviewer`, `sre-reviewer`, and the `pr-review-toolkit` reviewers on `git diff <previous-branch>...HEAD`. Then `code-simplifier` on the changed Go files. Fix findings; re-run the gates.
4. `tech-writer`: README (and runbooks from M3).
5. Write the milestone's "Pull request description" block in PLAN.md (summary, notable decisions, how to test). No AI attribution in it.
6. Tag nothing and merge nothing. Create the next milestone branch from this one and continue.

## 4. Blocked protocol

- **Needs the maintainer** (deploys, accounts, secrets, real Claude or phone tests, significant changes): write a precise, copy-pasteable entry under "Needs the maintainer" in PLAN.md (what, why, exact commands, how to verify). Continue with independent work.
- **Technical failure:** `systematic-debugging`. After 3 genuine attempts: record an incident with what you tried and your best hypothesis, restore the task's files to the last green state, mark the task blocked, move on.
- Never fake progress (CLAUDE.md section 7).

## 5. Finish line

When every in-scope task is done or blocked: final gates on the last branch; write PLAN.md's "Overnight report"; commit (`docs(plan): overnight report`); output the completion promise only if it is true.
