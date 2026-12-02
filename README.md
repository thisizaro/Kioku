# Kioku (記憶)

**Claude teaches. Kioku remembers.**

Kioku is a remote MCP server that gives Claude a long-term memory for teaching Japanese. Add it to Claude as a custom connector, and any chat on any device, including voice mode on a phone, starts with your profile, the words due for review today, your recurring mistakes and last lesson's plan. At the end of a lesson Claude saves everything in one call, and Kioku schedules each word with FSRS spaced repetition.

Status: under construction. See [docs/PLAN.md](docs/PLAN.md).

## Documents

- [docs/PRD.md](docs/PRD.md): what and why
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md): how (schema, MCP tool contracts, algorithms, deployment, task list)
- [docs/PLAN.md](docs/PLAN.md): status and what needs the maintainer
- [docs/decisions.jsonl](docs/decisions.jsonl): decisions and incidents (`scripts/decision.sh list`)
- [AGENTS.md](AGENTS.md): rules for anyone, human or agent, working in this repository

## Stack

Go 1.27, the official MCP Go SDK (stateless Streamable HTTP), `net/http`, `log/slog`, PostgreSQL with `pgx` and goose migrations, go-fsrs v4. Deployed as one static binary on Google Cloud Run with Neon Postgres.

## Develop

Open the repository in the dev container (`.devcontainer/`: Go, tools and a Postgres 17 service), then:

```sh
make check              # format check, vet, lint, unit tests, build, vulnerability check, decision log
make test-integration   # store and end-to-end tests against the dev container's Postgres
make run                # server on :8080
```

Outside the dev container, start Postgres with `docker compose -f compose.local.yaml up -d --wait` and set `DATABASE_URL=postgres://kioku:kioku@127.0.0.1:55432/kioku?sslmode=disable`.

## Run it locally

```sh
docker compose -f compose.local.yaml up -d --wait
export DATABASE_URL='postgres://kioku:kioku@127.0.0.1:55432/kioku?sslmode=disable'
export TOKEN_PEPPER="$(openssl rand -hex 32)"      # keep it: tokens stop working if it changes
go run ./cmd/kioku migrate up
go run ./cmd/kioku user create --name "Your name"  # prints the connector URL once
go run ./cmd/kioku serve                           # http://localhost:8080
```

The connector URL is `http://localhost:8080/mcp/u/<token>`. Clients that can send headers may use `http://localhost:8080/mcp` with `Authorization: Bearer <token>` instead. `kioku token rotate` and `kioku token revoke` (with `--user ID --label claude-connector|dashboard`) replace or disable a token. `curl http://localhost:8080/readyz` answers `{"ok":true}` once the database is reachable.

## Run the image

The image starts in production mode. It refuses to start without `ALLOWED_HOSTS`, `DATABASE_URL` (with `sslmode=require` for a remote database), `TOKEN_PEPPER` and an https `PUBLIC_BASE_URL`. Every setting is listed in `.env.example`.

```sh
make docker-build VERSION=local
```

First-time setup outside the container: `scripts/setup-repo.sh "Your Name" you@example.com` (enables git hooks and sets the commit identity).
