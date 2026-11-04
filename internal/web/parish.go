package web

import (
	"fmt"
	"strings"

	"ortodoxa-gudstjanster/internal/umap"
)

// ParishInfo holds information about an Orthodox parish.
type ParishInfo struct {
	Slug               string
	Name               string
	ShortName          string
	Address            string
	City               string
	County             string // short county name used in filter params, e.g. "Stockholm"
	Websites           []string
	PrimaryLanguage    string   // main liturgical language; used for language filtering of unlabelled events
	SecondaryLanguages []string // additional languages used at this parish
	Tradition          string
	Patriarchate       string
	Description        string
	MapQuery           string
	Lat                float64
	Lng                float64

	street string // normalized street and number, see streetKey
}

// SiteKey identifies the building a parish worships in: its street address and
// town. Parishes sharing a building get the same key even if their uMap
// markers sit a little apart. Returns "" for addresses without a street.
func (p ParishInfo) SiteKey() string {
	if p.street == "" {
		return ""
	}
	return p.street + ", " + strings.ToLower(p.City)
}

var parishes []ParishInfo
var parishBySlug map[string]ParishInfo
var parishByName map[string]ParishInfo
var parishesWithCalendar map[string]bool

// SetParishesWithCalendar records which parishes have services in Firestore.
func SetParishesWithCalendar(set map[string]bool) {
	parishesWithCalendar = set
}

// SetParishes replaces the in-memory parish list. Must be called before serving requests.
func SetParishes(umapParishes []umap.Parish) {
	parishes = make([]ParishInfo, len(umapParishes))
	for i, p := range umapParishes {
		parishes[i] = ParishInfo{
			Slug:               p.Slug,
			Name:               p.Name,
			ShortName:          p.ShortName,
			Address:            p.Address,
			City:               p.City,
			County:             shortCounty(p.County),
			Websites:           p.Websites,
			PrimaryLanguage:    p.PrimaryLanguage,
			SecondaryLanguages: p.SecondaryLanguages,
			Tradition:          p.Tradition,
			Patriarchate:       p.Patriarchate,
			Description:        p.Description,
			MapQuery:           mapQuery(p),
			Lat:                p.Lat,
			Lng:                p.Lng,
			street:             streetKey(p.Address),
		}
	}

	parishBySlug = make(map[string]ParishInfo, len(parishes))
	parishByName = make(map[string]ParishInfo, len(parishes))
	for _, p := range parishes {
		parishBySlug[p.Slug] = p
		parishByName[p.Name] = p
	}
}

// shortCounty converts "Stockholms län" → "Stockholm", "Västra Götalands län" → "Västra Götaland".
func shortCounty(county string) string {
	county = strings.TrimSuffix(county, "s län")
	county = strings.TrimSuffix(county, " län")
	return county
}

func mapQuery(p umap.Parish) string {
	if p.MapQuery != "" {
		return p.MapQuery
	}
	return fmt.Sprintf("%f,%f", p.Lat, p.Lng)
}

var countyNames = map[string]string{
	"Stockholm":       "Stockholms län",
	"Västra Götaland": "Västra Götalands län",
}

func countyDisplayName(county string) string {
	if name, ok := countyNames[county]; ok {
		return name
	}
	return county
}
