package database

import (
	"regexp"
	"time"
)

// PostgreSQL stores microseconds. Check the original digits before time.Parse
// can truncate them; only trailing zeros are harmless beyond six places.
var postgresInstant = regexp.MustCompile(`T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,6}0*)?(Z|[+-](0[0-9]|1[0-5]):[0-5][0-9])$`)

func parsePostgresInstant(value string) (time.Time, bool) {
	if !postgresInstant.MatchString(value) {
		return time.Time{}, false
	}
	instant, err := time.Parse(time.RFC3339, value)
	return instant, err == nil && instant.Year() != 0
}

func parsePostgresDate(value string) (time.Time, bool) {
	date, err := time.Parse(time.DateOnly, value)
	return date, err == nil && date.Year() != 0
}
