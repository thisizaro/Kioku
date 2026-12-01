---
name: decision-log
description: Use whenever you choose between real alternatives, make a judgement call the maintainer should review, or hit an incident (a gate failing after retries, a revert, a flaky test, a tooling or network problem, a security finding, a hook blocking you). Records entries in docs/decisions.jsonl through scripts/decision.sh.
---

# Decision and incident log

`docs/decisions.jsonl` records why Kioku is the way it is and what went wrong along the way. One JSON object per line: a **decision** (written like an architecture decision record) or an **incident** (written like a short postmortem). The maintainer reads it in the morning, so write for a smart reader with no context: plain language, specific, short. No em dashes.

## Always use the helper

The file is protected: hooks block direct edits. Use `scripts/decision.sh`, which assigns the id (`DEC-NNNN` or `INC-NNNN`), `date` (today, local) and `logged_at` (UTC), fills defaults, validates with `scripts/check-decisions.sh`, and only then writes.

```sh
scripts/decision.sh add <<'JSON'
{"type":"decision","status":"proposed","area":"store",
 "title":"Run each integration test package in its own Postgres schema",
 "context":"Store and e2e packages run in parallel against one database and would interfere.",
 "options":["One database, serial runs","Fresh database per package from a template","Schema per package"],
 "decision":"Each package creates schema kioku_test_<pkg>_<random>, runs goose migrations into it, and drops it on exit.",
 "rationale":"Parallel-safe and fast; no extra database permissions needed.",
 "tradeoffs":"search_path must be set on every pooled connection (AfterConnect hook).",
 "refs":["internal/store/postgres/testutil_test.go","docs/ARCHITECTURE.md#162-test-harness"]}
JSON

scripts/decision.sh add <<'JSON'
{"type":"incident","severity":"low","area":"tests",
 "title":"Streak test flaky around midnight IST",
 "what_happened":"TestStreakAlive failed 1 run in 5 under -count=5.",
 "impact":"Gate noise; no product impact.",
 "root_cause":"The test built its date from time.Now instead of the fixed clock.",
 "resolution":"","lessons":"","refs":["internal/domain/streak_test.go"]}
JSON

scripts/decision.sh resolve INC-0004 "Injected clock.Fixed; 50 runs green." "Never call time.Now in tests."
scripts/decision.sh supersede DEC-0021 DEC-0027
scripts/decision.sh list proposed      # the maintainer's review queue
scripts/decision.sh list open          # open incidents
```

## Fields

**Decision:** `type` "decision", `status` (`proposed` for your judgement calls in unattended runs; `accepted` only for things already decided in PRD, ARCHITECTURE or by the maintainer), `area` (short topic: `srs`, `store`, `mcp`, `auth`, `web`, `infra`, `tests`, `process`), `title` (the decision in one line), `context` (the situation that forced a choice), `options` (array, at least one), `decision`, `rationale`, `tradeoffs`, `refs` (files, ARCHITECTURE sections, commits, source URLs), optional `supersedes`.

**Incident:** `type` "incident", `severity` (`low`, `medium`, `high`), `status` (`open` until fixed), `area`, `title`, `what_happened`, `impact`, `root_cause`, `resolution`, `lessons`, `refs`. While open, `root_cause`, `resolution` and `lessons` may be empty strings; resolve with `scripts/decision.sh resolve`.

Severity: **high** = data loss, a security hole, a corrupted repository or a blocked milestone; **medium** = a blocked task, a revert, or wrong behaviour that shipped to a branch; **low** = a flaky test, a tooling hiccup, a misleading document.

## When to record (minimum)

- A dependency or version choice not already in ARCHITECTURE section 6.
- Any behaviour ARCHITECTURE leaves open (limits, error messages, edge cases, defaults).
- Any deviation from ARCHITECTURE or PRD (and add a one-line "Changed by DEC-NNNN" note in the affected ARCHITECTURE section).
- Every judgement call made instead of asking the maintainer (`status: proposed`).
- Every incident listed in the description above.

Don't record routine progress ("wrote tests for X"): that goes in commits and PLAN.md.

Rules: append only; never renumber; never edit old entries except through `resolve`, `supersede` (and `accept`, which is for the maintainer).
