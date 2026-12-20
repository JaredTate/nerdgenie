package memory

import (
	"testing"
	"time"
)

func FuzzParseWhenWindow(f *testing.F) {
	f.Add("today")
	f.Add("yesterday")
	f.Add("last week")
	f.Add("last month")
	f.Add("7d")
	f.Add("30 days")
	f.Add("2026-12-19")
	f.Add("2026-12")
	f.Add("all")
	f.Add("")
	f.Add("999999999999d")

	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, when string) {
		since, until, ok := parseWhenWindow(when, now)
		if !ok {
			return
		}
		if since.After(until) {
			t.Fatalf("parseWhenWindow(%q) returned inverted span [%s, %s]", when, since, until)
		}
	})
}
