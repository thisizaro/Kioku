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

First-time setup outside the container: `scripts/setup-repo.sh "Your Name" you@example.com` (enables git hooks and sets the commit identity).
