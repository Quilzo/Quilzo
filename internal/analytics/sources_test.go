// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func from(ip, path, referer string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "https://harts.example"+path, nil)
	r.RemoteAddr = ip + ":1234"
	r.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0) Firefox/140.0")
	if referer != "" {
		r.Header.Set("Referer", referer)
	}
	return r
}

func TestWhatKindOfPlaceItWas(t *testing.T) {
	for ref, want := range map[string]string{
		"https://www.google.com/": FromSearch, "https://www.google.co.uk/": FromSearch, "https://duckduckgo.com/": FromSearch, "https://uk.search.yahoo.com/": FromSearch,
		"https://maps.google.com/": FromMaps, "https://www.openstreetmap.org/": FromMaps, "https://gemini.google.com/": FromAssistants, "https://chatgpt.com/": FromAssistants,
		"https://www.perplexity.ai/": FromAssistants, "https://mail.google.com/": FromLetters, "https://l.facebook.com/": FromSocial, "https://t.co/": FromSocial,
		"android-app://com.google.android.gm/": FromSites, "android-app://com.google.android.googlequicksearchbox/": FromSearch, "https://news.example/": FromSites, "https://harts.example/about": "", "": "",
		"https://notgoogle.example/": FromSites, "https://googled.example/": FromSites, "https://netflix.com/": FromSites,
	} {
		if got := Source(from("203.0.113.1", "/", ref)); got != want {
			t.Errorf("%q is %q, not %q", ref, got, want)
		}
	}
	for utm, want := range map[string]string{"chatgpt.com": FromAssistants, "facebook": FromSocial, "newsletter": FromLetters, "gmb": FromMaps, "google": FromSearch, "leaflet": FromSites,
		"meta": FromSocial, "fb": FromSocial, "ig": FromSocial, "meta.ai": FromAssistants} {
		if got := Source(from("203.0.113.1", "/?utm_source="+utm, "")); got != want {
			t.Errorf("a campaign from %q is %q, not %q", utm, got, want)
		}
	}
}

func TestBuyersAreCountedForWhereTheyCameFrom(t *testing.T) {
	dir, now := t.TempDir(), time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	c, err := Open(dir, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	// Ann finds it on a search, looks round, and books on her third page.
	c.Visit(from("203.0.113.1", "/", "https://www.google.com/"), "/")
	c.Visit(from("203.0.113.1", "/prices", "https://harts.example/"), "/prices")
	c.Convert(from("203.0.113.1", "/book/cut", ""), "booking:cut")
	c.Convert(from("203.0.113.1", "/book/cut", ""), "booking:cut")
	// Ben types the address in the morning and scans the poster at noon.
	c.Visit(from("203.0.113.2", "/", ""), "/")
	c.Came(from("203.0.113.2", "/go/window", ""), "window")
	c.Came(from("203.0.113.2", "/go/window", ""), "window")
	c.Visit(from("203.0.113.2", "/book", ""), "/book")
	c.Convert(from("203.0.113.2", "/form/contact", ""), "form:contact")
	// She buys as well, four things of them: one person going to pay, and one
	// person who did something.
	for _, what := range []string{"mug", "jar", "tea", "pot"} {
		c.Convert(from("203.0.113.1", "/buy/"+what, ""), PayGoal+what)
	}
	// Dot does nothing until she has written, and searches in the evening:
	// what she did stays beside where she came from when she did it.
	c.Visit(from("203.0.113.5", "/", ""), "/")
	c.Convert(from("203.0.113.5", "/form/contact", ""), "form:contact")
	c.Visit(from("203.0.113.5", "/", "https://www.google.com/"), "/")
	// The first that says wins for the day.
	c.Visit(from("203.0.113.2", "/", "https://www.google.com/"), "/")
	// Cat says nothing and does nothing; a robot scans it too.
	c.Visit(from("203.0.113.3", "/", ""), "/")
	bot := from("203.0.113.4", "/go/window", "")
	bot.Header.Set("User-Agent", "somebot/1.0")
	c.Came(bot, "window")
	if got := c.From(from("203.0.113.2", "/", "")); got != "link:window" {
		t.Errorf("Ben came from %q", got)
	}
	if got := c.From(from("203.0.113.9", "/", "")); got != FromNowhere {
		t.Errorf("somebody not seen came from %q", got)
	}
	if err := c.Flush(); err != nil {
		t.Fatal(err)
	}

	days, err := Read(dir, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	rows := Sources(days)
	got := map[string]SourceRow{}
	seen := 0
	for _, r := range rows {
		got[r.Source] = r
		seen += r.Visitors
	}
	if r := got[FromSearch]; r.Visitors != 1 || r.Booked != 1 || r.Paying != 1 || r.Did != 1 {
		t.Errorf("search: %+v", r)
	}
	if r := got["link:window"]; r.Visitors != 1 || r.Wrote != 1 || r.Title != "window" {
		t.Errorf("the poster: %+v", r)
	}
	if r := got[FromNowhere]; r.Visitors != 2 || r.Did != 1 || r.Wrote != 1 {
		t.Errorf("nowhere: %+v", r)
	}
	if seen != 4 || days[len(days)-1].Links["window"] != 1 {
		t.Errorf("%d visitors, and the link %d times", seen, days[len(days)-1].Links["window"])
	}
	// What is kept is numbers: no mark, no address, nothing to join.
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, _ error) error {
		if b, err := os.ReadFile(path); err == nil && strings.Contains(string(b), "203.0") {
			t.Errorf("%s holds an address", path)
		}
		return nil
	})
	// And the next day nobody is known.
	now = now.Add(24 * time.Hour)
	if got := c.From(from("203.0.113.2", "/", "")); got != FromNowhere {
		t.Errorf("Ben is known the day after, as from %q", got)
	}
}

func TestOneSentenceAndOnlyWithEnough(t *testing.T) {
	row := func(source string, visitors, did int) SourceRow {
		return SourceRow{Source: source, Title: SourceTitle(source), Visitors: visitors, Did: did}
	}
	for name, c := range map[string]struct {
		rows []SourceRow
		want string
	}{
		"nine":           {[]SourceRow{row(FromMaps, 9, 9)}, ""},
		"nothing":        {nil, ""},
		"maps, by far":   {[]SourceRow{row(FromMaps, 30, 15), row(FromSearch, 400, 5)}, "Three in four who booked, wrote or went to pay came from maps. They do so at least twice as often as visitors do on average."},
		"most say not":   {[]SourceRow{row(FromNowhere, 50, 49), row(FromMaps, 3, 1)}, "Most who booked, wrote or went to pay came without saying from where. A link of its own on each poster, card and profile tells you."},
		"many say not":   {[]SourceRow{row(FromNowhere, 50, 8), row(FromMaps, 30, 7), row(FromSearch, 30, 3)}, "Of those who say where they came from, the most who booked, wrote or went to pay came from maps. A link of its own on each poster, card and profile tells you."},
		"spread":         {[]SourceRow{row(FromMaps, 90, 4), row(FromSearch, 90, 4), row(FromSocial, 90, 4), row(FromSites, 90, 4), row(FromAssistants, 90, 4), row(FromLetters, 90, 5)}, "The largest part who booked, wrote or went to pay came from your letters."},
		"two are not it": {[]SourceRow{row(FromMaps, 1, 4), row(FromSearch, 900, 3), row(FromSocial, 90, 3)}, "One in three who booked, wrote or went to pay came from maps."},
	} {
		if got := Says(c.rows); got != c.want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// Where the program is put away between visitors, somebody who comes back to
// a new one is still one visitor, from where they came; and the day after,
// and on a computer, nothing of it is on the disk.
func TestADaysMemoryOutlivesTheProgram(t *testing.T) {
	dir, now := t.TempDir(), time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	keep := filepath.Join(t.TempDir(), "tmp", "today.json")
	open := func() *Counter {
		t.Helper()
		c, err := OpenHeld(dir, keep, func() time.Time { return now })
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	flush := func(c *Counter) {
		t.Helper()
		if err := c.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	c := open()
	c.Came(from("203.0.113.2", "/go/window", ""), "window")
	c.Visit(from("203.0.113.2", "/book", ""), "/book")
	flush(c)
	for range 3 {
		now = now.Add(5 * time.Minute)
		c = open()
		c.Came(from("203.0.113.2", "/go/window", ""), "window")
		c.Visit(from("203.0.113.2", "/book", ""), "/book")
		c.Convert(from("203.0.113.2", "/book/cut", "https://harts.example/book"), "booking:cut")
		flush(c)
	}
	d := c.Today()
	if d.Visitors != 1 || d.Views != 4 || d.Pages["/book"].Visitors != 1 || d.Links["window"] != 1 || d.Goals["booking:cut"] != 1 || d.Acted[booked]["link:window"] != 1 || len(d.Sources) != 1 {
		t.Errorf("one person, four times: %+v", d)
	}
	b, err := os.ReadFile(keep)
	if err != nil || strings.Contains(string(b), "203.0") || strings.Contains(string(b), "Mozilla") {
		t.Errorf("kept: %v %s", err, b)
	}
	// The next day it is gone with the first who comes, and nobody is known.
	now = now.Add(24 * time.Hour)
	c = open()
	if _, err := os.Stat(keep); !os.IsNotExist(err) {
		t.Errorf("yesterday's is still there: %v", err)
	}
	if got := c.From(from("203.0.113.2", "/", "")); got != FromNowhere {
		t.Errorf("known the day after, from %q", got)
	}
	// One that runs over midnight takes it away as well.
	c.Visit(from("203.0.113.2", "/", ""), "/")
	flush(c)
	now = now.Add(24 * time.Hour)
	c.Today()
	if _, err := os.Stat(keep); !os.IsNotExist(err) {
		t.Errorf("it outlived the day: %v", err)
	}
	// Not whole, the day starts again rather than guess.
	if err := os.WriteFile(keep, []byte(`{"date":"2027-01-01","salt":"AAAA","who":[1],"seen":[7]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if c = open(); c.Today().Visitors != 0 {
		t.Error("a memory that is not whole was believed")
	}
	// A computer writes none.
	c, err = Open(dir, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(keep)
	c.Visit(from("203.0.113.2", "/", ""), "/")
	flush(c)
	if _, err := os.Stat(keep); !os.IsNotExist(err) {
		t.Error("written on a computer")
	}
}
