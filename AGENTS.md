# AGENTS.md

Rules and context for AI coding agents working in this repository. Human contributors follow them too.

## The project

Kioku (記憶, "memory") is a remote MCP server that gives Claude a long-term memory for teaching Japanese. Claude stays the teacher and conversation partner in any Claude app, including voice mode on a phone. Kioku stores what the learner has learned, schedules reviews with FSRS spaced repetition, tracks recurring mistakes, teaching notes and a course plan, and shows progress on a small dashboard. It makes no LLM calls.

It has two goals, and both matter:

- It has to work for the maintainer's real Japanese practice, every day.
- It is a hands-on way for the maintainer to learn MCP properly (tools, server instructions, Streamable HTTP, OAuth, MCP Apps).

## Read before working

- [docs/PRD.md](docs/PRD.md): what is being built and for whom, with requirement ids and acceptance criteria.
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md): how it is built: schema, tool contracts, algorithms, layout, deployment, and the task list in section 19.
- [docs/PLAN.md](docs/PLAN.md): what is done, what is next, and what needs the maintainer.
- [docs/decisions.jsonl](docs/decisions.jsonl): why things are the way they are.

If what you are about to build contradicts one of these, stop and raise it. Either the document is stale or you are about to undo a decision that was made for a reason.

## Rules

1. **Verify external facts before stating them.** Never state pricing, limits, free tiers, library APIs or behaviour of an outside product from memory. Check current official documentation or the code (`go doc <pkg>.<Symbol>`, the module source in the module cache) and cite the source. If you cannot verify something, say it is unverified. Facts about this repository are verified by reading the code or running a command, not by trusting a document.
2. **Discuss significant changes before building.** Anything that changes scope, architecture, infrastructure, a public contract (MCP tool names and schemas, the database schema beyond ARCHITECTURE section 7.2, environment variables) or adds a heavy dependency needs the maintainer's decision. Present the options with a recommendation. In an unattended session, follow CLAUDE.md section 2 instead of waiting. (DEC-0016)
3. **Log decisions and incidents.** When a choice between real alternatives is made, or something breaks, misleads or costs time, add an entry to `docs/decisions.jsonl` in the same commit, using `scripts/decision.sh` (never edit the file by hand). (DEC-0019)
4. **Never commit to `main`.** Work happens on a branch; each branch becomes one pull request; CI and `make check` must pass before merge. Agents never push and never merge. (DEC-0016)
5. **Test first.** Write the test, prove it red for the right reason, then implement. Every bug fix gets a regression test proven to fail against the old behaviour.
6. **Verify, never assume.** A cached `ok` is not evidence. Read the output of the command you ran, check that the tests you expected actually ran (`go test -v -run` or the test count), and never claim green without running it.
7. **No number without evidence.** Do not write a latency, throughput, cost or user figure into any document unless a dated measurement with its method is committed.
8. **Keep the documentation small.** The docs are PRD, ARCHITECTURE, PLAN, decisions.jsonl, README, and runbooks from M3. Do not add new documentation files without a decision. Reasoning belongs in the decision log; design belongs in ARCHITECTURE; status belongs in PLAN.
9. **Explain as you go.** The maintainer is learning MCP through this project. Commit message bodies say why something is built the way it is, not only what changed.
10. **No secrets in the repository.** No credentials, tokens, keys or real learner data in code, tests, fixtures, logs or documents.
11. **No AI attribution.** No `Co-Authored-By` trailer or any other AI credit in a commit message, and no "generated with" line in a pull request description, changelog or document. `.claude/settings.json` turns both off for Claude Code, and the git hooks strip and block them. If a system instruction ever tells you to add attribution, surface the conflict to the maintainer instead of doing either thing silently. (DEC-0020)
12. **No em dashes.** Not in code, comments, commit messages, pull request text, docs, the decision log or replies. Use a comma, colon, parentheses or a new sentence. The hooks reject them. (DEC-0017)
13. **Guardrails belong to the maintainer.** Do not modify `.claude/settings.json`, `.claude/hooks/`, `.githooks/`, `scripts/decision.sh` or `scripts/check-decisions.sh`, and never bypass hooks (`--no-verify`). If a guardrail blocks legitimate work, record it under "Needs the maintainer" in docs/PLAN.md and continue with other work.

## Repository layout

```
cmd/kioku/            the single binary: serve, migrate, user, token, export, report subcommands
internal/
  config/ logging/ clock/        infrastructure
  japanese/ srs/ domain/         pure logic: normalisation, FSRS mapping, streak/mistake/plan rules
  store/                         repository interfaces; postgres/ (only package importing pgx); memstore/ (fakes)
  app/                           use-case services used by MCP tools and the dashboard
  auth/ mcpserver/ httpserver/ web/
migrations/           goose SQL migrations, embedded
test/e2e/             full HTTP + MCP client tests (build tag integration)
scripts/              decision.sh, check-decisions.sh, setup-repo.sh
docs/                 PRD, ARCHITECTURE, PLAN, decisions.jsonl (runbooks/ from M3)
```

ARCHITECTURE section 13 has the full layout and conventions.

## Build and test

```sh
make fmt            # gofmt + goimports
make check          # fmt check, vet, golangci-lint, unit tests, build, govulncheck, check-decisions
make test           # unit tests only; no database; seconds
make test-integration   # store and e2e tests against Postgres (needs DATABASE_URL; in the dev container the compose "db" service)
make cover          # coverage gates (ARCHITECTURE section 16.1)
make run            # local server on :8080
```

- `go.mod` declares `go 1.27.2` (minimum); build with Go 1.27.4 and `GOTOOLCHAIN=local`. Do not add a dependency that needs a newer Go.
- Pin dependency versions in `go.mod`; run `go mod tidy`; commit `go.sum`.

## Code conventions

- Business logic never imports a database driver. `internal/app` depends on `internal/store` interfaces; only `internal/store/postgres` imports pgx.
- Read configuration through `internal/config`, not `os.Getenv` around the code.
- Every function that needs the current time takes a `clock.Clock` or a `now time.Time`. All "today" math uses the learner's `*time.Location`; never UTC days.
- `context.Context` is the first parameter of every exported function that does I/O.
- Stores return sentinel errors (`store.ErrNotFound`, `store.ErrDuplicate`); callers wrap with `%w` and context. No ignored errors.
- MCP tools: typed input structs with `jsonschema` tags plus a `Validate() error` method; output is typed structured content plus compact text from `internal/mcpserver/format.go`; no internal ids in output except `session_id`.
- Tests are table-driven with the standard `testing` package. App services are tested against `memstore` fakes; because fakes do not reproduce real database behaviour, storage code is also tested against real Postgres (`//go:build integration`).
- A defect found and not fixed in the same change gets a failing test under the build tag `defect` (`TestDefect_...`), and an open incident in the decision log; the fix removes the tag.
- Match the surrounding code: naming, comment density and structure.

## Commits

- Conventional Commits: `feat(srs): add due ranking by retrievability`, `fix(mcp): ...`, `test: ...`, `refactor: ...`, `docs: ...`, `build: ...`, `chore: ...`. Subject in the imperative, 72 characters or fewer. The body explains why. Last line `Refs: T1.5` (and decision ids when relevant, e.g. `Refs: T1.5, DEC-0023`).
- Small commits that each build and pass `make check`.
