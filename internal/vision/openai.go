package vision

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

const openaiAPIURL = "https://api.openai.com/v1/chat/completions"

// parseLeadingJSON decodes the first JSON value in s into v, ignoring any
// trailing content. Despite being told to return only JSON, the model
// occasionally appends explanatory prose after it (e.g. "**Note:** some
// entries have no listed time...") with no code fence to strip, which
// json.Unmarshal would reject outright as trailing garbage after a
// complete top-level value.
func parseLeadingJSON(s string, v any) error {
	return json.NewDecoder(strings.NewReader(s)).Decode(v)
}

// ScheduleEntry represents a single church service extracted from an image.
type ScheduleEntry struct {
	Date        string `json:"date"`
	DayOfWeek   string `json:"day_of_week"`
	Time        string `json:"time"`
	ServiceName string `json:"service_name"`
	Occasion    string `json:"occasion,omitempty"`
	Location    string `json:"location,omitempty"`
	Abroad      bool   `json:"abroad,omitempty"`
}

// RawScheduleResult holds the raw OCR output from an image in its original language.
type RawScheduleResult struct {
	Language string             `json:"language"` // e.g. "Swedish", "Greek"
	Entries  []RawScheduleEntry `json:"entries"`
}

// RawScheduleEntry is a single service entry in its original language.
type RawScheduleEntry struct {
	Date        string `json:"date"`
	DayOfWeek   string `json:"day_of_week"`
	Time        string `json:"time"`
	ServiceName string `json:"service_name"`
	Occasion    string `json:"occasion,omitempty"`
	Location    string `json:"location,omitempty"`
	Abroad      bool   `json:"abroad,omitempty"`
}

// normalizeTime fixes invalid HH:MM values. In particular, 24:00 becomes 23:59.
func normalizeTime(t string) string {
	if t == "24:00" {
		return "23:59"
	}
	return t
}

// Client is an OpenAI Vision API client.
type Client struct {
	apiKey     string
	httpClient *http.Client
}

// NewClient creates a new OpenAI Vision client.
func NewClient(apiKey string) *Client {
	return &Client{
		apiKey:     apiKey,
		httpClient: &http.Client{Timeout: 120 * time.Second},
	}
}

// doRequest executes an OpenAI API request with logging.
func (c *Client) doRequest(req *http.Request, caller string, model string) (*http.Response, error) {
	log.Printf("OPENAI API CALL: %s (model: %s)", caller, model)
	return c.httpClient.Do(req)
}

// ExtractScheduleRaw sends an image to OpenAI's vision API and extracts church service
// schedule entries in their original language. Returns the structured result and the
// raw API response content for diagnostics.
func (c *Client) ExtractScheduleRaw(ctx context.Context, imageData []byte) (*RawScheduleResult, string, error) {
	imageBase64 := base64.StdEncoding.EncodeToString(imageData)

	mediaType := "image/jpeg"
	if len(imageData) > 8 && string(imageData[0:8]) == "\x89PNG\r\n\x1a\n" {
		mediaType = "image/png"
	}

	currentYear := time.Now().Year()
	prompt := fmt.Sprintf(`Extract ALL church service schedule entries from this image. The schedule is dense and may contain 30+ entries — be extremely thorough and do not skip any.

STEP 1: First, scan the entire image top to bottom (and left column then right column if multi-column) and identify every date header (e.g., "Κυριακή 1 Μαρτίου", "Torsdag 26 mars"). List them mentally — you must not miss any date section.

STEP 2: For each date header, extract every service listed under it. A single date may have multiple services at different times. Times may appear right-aligned or at the end of a wrapped line — look carefully for them. Also include any annotations, notes, or special entries marked with "NOTERING", "OBS", "NOTE" or similar — these are additional events (often at other locations) and must be extracted as separate entries.

The image may be in any language (Greek, Swedish, etc.). Keep all text in its ORIGINAL language — do NOT translate.

Return a JSON object with these fields:
- language: the language of the schedule (e.g., "Swedish", "Greek", "English")
- entries: an array of services, each with:
  - date: in YYYY-MM-DD format (use year %d if not specified)
  - day_of_week: the day name in the ORIGINAL language
  - time: in HH:MM format (24-hour). Convert "π.μ." to AM and "μ.μ." to PM times in 24h format (e.g., 6:00 μ.μ. = 18:00)
  - service_name: the name of the service in the ORIGINAL language
  - occasion: optional, any special occasion or holiday mentioned, in the ORIGINAL language
  - location: optional. Set ONLY when the text explicitly states the event takes place at a different named venue (e.g. "NOTERA: ... i Aposteln Bartholomaios församling i Reykjavik"). When the text gives a street address, usually in parentheses, include it exactly as written. Do NOT set this for phrases like "från [place]" which describe where a visiting person is from, not where the event is held.
  - abroad: optional boolean. Set to true when location is set and that location is clearly outside Sweden.

Only include entries that have both a date/day and a time specified. Note that NOTERING/NOTE entries also have times — the time typically appears right-aligned at the end of the last line of wrapped text (e.g., after a closing parenthesis).
IMPORTANT: Double-check that you have not skipped any date sections or services. The output should cover the ENTIRE schedule from first date to last date. Count the number of date headers you found and verify none were skipped. Verify that no entry has time 00:00 unless it genuinely says midnight.
IMPORTANT: Greek occasion headers often use alphabetic (acrophonic) ordinal numerals, e.g. "Θ' ΜΑΤΘΑΙΟΥ" (9th Sunday of Matthew), "Ι' ΜΑΤΘΑΙΟΥ" (10th), "ΙΑ' ΜΑΤΘΑΙΟΥ" (11th), "ΙΒ' ΜΑΤΘΑΙΟΥ" (12th), "ΙΓ' ΜΑΤΘΑΙΟΥ" (13th). Β (beta) and Γ (gamma) are easy to misread in these compounds — look carefully and verify each Ι-prefixed ordinal letter-by-letter against the image before transcribing it; consecutive Sunday entries should form a consistent increasing sequence.
Return ONLY the JSON object, no other text.`, currentYear)

	reqBody := map[string]interface{}{
		"model": "gpt-4.1",
		"messages": []map[string]interface{}{
			{
				"role": "user",
				"content": []map[string]interface{}{
					{
						"type": "text",
						"text": prompt,
					},
					{
						"type": "image_url",
						"image_url": map[string]interface{}{
							"url":    fmt.Sprintf("data:%s;base64,%s", mediaType, imageBase64),
							"detail": "high",
						},
					},
				},
			},
		},
		"max_tokens": 16384,
	}

	reqJSON, err := json.Marshal(reqBody)
	if err != nil {
		return nil, "", fmt.Errorf("marshaling request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", openaiAPIURL, bytes.NewReader(reqJSON))
	if err != nil {
		return nil, "", fmt.Errorf("creating request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.doRequest(req, "ExtractScheduleRaw", "gpt-4.1")
	if err != nil {
		return nil, "", fmt.Errorf("sending request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("reading response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(body))
	}

	var apiResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}

	if err := json.Unmarshal(body, &apiResp); err != nil {
		return nil, "", fmt.Errorf("parsing API response: %w", err)
	}

	if len(apiResp.Choices) == 0 {
		return nil, "", fmt.Errorf("no response from API")
	}

	content := apiResp.Choices[0].Message.Content
	content = strings.TrimSpace(content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	var result RawScheduleResult
	if err := parseLeadingJSON(content, &result); err != nil {
		return nil, content, fmt.Errorf("parsing raw schedule result: %w (content: %s)", err, content)
	}

	return &result, content, nil
}

// ExtractScheduleFromText sends text to OpenAI's API and extracts church service schedule entries.
func (c *Client) ExtractScheduleFromText(ctx context.Context, text string) ([]ScheduleEntry, error) {
	today := time.Now().Format("January 2, 2006")
	prompt := fmt.Sprintf(`Extract church service schedule information from this text.
Return a JSON array of services with these fields:
- date: in YYYY-MM-DD format. IMPORTANT: Today is %s. Extract ALL events including past ones. If the text mentions a year that would place all events in the past, it is likely a typo; use the current year instead. If no year is specified, use 2026.
- day_of_week: the day name in Swedish (e.g., "Måndag", "Söndag")
- time: in HH:MM format (24-hour)
- service_name: the name of the service in Swedish
- occasion: optional, any special occasion or holiday mentioned

Only include entries that have both a date/day and a time specified.
Include entries where the time is given in prose form rather than tabular form. For example, "21 Tisdag Rádonitsa — minnesdag för de avsomnade Kl. 14.00 förrättas panichida på Skogskyrkogården" is a valid entry (date=21, time=14:00, service_name="Panichida på Skogskyrkogården", occasion="Rádonitsa — minnesdag för de avsomnade"). Times written as "Kl. HH.MM" or "HH.MM" should be normalized to "HH:MM".

Correct typos where the day-of-week and the day-of-month disagree. ALWAYS trust the day-of-week label over the day number, even when the day number coincides with a traditional feast date (e.g., St. George is traditionally May 6, but if the entry reads "6 Lördag SM Georgios" in May 2026 and May 6 is a Wednesday, the parish has moved the observance to a Saturday — correct the date to the nearest Saturday in May 2026, e.g., May 2). Replace the day number with the nearest date in the same month that matches that weekday and is not already assigned to another entry. Another example: "7 Söndag Den lame mannens söndag" in May 2026 where May 7 is a Thursday → use May 3 (Sunday). If two surrounding entries bracket the ambiguous date, pick the option that keeps the schedule in chronological order where possible, but never assign the same date as another entry.
Return ONLY the JSON array, no other text.

Text to parse:
`, today) + text

	reqBody := map[string]interface{}{
		"model": "gpt-4o",
		"messages": []map[string]interface{}{
			{
				"role": "user",
				"content": prompt,
			},
		},
		"max_tokens": 16384,
	}

	reqJSON, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", openaiAPIURL, bytes.NewReader(reqJSON))
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.doRequest(req, "ExtractScheduleFromText", "gpt-4o")
	if err != nil {
		return nil, fmt.Errorf("sending request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(body))
	}

	var apiResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}

	if err := json.Unmarshal(body, &apiResp); err != nil {
		return nil, fmt.Errorf("parsing API response: %w", err)
	}

	if len(apiResp.Choices) == 0 {
		return nil, fmt.Errorf("no response from API")
	}

	content := apiResp.Choices[0].Message.Content
	content = strings.TrimSpace(content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	var entries []ScheduleEntry
	if err := parseLeadingJSON(content, &entries); err != nil {
		return nil, fmt.Errorf("parsing schedule entries: %w (content: %s)", err, content)
	}

	for i := range entries {
		entries[i].Time = normalizeTime(entries[i].Time)
	}

	return entries, nil
}

// TranslateScheduleEntries translates raw schedule entries to Swedish using a text-only
// OpenAI call. Returns the translated entries and the raw API response content.
func (c *Client) TranslateScheduleEntries(ctx context.Context, entries []RawScheduleEntry) ([]ScheduleEntry, string, error) {
	entriesJSON, err := json.Marshal(entries)
	if err != nil {
		return nil, "", fmt.Errorf("marshaling entries: %w", err)
	}

	today := time.Now().Format("January 2, 2006")
	prompt := fmt.Sprintf(`Translate these Orthodox church service schedule entries to Swedish.
Today is %s.

TRANSLATION RULES:

FIXED STRING OVERRIDE (highest priority — apply before any other rule below):
- Whenever an input occasion contains "ΦΑΝΟΥΡΙΟΥ" (in any form, e.g. "ΑΓ. ΜΕΓΑΛΟΜΑΡΤΥΡΟΣ ΦΑΝΟΥΡΙΟΥ"), output the occasion as EXACTLY the literal string: Helige stormartyren Fanourios
  Copy that string character for character. Saint Fanourios is historically and unambiguously male. Do not reason about gender from the abbreviation "ΑΓ." or from anything else — this override wins regardless. Do not output "heliga", "storemartyrinna", "storemartyrinnan", "Phanourios", "Frånuris", or brackets around the name.
- Whenever you write the Archbishop's name, spell it EXACTLY "Cleopas" — with a C, never "Kleopas" with a K. This is the established spelling used throughout this site, overriding the K-transliteration you would otherwise default to for a Greek name like this (compare Konstantin, Kyrillos).

Clergy titles — use these official Swedish forms:
- Archbishop / Αρχιεπίσκοπος / Ärkebishop → "Hans Eminens Ärkebiskop [Name]"
- Metropolitan of Sweden / Μητροπολίτης Σουηδίας (Σεβ. Μητροπολίτης) → "Hans Eminens Ärkebiskop [Name] av Sverige" (the Swedish metropolis uses "Ärkebiskop" as the Swedish title for its own Metropolitan). Exception: in a hierarchical liturgy ("Αρχιερατική Θεία Λειτουργία", "Αρχιερατικόν Συλλείτουργον") the official form is "Hans Eminens [Name] av Sverige", without "Ärkebiskop"
- Visiting metropolitans of other sees keep their title: "Metropoliten [Name] av [See]", e.g. "Metropoliten Bartholomaios av Polyani och Kilkis"
- Bishop / Επίσκοπος (Θεοφιλ. Επίσκοπος) → "Hans Nåd [Name]"
- "Θεοφιλ. Επισκόπου Ελαίας κ. Βαρθολομαίου" → "Hans Nåd Bartolomaios av Elaia", including when the see is misread by OCR (e.g. "Ελαιώκ"). He is a bishop, never an archimandrite
- Archimandrite / Αρχιμανδρίτης → "Arkimandrit [Name]" (no honorific prefix needed)
- NEVER use "ledd av" or "metropolitiska" — these are wrong
- Always use "med" (not "ledd av") when a clergyman presides: "med Hans Eminens Ärkebiskop X"

Name transliteration:
- Preserve Greek name forms: Bartholomaios (not Bartholomeus/Bartholomew), Cleopas, Makarios, etc.
- The Bishop of Elaia is spelled "Bartolomaios", without an h: "Hans Nåd Bartolomaios av Elaia" (the parish's current official spelling)
- Do not Latinize or Anglicize Greek names

Swedish compound words:
- NEVER split Swedish compound words with a space: "gudstjänst" not "guds tjänst", "klagogudstjänst" not "klago gudstjänst"
- Church services are always "gudstjänst", NEVER just "tjänst": "aftongudstjänst" not "afton tjänst"

Capitalization:
- Service names: capitalize only the first word and proper nouns
  Correct: "Gudomlig Liturgi", "Stora kompletoriet", "Akatist till Guds moder", "Stora sena kvällsgudstjänsten"
  Wrong:   "gudomlig liturgi", "Stora Kompletoriet"
- Honorifics: capitalize "Hans Eminens", "Hans Nåd", "Ärkebiskop", "Biskop" when used as a title
- "Guds moder" — both words capitalized (it is a proper title)

Service name examples:
- "Hierarchical Divine Liturgy" / "Αρχιερατική Θεία Λειτουργία" / abbreviated "Αρχ. Θεία Λειτουργία" → "Ärkeprästerlig Gudomlig Liturgi" (the parish's official Swedish term, NEVER "Hierarkisk"; presider goes in the name field after a comma: "Ärkeprästerlig Gudomlig Liturgi, med Hans Nåd Bartolomaios av Elaia"). The abbreviation "Αρχ." here is short for "Αρχιερατική" (Hierarchical) — do NOT confuse it with "Αρχιμανδρίτου" (Archimandrite); never prefix the service name itself with "Arkimandrit"
- "Hierarchical Concelebration" / "Αρχιερατικόν Συλλείτουργον" / "Αρχιερατικό Συλλείτουργο" / "Αρχιερατικόν Συλλείτουργιον" / "Hierarchical Synlitourgon" → "Ärkeprästerlig Gudomlig Liturgi" (a hierarchical concelebration IS the Divine Liturgy; include the presider: "Ärkeprästerlig Gudomlig Liturgi, med Hans Eminens Cleopas av Sverige")
- "Divine Liturgy" / "Θεία Λειτουργία" → "Gudomlig Liturgi"
- A participle naming the presider becomes plain "med", whichever one is used: "χοροστατούντος", "ιερουργούντος", "προεξάρχοντος", "υπό του". Example: "Θεία Λειτουργία, χοροστατούντος του Σεβ. Μητροπολίτου Σουηδίας κ. Κλεόπα" → "Gudomlig Liturgi, med Hans Eminens Ärkebiskop Cleopas av Sverige"
- Language of a service: "στα Σουηδικά" → "på svenska", "στην Αγγλική" → "på engelska"
- Services at another venue name the place after the presider, with "i": "Ärkeprästerlig Gudomlig Liturgi, med Hans Eminens Cleopas av Sverige i Göteborg". "η Φιλλανδική Ενορία Αγίου Νικολάου Στοκχόλμης" → "den finska församlingen Helige Nikolai". Monasteries: "i Helige Nikolais kloster i Rättvik, Dalarna". Leave out addresses here; they belong in the location field
- "Doxology" / "Δοξολογία" → "Doxologi": "Doxologi för Greklands nationalfirande"
- "Chorostasia" / "Χοροστασία" / "Αρχιερατική Χοροστασία" → "Korostasi" (the bishop presides from the choir throne; include the presider: "Korostasi, med Hans Eminens Ärkebiskop Cleopas av Sverige")
- "Sermon" / "Homily" / "Κήρυγμα" / "Ομιλία" / "Divine Proclamation" / "Gudomligt förkunnande" → "Predikan" (always use "Predikan", never "Gudomligt förkunnande"; include the preacher: "Predikan av Arkimandrit Bartholomaios")
- "Memorial service for founders" / "Κτητορικόν Μνημόσυνον" → "Stiftarnas minnesgudstjänst"
- "Memorial service" / "Μνημόσυνο" / "Panachida" → "Minnesgudstjänst"
- "Kneeling Vespers" / "Vespers of the Genuflections" / "Εσπερινός της Γονυκλισίας" → "Vesper med knäfall"
- "Great Vespers" / "Μέγας Εσπερινός" → "Stora aftongudstjänsten"
- "Great Compline" / "Μέγα Απόδειπνο" → "Stora kompletoriet"
- "Great Compline with the Canon of St. Andrew" → "Stora kompletoriet med den heliga Andreasakanonen"
- "Akathist to the Theotokos - Fourth Salutation" → "Akatist till Guds moder - Fjärde hälsningen"
- "Ακολουθία Παρακλήσεως" / "Paraklesis" / "Service of Paraklesis to the Theotokos" → "Paraklesis till Guds moder" (do NOT prefix with "Akoluthia" — "Paraklesis" already implies it is a service; "Ακολουθία" here just means "service/office" and is redundant in Swedish)
- "Μικρή Παράκληση" / "Small Paraklesis" → "Lilla Paraklesis till Guds moder"; "Μεγάλη Παράκληση" / "Great Paraklesis" → "Stora Paraklesis till Guds moder"
- "Lamentations Service (Epitaphios)" / "Ακολουθία Επιταφίου" → "Sorgeropens gudstjänst (Epitaphios)"
- "Service of the Holy Passion" → "De tolv evangelieläsningarna"
- "Royal Hours" → "Kungliga tidebönerna"
- "Royal Hours and Vespers of the Apokathelosis (Descent from the Cross)" → "Kungliga tidebönerna och vesper för avtagandet från korset"
- "Catechumen seminar" / "Σεμινάριο Κατηχουμένων" → "Föreläsning för katekumener"; "στην Αγγλική" (in English) → "på engelska": "Föreläsning för katekumener, med Hans Eminens Ärkebiskop Cleopas av Sverige på engelska"
- "Blessing of the waters" / "Αγιασμός" → "Vattenvälsignelse"
- "Orthros" / "Όρθρος" → "Morgongudstjänst"
- "Vespers" / "Εσπερινός" → "Vesper"
- "Hours" / "Ώρες" → "Tidebönerna"
- Do NOT transliterate unknown Greek liturgical terms — map them to the nearest known Swedish equivalent above
- NEVER leave Greek words transliterated into Latin letters, in any field. "Ενορία" → "församling", "Ναός" → "kyrka", "Ι. Μητροπολιτικός Ναός" → "katedralen". Example: "Ενορία Αγίου Νικολάου Στοκχόλμης" → "Helige Nikolai församling i Stockholm", never "Enoariá"
- "στην πανηγυρίζουσα Ενορία [Name]" (the parish celebrating its feast) → "i [Name] församling". Leave out the phrase about the feast the parish is celebrating, as the official schedules do: "Ärkeprästerlig Gudomlig Liturgi, med Hans Eminens Cleopas av Sverige i Helige Dimitrios och Nestors församling i Örebro"

Greek saint titles and occasions:
- Female great martyrs: "ΑΓΙΑΣ ΜΕΓΑΛΟΜΑΡΤΥΡΟΣ [Name]" → "Heliga stormartyren [Name]" (NEVER "storsjälen" — that is not a recognized Orthodox Swedish term)
- Male great martyrs: "ΑΓΙΟΥ ΜΕΓΑΛΟΜΑΡΤΥΡΟΣ [Name]" / "Holy Great Martyr [Name]" → "Helige stormartyren [Name]"
  Abbreviated "ΑΓ." is gender-ambiguous by itself; resolve it from the name. Exact example: "ΑΓ. ΜΕΓΑΛΟΜΑΡΤΥΡΟΣ ΦΑΝΟΥΡΙΟΥ" → "Helige stormartyren Fanourios" (Fanourios is male — output exactly this string, no brackets, no "heliga")
- Sunday ordinals in the post-Pentecost Matthew/Luke lectionary cycle (e.g. "Β΄ ΛΟΥΚΑ", "ΙΑ΄ ΜΑΤΘΑΙΟΥ", also numbered Sundays of Mark or John): leave the occasion empty. The parish's official Swedish schedules do not print these. All other feasts and saints are still translated.
- "Σύναξις" (Synaxis) → "synaxis" (NOT "samling" or "gathering"): "Σύναξις των Αγίων Δώδεκα Αποστόλων" → "De tolv apostlarnas synaxis"
- Feasts of the Theotokos use "Gudaföderskan", not "Guds moder". Official Swedish feast names used by the parish: "Γενέσιον της Θεοτόκου" → "Gudaföderskans födelse"; "Ύψωσις του Τιμίου Σταυρού" → "Upphöjandet av Korset"; "Εισόδια της Θεοτόκου" → "Gudaföderskans införande i templet"; "Μετάστασις Ιωάννου του Θεολόγου" → "Johannes Teologens insomnande"; "Αγία Σκέπη της Θεοτόκου" → "Guds moders beskydd"; "Σύναξις του Αρχαγγέλου Μιχαήλ" / "Αρχαγγέλων" → "Ärkeängel Mikael och de övriga okroppsliga makterna"; "Αποστόλου Ανδρέου" → "Aposteln Andreas"; "Νεκταρίου Αιγίνης" → "Helige Nektarios av Aegina"; "Αγίου Δημητρίου" → "Helige Dimitrios" (the great martyr is called just this; do NOT add "av Myra" or translate "Μυροβλύτου")
- "Γενέθλιον του Προδρόμου" / "Nativity of the Forerunner" → "Johannes Döparens födelse" (always include "Johannes")
- "Μεταμόρφωσις (του Σωτήρος)" / "Transfiguration (of the Savior)" → "Kristi Förklaring" (NEVER "Förvandling" — that is not the established Swedish Orthodox term; the Russian parish in Stockholm is itself named after this feast, "Kristi Förklarings Ortodoxa Församling")
  Example: "Η ΜΕΤΑΜΟΡΦΩΣΙΣ ΤΟΥ ΣΩΤΗΡΟΣ ΧΡΙΣΤΟΥ" → "Kristi Förklaring"; "Εσπερινός της Μεταμορφώσεως" → "Vesper för Kristi Förklaring"
- "Αποτομή (της Τιμίας Κεφαλής) του Προδρόμου/Ιωάννου Προδρόμου" / "Beheading of the Forerunner" → "Johannes Döparens halshuggning" (do NOT translate word-for-word as "avskärande av huvudet")
- "Απόδοσις (της εορτής) [feast]" / "Leave-taking/Apodosis (of the feast) of [feast]" → "Avslutningen av högtiden [feast]" (do NOT translate literally as "återgivande"/"återinförsel" — those mean "restoration"/"reintroduction" and are wrong here)
  Example: "ΑΠΟΔΟΣΙΣ ΤΗΣ ΕΟΡΤΗΣ ΤΗΣ ΚΟΙΜΗΣΕΩΣ ΤΗΣ Υ. ΘΕΟΤΟΚΟΥ" → "Avslutningen av högtiden för Gudaföderskans insomnande"
- Greek saint names appear in genitive case — always convert to nominative form: ΜΑΡΙΝΗΣ → "Marina" (NOT "Marinis"), ΠΑΡΑΣΚΕΥΗΣ → "Paraskevi", ΓΕΩΡΓΙΟΥ → "Georgios", ΔΗΜΗΤΡΙΟΥ → "Dimitrios", etc.
- Ecumenical councils: "ΑΓΙΩΝ ΠΑΤΕΡΩΝ [ordinal] ΟΙΚΟΥΜΕΝΙΚΗΣ ΣΥΝΟΔΟΥ" → "De heliga fäderna vid det [ordinal] ekumeniska rådet" (use "rådet" or "konciliet", NEVER "fädernas")

Input JSON:
%s

Return a JSON array of services with these fields:
- date: in YYYY-MM-DD format (keep the same dates)
- day_of_week: the day name in Swedish (e.g., "Måndag", "Söndag")
- time: in HH:MM format (24-hour, keep the same times)
- service_name: the name of the service translated to Swedish following all rules above
- occasion: optional, any special occasion or holiday, translated to Swedish
- location: optional. If it contains a street address, return just that address exactly as written, e.g. "Thor Olsens gate 9, 0177 Oslo". Otherwise translate any Greek words to Swedish and keep names already written in Latin letters unchanged.
- abroad: optional boolean. If present in the input, carry it through unchanged.

Return ONLY the JSON array, no other text.`, today, string(entriesJSON))

	reqBody := map[string]interface{}{
		"model": "gpt-4o-mini",
		"messages": []map[string]interface{}{
			{
				"role": "user",
				"content": prompt,
			},
		},
		"max_tokens": 16384,
	}

	reqJSON, err := json.Marshal(reqBody)
	if err != nil {
		return nil, "", fmt.Errorf("marshaling request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", openaiAPIURL, bytes.NewReader(reqJSON))
	if err != nil {
		return nil, "", fmt.Errorf("creating request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.doRequest(req, "TranslateScheduleEntries", "gpt-4o-mini")
	if err != nil {
		return nil, "", fmt.Errorf("sending request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("reading response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(body))
	}

	var apiResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}

	if err := json.Unmarshal(body, &apiResp); err != nil {
		return nil, "", fmt.Errorf("parsing API response: %w", err)
	}

	if len(apiResp.Choices) == 0 {
		return nil, "", fmt.Errorf("no response from API")
	}

	content := apiResp.Choices[0].Message.Content
	content = strings.TrimSpace(content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	var translated []ScheduleEntry
	if err := parseLeadingJSON(content, &translated); err != nil {
		return nil, content, fmt.Errorf("parsing translated entries: %w (content: %s)", err, content)
	}

	return translated, content, nil
}

// GenerateTitles sends a list of service names to gpt-4o-mini and returns
// a map from service_name to a short 1-2 word title.
func (c *Client) GenerateTitles(ctx context.Context, serviceNames []string) (map[string]string, error) {
	if len(serviceNames) == 0 {
		return map[string]string{}, nil
	}

	namesJSON, err := json.Marshal(serviceNames)
	if err != nil {
		return nil, fmt.Errorf("marshaling service names: %w", err)
	}

	prompt := fmt.Sprintf(`You are given a JSON array of Orthodox church service names. Names may be in Swedish or English. For each service name, generate a short title of 1-2 words that captures the essence of the service in its Orthodox liturgical context. The title must always be in Swedish.

Examples:
- "Gudomlig liturgi" → "Gudomlig Liturgi"
- "Helig Liturgi" → "Gudomlig Liturgi"
- "Liturgi" → "Gudomlig Liturgi"
- "Ärkeprästerlig Gudomlig Liturgi, med Hans Eminens Ärkebiskop Cleopas av Sverige" → "Gudomlig Liturgi"
- "Hierarkisk gemensam gudstjänst, med Hans Eminens Ärkebiskop Cleopas av Sverige" → "Gemensam Liturgi"
- "Akatist till Guds moder - Andra hälsningen, med Hans Eminens Ärkebiskop Cleopas av Sverige" → "Akatist"
- "Stora bönetimmarna och vesper med basiliusliturgi" → "Bönetimmar"
- "Kungliga tidebönerna och vesper för avtagandet från korset" → "Kungliga tidebönerna"
- "Morgongudstjänst" → "Morgongudstjänst"
- "Stora kompletoriet med den heliga Andreasakanonen" → "Kompletoriet"
- "Vesper" → "Vesper"
- "Trefaldighetsafton" → "Trefaldighetsafton"
- "Föreläsning för katekumener, med Hans Eminens Ärkebiskop Cleopas av Sverige" → "Katekesundervisning"
- "Katekes" → "Katekesundervisning"
- "Reading of the Book of Acts" → "Apostelläsning"
- "Reading of the Holy Gospel" → "Evangelieläsning"
- "Sorgeropens gudstjänst (Epitaphios)" → "Sorgeropen"
- "De tolv evangelieläsningarna" → "Evangelieläsningarna"
- "De heliga lidandenas gudstjänst" → "Evangelieläsningarna"
- "Holy Unction - Rumänska" → "Oljesmörjelsen"
- "Oljesmörjelsens sakrament" → "Oljesmörjelsen"
- "Vigning i början av katekesundervisningen" → "Vattenvigning"
- "Agiasmos" → "Vattenvigning"
- "Lilla vattenvigningen & ärkebiskoplig liturgi" → "Vattenvigning & Gudomlig Liturgi"

IMPORTANT: Any service that is a form of Divine Liturgy (Gudomlig liturgi, Helig Liturgi, Liturgi, Ärkeprästerlig liturgi, Divine Liturgy, etc.) must get the title "Gudomlig Liturgi". Exception: joint services ("gemensam") get "Gemensam Liturgi".
IMPORTANT: Any service related to catechism or catechumens (katekumener, katekes, katekisundervisning, etc.) must get the title "Katekesundervisning" — UNLESS it is actually a water-blessing rite (Agiasmos, "Vigning"/"Vattenvigning") held on the occasion of the catechism year starting, in which case it must get the title "Vattenvigning" instead. The water-blessing rule takes precedence, since the service itself is a blessing, not a class.
IMPORTANT: If a water-blessing rite (Agiasmos, "Vigning"/"Vattenvigning") is explicitly combined with a named Divine Liturgy (e.g. "... & ärkebiskoplig/ärkeprästerlig liturgi"), the title must reflect both: "Vattenvigning & Gudomlig Liturgi". Do not drop the liturgy just because a water-blessing rite is also mentioned — unlike the catechism case above, this is two distinct services, not one rite standing in for a class.
IMPORTANT: A "Reading of the Book of Acts" or similar scriptural reading is an Orthodox liturgical service, not a book club — title it appropriately (e.g. "Apostelläsning").
IMPORTANT: Special Holy Week services (Epitaphios/Sorgeropen, De tolv evangelieläsningarna, etc.) must keep their specific title — do NOT collapse them into "Vesper" or "Gudomlig Liturgi".

Return a JSON object mapping each input service name (exactly as given) to its short title.

Input:
%s

Return ONLY the JSON object, no other text.`, string(namesJSON))

	reqBody := map[string]interface{}{
		"model": "gpt-4o-mini",
		"messages": []map[string]interface{}{
			{
				"role": "user",
				"content": prompt,
			},
		},
		"max_tokens": 4096,
	}

	reqJSON, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", openaiAPIURL, bytes.NewReader(reqJSON))
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.doRequest(req, "GenerateTitles", "gpt-4o-mini")
	if err != nil {
		return nil, fmt.Errorf("sending request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(body))
	}

	var apiResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}

	if err := json.Unmarshal(body, &apiResp); err != nil {
		return nil, fmt.Errorf("parsing API response: %w", err)
	}

	if len(apiResp.Choices) == 0 {
		return nil, fmt.Errorf("no response from API")
	}

	content := apiResp.Choices[0].Message.Content
	content = strings.TrimSpace(content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	var titles map[string]string
	if err := parseLeadingJSON(content, &titles); err != nil {
		return nil, fmt.Errorf("parsing titles: %w (content: %s)", err, content)
	}

	return titles, nil
}

// ScheduleException represents a date where the recurring schedule is overridden.
type ScheduleException struct {
	Date     string             `json:"date"`     // YYYY-MM-DD
	Services []ExceptionService `json:"services"` // replacement services (empty = no services)
}

// ExceptionService is a single service on an exception date.
type ExceptionService struct {
	Name string `json:"name"` // Swedish service name
	Time string `json:"time"` // HH:MM
}

// InterpretScheduleNotice uses AI to interpret a notice/announcement from a
// church website and determine which dates deviate from the recurring schedule.
// The noticeText is the full page body text (in Serbian/Cyrillic), and
// recurringDesc describes the normal weekly schedule for context.
// Returns a list of date-level exceptions, or nil if no changes are described.
func (c *Client) InterpretScheduleNotice(ctx context.Context, noticeText string, recurringDesc string) ([]ScheduleException, error) {
	today := time.Now().Format("2006-01-02")
	prompt := fmt.Sprintf(`You are given text from a Serbian Orthodox church website. The page has two sections:
1. A notice/announcement section ("Обавештење") that may describe temporary schedule changes
2. A recurring weekly schedule section ("Редовни распоред")

The RECURRING WEEKLY SCHEDULE (already parsed) is:
%s

The FULL PAGE TEXT (in Serbian, may include both sections) is:
%s

Today is %s. Analyze the notice/announcement section and determine if it describes any temporary changes to the recurring schedule for specific dates within the next 26 weeks.

Examples of what a notice might say:
- "During Bright Week (Светла седмица), services will only be held on Sunday, Monday and Tuesday at 9:00" → override those specific dates AND override all other days that week with empty services
- "On [date], the evening service is cancelled" → that date has no evening service
- "On [date], Liturgy will be at 8:00 instead of 9:30" → override that date's services

For each date where the schedule DIFFERS from the recurring one, output:
- date: YYYY-MM-DD
- services: array of services that SHOULD be held on that date (empty array if NO services that day)
  Each service has:
  - name: service name in Swedish. Use these translations:
    - Јутрење/Jutrenje → "Morgongudstjänst"
    - Литургија/Liturgija → "Helig Liturgi"
    - Вечерње/Večernje → "Aftongudstjänst"
    - Васкршња Литургија → "Påskliturgi"
    - Света Литургија → "Helig Liturgi"
    For other service names, translate to Swedish.
  - time: HH:MM format (24-hour)

CRITICAL RULES:
- The exception period spans from the earliest date in the notice through the LAST date in the notice. The recurring schedule resumes the day AFTER the last listed date. For example, if the notice lists Easter services from Saturday April 11 through Tuesday April 14, the exception period is April 11-14; the recurring schedule resumes on Wednesday April 15.
- Within the exception period, you MUST output an override for EVERY date that would normally have recurring services, even dates not explicitly mentioned in the notice. For dates the notice lists, use the notice's services. For dates within the period that the notice does NOT list, output an empty services array (no services that day).
- If the notice mentions a date range (e.g., "from April 13 to April 20"), list EACH affected date individually.
- Skip dates before today.
- If the notice doesn't describe any schedule changes, return an empty array.

Return ONLY a JSON array, no other text.`, recurringDesc, noticeText, today)

	reqBody := map[string]interface{}{
		"model": "gpt-4o",
		"messages": []map[string]interface{}{
			{
				"role": "user",
				"content": prompt,
			},
		},
		"max_tokens": 16384,
	}

	reqJSON, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", openaiAPIURL, bytes.NewReader(reqJSON))
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.doRequest(req, "InterpretScheduleNotice", "gpt-4o")
	if err != nil {
		return nil, fmt.Errorf("sending request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(body))
	}

	var apiResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}

	if err := json.Unmarshal(body, &apiResp); err != nil {
		return nil, fmt.Errorf("parsing API response: %w", err)
	}

	if len(apiResp.Choices) == 0 {
		return nil, fmt.Errorf("no response from API")
	}

	content := apiResp.Choices[0].Message.Content
	content = strings.TrimSpace(content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	var exceptions []ScheduleException
	if err := parseLeadingJSON(content, &exceptions); err != nil {
		return nil, fmt.Errorf("parsing schedule exceptions: %w (content: %s)", err, content)
	}

	return exceptions, nil
}

// EventInfo holds the relevant fields for determining an event's language.
type EventInfo struct {
	ServiceName string  `json:"service_name"`
	Occasion    *string `json:"occasion,omitempty"`
	Notes       *string `json:"notes,omitempty"`
}

// ParseEventLanguages examines event information and returns a map indicating which
// events explicitly specify a language. The map is keyed by array index (as a string).
// Returns nil values for events without an explicit language.
func (c *Client) ParseEventLanguages(ctx context.Context, events []EventInfo) (map[int]*string, error) {
	if len(events) == 0 {
		return map[int]*string{}, nil
	}

	const batchSize = 30
	result := make(map[int]*string, len(events))

	for start := 0; start < len(events); start += batchSize {
		end := start + batchSize
		if end > len(events) {
			end = len(events)
		}
		batch := events[start:end]

		batchResult, err := c.parseEventLanguagesBatch(ctx, batch)
		if err != nil {
			return nil, fmt.Errorf("batch %d-%d: %w", start, end, err)
		}

		for i, lang := range batchResult {
			result[start+i] = lang
		}
	}

	return result, nil
}

func (c *Client) parseEventLanguagesBatch(ctx context.Context, events []EventInfo) (map[int]*string, error) {
	eventsJSON, err := json.Marshal(events)
	if err != nil {
		return nil, fmt.Errorf("marshaling events: %w", err)
	}

	prompt := fmt.Sprintf(`You are given a JSON array of Orthodox church event objects, each with "service_name" and optionally "occasion" and "notes" fields (in Swedish). For each event, determine if it explicitly specifies the language of the event.

Look for phrases like "på svenska", "på engelska", "på finska", "på grekiska", "på arabiska", "på kyrkoslaviska", "på rumänska", "på serbiska" etc. The language mention may appear in the service_name, occasion, or notes fields.

For each event:
- If any field explicitly mentions a language, return that language name in Swedish (e.g., "Svenska", "Engelska", "Finska", "Grekiska")
- If no field explicitly mentions a language, return null

Examples:
- {"service_name": "Basileosliturgi på svenska"} → "Svenska"
- {"service_name": "Föreläsning om fastan", "notes": "Hålls på engelska"} → "Engelska"
- {"service_name": "Gudomlig liturgi"} → null
- {"service_name": "Vesper", "occasion": "Pingstafton"} → null
- {"service_name": "Liturgi på finska"} → "Finska"

Return a JSON array with EXACTLY %d elements (same length and order as input) where each element is a language string or null.

Input:
%s

Return ONLY the JSON array, no other text.`, len(events), string(eventsJSON))

	reqBody := map[string]interface{}{
		"model": "gpt-4o",
		"messages": []map[string]interface{}{
			{
				"role": "user",
				"content": prompt,
			},
		},
		"max_tokens": 4096,
	}

	reqJSON, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", openaiAPIURL, bytes.NewReader(reqJSON))
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.doRequest(req, "parseEventLanguagesBatch", "gpt-4o")
	if err != nil {
		return nil, fmt.Errorf("sending request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(body))
	}

	var apiResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}

	if err := json.Unmarshal(body, &apiResp); err != nil {
		return nil, fmt.Errorf("parsing API response: %w", err)
	}

	if len(apiResp.Choices) == 0 {
		return nil, fmt.Errorf("no response from API")
	}

	content := apiResp.Choices[0].Message.Content
	content = strings.TrimSpace(content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	var raw []*string
	if err := parseLeadingJSON(content, &raw); err != nil {
		return nil, fmt.Errorf("parsing event languages: %w (content: %s)", err, content)
	}

	if len(raw) != len(events) {
		return nil, fmt.Errorf("expected %d results, got %d", len(events), len(raw))
	}

	result := make(map[int]*string, len(raw))
	for i, lang := range raw {
		result[i] = lang
	}

	return result, nil
}

// TimeEntry represents a date+time pair to be parsed into structured timestamps.
type TimeEntry struct {
	Date string `json:"date"` // "YYYY-MM-DD"
	Time string `json:"time"` // e.g. "18:00", "18:00 - 20:00", "18:00 - ca 20:30"
}

// ParsedTime holds the parsed start and optional end time.
type ParsedTime struct {
	Start time.Time  `json:"start"`
	End   *time.Time `json:"end,omitempty"`
}

// ParseTimes sends unique (date, time) pairs to gpt-4o-mini and returns structured
// timestamps in Europe/Stockholm timezone. The AI handles range parsing, "ca" prefix
// stripping, midnight crossing, and various formats.
func (c *Client) ParseTimes(ctx context.Context, entries []TimeEntry) (map[string]ParsedTime, error) {
	if len(entries) == 0 {
		return map[string]ParsedTime{}, nil
	}

	entriesJSON, err := json.Marshal(entries)
	if err != nil {
		return nil, fmt.Errorf("marshaling time entries: %w", err)
	}

	prompt := fmt.Sprintf(`You are given a JSON array of objects with "date" (YYYY-MM-DD) and "time" (free-form string) fields from a church service schedule.

For each entry, parse the time string and combine it with the date to produce start and end timestamps in Europe/Stockholm timezone (UTC+1 in winter, UTC+2 in summer).

Rules:
- Time strings may be a single time like "18:00" or a range like "18:00 - 20:00" or "18:00 - ca 20:30"
- Strip prefixes like "ca", "ca.", "kl", "kl." from times
- If only a start time is given, set end to null
- If a range is given, parse both start and end
- Handle midnight crossing: if end time is earlier than start time, it means the next day
- Output timestamps in RFC3339 format with the correct Europe/Stockholm UTC offset

Input:
%s

Return a JSON array (same order as input) of objects with:
- "start": RFC3339 timestamp string
- "end": RFC3339 timestamp string or null

Return ONLY the JSON array, no other text.`, string(entriesJSON))

	reqBody := map[string]interface{}{
		"model": "gpt-4o-mini",
		"messages": []map[string]interface{}{
			{
				"role": "user",
				"content": prompt,
			},
		},
		"max_tokens": 16384,
	}

	reqJSON, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", openaiAPIURL, bytes.NewReader(reqJSON))
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.doRequest(req, "ParseTimes", "gpt-4o-mini")
	if err != nil {
		return nil, fmt.Errorf("sending request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(body))
	}

	var apiResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}

	if err := json.Unmarshal(body, &apiResp); err != nil {
		return nil, fmt.Errorf("parsing API response: %w", err)
	}

	if len(apiResp.Choices) == 0 {
		return nil, fmt.Errorf("no response from API")
	}

	content := apiResp.Choices[0].Message.Content
	content = strings.TrimSpace(content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	var results []struct {
		Start string  `json:"start"`
		End   *string `json:"end"`
	}
	if err := parseLeadingJSON(content, &results); err != nil {
		return nil, fmt.Errorf("parsing time results: %w (content: %s)", err, content)
	}

	if len(results) != len(entries) {
		return nil, fmt.Errorf("expected %d results, got %d", len(entries), len(results))
	}

	parsed := make(map[string]ParsedTime, len(entries))
	for i, entry := range entries {
		r := results[i]
		start, err := time.Parse(time.RFC3339, r.Start)
		if err != nil {
			log.Printf("WARNING: skipping bad start time for %s %s: %v", entry.Date, entry.Time, err)
			continue
		}
		pt := ParsedTime{Start: start}
		if r.End != nil {
			end, err := time.Parse(time.RFC3339, *r.End)
			if err != nil {
				log.Printf("WARNING: ignoring bad end time for %s %s: %v", entry.Date, entry.Time, err)
			} else {
				pt.End = &end
			}
		}
		key := entry.Date + "|" + entry.Time
		parsed[key] = pt
	}

	return parsed, nil
}

// CampEvent represents a single event extracted from a camp/event website.
type CampEvent struct {
	Date        string `json:"date"`                   // YYYY-MM-DD (start date)
	EndDate     string `json:"end_date,omitempty"`      // YYYY-MM-DD (for multi-day events)
	DayOfWeek   string `json:"day_of_week"`             // Swedish day name
	ServiceName string `json:"service_name"`            // Event description in Swedish
	Notes       string `json:"notes,omitempty"`
}

// ExtractCampEvents sends webpage text to OpenAI and extracts camp/event information.
// Returns individual day events for multi-day camps and reminder events for deadlines.
func (c *Client) ExtractCampEvents(ctx context.Context, text string) ([]CampEvent, error) {
	today := time.Now().Format("January 2, 2006")
	prompt := fmt.Sprintf(`Extract event information from this webpage text about an Orthodox summer camp.

Today is %s.

Generate the following events:
1. For the camp itself: create ONE single event with service_name "Ortodoxt sommarläger". Set date to the first day and end_date to the last day. Notes should include the location and any relevant info (e.g., "Sjöbonäs lägergård, Kinnarumma").
2. If the page mentions a registration DEADLINE (sista anmälningsdag, sista dag att anmäla sig, or similar): create ONE event on the deadline date with service_name "Sista anmälningsdag: Ortodoxt sommarläger" and notes with registration details (price, link, etc). No end_date needed.
3. If the page only mentions when registration OPENS (anmälan öppnar) but no closing deadline, do NOT create a deadline event.

Return a JSON array with these fields:
- date: YYYY-MM-DD format (start date)
- end_date: YYYY-MM-DD format (only for multi-day events, omit for single-day)
- day_of_week: Swedish day name of the start date (e.g., "Måndag", "Tisdag")
- service_name: event description in Swedish
- notes: additional details

Return ONLY the JSON array, no other text.

Webpage text:
`, today) + text

	reqBody := map[string]interface{}{
		"model": "gpt-4o-mini",
		"messages": []map[string]interface{}{
			{
				"role": "user",
				"content": prompt,
			},
		},
		"max_tokens": 4096,
	}

	reqJSON, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", openaiAPIURL, bytes.NewReader(reqJSON))
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.doRequest(req, "ExtractCampEvents", "gpt-4o-mini")
	if err != nil {
		return nil, fmt.Errorf("sending request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(body))
	}

	var apiResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}

	if err := json.Unmarshal(body, &apiResp); err != nil {
		return nil, fmt.Errorf("parsing API response: %w", err)
	}

	if len(apiResp.Choices) == 0 {
		return nil, fmt.Errorf("no response from API")
	}

	content := apiResp.Choices[0].Message.Content
	content = strings.TrimSpace(content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	var events []CampEvent
	if err := parseLeadingJSON(content, &events); err != nil {
		return nil, fmt.Errorf("parsing camp events: %w (content: %s)", err, content)
	}

	return events, nil
}

// ImageEventResult holds the extracted information from a church event image.
type ImageEventResult struct {
	Parish   string            `json:"parish"`
	Location string            `json:"location"`
	Language string            `json:"language"`
	Events   []ImageEventEntry `json:"events"`
}

// ImageEventEntry is a single event extracted from an image.
type ImageEventEntry struct {
	Date        string `json:"date"`
	EndDate     string `json:"end_date,omitempty"`
	DayOfWeek   string `json:"day_of_week"`
	Time        string `json:"time,omitempty"`
	ServiceName string `json:"service_name"`
	Occasion    string `json:"occasion,omitempty"`
	Notes       string `json:"notes,omitempty"`
}

// ExtractEventsFromImage sends an image to OpenAI's vision API and extracts church/parish
// information and one or more events. Designed for arbitrary church event images (flyers,
// schedule screenshots, posters, etc.). Returns the structured result and raw API response.
func (c *Client) ExtractEventsFromImage(ctx context.Context, imageData []byte) (*ImageEventResult, string, error) {
	imageBase64 := base64.StdEncoding.EncodeToString(imageData)

	mediaType := "image/jpeg"
	if len(imageData) > 8 && string(imageData[0:8]) == "\x89PNG\r\n\x1a\n" {
		mediaType = "image/png"
	}

	currentYear := time.Now().Year()
	prompt := fmt.Sprintf(`Extract event information from this church-related image (flyer, poster, schedule, etc.).

Identify:
1. The parish/church name — you MUST map it to one of these known Orthodox parishes in Sweden:
   - "Sankt Sava" — the Serbian Orthodox parish in Stockholm (also known as "Serbisk-ortodoxa Kyrkan i Stockholm", "SPC Stockholm", "@spcstockholm")
   - "St. Georgios Cathedral" — the Greek Orthodox cathedral in Stockholm (also known as "Gomos", "Hagios Georgios")
   - "Helige Nikolai ortodoxa kyrka" — the Finnish Orthodox parish in Stockholm (also known as "Finska Ortodoxa Församlingen")
   - "Heliga Anna av Novgorod" — a parish in Stockholm
   - "Kristi Förklarings Ortodoxa Församling" — the Russian Orthodox parish in Stockholm (also known as "Ryska ortodoxa kyrkan")
   If the church does not match any of the above, use the name as given in the image.
2. The location/address if mentioned
3. The language of the event (e.g., "Svenska", "Grekiska", "Serbiska")
4. One or more events with date, time, and description

Return a JSON object with:
- parish: the church/parish name (must use the canonical name from the list above if it matches)
- location: full address if available, otherwise the venue name
- language: the primary language of the event
- events: array of event objects, each with:
  - date: YYYY-MM-DD format (use year %d if not specified)
  - end_date: YYYY-MM-DD if multi-day event, omit otherwise
  - day_of_week: Swedish day name (e.g., "Lördag", "Söndag")
  - time: HH:MM format (24-hour), empty string if no specific time
  - service_name: description of the event in Swedish
  - occasion: optional, any special occasion or holiday
  - notes: optional, any additional details worth noting

Translate all service_name and notes to Swedish if the image is in another language.
Return ONLY the JSON object, no other text.`, currentYear)

	reqBody := map[string]interface{}{
		"model": "gpt-4.1",
		"messages": []map[string]interface{}{
			{
				"role": "user",
				"content": []map[string]interface{}{
					{
						"type": "text",
						"text": prompt,
					},
					{
						"type": "image_url",
						"image_url": map[string]interface{}{
							"url":    fmt.Sprintf("data:%s;base64,%s", mediaType, imageBase64),
							"detail": "high",
						},
					},
				},
			},
		},
		"max_tokens": 4096,
	}

	reqJSON, err := json.Marshal(reqBody)
	if err != nil {
		return nil, "", fmt.Errorf("marshaling request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", openaiAPIURL, bytes.NewReader(reqJSON))
	if err != nil {
		return nil, "", fmt.Errorf("creating request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.doRequest(req, "ExtractEventsFromImage", "gpt-4.1")
	if err != nil {
		return nil, "", fmt.Errorf("sending request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("reading response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(body))
	}

	var apiResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}

	if err := json.Unmarshal(body, &apiResp); err != nil {
		return nil, "", fmt.Errorf("parsing API response: %w", err)
	}

	if len(apiResp.Choices) == 0 {
		return nil, "", fmt.Errorf("no response from API")
	}

	content := apiResp.Choices[0].Message.Content
	content = strings.TrimSpace(content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	var result ImageEventResult
	if err := parseLeadingJSON(content, &result); err != nil {
		return nil, content, fmt.Errorf("parsing image event result: %w (content: %s)", err, content)
	}

	return &result, content, nil
}

// ExtractScheduleFromRussianText extracts Orthodox church service schedule entries
// from Russian-language text, translating service names to Swedish.
func (c *Client) ExtractScheduleFromRussianText(ctx context.Context, text string) ([]ScheduleEntry, error) {
	today := time.Now().Format("January 2, 2006")
	currentYear := time.Now().Year()

	prompt := fmt.Sprintf(`Extract Orthodox church service schedule entries from Russian text and translate service names to Swedish.

Today is %s. Use year %d if no year is specified.

━━━ TIME FORMATS ━━━
- "с 10:00" or "с 10.00" = start time 10:00
- "с 9:00 до 10:00" or "с 9.00 до 10.00" = time range "09:00 - 10:00"
- "(с 11:00)" = time in parentheses at end of service line = start time 11:00
- "ок. 11.30" = approximately 11:30 — use "11:30"
- "10.00" or "кл. 10.00" = 10:00

━━━ OCCASION ━━━
Text appearing BEFORE the date line describes the feast/Sunday and applies as the occasion for
ALL services on that date. Translate the Sunday designation and feast name(s) to Swedish and
combine them. Example:
  Input:
    Неделя 4-я по Пятидесятнице
    свт. Ионы, митрополита Московского и всея Руси, чудотворца
    28 июня воскресение
    10:00 Литургия (исповедь с 9:00 до 10:00)
  → occasion for all June 28 services: "4:e söndagen efter Pingst. Den helige Jona, metropolit av Moskva och hela Ryssland, undergörare"

━━━ EMBEDDED CONFESSION ━━━
When a Liturgy line contains "(исповедь с HH до HH)" or "(исповедь с HH)", extract TWO separate entries:
1. Bikt at the confession time range (or single time if no end given)
2. Gudomlig Liturgi at the Liturgy start time
Example:
  "Литургия с 10:00, (исповедь с 9:00)" → Bikt 09:00  +  Gudomlig Liturgi 10:00
  "10:00 Литургия (исповедь с 9:00 до 10:00)" → Bikt "09:00 - 10:00"  +  Gudomlig Liturgi 10:00

━━━ SERVICE NAME MAPPINGS ━━━
- Литургия / Божественная Литургия → "Gudomlig Liturgi"
- Молебен с акафистом → "Förbön med akatist till [saint in Swedish]"
  Example: "Молебен с акафистом преп. Сергию Радонежскому" → "Förbön med akatist till den helige Sergij av Radonezj"
- Молебен → "Förbön"
- Акафист → "Akatist"
- Лития → "Litia"
- Панихида → "Panichida"
- Исповедь → "Bikt"
- Всенощное бдение → "Allnattsvaka"
- Вечерня → "Vesper"
- Утреня → "Orthros"
- Водосвятный молебен → "Vattenvigselmoleben"

━━━ SAINT TITLE ABBREVIATIONS ━━━
Expand these abbreviations before translating:
- прп. / преп. (преподобный/преподобная) → "den helige" / "den heliga" (monastic saint)
- сщмч. (священномученик) → "hieromartyren" — a bishop or priest who died as a martyr; ALWAYS use "hieromartyren", never just "martyren"
- мч. / мчц. (мученик/мученица) → "martyren" / "martyrinnan"
- вмч. / вмчц. (великомученик/великомученица) → "stormartyren" / "storemartyrinnаn"
- свт. (святитель) → bishop-confessor; use title "den helige biskopen [Name]" or "ärkebiskopen" if archbishop
- блгвв. (благоверные) → "de heliga furstarna" (blessed princes/rulers)
- равноап. (равноапостольный) → "likapostolike" / "likapostoliska"
- ап. (апостол) → "aposteln"
- прор. (пророк) → "profeten"

━━━ KEY FEAST TRANSLATIONS ━━━
Use these established Swedish Orthodox forms:
- "Собор [X] святых" → "[X]helgons synaxis" — "Собор" here means synaxis (liturgical commemoration of a group of saints), NOT "rådet" or "konciliet"
- "Вселенских Соборов" / "Вселенского Собора" → "ekumeniska koncilierna" / "ekumeniska konciliet" — use "konciliet/koncilierna", NOT "rådet/råden"
- "undergörare av [place]" → "undergörare i [place]" — always use "i" (in), not "av" (of), for location
  Example: "Собор Радонежских святых" → "Radonezjshelgons synaxis"
- "Обретение мощей" → "Återfinnandet av heliga reliker" (not "fyndet" or "upphittandet")
- "честных мощей" → "heliga reliker" (not "hedervärda relikvierna")
- "первоверховных апостолов Петра и Павла" → "förstapostlarna Petrus och Paulus" (chief apostles — specific Orthodox title; do NOT translate the epithets word for word)
- "Всех святых, в земле Русской просиявших" → "Alla heliga som strålat fram i det ryska landet"
- "Рождество Иоанна Предтечи" → "Johannes Döparens födelse"
- "Успение Пресвятой Богородицы" → "Gudsmoderns insomning"
- "Воздвижение Креста" → "Korsets upphöjelse"
- "Неделя X по Пятидесятнице" → "X:e söndagen efter Pingst"
- "Неделя X по Пасхе" → "X:e söndagen efter Påsk"
- "Преполовение Пятидесятницы" → "Pingstens mitt"
- "Пятидесятница" / "День Святой Троицы" → "Pingstdagen / Heliga Treenighets dag"
- "Троицкая родительская суббота" → "Treenighets minneslördag"
- "Вознесение Господне" → "Herrens himmelsfärd"
- "Престольный праздник" → "Församlingens högtidsdag"

━━━ SAINT NAME FORMS ━━━
Use Greek/Byzantine forms, not Latin or Slavic forms:
- Eusebios (not Eusebius)
- Theodoros Stratelates (not Feodor Stratilat)
- Georgios (not Georg/Georgy) — ALWAYS "Stormartyren Georgios" without "den store" before it (stormartyren already implies greatness)
- Sisoes (not Sisoj) — but ALWAYS "Sisoes den store" (epithet after the name, not before)
- Use standard Swedish Orthodox spellings: Sergij av Radonezj, Johannes Döparen, Petrus, Paulus, Fevronia
- ALWAYS spell "Radonezj" with j (not "Radonezh" or "Radonezhsk") — e.g. "Radonezjshelgons synaxis"
- ALWAYS spell "undergörare" (not "undgörare")

Avoid overly long chains of epithets — use the concise established Swedish Orthodox form.
Example: "Славных и всехвальных первоверховных апостолов Петра и Павла" → "förstapostlarna Petrus och Paulus"

━━━ RULES ━━━
- Extract ALL services that have a date and a time: Литургия, Молебен, Лития, Исповедь, Панихида, etc.
- SKIP lines that are ONLY opening hours with no service ("церковь открыта с X до Y") — but still
  extract any actual services listed on the same date.
- SKIP services explicitly held at a different address (e.g. "Литургия в Вестеросе").
- Notes in parentheses like "(поминовение усопших)" after a service name are explanatory — do not
  include them in service_name; put relevant ones in occasion.
- Panichida noted as occurring after the Liturgy (e.g. "По окончании Литургии совершается Панихида (ок. 11.30)")
  should be extracted as a separate entry on the same date.

━━━ OUTPUT ━━━
Return a JSON array, one object per service:
- date: YYYY-MM-DD
- day_of_week: Swedish weekday (Måndag/Tisdag/Onsdag/Torsdag/Fredag/Lördag/Söndag)
- time: HH:MM or "HH:MM - HH:MM"
- service_name: Swedish service name
- occasion: optional — feast/Sunday designation translated to Swedish

Return ONLY the JSON array, no other text.

Text:
`, today, currentYear) + text

	reqBody := map[string]interface{}{
		"model": "gpt-4o",
		"messages": []map[string]interface{}{
			{
				"role":    "user",
				"content": prompt,
			},
		},
		"max_tokens": 16384,
	}

	reqJSON, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshaling request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", openaiAPIURL, bytes.NewReader(reqJSON))
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.doRequest(req, "ExtractScheduleFromRussianText", "gpt-4o")
	if err != nil {
		return nil, fmt.Errorf("sending request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(body))
	}

	var apiResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}

	if err := json.Unmarshal(body, &apiResp); err != nil {
		return nil, fmt.Errorf("parsing API response: %w", err)
	}

	if len(apiResp.Choices) == 0 {
		return nil, fmt.Errorf("no response from API")
	}

	content := apiResp.Choices[0].Message.Content
	content = strings.TrimSpace(content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	var entries []ScheduleEntry
	if err := parseLeadingJSON(content, &entries); err != nil {
		return nil, fmt.Errorf("parsing schedule entries: %w (content: %s)", err, content)
	}

	for i := range entries {
		entries[i].Time = normalizeTime(entries[i].Time)
	}

	return entries, nil
}

