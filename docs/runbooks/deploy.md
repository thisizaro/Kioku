# Deploy

Two ways to run Kioku: on your machine with Docker Desktop (now), and on Cloud Run with Neon (later). Run every command from the repository root.

## Local, with Docker Desktop

1. Start Postgres (loopback only, its own volume):

   ```sh
   docker compose -f compose.local.yaml up -d --wait
   export DATABASE_URL='postgres://kioku:kioku@127.0.0.1:55432/kioku?sslmode=disable'
   ```

2. Create the token pepper once and keep it in your password manager. Every token stops working if it changes.

   ```sh
   export TOKEN_PEPPER="$(openssl rand -hex 32)"
   ```

3. Apply the migrations and create yourself. `user create` prints the connector URL and the dashboard token once; store both.

   ```sh
   go run ./cmd/kioku migrate up
   go run ./cmd/kioku user create --name "Your name" --tz Asia/Kolkata
   ```

4. Build the image and run it on the compose network, so it reaches the database as `db`. The image defaults to production mode; `KIOKU_ENV=development` relaxes the production checks for a local run.

   ```sh
   make docker-build VERSION=local
   docker run --rm --name kioku --network kioku-local_default -p 127.0.0.1:8080:8080 \
     -e KIOKU_ENV=development \
     -e DATABASE_URL='postgres://kioku:kioku@db:5432/kioku?sslmode=disable' \
     -e TOKEN_PEPPER="$TOKEN_PEPPER" \
     kioku:local
   ```

5. Check it, in another terminal:

   ```sh
   curl http://localhost:8080/healthz   # {"ok":true}: the process is up
   curl http://localhost:8080/readyz    # {"ok":true}: the database answers
   ```

   Open http://localhost:8080/app and sign in with the dashboard token. Without `SESSION_SECRET` the server makes a random one at start, so you sign in again after each restart; set it (`openssl rand -hex 32`) to keep sign-ins.

Without Docker, `go run ./cmd/kioku serve` (or `make run`) does the same with the variables from steps 1 and 2.

Claude calls the server from Anthropic's cloud, so it cannot reach `localhost`. To connect Claude you need a public https URL: set `PUBLIC_BASE_URL` to it and add its host to `ALLOWED_HOSTS`. Tunnels are out of scope here; the Cloud Run deploy below gives you such a URL.

Stop the server with Ctrl-C (the container is removed). `docker compose -f compose.local.yaml down` stops Postgres and keeps its data; add `-v` only to delete the data.

## Later: Cloud Run and Neon

Not done yet. These are the steps from ARCHITECTURE section 15. Re-check the current Google Cloud and Neon documentation and pricing before you start.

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
