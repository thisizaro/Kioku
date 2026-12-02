# Token rotation

Each learner has two tokens: `claude-connector` (inside the connector URL) and `dashboard` (to sign in to the dashboard at `/app`). Only an HMAC hash of each is stored, so a lost token cannot be shown again: rotate it.

Run these from your machine with the production `DATABASE_URL`, the same `TOKEN_PEPPER` the server uses and, for connector URLs, the real `PUBLIC_BASE_URL`. You need the user id that `kioku user create` printed. To find it, run `kioku report`: it lists every user with their id.

## Rotate (replace) a token

Use this when a token may have leaked, or you lost it.

```sh
go run ./cmd/kioku token rotate --user <user-id> --label claude-connector
go run ./cmd/kioku token rotate --user <user-id> --label dashboard
```

The command revokes every valid token with that label and prints the new one once. Store it in your password manager.

What breaks, at once:

- `claude-connector`: Claude's calls with the old URL get 401. Edit the Kioku connector in Claude, paste the new URL, and check it with ping ([connect-claude.md](connect-claude.md)).
- `dashboard`: the old token no longer signs in. Browsers already signed in stay signed in until their 30-day cookie expires (DEC-0045). To sign every browser out now, replace `SESSION_SECRET` with a new value and restart the server.

## Revoke without a replacement

Use this to cut off access entirely.

```sh
go run ./cmd/kioku token revoke --user <user-id> --label claude-connector
```

It prints how many tokens it revoked. Nothing is deleted: the learner's data stays, and `token rotate` issues a fresh token later.

## Changing TOKEN_PEPPER

Changing the pepper invalidates every token of every user at once. Only do it if the pepper itself leaked: update the secret, redeploy, then rotate both tokens of every user.
