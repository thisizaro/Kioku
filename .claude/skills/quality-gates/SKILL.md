---
name: quality-gates
description: Use before every commit, before marking a task done, and before closing a milestone. The exact commands, coverage thresholds and Definition of Done for this repository.
---

# Quality gates and Definition of Done

## Gates (run all; read the output)

```sh
make check              # gofmt check, go vet, golangci-lint, unit tests (-race), build, govulncheck, check-decisions
make test-integration   # store + e2e tests against Postgres (dev container: compose service "db")
make cover              # coverage gates
git status --porcelain  # nothing unintended left behind
```

- Check that the tests you expected ran: `go test ./internal/srs/... -run TestDue -v` shows them; a package reporting `[no test files]` is not a pass.
- Integration tests must actually reach Postgres. If `DATABASE_URL` is unset they must fail loudly, not skip silently.
- Docker image: run `make docker-build` if Docker is available inside the environment; if not, add "verify docker build" once under Needs the maintainer in PLAN.md.

Coverage gates (never lower them): `internal/domain`, `internal/srs`, `internal/japanese`, `internal/app` at 85 % or more statements each; whole module at 75 % or more (ARCHITECTURE section 16.1).

## Definition of Done (task)

- [ ] Every "Done when" item from ARCHITECTURE section 19 is demonstrably true (a test or command proves it).
- [ ] The PRD requirements the task covers have tests.
- [ ] Tests were written first and failed for the right reason before the fix.
- [ ] All gates pass, with evidence read from the output.
- [ ] Layering holds: only `store/postgres` imports pgx; `app` uses store interfaces; no business logic in handlers or templates.
- [ ] Errors are wrapped with context and never ignored; user-facing tool errors are actionable.
- [ ] Inputs are validated (schema tags plus `Validate()`); limits match ARCHITECTURE section 8.
- [ ] No secrets, tokens or learner text in logs.
- [ ] Public contracts (tool names and schemas, DB schema, env vars) match ARCHITECTURE, or a decision records the deviation.
- [ ] Conventional Commit with a why-body and `Refs:` trailer; no AI attribution; no em dashes.
- [ ] PLAN.md updated; decisions and incidents recorded.

## Definition of Done (milestone)

- [ ] All tasks done, or blocked with incidents and PLAN.md entries.
- [ ] product-owner, architect, security, SRE and pr-review-toolkit reviews done; important findings fixed or a decision records why not.
- [ ] README current (runbooks from M3).
- [ ] Pull request description block written in PLAN.md.

## Review checklist

- **Correctness:** ARCHITECTURE 16.3 cases (IST midnight, duplicates, unknown words, stale sessions, idempotency, atomic end_session, cross-user isolation).
- **Design:** small packages with one job; dependencies point inward (handlers to app to store interfaces); no duplicated rules between MCP tools and the dashboard.
- **Go specifics:** context propagation and cancellation; no goroutine leaks; `defer rows.Close()` and `rows.Err()` checked; transactions with `pgx.BeginFunc`; no global mutable state except caches guarded by a mutex; `errors.Is/As` for sentinels.
- **Scalability:** indexed query paths (ARCHITECTURE 7.2); no queries in loops where a batch works; bounded results (section 8 caps); stateless request handling.
- **Security:** user id from context on every query; HMAC token hashing; host check; body limit; rate limit; no SQL built by string concatenation.
- **Operability:** structured `tool_call` logs; /healthz and /readyz; config validated at boot; graceful shutdown.
