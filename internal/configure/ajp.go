package configure

import (
	"os"
	"strings"
)

// defaultAJPCountries is what AJPCountries returns when AJP_COUNTRIES isn't
// set at all — explicitly setting it to an empty string is a different,
// deliberate choice ("report only, import nothing") and doesn't fall back
// to this.
var defaultAJPCountries = []string{"RU", "BY", "AZ", "AM", "KZ", "TR:Istanbul", "AE:Dubai", "AE:Abu Dhabi"}

// AJPCountries reads which competitions the AJP import takes: whole
// countries ("RU") or single cities of one ("AE:Dubai", spelled as AJP does) —
// shared by the bot (a page uploaded by the admin) and by
// cmd/cron/competition_import/ajp, so both filter the same way.
func AJPCountries() []string {
	raw, ok := os.LookupEnv("AJP_COUNTRIES")
	if !ok {
		return defaultAJPCountries
	}

	countries := []string{}

	for _, c := range strings.Split(raw, ",") {
		if c = strings.TrimSpace(c); c != "" {
			countries = append(countries, c)
		}
	}

	return countries
}
