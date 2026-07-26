# Personal Finance Analyzer

Local Go app that ingests photos of (German REWE-style) shopping receipts, uses an
LLM to extract structured data, stores it in Postgres, lets you review/correct the
extraction and tag items, and breaks down spending over time by item and by tag.
Duplicate uploads are detected and rejected, interactive charts let you drill into
spending, and access is gated behind a single-user password login.

## Stack
- Go 1.25, single binary (`cmd/pfa`)
- Postgres 17 via Docker (host port **5433**, so it won't clash with other local PG)
- OpenRouter `google/gemini-2.5-flash` for vision extraction (~$0.002/receipt)
- Server-rendered UI (`html/template`), no JS build step

## Setup
```bash
docker compose up -d          # starts postgres on :5433
go build -o pfa ./cmd/pfa     # build the binary
```
`.env` must contain `OPENROUTER_API_KEY=...`. Login requires seeding a user:
`PFA_ADMIN_USERNAME` and `PFA_ADMIN_PASSWORD` (created on first `serve`; a no-op
if the user already exists). Optional overrides: `DATABASE_URL`, `PORT`
(default 8080), `PFA_MODEL`, `PFA_IMAGE_DIR` (default `img`), `ENVIRONMENT_MODE`
(`development` (default) or `production` — the latter enables the secure
`__Secure-session` cookie).

Migrations run automatically on startup.

## Usage
```bash
./pfa serve                   # web UI at http://localhost:8080
./pfa ingest ./img            # CLI: extract every image in ./img
./pfa ingest a.jpg b.jpg      # CLI: extract specific files
```

### Web UI
- **Belege** (`/`) — all receipts with totals; click a date to open one.
- **Hochladen** (`/upload`) — upload a photo; it's extracted and you land on its detail page.
- **Receipt detail** (`/receipts/{id}`) — the image, editable header + line items, the raw
  model extraction trace, and a reconciliation check (flags when line-item sum ≠ printed total
  so you can spot/fix misreads). Add arbitrary tags per item (e.g. `cheese`, `luxury`).
- **Auswertungen** (`/reports`) — spend over time by item name (substring, case-insensitive)
  or by tag.
- **Diagramme** (`/analyze`) — interactive Chart.js charts: a spend-over-time timeline
  (click a bucket to list its items; click an item to filter the timeline to it) and a
  top-spend chart over a configurable date window, by item or tag.
- **Login** (`/login`) — all pages above require a session; unauthenticated requests
  redirect here. `/api/health` is public (used by the Railway healthcheck).

## Deployment (Railway)
`Dockerfile` (multi-stage, static binary → alpine) and `railway.toml` (healthcheck on
`/api/health`) are set up for Railway. `.github/workflows/ci.yml` runs build/vet/tests
against a Postgres service container on every push/PR, then deploys on push to `main`.

Configure these in the GitHub repo before enabling deploys:
- **Secrets**: `RAILWAY_TOKEN`, `OPENROUTER_API_KEY`, `PFA_ADMIN_USERNAME`, `PFA_ADMIN_PASSWORD`
- **Variable**: `RAILWAY_SERVICE_NAME` (your Railway service name)

Railway provides `DATABASE_URL` and `PORT` automatically. The CI deploy step sets
`ENVIRONMENT_MODE=production` (secure cookies) and the admin creds. Uploaded images are
stored under `PFA_IMAGE_DIR` (`/data/img` in the container); Railway's filesystem is
ephemeral, so mount a volume there to persist originals — receipt *data* lives in Postgres
regardless, so image loss only means re-uploading photos.

## Money & locale
Amounts are stored as integer euro-cents and parsed/formatted in German notation
(`1.234,56`). See `internal/money`.

## Tests
```bash
go test ./...
```
Unit tests cover money parsing/formatting and receipt parsing (with a golden fixture
of a real Gemini extraction). `internal/store` has an integration test that runs against
the local Postgres (skips if unreachable); override with `PFA_TEST_DATABASE_URL`.

## Layout
```
cmd/pfa/            entrypoint (serve | ingest)
internal/config     env/.env loading
internal/money      EUR cents <-> German formatting
internal/db         pgx pool + embedded migrations
internal/store      domain types + all SQL (receipts, items, tags, reports)
internal/auth       Argon2id passwords, Postgres-backed sessions, middleware
internal/llm        OpenRouter vision call, captures raw trace + cost
internal/receipt    maps LLM output -> domain, German number/date parsing, dedup keys
internal/ingest     shared extract->persist service (CLI + web upload), dedup checks
internal/server     HTTP handlers + templates
```
