# Deploy

Kioku is free to run: your own computer runs the server and its database with Docker, and Tailscale Funnel gives it the public https address Claude needs. Run every command from the repository root.

## Self-host with Docker and Tailscale Funnel (recommended, free)

Know this first:

- **Your computer must be on and awake** whenever you use Kioku, including from your phone. Claude calls the server from Anthropic's cloud, so while the computer sleeps no lesson can be saved. An always-on machine (an old PC or a Raspberry Pi) avoids this.
- Measured once, 2026-12-09, on the maintainer's Windows machine with Docker Desktop (WSL 2): from `docker compose up` to a created user and green health checks took 77 seconds. Docker's build cache may have been warm, and Tailscale setup is not included.
- Tailscale Funnel is in beta and available on all Tailscale plans, including the free one (https://tailscale.com/kb/1223/funnel, page validated 2026-01-20).

1. Install Docker Desktop and Tailscale, sign in to Tailscale, and in the Tailscale admin console turn on MagicDNS and HTTPS certificates (https://tailscale.com/kb/1223/funnel lists both as prerequisites). Find your machine's name with `tailscale status`. Your address is `https://<machine>.<tailnet>.ts.net`.

2. Create `.env` next to `compose.yaml` (git ignores it) with these lines. Generate each secret with `openssl rand -hex 32`; on Windows run that in WSL or Git Bash, since PowerShell has no `openssl`.

   ```sh
   TOKEN_PEPPER=<64 hex characters>
   SESSION_SECRET=<64 hex characters>
   POSTGRES_PASSWORD=<64 hex characters>
   PUBLIC_BASE_URL=https://<machine>.<tailnet>.ts.net
   ALLOWED_HOSTS=<machine>.<tailnet>.ts.net,localhost
   ```

   `.env` holds your secrets in plain text. On Linux or macOS run `chmod 600 .env`; keep it out of cloud-synced folders. Copy `TOKEN_PEPPER` into your password manager before you create your user: if it changes, every token stops working. Set `POSTGRES_PASSWORD` before the first start; the database keeps the password it was created with.

3. Start Kioku. This builds the image, starts Postgres, applies the migrations and starts the server on `127.0.0.1:8080` (stop `make run` first if it uses that port). Docker starts Kioku again whenever Docker starts, so set Docker Desktop to start when you sign in.

   ```sh
   docker compose up -d --build --wait
   curl http://localhost:8080/healthz   # {"ok":true}
   ```

4. Create yourself. It prints your connector URL and dashboard token once; store both.

   ```sh
   docker compose run --rm kioku user create --name "Your name" --tz Asia/Kolkata
   ```

5. Publish it with Funnel, in the background so it keeps running (https://tailscale.com/kb/1311/tailscale-funnel):

   ```sh
   tailscale funnel --bg 8080
   tailscale funnel status
   curl https://<machine>.<tailnet>.ts.net/healthz
   ```

   Turn it off with `tailscale funnel --bg 8080 off`.

   Check your setup: `docker compose run --rm kioku doctor` checks your settings, the database and the public address, and tells you what to fix.

6. Add the connector URL in Claude: [connect-claude.md](connect-claude.md). Open the dashboard at `https://<machine>.<tailnet>.ts.net/app` (or `http://localhost:8080/app` on the same computer) and sign in with the dashboard token.

Stop with `docker compose down`; your data stays in the `kioku-data` volume (`down -v` deletes it).

**Back up before every update.** Migrations only go forward, so take a database dump first:

```sh
docker compose exec -T db pg_dump -U kioku -d kioku --format=custom > kioku-backup.dump
git pull
docker compose up -d --build --wait      # migrations run first
```

To restore a dump into an empty database (this deletes the current data):

```sh
docker compose down -v
docker compose up -d --wait db
docker compose exec -T db pg_restore -U kioku -d kioku --no-owner < kioku-backup.dump
docker compose up -d --build --wait
```

For a readable per-learner copy, see the export in [backup-restore.md](backup-restore.md).

Fallback without a Tailscale account: a Cloudflare quick tunnel (`cloudflared tunnel --url http://localhost:8080`) needs no account, but its address changes every time it starts, so you would add the connector again each time (https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/do-more-with-tunnels/trycloudflare/).

Do not point an uptime monitor at `/readyz`: it queries the database on every call. Use `/healthz`.

## Development: Postgres only

For working on the code, `compose.local.yaml` runs just Postgres on `127.0.0.1:55432`:

```sh
docker compose -f compose.local.yaml up -d --wait
export DATABASE_URL='postgres://kioku:kioku@127.0.0.1:55432/kioku?sslmode=disable'
export TOKEN_PEPPER="$(openssl rand -hex 32)"
go run ./cmd/kioku migrate up
go run ./cmd/kioku serve        # or: make run
```

## Paused: Cloud Run and Neon

Paused while the team runs Kioku for free (DEC-0049). These are the steps from ARCHITECTURE section 15. Re-check the current Google Cloud and Neon documentation and pricing before you start.

1. Variables, project and APIs:

   ```sh
   export PROJECT_ID=kioku-<suffix> REGION=us-central1 SA=kioku-run
   gcloud projects create $PROJECT_ID && gcloud config set project $PROJECT_ID
   gcloud billing projects link $PROJECT_ID --billing-account <BILLING_ACCOUNT_ID>
   gcloud services enable run.googleapis.com cloudbuild.googleapis.com \
     artifactregistry.googleapis.com secretmanager.googleapis.com
   gcloud iam service-accounts create $SA --display-name "Kioku Cloud Run"
   ```

2. In the Neon console, create a project named `kioku` in a US region near `$REGION`. Copy the pooled connection string (its host ends in `-pooler`) and the direct one. Both need `sslmode=require`.

   ```sh
   export DATABASE_URL='<pooled connection string>'
   export DATABASE_URL_DIRECT='<direct connection string>'
   ```

3. Secrets. Reuse the `TOKEN_PEPPER` from your password manager if tokens already exist.

   ```sh
   printf %s "$DATABASE_URL"           | gcloud secrets create kioku-database-url   --data-file=-
   printf %s "$TOKEN_PEPPER"           | gcloud secrets create kioku-token-pepper   --data-file=-
   printf %s "$(openssl rand -hex 32)" | gcloud secrets create kioku-session-secret --data-file=-
   for s in kioku-database-url kioku-token-pepper kioku-session-secret; do
     gcloud secrets add-iam-policy-binding $s \
       --member "serviceAccount:$SA@$PROJECT_ID.iam.gserviceaccount.com" \
       --role roles/secretmanager.secretAccessor
   done
   ```

4. Set a budget alert: Console > Billing > Budgets & alerts.

5. Migrate from your machine against the direct URL. `migrate` refuses a pooled URL.

   ```sh
   go run ./cmd/kioku migrate up
   ```

6. Deploy. The service URL is unknown the first time: deploy once, then deploy again with the real `PUBLIC_BASE_URL` and `ALLOWED_HOSTS`.

   ```sh
   gcloud run deploy kioku --source . --region $REGION \
     --service-account $SA@$PROJECT_ID.iam.gserviceaccount.com \
     --allow-unauthenticated \
     --set-secrets DATABASE_URL=kioku-database-url:latest,TOKEN_PEPPER=kioku-token-pepper:latest,SESSION_SECRET=kioku-session-secret:latest \
     --set-env-vars KIOKU_ENV=production,LOG_LEVEL=info,PUBLIC_BASE_URL=https://<service-host>,ALLOWED_HOSTS=<service-host> \
     --min-instances 0 --max-instances 3 --cpu 1 --memory 256Mi \
     --concurrency 40 --timeout 60s --cpu-boost
   ```

   `--allow-unauthenticated` is needed because Claude must reach the endpoint; the token in the URL is the authentication.

7. Create your user in Neon from your machine, with the same `TOKEN_PEPPER` and the real `PUBLIC_BASE_URL` so the printed URL is right. Then follow [connect-claude.md](connect-claude.md).

   ```sh
   PUBLIC_BASE_URL=https://<service-host> go run ./cmd/kioku user create --name "Your name" --tz Asia/Kolkata
   curl https://<service-host>/readyz
   ```

To ship a new version, run step 5 if there are new migrations, then step 6.
