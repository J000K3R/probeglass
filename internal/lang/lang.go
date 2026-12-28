// Package lang holds the words ProbeGlass sends out: alerts, the test message and
// the weekly report. The dashboard has catalogues of its own, in its assets; these
// are the texts nobody is looking at a browser for.
//
// Every language the dashboard can be switched to has a catalogue here, and tests
// hold the two lists and the keys of every catalogue together.
package lang

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Default is the language used when nothing says otherwise.
const Default = "en"

// Codes lists the languages, the default first.
var Codes = []string{Default, "de"}

var catalogues = map[string]map[string]string{"en": en, "de": de}

// Known reports whether there is a catalogue for code.
func Known(code string) bool { return catalogues[code] != nil }

// T is the text for key, with args filled in the way fmt does.
func T(code, key string, args ...any) string {
	text, ok := catalogues[code][key]
	if !ok {
		text = en[key]
	}
	if len(args) == 0 {
		return text
	}
	return fmt.Sprintf(text, args...)
}

// Time writes a moment with its weekday, date, time and zone.
func Time(code string, t time.Time) string {
	if code == "de" {
		return deDays[t.Weekday()] + ", " + t.Format("02.01.2006, 15:04:05 MST")
	}
	return t.Format(time.RFC1123)
}

// Day writes a date with its weekday; the year is optional because the first day of
// a period does not need it.
func Day(code string, t time.Time, year bool) string {
	switch {
	case code == "de" && year:
		return deDays[t.Weekday()] + ", " + t.Format("2.1.2006")
	case code == "de":
		return deDays[t.Weekday()] + ", " + t.Format("2.1.")
	case year:
		return t.Format("Mon 2 Jan 2006")
	default:
		return t.Format("Mon 2 Jan")
	}
}

var deDays = [...]string{"So.", "Mo.", "Di.", "Mi.", "Do.", "Fr.", "Sa."}

// Percent writes a share from 0 to 100. Only a full hundred is written as one, so a
// single lost probe does not disappear in the rounding.
func Percent(code string, p float64) string {
	num, sign := "100", "%"
	if p < 99.995 {
		num = strconv.FormatFloat(p, 'f', 2, 64)
	}
	if code == "de" {
		num, sign = strings.Replace(num, ".", ",", 1), "\u00a0%"
	}
	return num + sign
}
