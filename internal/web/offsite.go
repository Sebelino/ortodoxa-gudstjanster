package web

import (
	"strings"
	"unicode"

	"ortodoxa-gudstjanster/internal/address"
	"ortodoxa-gudstjanster/internal/model"
)

// streetKey returns the lowercased street and number from an address, or "" if
// it has none. Parish addresses may lead with a venue name ("Matteus Kapelle,
// Sannaplan 3, Göteborg"), so every comma-separated segment is considered.
func streetKey(addr string) string {
	for _, segment := range strings.Split(addr, ",") {
		if street := address.StreetRe.FindString(normalizeAddress(segment)); street != "" {
			return street
		}
	}
	return ""
}

// icsLocation drops any venue name in front of the street address, since
// Google Calendar resolves a leading name to the wrong map location, and adds
// the country so map apps don't look for the address abroad. Locations without
// a recognizable street keep their name.
func icsLocation(location string) string {
	segments := strings.Split(location, ",")
	for i, segment := range segments {
		if address.StreetRe.MatchString(normalizeAddress(segment)) {
			segments = segments[i:]
			break
		}
	}
	location = strings.TrimSpace(strings.Join(segments, ","))
	if location == "" || strings.HasSuffix(location, ", Sweden") {
		return location
	}
	return location + ", Sweden"
}

func normalizeAddress(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// hasStreet reports whether location mentions the street key as whole words, so
// that "birger jarlsgatan 9" doesn't match "Birger Jarlsgatan 92". Scrapers
// format the same address in many ways, which rules out comparing them whole.
func hasStreet(location, key string) bool {
	location = normalizeAddress(location)
	for offset := 0; ; {
		i := strings.Index(location[offset:], key)
		if i < 0 {
			return false
		}
		start, end := offset+i, offset+i+len(key)
		before := []rune(location[:start])
		after := []rune(location[end:])
		if (len(before) == 0 || !isWordRune(before[len(before)-1])) &&
			(len(after) == 0 || !isWordRune(after[0])) {
			return true
		}
		offset = end
	}
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// lookupParish finds the parish a service belongs to.
func lookupParish(s model.ChurchService) (ParishInfo, bool) {
	if parish, ok := parishBySlug[s.ParishSlug]; ok {
		return parish, true
	}
	parish, ok := parishByName[s.Parish]
	return parish, ok
}

// offsiteVenue returns a short name for where a service is held if that differs
// from the parish's own address, and "" otherwise. Services with no location,
// and parishes without a comparable address, are never treated as off-site.
// A parish without a building of its own has every located service named.
func offsiteVenue(s model.ChurchService) string {
	if s.Location == nil || strings.TrimSpace(*s.Location) == "" {
		return ""
	}
	parish, ok := lookupParish(s)
	if !ok {
		return ""
	}
	hosts := parish.Hosts()
	if len(hosts) == 0 && (parish.street == "" || hasStreet(*s.Location, parish.street)) {
		return ""
	}
	for _, host := range hosts {
		if host.street != "" && hasStreet(*s.Location, host.street) {
			return host.VenueName()
		}
	}

	// Prefer the name of a known parish at that address. An address shared by
	// several parishes can't be attributed to one of them, and a parish without
	// a building of its own doesn't name one.
	var owners []ParishInfo
	for _, p := range parishes {
		if len(p.Venues) == 0 && p.street != "" && hasStreet(*s.Location, p.street) {
			owners = append(owners, p)
		}
	}
	if len(owners) == 1 {
		return owners[0].VenueName()
	}
	venue, _, _ := strings.Cut(*s.Location, ",")
	return strings.TrimSpace(venue)
}
