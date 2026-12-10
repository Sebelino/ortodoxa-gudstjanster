package scraper

import (
	"context"
	"fmt"
	"time"

	"ortodoxa-gudstjanster/internal/model"
	"ortodoxa-gudstjanster/internal/srpska"
)

const (
	konstantinHelenaSourceName = "Google Calendar (Konstantin och Helena)"
	konstantinHelenaURL        = "https://calendar.google.com/calendar/ical/47db62ba9e335d56f32878736be14f17cb35ae131ae9bb4fbb1062bb649cf219@group.calendar.google.com/public/basic.ics"
	konstantinHelenaSourcePage = "https://calendar.google.com/calendar/embed?src=47db62ba9e335d56f32878736be14f17cb35ae131ae9bb4fbb1062bb649cf219%40group.calendar.google.com&ctz=Europe%2FStockholm"
	konstantinHelenaParish     = "Rumänska ortodoxa kyrkan i Västerås"
	konstantinHelenaLocation   = "Meditationsrummet på Kyrkbacksgården, Lykttändargränd 8 / Västra Kyrkogatan 10, 722 15 Västerås"
)

type KonstantinHelenaScraper struct{ NoteCollector }

func NewKonstantinHelenaScraper() *KonstantinHelenaScraper {
	return &KonstantinHelenaScraper{}
}

func (s *KonstantinHelenaScraper) AllowDecrease() bool { return true }

func (s *KonstantinHelenaScraper) Name() string {
	return konstantinHelenaSourceName
}

func (s *KonstantinHelenaScraper) Fetch(ctx context.Context) ([]model.ChurchService, error) {
	s.resetNotes()
	data, err := fetchURL(ctx, konstantinHelenaURL)
	if err != nil {
		return nil, fmt.Errorf("fetching ICS feed: %w", err)
	}

	stockholm, err := time.LoadLocation("Europe/Stockholm")
	if err != nil {
		return nil, fmt.Errorf("loading timezone: %w", err)
	}

	events, err := ParseAndExpandICS(string(data), stockholm)
	if err != nil {
		return nil, fmt.Errorf("parsing ICS feed: %w", err)
	}

	var services []model.ChurchService
	for _, ev := range events {
		if ev.Cancelled {
			continue
		}

		location := konstantinHelenaLocation
		if ev.Location != "" {
			location = ev.Location
		}

		desc := htmlBrRE.ReplaceAllString(ev.Description, "\n")
		desc = htmlTagRE.ReplaceAllString(desc, "")

		language := firstSubmatch(gcalManualLanguageRE, desc)
		descField := firstSubmatch(gcalManualDescRE, desc)
		if descField == "" {
			descField = stripStructuredFields(desc)
		}

		svc := model.ChurchService{
			Parish:        konstantinHelenaParish,
			Source:        konstantinHelenaSourceName,
			SourceURL:     konstantinHelenaSourcePage,
			Date:          ev.Start.Format("2006-01-02"),
			DayOfWeek:     srpska.WeekdayToSwedish(ev.Start.Weekday()),
			ServiceName:   ev.Summary,
			Location:      &location,
			Time:          formatTimeRange(ev),
			Notes:         strPtr(descField),
			EventLanguage: strPtr(language),
		}
		services = append(services, svc)
	}

	s.note("parsed %d events → %d services", len(events), len(services))
	return services, nil
}
