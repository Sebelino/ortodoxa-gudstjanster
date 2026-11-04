package model

import "time"

// ChurchService represents a single church service event.
type ChurchService struct {
	ID          string     `json:"id,omitempty"`
	Parish      string     `json:"parish"`
	ParishSlug  string     `json:"parish_slug,omitempty"`
	Source      string     `json:"source"`
	SourceURL   string     `json:"source_url,omitempty"`
	Date        string     `json:"date"`
	DayOfWeek   string     `json:"day_of_week"`
	ServiceName string     `json:"service_name"`
	Title       string     `json:"title,omitempty"`
	Location    *string    `json:"location"`
	Time        *string    `json:"time"`
	StartTime   *time.Time `json:"start_time,omitempty"`
	EndTime     *time.Time `json:"end_time,omitempty"`
	Occasion    *string    `json:"occasion"`
	Notes       *string    `json:"notes"`
	Language       *string    `json:"language,omitempty"`
	ParishLanguage *string    `json:"parish_language,omitempty"`
	EventLanguage  *string    `json:"event_language,omitempty"`
	Correction     *string    `json:"correction,omitempty"`

	// OffsiteVenue names the place when a service isn't held at its parish's
	// usual address. Derived when serving; not stored in Firestore.
	OffsiteVenue string `json:"offsite_venue,omitempty"`

	// Hosted marks services of a parish without a building of its own. Every
	// one of them names its venue in OffsiteVenue, which is empty when the
	// source doesn't say where the service is held. Derived when serving.
	Hosted bool `json:"hosted,omitempty"`
}
