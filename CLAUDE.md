# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

A Go web service that serves church service calendar data from multiple Orthodox churches in Sweden. Data is scraped periodically by an ingestion job and stored in Firestore. The web service reads from Firestore. Deployed on Google Cloud Run at https://ortodoxagudstjanster.se.

## System Architecture

```
┌──────────────────────────────────────────────────────────┐
│ Ingestion (6x daily, every 3h during daytime)            │
│ Cloud Scheduler → Cloud Run Job → Scrape → Firestore     │
└──────────────────────────────────────────────────────────┘
                                          ↓
┌──────────────────────────────────────────────────────────┐
│ Web Service                                              │
│ ortodoxagudstjanster.se → Cloud Run → Read Firestore     │
└──────────────────────────────────────────────────────────┘
```

- **Web Service** (`cmd/server`): Serves the calendar UI and API, reads from Firestore
- **Ingestion Job** (`cmd/ingest`): Runs all scrapers, stores results in Firestore
- **Cloud Scheduler**: Triggers ingestion every 3 hours during daytime (`0 6,9,12,15,18,21 * * *`)

## Development Setup

Requires Go 1.25+.

```bash
go mod download
```

## Running Locally

### Web Server (requires Firestore access)

```bash
export GCP_PROJECT_ID=ortodoxa-gudstjanster
export FIRESTORE_COLLECTION=services
go run ./cmd/server
```

The server starts on port 8080 (configurable via `PORT` env var). Templates are embedded in the binary, so restart the server after changing HTML.

### Ingestion Job (requires GCS and OpenAI API)

```bash
export GCP_PROJECT_ID=ortodoxa-gudstjanster
export FIRESTORE_COLLECTION=services
export GCS_BUCKET=ortodoxa-gudstjanster-ortodoxa-store
export GCS_UPLOAD_BUCKET=ortodoxa-gudstjanster-ortodoxa-uploads  # optional
export OPENAI_API_KEY=your-api-key
go run ./cmd/ingest
```

Note: this writes to the production Firestore and reloads the live site (`cmd/ingest` posts to `https://ortodoxagudstjanster.se/reload-parishes`).

### Environment Variables

**Web Server:**
- `PORT` - Server port (default: 8080)
- `GCP_PROJECT_ID` - GCP project ID (required)
- `FIRESTORE_COLLECTION` - Firestore collection name (default: `services`)
- `SMTP_HOST` - SMTP server hostname (e.g., `smtp.gmail.com`)
- `SMTP_PORT` - SMTP server port (e.g., `587`)
- `SMTP_USER` - SMTP username/email
- `SMTP_PASS` - SMTP password (use app password for Gmail)
- `SMTP_TO` - Email address to receive feedback notifications

**Ingestion Job:**
- `GCP_PROJECT_ID` - GCP project ID (required)
- `FIRESTORE_COLLECTION` - Firestore collection name (default: `services`)
- `GCS_BUCKET` - GCS bucket for Vision API results cache (required)
- `GCS_UPLOAD_BUCKET` - GCS bucket for manually uploaded schedule images (optional, enables fallback)
- `OPENAI_API_KEY` - Required for scrapers that use OpenAI Vision API
- `SMTP_HOST` - SMTP server hostname for alerting (optional, enables email alerts)
- `SMTP_PORT` - SMTP server port for alerting
- `SMTP_USER` - SMTP username/email for alerting
- `SMTP_PASS` - SMTP password for alerting
- `SMTP_TO` - Email address to receive ingestion alerts

## Running with Docker

```bash
docker build -t ortodoxa-gudstjanster .

# Run web server
docker run -p 8080:8080 \
  -e GCP_PROJECT_ID=ortodoxa-gudstjanster \
  -e FIRESTORE_COLLECTION=services \
  ortodoxa-gudstjanster ./server

# Run ingestion
docker run \
  -e GCP_PROJECT_ID=ortodoxa-gudstjanster \
  -e FIRESTORE_COLLECTION=services \
  -e GCS_BUCKET=ortodoxa-gudstjanster-ortodoxa-store \
  -e OPENAI_API_KEY=your-api-key \
  ortodoxa-gudstjanster ./ingest
```

## Endpoints

- `GET /` - Web UI showing the calendar (county prompt on first visit, parish and language filters)
- `GET /api/services` - JSON API returning all services (`/services` redirects here)
- `GET /api/parishes` - JSON API returning all parishes from uMap (address, county, coordinates)
- `GET /api/last-updated` - Batch ID of the latest ingestion run (`/last-updated` redirects here)
- `GET /calendar.ics` - ICS calendar feed. Filters: `includeCounties=`, `includeParishes=`, `includeLang=`; legacy `include=` and `exclude=` still work; no parameters means Stockholm only
- `GET /calendar` - Calendar subscription page; builds the visitor's own ICS link from the start page's saved filters
- `GET /parishes` - Parish list and map; `GET /parish/{slug}` - parish page
- `GET /event/...` - Single service page
- `GET /feedback` - Feedback form page
- `POST /feedback` - Submit feedback (sends email via SMTP)
- `GET /about`, `/privacy`, `/byzantine-time` - Static pages
- `GET /health` - Health check endpoint

## Project Structure

```
ortodoxa-gudstjanster/
├── cmd/
│   ├── server/main.go       # Web server entry point (reads from Firestore)
│   ├── ingest/main.go       # Ingestion job entry point (scrapes → Firestore)
│   ├── scrape/              # Run the Finska, Gomos, Heliga Anna and Ryska scrapers locally
│   ├── extract-text/        # Print the raw Kristi Förklaring schedule text
│   └── srpska-*/            # Standalone tools for the Sankt Sava recurring schedule
├── internal/
│   ├── model/
│   │   ├── service.go       # ChurchService data model
│   │   └── correction.go    # Manual corrections applied during ingestion
│   ├── address/address.go   # Location normalization (run on every service during ingestion)
│   ├── email/email.go       # Shared SMTP email package (used by web + ingest)
│   ├── firestore/client.go  # Firestore client for storing/retrieving services
│   ├── umap/client.go       # Fetches parish data from the uMap map
│   ├── srpska/              # Recurring-schedule helpers (Swedish weekday names etc.)
│   ├── scraper/
│   │   ├── scraper.go       # Scraper interface, registry, HTTP helpers
│   │   ├── icsutil.go       # ICS parsing and recurrence expansion for calendar scrapers
│   │   ├── finska.go        # Helige Nikolai (HTML parsing)
│   │   ├── gomos.go         # St. Georgios (Vision API OCR, upload-bucket fallback)
│   │   ├── heligaanna.go    # Heliga Anna (HTML parsing)
│   │   ├── ryska.go         # Kristi Förklaring (Vision API)
│   │   ├── heligesergij.go  # Helige Sergij (Telegram posts, parsed with OpenAI)
│   │   ├── demetrios.go     # De Helige Demetrios & Nestor, Örebro (Vision API)
│   │   ├── ukrainska.go     # Pochaiv-ikonens ukrainska församling (Vision API)
│   │   ├── sommarlager.go   # Ortodoxt sommarläger (Vision API)
│   │   ├── gcalendar.go     # Google Calendar: Heliga Anna / St. Ignatios
│   │   ├── gcalendar_manual.go # User-curated Google Calendar (parish set per event; e.g. Sankt Sava)
│   │   ├── uppstandelse.go  # Kristi Uppståndelse, Göteborg (Google Calendar)
│   │   ├── romanian.go      # Sankt Göran (Google Calendar)
│   │   ├── sigfrid.go       # Helige Sigfrid och Rafael, Linköping (Google Calendar)
│   │   ├── rumanska_linkoping.go # Rumänska ortodoxa kyrkan i Linköping (Google Calendar)
│   │   └── uploads.go       # Manually uploaded schedule images (e.g. Helige Giorgis)
│   ├── cache/cache.go       # HTTP response cache (used by scrapers)
│   ├── store/
│   │   ├── store.go         # Store interface and local file implementation
│   │   ├── gcs.go           # Google Cloud Storage implementation
│   │   └── bucket_reader.go # Read-only GCS bucket access (for upload bucket)
│   ├── vision/              # OpenAI client (schedule OCR, text parsing, titles)
│   └── web/
│       ├── handler.go       # HTTP handlers and ICS generation (uses ServiceFetcher interface)
│       ├── parish.go        # Parish data for pages and filters
│       ├── offsite.go       # Off-site venue detection and ICS location formatting
│       ├── templates/       # Embedded HTML templates (_theme.html holds shared parts)
│       └── static/          # Images for the calendar instructions
├── scripts/
│   ├── deploy.sh            # Build, push and deploy web service + ingestion job
│   ├── inspect-firestore.go # CLI tool to inspect Firestore contents
│   ├── list-titles.go       # CLI tool to list title → service_name mappings
│   ├── add-correction.go    # Add a manual correction for a scraped event
│   ├── delete-events.go, delete-source.go # Remove services from Firestore
│   └── umap-*.go            # List, add and delete markers on the parish map
├── terraform/               # Infrastructure as code (Google Cloud)
│   ├── main.tf              # Provider config
│   ├── variables.tf         # Input variables
│   ├── storage.tf           # GCS bucket, Artifact Registry
│   ├── secrets.tf           # Secret Manager resources
│   ├── cloudrun.tf          # Cloud Run service, domain mapping
│   ├── firestore.tf         # Firestore database and indexes
│   ├── job.tf               # Cloud Run Job for ingestion
│   ├── scheduler.tf         # Cloud Scheduler for periodic ingestion
│   ├── iam.tf               # Service accounts, permissions
│   └── outputs.tf           # Service URL, bucket name, job names
├── run.sh                   # Docker build and run script
├── run_tests.sh             # Test runner for scraper tests
└── Dockerfile               # Multi-stage Alpine build (builds both binaries)
```

## Scripts

### Inspect Firestore

View the contents of the Firestore `services` collection:

```bash
# Show counts per source
go run scripts/inspect-firestore.go -count

# Show 10 documents (default)
go run scripts/inspect-firestore.go

# Filter by source
go run scripts/inspect-firestore.go -source="St. Georgios Cathedral" -limit=5

# Show all documents
go run scripts/inspect-firestore.go -limit=0

# Use different project/collection
go run scripts/inspect-firestore.go -project=my-project -collection=my-collection -count
```

### List Titles

Show a table of title → service_name for all services in Firestore:

```bash
go run scripts/list-titles.go
```

## Adding a New Scraper

1. Create a new file in `internal/scraper/` (e.g., `mychurch.go`)
2. Implement the `Scraper` interface:
   ```go
   type Scraper interface {
       Name() string
       Fetch(ctx context.Context) ([]model.ChurchService, error)
   }
   ```
3. Register it in `cmd/ingest/main.go`:
   ```go
   registry.Register(scraper.NewMyChurchScraper())
   ```

## Ingestion Alerting

When a scraper returns fewer services than are currently stored in Firestore for that source, the ingestion job:
1. **Skips the replacement** — existing data in Firestore is preserved
2. **Saves rejected data** to GCS under `diagnostics/{source-name}/{timestamp}.json` for inspection
3. **Sends an email alert** (if SMTP is configured) with the scraper name, old/new counts, and GCS path to the rejected data

This prevents broken scrapers or flaky networks from silently replacing good data with incomplete data.

## Locations

- Scrapers should output locations as "Street N, postcode City", without ", Sweden"
- `address.Normalize` runs on every service during ingestion; its `canonical` map fixes known address variants
- Stored locations keep a leading venue name, since the location tag falls back to it. `icsLocation` strips the venue name and adds ", Sweden" only when writing the ICS feed

## Web Frontend

- All user-facing text is in Swedish. Instructions should use the names shown on Swedish-language devices (e.g. "Synkronisera", "Lägg till abonnerad kalender"). Check them against Apple's and Google's Swedish help pages (e.g. support.apple.com/sv-se) rather than guessing
- The start page and `/calendar` share the saved filters in localStorage (`includedParishes`, `includedLanguages`) and the link-building code in the `subscribe-js` template in `_theme.html`. Change both pages together

## Parish Data (uMap)

Parishes come from the [Ortodoxi i Sverige](https://umap.openstreetmap.fr/sv/map/ortodoxi-i-sverige_1414550) uMap. Each ingestion run syncs them to Firestore and calls `/reload-parishes`, so uMap edits show up after the next run. Notable marker properties:
- `address` - A leading venue name ("Sankt Matteus kapell, Sannaplan 1, 414 74 Göteborg") is used as the location tag when other parishes hold services there; otherwise the tag uses `short_name`
- `venues` - Comma-separated slugs of host parishes, for a parish without a building of its own (e.g. Kristi Uppståndelse: `rumanska-goteborg, sveti-stefan-decanski-goteborg`). Such a parish gets no pin of its own on `/parishes` but is listed in its hosts' popups. Its parish page shows the host buildings instead of an address. Every one of its services gets a location tag ("Plats ej angiven" when the event has no location), and ICS titles get "(i <venue>)" instead of "(obs: <venue>)"
- Parishes at the same street address and town share one map marker, even if their uMap markers are placed apart

## Data Storage

### Firestore

Services are stored in the `services` collection with:
- Document ID: SHA256 hash of `(source, date, service_name, time)`
- Fields: `parish`, `source`, `source_url`, `date`, `day_of_week`, `service_name`, `title`, `location`, `time`, `occasion`, `notes`, `language`, `batch_id`
- `parish` identifies the church (used for UI filtering/grouping); `source` describes where the data came from (displayed as "Källa"). For most scrapers these are identical; the Google Calendar manual scraper can set them differently. Legacy docs without `parish` fall back to `source`.
- Composite index on `source` + `date` for efficient queries

### Vision API Cache (GCS)

Permanent cache for OpenAI Vision API results:
- Keyed by image checksum (SHA256)
- Stored in GCS bucket `ortodoxa-gudstjanster-ortodoxa-store`
- Prevents re-processing identical images
- Cache keys carry a version prefix (e.g. `gomos-ocr/v3/`). Bumping it sends every image to OpenAI again, which costs money; do it only when a prompt change requires it

### Title Cache (GCS)

Permanent cache for AI-generated short titles (1-2 words) for service names:
- Stored in GCS bucket `ortodoxa-gudstjanster-ortodoxa-store` under `titles/v1/`
- Keyed by SHA256 hash of the `service_name` string
- Generated during ingestion using `gpt-4o-mini`; cached per individual service name
- Title generation failure is non-fatal — ingestion proceeds without titles

### Manual Upload Bucket (GCS)

Fallback source for schedule images when a church website doesn't publish them:
- Bucket: `ortodoxa-gudstjanster-ortodoxa-uploads`
- Images organized by parish prefix (e.g., `gomos/march-2026.jpg`)
- Ingest SA has read-only access; images are uploaded manually
- The Gomos scraper tries its website first, then falls back to `gomos/` in this bucket

## Vision API Integration

Some scrapers (Gomos, Ryska) use OpenAI Vision API to extract schedules from images or text:
- `ExtractSchedule`: OCR from schedule images (gpt-4o)
- `ExtractScheduleFromText`: Parse schedule from extracted text (gpt-4o-mini)
- `CompareScheduleImages`: Detect duplicate schedules in different languages (gpt-4o-mini)
- `GenerateTitles`: Generate short 1-2 word titles from service names (gpt-4o-mini)

The Gomos scraper filters duplicate images (same schedule in Swedish/Greek) before processing.

## Testing

```bash
# Unit tests (fast, offline; -short skips tests that hit live websites,
# and tests that need OpenAI skip themselves without OPENAI_API_KEY)
go test -short ./...

# Scraper tests against the live websites
./run_tests.sh
```

`run_tests.sh` requires `OPENAI_API_KEY` in `gitignore/apikey.txt` and verifies each scraper returns events.

## Deployment (Google Cloud)

Infrastructure is managed with Terraform in `terraform/`.

### Initial Setup

```bash
cd terraform

# First time setup
terraform init
cp terraform.tfvars.example terraform.tfvars
# Edit terraform.tfvars with your project_id

# Deploy infrastructure
terraform apply
```

### Deploy New Version

```bash
./scripts/deploy.sh

# The ingestion job automatically uses the latest image on next run
```

### Manually Trigger Ingestion

```bash
gcloud run jobs execute ortodoxa-gudstjanster-ingest --region=europe-north1
```

### View Ingestion Logs

```bash
gcloud logging read 'resource.type="cloud_run_job" resource.labels.job_name="ortodoxa-gudstjanster-ingest"' \
  --project=ortodoxa-gudstjanster --limit=50 --format="value(textPayload)"
```

### Secrets (Secret Manager)

Secrets must be populated manually in Google Secret Manager:
- `ortodoxa-gudstjanster-openai-api-key` - Used by ingestion job
- `ortodoxa-gudstjanster-smtp-host` - Used by web service
- `ortodoxa-gudstjanster-smtp-port` - Used by web service
- `ortodoxa-gudstjanster-smtp-user` - Used by web service
- `ortodoxa-gudstjanster-smtp-pass` - Used by web service
- `ortodoxa-gudstjanster-smtp-to` - Used by web service

### GCP Resources

| Resource | Name | Purpose |
|----------|------|---------|
| Cloud Run Service | `ortodoxa-gudstjanster` | Web server |
| Cloud Run Job | `ortodoxa-gudstjanster-ingest` | Ingestion (scraping) |
| Cloud Scheduler | `ortodoxa-gudstjanster-ingest-schedule` | Triggers ingestion every 3h, 06–21 |
| Firestore | `(default)` | Service data storage |
| GCS Bucket | `ortodoxa-gudstjanster-ortodoxa-store` | Vision API cache, title cache |
| GCS Bucket | `ortodoxa-gudstjanster-ortodoxa-uploads` | Manual schedule image uploads |
| Artifact Registry | `ortodoxa-gudstjanster` | Docker images |

### Service Accounts

| Account | Purpose |
|---------|---------|
| `ortodoxa-gudstjanster-sa` | Web service (Firestore read, SMTP secrets) |
| `ortodoxa-ingest-sa` | Ingestion job (Firestore write, GCS, OpenAI secret) |
| `ortodoxa-scheduler-sa` | Cloud Scheduler (invoke ingestion job) |

## Android App (TWA)

The `android/` directory contains a Trusted Web Activity (TWA) wrapper that packages the website as an Android app.

- **Package name:** `se.ortodoxagudstjanster.twa`
- **App name:** Ortodoxa Gudstjänster
- **Min SDK:** 21, **Target SDK:** 35, **Compile SDK:** 36
- **Default URL:** `https://ortodoxagudstjanster.se`
- Uses `com.google.androidbrowserhelper:androidbrowserhelper:2.6.0`
- Signing config loaded from `android/keystore.properties` (not checked in)
- Build with Gradle: `cd android && ./gradlew assembleRelease`
