# Backup and restore

## Weekly export

Once a week, write a full JSON export of each learner to a dated file. Run it from your machine with the production `DATABASE_URL` (the export only reads; `TOKEN_PEPPER` is not needed).

```sh
go run ./cmd/kioku report                     # lists each user with their id
go run ./cmd/kioku export --user <user-id> --out "kioku-export-$(date +%F).json"
```

Without `--out` the document goes to stdout. With `--out` the file is created readable by you only (mode 0600) and is written only after the whole export succeeded. An unknown user id fails with `no user with id ...` and writes nothing.

The file holds everything about the learner: user, profile, sessions with summaries and notes, words, cards, review logs, mistake patterns and events, and course plans with units. It holds no tokens or token hashes. It does hold the learner's own sentences, so keep it somewhere private (an encrypted drive or password-manager attachment), not in this repository.

The format: one JSON object with `format` set to `kioku-export` and a `format_version`. Field names are the database column names; instants are RFC 3339 in UTC; learner-local dates are `YYYY-MM-DD`; a value that was never set is `null`.

There is no import command yet. To restore from an export, the rows would have to be loaded back with SQL; treat the export as the copy of last resort and as a way to take your data elsewhere.

## Weekly self-check

The same week, run the report:

```sh
go run ./cmd/kioku report            # last 7 days; --days N for 1 to 365
```

It shows, per learner, lessons finished, the share saved by `end_session` (target 90 % or more), auto-closed lessons, minutes, words added, reviews and open mistake patterns. It prints no learner text. Tool error rate and latency are only in the server logs: in Cloud Logging, filter on `jsonPayload.message="tool_call"`, and add `AND jsonPayload.ok=false` for failures.

## Neon point-in-time restore

Neon can restore a database branch to an earlier moment. How far back depends on your Neon plan and is **unverified here**: check the current Neon documentation and your plan's history retention before you rely on it.

The safe pattern, when something wrote bad data:

1. In the Neon console, create a branch from the main branch at a time just before the problem, or restore the main branch to that time; follow the current Neon documentation for the exact steps.
2. Point a local `kioku report` (and, if needed, `kioku export`) at the restored branch's connection string to check that it has what you expect.
3. Only then switch production to it: update the `kioku-database-url` secret (and your `DATABASE_URL_DIRECT`) and redeploy ([deploy.md](deploy.md)).

Log the incident in `docs/decisions.jsonl` with `scripts/decision.sh add`.
