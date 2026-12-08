# Kioku (記憶)

Kioku is a remote MCP server that gives Claude a long-term memory for teaching Japanese. Claude stays the teacher in any Claude app, including voice mode. Kioku stores your words, schedules reviews with FSRS spaced repetition, tracks recurring mistakes, teaching notes and a course plan, and shows progress on a small dashboard. It makes no LLM calls.

Status: see [docs/PLAN.md](docs/PLAN.md).

## Use it (free, self-hosted)

Kioku runs on your own computer with Docker and is published to Claude through Tailscale Funnel, at no cost:

```sh
docker compose up -d --build --wait     # needs a .env with 4 values; see the runbook
docker compose run --rm kioku user create --name "Your name" --tz Asia/Kolkata
tailscale funnel --bg 8080
```

Full steps, including the `.env` values and what to know first (the computer must stay awake): [docs/runbooks/deploy.md](docs/runbooks/deploy.md). Kioku is licensed under [Apache-2.0](LICENSE).

### Token rotation

Lost your connector URL or dashboard token? Make a new one (the old one stops working at once):

```sh
docker compose run --rm kioku token rotate --user <user-id> --label claude-connector   # or --label dashboard
```

`docker compose run --rm kioku report` lists your user id. Details: [docs/runbooks/token-rotation.md](docs/runbooks/token-rotation.md). Check a setup with `docker compose run --rm kioku doctor`.

## Documents

- [docs/PRD.md](docs/PRD.md): what and why
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md): how (schema, MCP tool contracts, algorithms, deployment, task list)
- [docs/PLAN.md](docs/PLAN.md): status and what needs the maintainer
- [docs/decisions.jsonl](docs/decisions.jsonl): decisions and incidents (`scripts/decision.sh list`)
- [AGENTS.md](AGENTS.md): rules for anyone working in this repository
- Runbooks: [deploy](docs/runbooks/deploy.md), [connect Claude](docs/runbooks/connect-claude.md), [token rotation](docs/runbooks/token-rotation.md), [backup and restore](docs/runbooks/backup-restore.md)

## How it fits together

```
Claude app --HTTPS--> /mcp/u/<token>  (stateless Streamable HTTP, JSON responses)
browser    --HTTPS--> /app            (dashboard, signed cookie)
                         |
                   one Go binary: kioku serve
                         |
                     PostgreSQL
```

One binary, `kioku`, serves MCP and the dashboard and also runs the maintenance commands. Stack: Go, the official MCP Go SDK, `net/http`, `log/slog`, PostgreSQL with `pgx` and goose migrations (embedded), go-fsrs v4.

### MCP tools

| Tool | What it does |
|---|---|
| `ping` | Server time in UTC and IST; checks the connection |
| `start_session` | Called first in a lesson: profile, teaching notes, streak, due reviews, mistakes, last lesson's plan |
| `add_words` | Saves taught words and schedules them |
| `record_reviews` | Grades review words |
| `log_mistakes` | Records recurring error patterns and correct uses |
| `update_profile` | Saves facts about the learner and teaching notes |
| `search_words` | Checks whether the learner already knows a word |
| `end_session` | Saves the whole lesson in one call |
| `set_course_plan` | Saves a multi-week course plan |
| `get_progress` | Practice days, minutes, streak, vocabulary and more |

The exact schemas are in `internal/mcpserver/testdata/tools.golden.json`.

### HTTP routes

- `/mcp/u/{token}`: MCP with the token in the URL (what Claude's custom connector uses).
- `/mcp`: MCP with `Authorization: Bearer <token>`.
- `/app`: the dashboard. Pages: today (`/app`), `/app/words`, `/app/mistakes`, `/app/plan`, `/app/sessions`. Sign in at `/app/login` with the dashboard token.
- `/healthz`: `{"ok":true}` while the process runs. `/readyz`: `{"ok":true}` once the database answers.

## Prerequisites

- Go 1.27.4 (`go.mod` declares `go 1.27.2`; the Makefile sets `GOTOOLCHAIN=local`).
- Docker Desktop, for Postgres outside the dev container and for the image.
- `golangci-lint` and `govulncheck` for `make check` (`make tools` installs them).
- Or open the repository in the dev container (`.devcontainer/`), which has Go, the tools and a Postgres 17 service with `DATABASE_URL` set.

First-time setup: `scripts/setup-repo.sh "Your Name" you@example.com` enables the git hooks and sets the commit identity.

## Run it locally

```sh
docker compose -f compose.local.yaml up -d --wait
export DATABASE_URL='postgres://kioku:kioku@127.0.0.1:55432/kioku?sslmode=disable'
export TOKEN_PEPPER="$(openssl rand -hex 32)"     # keep it: tokens stop working if it changes
export SESSION_SECRET="$(openssl rand -hex 32)"   # optional locally: keeps dashboard sign-ins across restarts
go run ./cmd/kioku migrate up                     # or: make migrate-up
go run ./cmd/kioku user create --name "Your name" --tz Asia/Kolkata
make run                                          # http://localhost:8080
```

`user create` prints the user id, the connector URL (`http://localhost:8080/mcp/u/<token>`) and the dashboard token, each once. Open http://localhost:8080/app and sign in with the dashboard token. `curl http://localhost:8080/readyz` answers `{"ok":true}` once the database is reachable.

To run the whole stack in Docker instead, see "Use it" above.

## Configuration

The server reads only the environment (`internal/config/config.go`). `.env.example` has sample values.

| Variable | Default | Notes |
|---|---|---|
| `KIOKU_ENV` | `development` | `development`, `test` or `production`. The image sets `production`. |
| `PORT` | `8080` | |
| `ALLOWED_HOSTS` | `localhost,127.0.0.1` outside production | Comma-separated host names. Required in production. |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `SHUTDOWN_TIMEOUT` | `8s` | Up to `60s` |
| `DATABASE_URL` | none | Pooled connection string. Remote hosts need `sslmode=require`. Required in production. |
| `DATABASE_URL_DIRECT` | none | Used by `migrate` if set. `migrate` refuses a `-pooler` host. |
| `TOKEN_PEPPER` | none | HMAC key for stored tokens, at least 32 characters. Changing it disables every token. Required in production. |
| `SESSION_SECRET` | random per start outside production | HMAC key for dashboard cookies, at least 32 characters. Required in production. |
| `PUBLIC_BASE_URL` | `http://localhost:8080` | Printed in connector URLs. Must be https in production. |
| `DEFAULT_TIMEZONE` | `Asia/Kolkata` | Time zone for new learners |
| `RATE_LIMIT_PER_MIN` | `60` | Tool calls per learner per minute |

## Commands

```
kioku serve
kioku migrate up | down | status
kioku user create --name NAME [--tz ZONE]
kioku token rotate --user ID --label claude-connector|dashboard
kioku token revoke --user ID --label claude-connector|dashboard
kioku report [--days N]           (N from 1 to 365, default 7)
kioku export --user ID [--out FILE]
kioku doctor [--url URL]          (checks your setup; URL defaults to PUBLIC_BASE_URL)
```

- `migrate down` runs only against a local database.
- `user create`, `token rotate` and `token revoke` need `DATABASE_URL` and `TOKEN_PEPPER`.
- `report` prints, per learner (with the user id), lessons, the share saved by `end_session`, words, reviews and open mistakes. It prints no learner text.
- `export` writes one learner's data as JSON, with no tokens. With `--out` the file is mode 0600. See [backup-restore.md](docs/runbooks/backup-restore.md).

Run them with `go run ./cmd/kioku <command>`, or build `bin/kioku` with `make build`.

## Make targets

| Target | What it does |
|---|---|
| `make check` | Format check, vet, lint, unit tests, build, govulncheck, decision log check. Every commit must pass it. |
| `make test` | Unit tests with `-race`; no database |
| `make test-integration` | Store and end-to-end tests against Postgres (needs `DATABASE_URL`) |
| `make cover` | Coverage gates (85% core packages, 75% total), unit and integration (needs `DATABASE_URL`) |
| `make test-defect` | Failing tests for known, unfixed defects |
| `make fmt` | Format code |
| `make run` | `kioku serve` on :8080 |
| `make migrate-up` / `make migrate-down` | Apply or roll back one migration |
| `make build` | Static binary in `bin/kioku` |
| `make docker-build VERSION=local` | Production image `kioku:local` |
| `make tools` | Install golangci-lint, govulncheck, gopls |
| `make help` | List targets |

## Testing tiers

1. **Unit** (`make test`): pure logic and app services against `memstore` fakes. No database, seconds.
2. **Integration** (`make test-integration`, build tag `integration`): `internal/store/postgres` against real Postgres, and `test/e2e`, which drives the full HTTP server with an MCP client.
3. **Defect** (`make test-defect`, build tag `defect`): `TestDefect_...` tests that fail until a known bug is fixed.

## Connect Claude

Claude calls the server from Anthropic's cloud, so it needs a public https URL; `localhost` will not work. Once the server is deployed, add the connector URL in Claude as a custom connector with no sign-in and set the Kioku tools to always allow. Exact steps: [docs/runbooks/connect-claude.md](docs/runbooks/connect-claude.md).

## Project layout

```
cmd/kioku/            the binary: serve, migrate, user, token, report, export
internal/
  config/ logging/ clock/        infrastructure
  japanese/ srs/ domain/         pure logic: normalisation, FSRS mapping, streak/mistake/plan rules
  store/                         repository interfaces; postgres/ (only package importing pgx); memstore/ (fakes)
  app/                           use-case services used by MCP tools and the dashboard
  auth/                          tokens (HMAC with TOKEN_PEPPER)
  mcpserver/                     MCP tools and server instructions
  httpserver/                    routes, host check, rate limit, health
  web/                           dashboard at /app (templates, static files)
migrations/           goose SQL migrations, embedded
test/e2e/             full HTTP + MCP client tests (build tag integration)
scripts/              decision.sh, check-decisions.sh, cover-gate.sh, setup-repo.sh
docs/                 PRD, ARCHITECTURE, PLAN, decisions.jsonl, runbooks/
```
