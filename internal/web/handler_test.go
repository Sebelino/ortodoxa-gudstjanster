package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"ortodoxa-gudstjanster/internal/model"
	"ortodoxa-gudstjanster/internal/umap"
)

func TestMain(m *testing.M) {
	SetParishes([]umap.Parish{
		{Slug: "st-georgios", Name: "St. Georgios Cathedral", ShortName: "St. Georgios", Address: "Birger Jarlsgatan 92, Stockholm", City: "Stockholm", County: "Stockholms län", PrimaryLanguage: "Grekiska", SecondaryLanguages: []string{"Svenska", "Engelska"}, Patriarchate: "Ekumeniska patriarkatet", Lat: 59.346, Lng: 18.063},
		{Slug: "sankt-goran", Name: "Sankt Göran", ShortName: "Sankt Göran", Address: "Vanadisvägen 35, Stockholm", City: "Stockholm", County: "Stockholms län", PrimaryLanguage: "Rumänska", SecondaryLanguages: []string{"Svenska", "Engelska"}, Patriarchate: "Rumänska patriarkatet", Lat: 59.345, Lng: 18.042},
	})
	os.Exit(m.Run())
}

// mockFetcher implements ServiceFetcher for testing.
type mockFetcher struct {
	services []model.ChurchService
	batchID  string
	err      error
}

func (m *mockFetcher) GetAllServices(ctx context.Context) ([]model.ChurchService, error) {
	return m.services, m.err
}

func (m *mockFetcher) GetServiceByID(ctx context.Context, id string) (*model.ChurchService, error) {
	for _, s := range m.services {
		if s.ID == id {
			return &s, nil
		}
	}
	return nil, fmt.Errorf("not found")
}

func (m *mockFetcher) GetLatestBatchID(ctx context.Context) (string, error) {
	return m.batchID, m.err
}

func ptr(s string) *string { return &s }

// --- parseStartTime ---

func TestParseStartTime(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"18:00", "180000"},
		{"9:30", "093000"},
		{"18:00 - 20:00", "180000"},
		{"18:00 – 20:00", "180000"},
		{"1800", "180000"},
		{"1800 - ca 2000", "180000"},
		{"08:30", "083000"},
		{"", ""},
		{"TBD", ""},
		// Invalid values should be rejected
		{"99:99", ""},
		{"25:00", ""},
		{"12:60", ""},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := parseStartTime(tt.input)
			if got != tt.want {
				t.Errorf("parseStartTime(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

// --- escapeICS ---

func TestEscapeICS(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"simple text", "simple text"},
		{"semi;colon", "semi\\;colon"},
		{"com,ma", "com\\,ma"},
		{"new\nline", "new\\nline"},
		{"back\\slash", "back\\\\slash"},
		{"all;of,them\nhere\\now", "all\\;of\\,them\\nhere\\\\now"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := escapeICS(tt.input)
			if got != tt.want {
				t.Errorf("escapeICS(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

// --- writeICSLine ---

func TestWriteICSLineFolding(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			"short line",
			"SUMMARY:Short",
			"SUMMARY:Short\r\n",
		},
		{
			"exactly 75 bytes",
			"DESCRIPTION:" + strings.Repeat("x", 63),
			"DESCRIPTION:" + strings.Repeat("x", 63) + "\r\n",
		},
		{
			"76 bytes folds",
			"DESCRIPTION:" + strings.Repeat("x", 64),
			"DESCRIPTION:" + strings.Repeat("x", 63) + "\r\n x\r\n",
		},
		{
			"long line folds correctly",
			"DESCRIPTION:" + strings.Repeat("a", 150),
			"DESCRIPTION:" + strings.Repeat("a", 63) + "\r\n" +
				" " + strings.Repeat("a", 74) + "\r\n" +
				" " + strings.Repeat("a", 13) + "\r\n",
		},
		{
			"does not split multi-byte UTF-8",
			// 'å' is 2 bytes (0xC3 0xA5). Place it at the fold boundary.
			"DESCRIPTION:" + strings.Repeat("x", 62) + "å" + "after",
			// 12 + 62 = 74 bytes, then 'å' would start at byte 74 but is 2 bytes
			// so it fits (74+2=76 > 75), fold must happen before 'å'
			"DESCRIPTION:" + strings.Repeat("x", 62) + "\r\n" +
				" å" + "after\r\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sb strings.Builder
			writeICSLine(&sb, tt.input)
			got := sb.String()
			if got != tt.want {
				t.Errorf("writeICSLine(%q):\ngot:  %q\nwant: %q", tt.input, got, tt.want)
			}
		})
	}
}

// --- langCategory ---

func TestLangCategory(t *testing.T) {
	tests := []struct {
		name   string
		svc    model.ChurchService
		want   string
	}{
		{
			name: "explicit Svenska",
			svc:  model.ChurchService{EventLanguage: ptr("Svenska")},
			want: "Svenska",
		},
		{
			name: "explicit Engelska",
			svc:  model.ChurchService{EventLanguage: ptr("Engelska")},
			want: "Engelska",
		},
		{
			name: "parish language svenska fallback",
			svc:  model.ChurchService{ParishLanguage: ptr("Svenska, finska")},
			want: "Svenska",
		},
		{
			name: "parish language engelska fallback",
			svc:  model.ChurchService{ParishLanguage: ptr("Engelska")},
			want: "Engelska",
		},
		{
			name: "no language info",
			svc:  model.ChurchService{},
			want: "Övrigt",
		},
		{
			name: "event language overrides parish",
			svc:  model.ChurchService{EventLanguage: ptr("Engelska"), ParishLanguage: ptr("Svenska")},
			want: "Engelska",
		},
		{
			name: "unknown event language falls through",
			svc:  model.ChurchService{EventLanguage: ptr("Finska")},
			want: "Övrigt",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := langCategory(tt.svc)
			if got != tt.want {
				t.Errorf("langCategory() = %q, want %q", got, tt.want)
			}
		})
	}
}

// --- getClientIP ---

func TestGetClientIP(t *testing.T) {
	tests := []struct {
		name       string
		xff        string
		xri        string
		remoteAddr string
		want       string
	}{
		{
			name:       "X-Forwarded-For single IP",
			xff:        "1.2.3.4",
			remoteAddr: "5.6.7.8:1234",
			want:       "1.2.3.4",
		},
		{
			name:       "X-Forwarded-For multiple IPs uses last",
			xff:        "1.2.3.4, 10.0.0.1, 9.8.7.6",
			remoteAddr: "5.6.7.8:1234",
			want:       "9.8.7.6",
		},
		{
			name:       "X-Real-IP fallback",
			xri:        "1.2.3.4",
			remoteAddr: "5.6.7.8:1234",
			want:       "1.2.3.4",
		},
		{
			name:       "RemoteAddr fallback",
			remoteAddr: "5.6.7.8:1234",
			want:       "5.6.7.8",
		},
		{
			name:       "RemoteAddr without port",
			remoteAddr: "5.6.7.8",
			want:       "5.6.7.8",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			if tt.xff != "" {
				r.Header.Set("X-Forwarded-For", tt.xff)
			}
			if tt.xri != "" {
				r.Header.Set("X-Real-IP", tt.xri)
			}
			r.RemoteAddr = tt.remoteAddr

			got := getClientIP(r)
			if got != tt.want {
				t.Errorf("getClientIP() = %q, want %q", got, tt.want)
			}
		})
	}
}

// --- rateLimiter ---

func TestRateLimiter(t *testing.T) {
	rl := newRateLimiter(2, time.Hour)

	if !rl.allow("1.2.3.4") {
		t.Error("first request should be allowed")
	}
	if !rl.allow("1.2.3.4") {
		t.Error("second request should be allowed")
	}
	if rl.allow("1.2.3.4") {
		t.Error("third request should be denied")
	}
	// Different IP should still be allowed
	if !rl.allow("5.6.7.8") {
		t.Error("different IP should be allowed")
	}
}

func TestRateLimiterWindowExpiry(t *testing.T) {
	rl := newRateLimiter(1, 10*time.Millisecond)

	if !rl.allow("1.2.3.4") {
		t.Error("first request should be allowed")
	}
	if rl.allow("1.2.3.4") {
		t.Error("second request should be denied")
	}

	time.Sleep(15 * time.Millisecond)

	if !rl.allow("1.2.3.4") {
		t.Error("request after window expiry should be allowed")
	}
}

func TestRateLimiterPrunesExpiredIPs(t *testing.T) {
	rl := newRateLimiter(1, 10*time.Millisecond)

	// Generate requests from many IPs
	for i := 0; i < 100; i++ {
		rl.allow(fmt.Sprintf("10.0.0.%d", i))
	}

	// All 100 IPs should be in the map
	rl.mu.Lock()
	countBefore := len(rl.requests)
	rl.mu.Unlock()
	if countBefore != 100 {
		t.Errorf("expected 100 IPs tracked, got %d", countBefore)
	}

	// Wait for window to expire
	time.Sleep(15 * time.Millisecond)

	// Trigger a request which should prune expired entries
	rl.allow("trigger")

	rl.mu.Lock()
	countAfter := len(rl.requests)
	rl.mu.Unlock()

	// After pruning, only "trigger" should remain (or very few)
	if countAfter > 10 {
		t.Errorf("expected expired IPs to be pruned, but %d IPs still tracked", countAfter)
	}
}

// --- filterAndSort ---

func TestFilterAndSort(t *testing.T) {
	today := time.Now().Format("2006-01-02")
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	longAgo := time.Now().AddDate(0, 0, -30).Format("2006-01-02")
	tomorrow := time.Now().AddDate(0, 0, 1).Format("2006-01-02")

	services := []model.ChurchService{
		{Date: tomorrow, ServiceName: "B", Time: ptr("10:00")},
		{Date: today, ServiceName: "A", Time: ptr("09:00")},
		{Date: longAgo, ServiceName: "Old"},
		{Date: yesterday, ServiceName: "C", Time: ptr("18:00")},
	}

	result := filterAndSort(services)

	// longAgo should be filtered out (older than 7 days)
	for _, s := range result {
		if s.Date == longAgo {
			t.Error("service from 30 days ago should be filtered out")
		}
	}

	// Should be sorted by date, then time
	if len(result) < 2 {
		t.Fatalf("expected at least 2 results, got %d", len(result))
	}
	for i := 1; i < len(result); i++ {
		prev := result[i-1]
		curr := result[i]
		if prev.Date > curr.Date {
			t.Errorf("not sorted by date: %s > %s", prev.Date, curr.Date)
		}
	}
}

// --- generateICS ---

func TestGenerateICS(t *testing.T) {
	loc := "Stockholm"
	timeStr := "10:00"
	services := []model.ChurchService{
		{
			Parish:      "Test Parish",
			Source:      "Test Parish",
			Date:        "2026-03-08",
			DayOfWeek:   "Söndag",
			ServiceName: "Helig Liturgi",
			Location:    &loc,
			Time:        &timeStr,
		},
	}

	ics := generateICS(services)

	checks := []string{
		"BEGIN:VCALENDAR",
		"END:VCALENDAR",
		"BEGIN:VEVENT",
		"END:VEVENT",
		"SUMMARY:Helig Liturgi",
		"LOCATION:Stockholm\\, Sweden",
		"DTSTART;TZID=Europe/Stockholm:20260308T100000",
		"DURATION:PT1H",
		"VERSION:2.0",
		"BEGIN:VTIMEZONE",
		"TZID:Europe/Stockholm",
		"END:VTIMEZONE",
		"DTSTAMP:20250101T000000Z",
	}

	for _, check := range checks {
		if !strings.Contains(ics, check) {
			t.Errorf("ICS output missing %q", check)
		}
	}

	// Verify CRLF line endings
	if strings.Contains(ics, "\n") {
		for _, line := range strings.Split(ics, "\n") {
			if line != "" && !strings.HasSuffix(line, "\r") {
				t.Errorf("line missing CRLF: %q", line)
				break
			}
		}
	}

	// Verify description is present (may be folded across lines)
	unfolded := strings.ReplaceAll(ics, "\r\n ", "")
	if !strings.Contains(unfolded, "Församling: Test Parish") {
		t.Error("ICS output missing parish in description (after unfolding)")
	}
}

func TestGenerateICSAllDayEvent(t *testing.T) {
	services := []model.ChurchService{
		{
			Parish:      "Test",
			Source:      "Test",
			Date:        "2026-03-08",
			ServiceName: "Fastedag",
		},
	}

	ics := generateICS(services)

	if !strings.Contains(ics, "DTSTART;VALUE=DATE:20260308") {
		t.Error("all-day event should use VALUE=DATE format")
	}
}

func TestGenerateICSSummarySimplification(t *testing.T) {
	tests := []struct {
		serviceName string
		title       string
		wantSummary string
	}{
		{"Morgongudstjänst", "", "Morgongudstjänst"},
		{"Aftongudstjänst", "", "Aftongudstjänst"},
		{"Kvällsgudstjänst", "", "Kvällsgudstjänst"},
		{"Helig Liturgi", "", "Helig Liturgi"},
		{"Morgongudstjänst", "Morgon", "Morgon"},
		{"Helig Liturgi", "Liturgi", "Liturgi"},
	}

	for _, tt := range tests {
		t.Run(tt.serviceName+"/"+tt.title, func(t *testing.T) {
			services := []model.ChurchService{
				{
					Parish:      "Test",
					Source:      "Test",
					Date:        "2026-03-08",
					ServiceName: tt.serviceName,
					Title:       tt.title,
				},
			}
			ics := generateICS(services)
			expected := "SUMMARY:" + escapeICS(tt.wantSummary)
			if !strings.Contains(ics, expected) {
				t.Errorf("expected SUMMARY to contain %q, got ICS:\n%s", expected, ics)
			}
		})
	}
}

// --- HTTP handler tests ---

func TestHandleHealth(t *testing.T) {
	h := New(&mockFetcher{})
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/health", nil)

	h.handleHealth(w, r)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if w.Body.String() != "ok" {
		t.Errorf("body = %q, want %q", w.Body.String(), "ok")
	}
}

func TestHandleServices(t *testing.T) {
	today := time.Now().Format("2006-01-02")
	fetcher := &mockFetcher{
		services: []model.ChurchService{
			{
				Parish:      "Test",
				Source:      "Test",
				Date:        today,
				DayOfWeek:   "Söndag",
				ServiceName: "Liturgi",
			},
		},
	}

	h := New(fetcher)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/services", nil)

	h.handleServices(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}

	ct := w.Header().Get("Content-Type")
	if !strings.Contains(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}

	var result []model.ChurchService
	if err := json.NewDecoder(w.Body).Decode(&result); err != nil {
		t.Fatalf("failed to decode JSON: %v", err)
	}
	if len(result) != 1 {
		t.Errorf("got %d services, want 1", len(result))
	}
}

func TestHandleICSExcludeFilter(t *testing.T) {
	today := time.Now().Format("2006-01-02")
	// Use real Stockholm parishes so that the exclude filter (scoped to Stockholm) works.
	fetcher := &mockFetcher{
		services: []model.ChurchService{
			{Parish: "St. Georgios Cathedral", Source: "St. Georgios Cathedral", Date: today, ServiceName: "A"},
			{Parish: "Sankt Göran", Source: "Sankt Göran", Date: today, ServiceName: "B"},
		},
	}

	h := New(fetcher)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/calendar.ics?exclude=Sankt+G%C3%B6ran", nil)

	h.handleICS(w, r)

	body := w.Body.String()
	if !strings.Contains(body, "St. Georgios Cathedral") {
		t.Error("ICS should contain St. Georgios Cathedral parish")
	}
	if strings.Contains(body, "CATEGORIES:Sankt Göran") {
		t.Error("ICS should not contain Sankt Göran parish")
	}
}

func TestHandleICSExcludeLangFilter(t *testing.T) {
	today := time.Now().Format("2006-01-02")
	// Use real Stockholm parishes so default Stockholm scoping keeps them.
	fetcher := &mockFetcher{
		services: []model.ChurchService{
			{Parish: "St. Georgios Cathedral", Source: "St. Georgios Cathedral", Date: today, ServiceName: "S1", EventLanguage: ptr("Svenska")},
			{Parish: "Sankt Göran", Source: "Sankt Göran", Date: today, ServiceName: "S2", EventLanguage: ptr("Engelska")},
		},
	}

	h := New(fetcher)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/calendar.ics?excludeLang=Engelska", nil)

	h.handleICS(w, r)

	body := w.Body.String()
	if !strings.Contains(body, "CATEGORIES:St. Georgios Cathedral") {
		t.Error("ICS should contain St. Georgios Cathedral (Svenska)")
	}
	if strings.Contains(body, "CATEGORIES:Sankt Göran") {
		t.Error("ICS should not contain Sankt Göran (Engelska)")
	}
}

func TestHandleIndexNotFound(t *testing.T) {
	h := New(&mockFetcher{})
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/nonexistent", nil)

	h.handleIndex(w, r)

	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotFound)
	}
}

func TestHandleFeedbackGet(t *testing.T) {
	h := New(&mockFetcher{})
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/feedback", nil)

	h.handleFeedback(w, r)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if !strings.Contains(w.Header().Get("Content-Type"), "text/html") {
		t.Errorf("Content-Type = %q, want text/html", w.Header().Get("Content-Type"))
	}
}

func TestHandleFeedbackPostHoneypot(t *testing.T) {
	h := New(&mockFetcher{})
	w := httptest.NewRecorder()
	body := `{"type":"error","message":"test","website":"http://spam.com"}`
	r := httptest.NewRequest("POST", "/feedback", strings.NewReader(body))

	h.handleFeedback(w, r)

	// Should silently accept (200) but not actually send
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", w.Code, http.StatusOK)
	}
}

func TestHandleFeedbackPostMissingFields(t *testing.T) {
	h := New(&mockFetcher{})
	h.SetSMTP(nil) // no SMTP
	w := httptest.NewRecorder()
	body := `{"type":"","message":"","timestamp":1000}`
	r := httptest.NewRequest("POST", "/feedback", strings.NewReader(body))
	r.RemoteAddr = "1.2.3.4:5678"

	h.handleFeedback(w, r)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func TestHandleFeedbackPostOversizedBody(t *testing.T) {
	h := New(&mockFetcher{})
	w := httptest.NewRecorder()
	// Valid JSON with a very large message field (2MB)
	bigMsg := strings.Repeat("a", 2*1024*1024)
	body := fmt.Sprintf(`{"type":"error","message":"%s","timestamp":1000}`, bigMsg)
	r := httptest.NewRequest("POST", "/feedback", strings.NewReader(body))
	r.RemoteAddr = "1.2.3.4:5678"

	h.handleFeedback(w, r)

	// Should be rejected — either 400 (bad request) or 413 (too large)
	if w.Code == http.StatusOK || w.Code == http.StatusInternalServerError {
		t.Errorf("oversized body should be rejected, got status %d", w.Code)
	}
}

func TestHandleFeedbackMethodNotAllowed(t *testing.T) {
	h := New(&mockFetcher{})
	w := httptest.NewRecorder()
	r := httptest.NewRequest("PUT", "/feedback", nil)

	h.handleFeedback(w, r)

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want %d", w.Code, http.StatusMethodNotAllowed)
	}
}

func TestHandleLastUpdated(t *testing.T) {
	fetcher := &mockFetcher{batchID: "batch-123"}
	h := New(fetcher)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/last-updated", nil)

	h.handleLastUpdated(w, r)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}

	var result map[string]string
	if err := json.NewDecoder(w.Body).Decode(&result); err != nil {
		t.Fatalf("failed to decode JSON: %v", err)
	}
	if result["batch_id"] != "batch-123" {
		t.Errorf("batch_id = %q, want %q", result["batch_id"], "batch-123")
	}
}

func TestGenerateIcon(t *testing.T) {
	for _, size := range []int{180, 192, 512} {
		img := generateIcon(size)
		if img.Bounds().Dx() != size || img.Bounds().Dy() != size {
			t.Errorf("generateIcon(%d) size = %dx%d", size, img.Bounds().Dx(), img.Bounds().Dy())
		}
		// Check center pixel is cross color (vertical shaft)
		c := img.RGBAAt(size/2, size/2)
		if c != crossColor {
			t.Errorf("generateIcon(%d) center pixel = %v, want %v", size, c, crossColor)
		}
		// Check corner pixel is background (with rounded corners, the very corner is transparent)
		corner := img.RGBAAt(0, 0)
		if corner == crossColor {
			t.Errorf("generateIcon(%d) corner pixel should not be cross color", size)
		}
	}
}

func TestServeIcon(t *testing.T) {
	w := httptest.NewRecorder()
	serveIcon(w, 192)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q, want image/png", ct)
	}
	// PNG magic bytes
	body := w.Body.Bytes()
	if len(body) < 8 || string(body[1:4]) != "PNG" {
		t.Errorf("response is not a valid PNG (len=%d)", len(body))
	}
}

func TestDeduplicateServicesKeepsSameSourceEvents(t *testing.T) {
	today := time.Now().Format("2006-01-02")
	services := []model.ChurchService{
		{
			Parish:      "St. Georgios Cathedral",
			Source:      "St. Georgios Cathedral",
			Date:        today,
			ServiceName: "Gudomlig liturgi",
			Time:        ptr("10:00"),
			Location:    ptr("Birger Jarlsgatan 92, 114 20 Stockholm"),
		},
		{
			Parish:      "St. Georgios Cathedral",
			Source:      "St. Georgios Cathedral",
			Date:        today,
			ServiceName: "Ärkeprästerlig gudomlig liturgi i den finska församlingen",
			Time:        ptr("10:00"),
			Location:    ptr("Bellmansgatan 13, 118 47 Stockholm"),
		},
	}

	if got := deduplicateServices(services); len(got) != 2 {
		t.Fatalf("expected both same-source events to be kept, got %d", len(got))
	}
}

func TestDeduplicateServices(t *testing.T) {
	today := time.Now().Format("2006-01-02")

	services := []model.ChurchService{
		{
			Parish:      "Heliga Anna av Novgorod",
			Source:      "Heliga Anna av Novgorod",
			Date:        today,
			DayOfWeek:   "Söndag",
			ServiceName: "Liturgi",
			Time:        ptr("9:00"),
			Occasion:    ptr("Palmsöndagen"),
		},
		{
			Parish:      "Heliga Anna av Novgorod",
			Source:      "Google Calendar (Heliga Anna / St. Ignatios)",
			Date:        today,
			DayOfWeek:   "Söndag",
			ServiceName: "Divine Liturgy (Palm Sunday) at Heliga Anna",
			Time:        ptr("9:00 - 11:00"),
		},
		{
			Parish:      "St. Ignatios",
			Source:      "Google Calendar (Heliga Anna / St. Ignatios)",
			Date:        today,
			DayOfWeek:   "Söndag",
			ServiceName: "Divine Liturgy",
			Time:        ptr("9:00 - 10:30"),
		},
	}

	result := deduplicateServices(services)

	if len(result) != 2 {
		t.Fatalf("expected 2 services after dedup, got %d", len(result))
	}

	// The Heliga Anna duplicate should be resolved - the one with Occasion wins
	var ha model.ChurchService
	for _, s := range result {
		if s.Parish == "Heliga Anna av Novgorod" {
			ha = s
			break
		}
	}
	if ha.Occasion == nil || *ha.Occasion != "Palmsöndagen" {
		t.Errorf("expected Heliga Anna event with Occasion, got %+v", ha)
	}

	// St. Ignatios should remain
	var found bool
	for _, s := range result {
		if s.Parish == "St. Ignatios" {
			found = true
		}
	}
	if !found {
		t.Error("St. Ignatios event should not be deduplicated")
	}
}
