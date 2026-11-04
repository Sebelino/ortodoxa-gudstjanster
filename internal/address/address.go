// Package address normalizes the location strings scrapers produce.
package address

import (
	"regexp"
	"strings"
)

// StreetRe matches a lowercased address segment that starts with a street and
// number, e.g. "birger jarlsgatan 92" or "nynäsvägen 3c". It deliberately can't
// match postal segments ("605 97 norrköping") or bare venue names ("trollhättan").
var StreetRe = regexp.MustCompile(`^\p{L}[\p{L}. -]*\s\d+\p{L}?`)

// canonical maps a street to its full address, for streets that sources spell
// in several ways.
var canonical = map[string]string{
	"bägerstavägen 68": "Bägerstavägen 68, 120 47 Enskede Gård",
}

// Normalize tidies a location into "Street, PostalCode City": it trims
// whitespace, drops the country, and keeps only the first street when a
// source lists several. A venue name in front of the street is kept, since the
// web UI uses it to label off-site services.
func Normalize(location string) string {
	var kept []string
	hasStreet := false
	for _, segment := range strings.Split(location, ",") {
		segment = strings.Join(strings.Fields(segment), " ")
		lower := strings.ToLower(segment)
		if segment == "" || lower == "sweden" || lower == "sverige" {
			continue
		}
		if street := StreetRe.FindString(lower); street != "" {
			if hasStreet {
				continue
			}
			hasStreet = true
			if full, ok := canonical[street]; ok {
				return strings.Join(append(kept, full), ", ")
			}
		}
		kept = append(kept, segment)
	}
	return strings.Join(kept, ", ")
}
