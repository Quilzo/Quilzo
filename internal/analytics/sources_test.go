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
		"android-app://com.google.android.gm/": FromSites, "https://news.example/": FromSites, "https://harts.example/about": "", "": "",
		"https://notgoogle.example/": FromSites, "https://googled.example/": FromSites, "https://netflix.com/": FromSites,
	} {
		if got := Source(from("203.0.113.1", "/", ref)); got != want {
			t.Errorf("%q is %q, not %q", ref, got, want)
		}
	}
	for utm, want := range map[string]string{"chatgpt.com": FromAssistants, "facebook": FromSocial, "newsletter": FromLetters, "gmb": FromMaps, "google": FromSearch, "leaflet": FromSites} {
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
	if r := got[FromSearch]; r.Visitors != 1 || r.Booked != 1 {
		t.Errorf("search: %+v", r)
	}
	if r := got["link:window"]; r.Visitors != 1 || r.Wrote != 1 || r.Title != "window" {
		t.Errorf("the poster: %+v", r)
	}
	if r := got[FromNowhere]; r.Visitors != 1 || r.Did() != 0 {
		t.Errorf("nowhere: %+v", r)
	}
	if seen != 3 || days[len(days)-1].Links["window"] != 1 {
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
	if got := Says([]SourceRow{{Source: FromMaps, Title: "maps", Visitors: 9, Booked: 9}}); got != "" {
		t.Errorf("nine is enough to say %q", got)
	}
	got := Says([]SourceRow{{Source: FromMaps, Title: "maps", Visitors: 30, Booked: 12, Wrote: 3}, {Source: FromSearch, Title: "search engines", Visitors: 400, Booked: 5}})
	if got != "Three in four who booked, wrote or went to pay came from maps. They do so at least twice as often as visitors do on average." {
		t.Errorf("said %q", got)
	}
	if got := Says([]SourceRow{{Source: FromNowhere, Visitors: 50, Booked: 20}, {Source: FromSearch, Visitors: 3}}); !strings.Contains(got, "without saying from where") {
		t.Errorf("said %q", got)
	}
	if got := Says(nil); got != "" {
		t.Errorf("said %q of nothing", got)
	}
}
