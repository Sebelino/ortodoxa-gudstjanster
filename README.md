# Ortodoxa Gudstjänster

En webbtjänst som samlar gudstjänstscheman från östortodoxa församlingar i Sverige i en gemensam kalender.

**https://ortodoxagudstjanster.se**

## Funktioner

- Samlar scheman från östortodoxa församlingar i flera län
- Välj län och församlingar att följa, och filtrera efter språk
- Personlig kalenderlänk (ICS) för de församlingar du har valt, för Google Kalender, Apple Kalender m.fl.
- Församlingssidor och en karta över ortodoxa församlingar i hela Sverige
- Markerar gudstjänster som hålls på annan plats än församlingens vanliga adress
- Android-app och stöd för att lägga till webbplatsen på hemskärmen i iOS
- JSON-API för programmatisk åtkomst

## Arkitektur

```
┌──────────────────────────────────────────────────────────┐
│ Insamling (var 3:e timme, 06–21)                         │
│ Cloud Scheduler → Cloud Run Job → Scraping → Firestore   │
└──────────────────────────────────────────────────────────┘
                                          ↓
┌──────────────────────────────────────────────────────────┐
│ Webbserver                                               │
│ ortodoxagudstjanster.se → Cloud Run → Läs Firestore      │
└──────────────────────────────────────────────────────────┘
```

Ett schemalagt jobb kör alla scrapers och sparar resultaten i Firestore. Vissa församlingar publicerar sina scheman som bilder eller fritext; de tolkas med OpenAI:s API. Webbservern läser från Firestore för snabb responstid.

## Församlingar

**Stockholms län**
- Helige Nikolai ortodoxa kyrka (Stockholm)
- St. Georgios Cathedral (Stockholm)
- Kristi Förklarings Ortodoxa Församling (Stockholm)
- Helige Sergij rysk-ortodoxa församling (Stockholm)
- Pochaiv-ikonens ukrainsk-ortodoxa församling (Stockholm)
- Sankt Göran (Stockholm)
- Sankt Sava (Enskede)
- Heliga Anna av Novgorod (Stocksund)
- Helige Giorgis (Stocksund)
- St. Ignatios (Södertälje)

**Västra Götalands län**
- Kristi Uppståndelses Ortodoxa församling (Göteborg)

**Örebro län**
- De Helige Demetrios & Nestor grekisk-ortodoxa församling (Örebro)

**Östergötlands län**
- Helige Sigfrid och Rafael (Linköping)
- Rumänska ortodoxa kyrkan i Linköping (Linköping)

Dessutom visas Ortodoxt sommarläger. De flesta ortodoxa församlingar i Sverige publicerar ännu inga scheman här; alla finns på kartan på [ortodoxagudstjanster.se/parishes](https://ortodoxagudstjanster.se/parishes).

## Användning

### Webbgränssnitt

Besök [ortodoxagudstjanster.se](https://ortodoxagudstjanster.se). Vid första besöket väljer du ditt län, och sedan kan du justera vilka församlingar och språk som visas i filterpanelen. Valet sparas i webbläsaren.

### Kalenderprenumeration

Kalenderlänken finns längst ner i filterpanelen på startsidan och på [ortodoxagudstjanster.se/calendar](https://ortodoxagudstjanster.se/calendar), tillsammans med instruktioner för Google Kalender, Apple Kalender och andra appar. Länken innehåller de församlingar och språk du har valt.

### API

| Endpoint | Beskrivning |
|----------|-------------|
| `GET /api/services` | Alla gudstjänster som JSON |
| `GET /api/parishes` | Alla församlingar med adress, län och koordinater |
| `GET /api/last-updated` | ID för senaste insamlingen (en tidsstämpel i UTC) |
| `GET /calendar.ics` | ICS-flöde (se parametrar nedan) |

Parametrar för `/calendar.ics`:

| Parameter | Beskrivning |
|-----------|-------------|
| `includeCounties` | Kommaseparerade län, t.ex. `Stockholm,Örebro`. Nya församlingar i länet tas med automatiskt. |
| `includeParishes` | Kommaseparerade församlingsnamn |
| `includeLang` | Kommaseparerade språk: `Svenska`, `Engelska`, `Övrigt` |

Utan parametrar returneras församlingarna i Stockholms län. De äldre parametrarna `include` och `exclude` fungerar fortfarande för befintliga prenumerationer.

## Utveckling

Kräver Go 1.25+.

```bash
# Installera beroenden
go mod download

# Kör webbserver lokalt (kräver Firestore-åtkomst)
export GCP_PROJECT_ID=ortodoxa-gudstjanster
export FIRESTORE_COLLECTION=services
go run ./cmd/server

# Kör insamlingsjobb lokalt (kräver GCS och OpenAI API)
export GCP_PROJECT_ID=ortodoxa-gudstjanster
export FIRESTORE_COLLECTION=services
export GCS_BUCKET=ortodoxa-gudstjanster-ortodoxa-store
export OPENAI_API_KEY=din-nyckel
go run ./cmd/ingest
```

Servern startar på http://localhost:8080.

### Miljövariabler

#### Webbserver

| Variabel | Beskrivning | Standard |
|----------|-------------|----------|
| `PORT` | Serverport | `8080` |
| `GCP_PROJECT_ID` | GCP-projekt-ID | (krävs) |
| `FIRESTORE_COLLECTION` | Firestore-collection | `services` |
| `SMTP_HOST` | SMTP-server för feedback-mejl | - |
| `SMTP_PORT` | SMTP-port | - |
| `SMTP_USER` | SMTP-användarnamn | - |
| `SMTP_PASS` | SMTP-lösenord | - |
| `SMTP_TO` | Mottagare för feedback | - |

#### Insamlingsjobb

| Variabel | Beskrivning | Standard |
|----------|-------------|----------|
| `GCP_PROJECT_ID` | GCP-projekt-ID | (krävs) |
| `FIRESTORE_COLLECTION` | Firestore-collection | `services` |
| `GCS_BUCKET` | GCS-bucket för cache av API-svar och titlar | (krävs) |
| `GCS_UPLOAD_BUCKET` | GCS-bucket med manuellt uppladdade schemabilder | - |
| `OPENAI_API_KEY` | Krävs för scrapers som tolkar bilder och fritext | (krävs) |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_USER`, `SMTP_PASS`, `SMTP_TO` | Mejlaviseringar när en scraper misslyckas | - |

Om en scraper returnerar betydligt färre gudstjänster än vad som redan finns sparat behålls den gamla datan, den avvisade datan sparas i GCS och en avisering skickas.

### Köra med Docker

```bash
docker build -t ortodoxa-gudstjanster .

# Kör webbserver
docker run -p 8080:8080 \
  -e GCP_PROJECT_ID=ortodoxa-gudstjanster \
  -e FIRESTORE_COLLECTION=services \
  ortodoxa-gudstjanster ./server

# Kör insamlingsjobb
docker run \
  -e GCP_PROJECT_ID=ortodoxa-gudstjanster \
  -e FIRESTORE_COLLECTION=services \
  -e GCS_BUCKET=ortodoxa-gudstjanster-ortodoxa-store \
  -e OPENAI_API_KEY=din-nyckel \
  ortodoxa-gudstjanster ./ingest
```

### Tester

```bash
# Enhetstester (snabba, utan nätverk eller API-nyckel)
go test -short ./...

# Scrapertester mot de riktiga webbplatserna (läser API-nyckeln från gitignore/apikey.txt)
./run_tests.sh
```

### Hjälpskript

Katalogen `scripts/` innehåller verktyg för att inspektera och rätta Firestore-data, hantera markörerna på församlingskartan och driftsätta. [scripts/README.md](scripts/README.md) beskriver `inspect-firestore.go` och `list-titles.go`.

## Driftsättning

Tjänsten körs på Google Cloud Run. Infrastruktur hanteras med Terraform i `terraform/`; se [terraform/README.md](terraform/README.md).

```bash
# Bygg och driftsätt en ny version (webbserver och insamlingsjobb)
./scripts/deploy.sh

# Kör insamlingen direkt i stället för att vänta på nästa schemalagda körning
gcloud run jobs execute ortodoxa-gudstjanster-ingest --region=europe-north1
```

## Android-app

Katalogen `android/` innehåller en Trusted Web Activity som paketerar webbplatsen som en Android-app (`se.ortodoxagudstjanster.twa`). Bygg med `cd android && ./gradlew assembleRelease`.

## Mer information

Se [CLAUDE.md](CLAUDE.md) för fullständig teknisk dokumentation.
