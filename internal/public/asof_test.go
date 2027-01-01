// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/site"
)

// A site is drawn as at a day somebody says, pages and lists alike, and others
// that read the same lists do so by the clock on the wall.
func TestASiteIsDrawnAsAtAnotherDay(t *testing.T) {
	st := boxSite(t, map[string]any{
		"offer": map[string]any{"title": "Offer", site.Expires: "2031-01-01"},
		"soon":  map[string]any{"title": "Soon", site.Starts: "2031-02-01"}})
	l := listing.Listing{Name: "next", Where: []listing.Condition{{Field: "date", Match: listing.Upcoming}}}
	theirs := &listing.Set{Listings: []listing.Listing{l}}
	st.Listings = &listing.Resolver{Set: theirs}
	for day, want := range map[string][2]bool{"2030-12-31": {true, false}, "2031-01-15": {false, false}, "2031-02-02": {false, true}} {
		at, err := time.Parse(time.DateOnly, day)
		if err != nil {
			t.Fatal(err)
		}
		st.AsOf(at)
		pages, _, err := st.pages()
		if got := [2]bool{pages["offer"] != nil, pages["soon"] != nil}; err != nil || got != want {
			t.Errorf("on %s: %v, %v", day, got, err)
		}
		if got := st.Listings.Set.Listings[0].Clock; got != day+"T00:00" {
			t.Errorf("on %s a list is read at %q", day, got)
		}
	}
	if theirs.Listings[0].Clock != "" {
		t.Error("everybody else reads the list on that day too")
	}
}

// Turns is the first moment at which something changes by itself.
func TestWhenPagesHaveToBeMadeAgain(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	turns := func(st *Site, now string) string {
		st.AsOf(at(now))
		next, err := st.Turns()
		if err != nil {
			t.Fatal(err)
		}
		if next.IsZero() {
			return ""
		}
		return next.UTC().Format(time.RFC3339)
	}
	st := boxSite(t, map[string]any{
		"offer": map[string]any{"title": "Offer", site.Expires: "2031-01-01T18:30:00Z"},
		"soon":  map[string]any{"title": "Soon", site.Starts: "2031-02-01"}})
	for now, want := range map[string]string{"2030-12-31T09:00:00Z": "2031-01-01T18:30:00Z", "2031-01-01T18:30:00Z": "2031-02-01T00:00:00Z", "2031-02-01T00:00:00Z": ""} {
		if got := turns(st, now); got != want {
			t.Errorf("made %s: %q", now, got)
		}
	}
	st.Security = &SecurityContact{}
	if got := turns(st, "2031-12-05T00:00:00Z"); got != "2032-01-01T00:00:00Z" {
		t.Errorf("security.txt ends a year after %q", got)
	}
	st.Security = nil
	st.Listings = &listing.Resolver{Set: &listing.Set{Listings: []listing.Listing{{Where: []listing.Condition{{Match: listing.Past}}}}}}
	t.Cleanup(func() { listing.SetZone(nil) })
	// The day is over where the shop is: in Nepal at a quarter past six in the
	// evening elsewhere, and in São Paulo an hour later on the night on which
	// its clocks went from midnight to one.
	for _, c := range [][3]string{{"Asia/Kathmandu", "2031-06-01T18:14:00Z", "2031-06-01T18:15:00Z"}, {"Asia/Kathmandu", "2031-06-01T18:15:00Z", "2031-06-02T18:15:00Z"},
		{"America/Sao_Paulo", "2018-11-04T01:30:00Z", "2018-11-04T03:00:00Z"}, {"America/Sao_Paulo", "2018-11-04T02:59:00Z", "2018-11-04T03:00:00Z"}} {
		zone, err := time.LoadLocation(c[0])
		if err != nil {
			t.Fatal(err)
		}
		listing.SetZone(func() *time.Location { return zone })
		if got := turns(st, c[1]); got != c[2] {
			t.Errorf("%s, made %s: %q and not %q", c[0], c[1], got, c[2])
		}
	}
}
