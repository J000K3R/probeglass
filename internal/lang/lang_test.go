package lang

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// A text missing from one catalogue would show up as an English line in the middle
// of a German mail, and a placeholder missing from one as "%!d(string=…)".
func TestCataloguesMatch(t *testing.T) {
	holes := regexp.MustCompile(`%[A-Z_]+%|%[sd]`)
	if len(catalogues) != len(Codes) {
		t.Errorf("%d catalogues, %d codes", len(catalogues), len(Codes))
	}
	for _, code := range Codes {
		if !Known(code) {
			t.Fatalf("no catalogue for %q", code)
		}
		for key, text := range en {
			other, ok := catalogues[code][key]
			if !ok || other == "" {
				t.Errorf("%s: %q is missing", code, key)
				continue
			}
			want, got := holes.FindAllString(text, -1), holes.FindAllString(other, -1)
			if strings.HasPrefix(key, "msg.") || strings.HasPrefix(key, "sample.") { // these may name them in any order
				slices.Sort(want)
				slices.Sort(got)
			}
			if !slices.Equal(want, got) {
				t.Errorf("%s: %q has %v, English has %v", code, key, got, want)
			}
		}
		for key := range catalogues[code] {
			if _, ok := en[key]; !ok {
				t.Errorf("%s: %q does not exist in English", code, key)
			}
		}
	}
}

func TestFormats(t *testing.T) {
	at := time.Date(2026, 12, 28, 21, 5, 7, 0, time.UTC)
	for _, tc := range [][2]string{
		{Time("en", at), "Mon, 28 Dec 2026 21:05:07 UTC"},
		{Time("de", at), "Mo., 28.12.2026, 21:05:07 UTC"},
		{Day("en", at, false), "Mon 28 Dec"},
		{Day("de", at, true), "Mo., 28.12.2026"},
		{Percent("en", 99.714), "99.71%"},
		{Percent("de", 99.714), "99,71\u00a0%"},
		{Percent("de", 100), "100\u00a0%"},
		{T("de", "report.down.for", "2h 5m"), "seit 2h 5m"},
		{T("xx", "report.down"), "Down right now"},
	} {
		if tc[0] != tc[1] {
			t.Errorf("got %q, want %q", tc[0], tc[1])
		}
	}
}
