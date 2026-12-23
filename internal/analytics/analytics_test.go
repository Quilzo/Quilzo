// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const chrome = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0 Safari/537.36"

func visit(c *Counter, path, ip, ua string, headers map[string]string) {
	r := httptest.NewRequest("GET", "http://shop.example"+path, nil)
	r.RemoteAddr = ip + ":5555"
	r.Header.Set("User-Agent", ua)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	c.Visit(r, strings.SplitN(path, "?", 2)[0])
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func counter(t *testing.T) (*Counter, *clock, string) {
	dir := t.TempDir()
	cl := &clock{time.Date(2026, 9, 29, 10, 0, 0, 0, time.UTC)}
	c, err := Open(dir, cl.now)
	if err != nil {
		t.Fatal(err)
	}
	return c, cl, dir
}

func TestViewsAndVisitorsWithoutACookie(t *testing.T) {
	c, _, _ := counter(t)
	visit(c, "/", "203.0.113.1", chrome, nil)
	visit(c, "/", "203.0.113.1", chrome, nil)
	visit(c, "/returns", "203.0.113.1", chrome, nil)
	visit(c, "/", "203.0.113.2", chrome, nil)
	d := c.Today()
	if d.Views != 4 || d.Visitors != 2 {
		t.Fatalf("views %d visitors %d", d.Views, d.Visitors)
	}
	if d.Pages["/"].Views != 3 || d.Pages["/"].Visitors != 2 || d.Pages["/returns"].Visitors != 1 {
		t.Fatalf("%+v", d.Pages)
	}
}

func TestCrawlersAndPrefetchesAreNotViews(t *testing.T) {
	c, _, _ := counter(t)
	for _, ua := range []string{"", "Googlebot/2.1", "curl/8.5", "python-requests/2.31",
		"Mozilla/5.0 (compatible; Bingbot/2.0)", "UptimeRobot/2.0"} {
		visit(c, "/", "198.51.100.1", ua, nil)
	}
	visit(c, "/returns", "198.51.100.2", chrome, map[string]string{"Sec-Purpose": "prefetch"})
	d := c.Today()
	if d.Views != 0 || d.Visitors != 0 {
		t.Fatalf("crawlers or prefetches counted as views: %+v", d)
	}
	if d.Prefetch != 1 {
		t.Fatalf("the prefetch was not counted separately: %d", d.Prefetch)
	}
}

func TestReferrersAreOtherSitesAndCampaigns(t *testing.T) {
	c, _, _ := counter(t)
	visit(c, "/", "203.0.113.1", chrome, map[string]string{"Referer": "https://news.example/story"})
	visit(c, "/returns", "203.0.113.1", chrome, map[string]string{"Referer": "https://shop.example/"})
	visit(c, "/?utm_source=newsletter", "203.0.113.3", chrome, nil)
	d := c.Today()
	if d.Referrers["news.example"] != 1 || d.Referrers["newsletter"] != 1 || len(d.Referrers) != 2 {
		t.Fatalf("%+v", d.Referrers)
	}
}

// TestNothingIdentifyingIsWritten.
func TestNothingIdentifyingIsWritten(t *testing.T) {
	c, _, dir := counter(t)
	visit(c, "/", "203.0.113.77", chrome, nil)
	if err := c.Flush(); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, f := range files {
		b, _ := os.ReadFile(f)
		for _, bad := range []string{"203.0.113.77", "Chrome/149", string(c.salt)} {
			if strings.Contains(string(b), bad) {
				t.Errorf("%s holds %q", f, bad)
			}
		}
		if fi, _ := os.Stat(f); runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s is readable by others", f)
		}
	}
}

func TestADayRollsOverWithANewSalt(t *testing.T) {
	c, cl, dir := counter(t)
	visit(c, "/", "203.0.113.1", chrome, nil)
	firstSalt := string(c.salt)
	cl.t = cl.t.Add(24 * time.Hour)
	visit(c, "/", "203.0.113.1", chrome, nil)
	if string(c.salt) == firstSalt {
		t.Fatal("the salt survived midnight, so visitors can be joined across days")
	}
	if err := c.Flush(); err != nil {
		t.Fatal(err)
	}
	days, err := Read(dir, 3, cl.t)
	if err != nil {
		t.Fatal(err)
	}
	if len(days) != 3 || days[0].Views != 0 || days[1].Views != 1 || days[2].Views != 1 {
		t.Fatalf("%+v", days)
	}
	if s := Summarise(days); s.Views != 2 || s.Visitors != 2 {
		t.Fatalf("%+v", s)
	}
}

func TestARestartCarriesOnTheDay(t *testing.T) {
	c, cl, dir := counter(t)
	visit(c, "/", "203.0.113.1", chrome, nil)
	c.Flush()
	c2, err := Open(dir, cl.now)
	if err != nil {
		t.Fatal(err)
	}
	visit(c2, "/", "203.0.113.9", chrome, nil)
	if d := c2.Today(); d.Views != 2 {
		t.Fatalf("a restart lost the day: %+v", d)
	}
}

func TestAFloodCannotGrowTheDayWithoutLimit(t *testing.T) {
	c, _, _ := counter(t)
	for i := 0; i < MaxPaths+50; i++ {
		visit(c, fmt.Sprintf("/p%d", i), "203.0.113.1", chrome,
			map[string]string{"Referer": fmt.Sprintf("https://r%d.example/", i)})
	}
	d := c.Today()
	if len(d.Pages) > MaxPaths+1 || len(d.Referrers) > MaxReferrers+1 || d.Pages[Other].Views != 50 {
		t.Fatalf("pages %d referrers %d other %d", len(d.Pages), len(d.Referrers), d.Pages[Other].Views)
	}
}

func TestAConversionIsCountedOncePerVisitor(t *testing.T) {
	c, _, _ := counter(t)
	r := httptest.NewRequest("POST", "http://shop.example/form/contact", nil)
	r.RemoteAddr = "203.0.113.1:1"
	r.Header.Set("User-Agent", chrome)
	c.Convert(r, "form:contact")
	c.Convert(r, "form:contact")
	if d := c.Today(); d.Goals["form:contact"] != 1 {
		t.Fatalf("%+v", d.Goals)
	}
}

func TestBucketsAreStableWeightedAndCrawlersSeeTheControl(t *testing.T) {
	c, _, _ := counter(t)
	req := func(ip, ua string) *http.Request {
		r := httptest.NewRequest("GET", "http://shop.example/pricing", nil)
		r.RemoteAddr = ip + ":1"
		r.Header.Set("User-Agent", ua)
		return r
	}
	counts := make([]int, 2)
	for i := 0; i < 4000; i++ {
		ip := fmt.Sprintf("10.%d.%d.%d", i/65536, (i/256)%256, i%256)
		b := c.Bucket(req(ip, chrome), "exp", []int{75, 25})
		if again := c.Bucket(req(ip, chrome), "exp", []int{75, 25}); again != b {
			t.Fatal("the same visitor moved between arms")
		}
		counts[b]++
	}
	if share := float64(counts[1]) / 4000; share < 0.22 || share > 0.28 {
		t.Fatalf("a 25%% arm got %.3f", share)
	}
	if c.Bucket(req("10.0.0.1", "Googlebot/2.1"), "exp", []int{1, 1}) != 0 {
		t.Fatal("a crawler was put in a variant")
	}
}

// Addresses that were not there and searches that found nothing are counted
// for people, bounded, and added up across days.
func TestMissingAddressesAndEmptySearchesAreCounted(t *testing.T) {
	c, _, _ := counter(t)
	req := func(ua string) *http.Request {
		r := httptest.NewRequest("GET", "http://shop.example/x", nil)
		r.RemoteAddr = "203.0.113.4:5555"
		r.Header.Set("User-Agent", ua)
		return r
	}
	c.NotFound(req(chrome), "/old-prices")
	c.NotFound(req(chrome), "/old-prices")
	c.NotFound(req("Googlebot/2.1"), "/old-prices")
	c.NoResult(req(chrome), "  Gift   VOUCHERS ")
	c.NoResult(req(chrome), "")
	d := c.Today()
	if d.Missing["/old-prices"] != 2 || d.NoResults["gift vouchers"] != 1 || len(d.NoResults) != 1 {
		t.Fatalf("%+v %+v", d.Missing, d.NoResults)
	}
	for i := 0; i < MaxMissing+20; i++ {
		c.NotFound(req(chrome), fmt.Sprintf("/p%d", i))
	}
	if d := c.Today(); len(d.Missing) > MaxMissing+1 || d.Missing[Other] == 0 {
		t.Fatalf("%d addresses, other %d", len(d.Missing), d.Missing[Other])
	}
	s := Summarise([]Day{{Missing: map[string]int{"/a": 2}}, {Missing: map[string]int{"/a": 3, "/b": 9}}})
	if len(s.Missing) != 2 || s.Missing[0].Name != "/b" || s.Missing[1].Count != 5 {
		t.Fatalf("%+v", s.Missing)
	}
}

// Days kept before a page was counted under another name are counted again
// under it.
//
// The site came to count addresses that are somebody's key (a chatbot
// conversation's, a shared draft's) under their prefix, but the days it had
// already written kept each one in clear, for as long as the files are
// kept, where anybody who may read the totals lists them. Refolding them is
// what takes them out; what they add up to is unchanged.
func TestKeptDaysAreCountedAgainUnderTheirNewNames(t *testing.T) {
	dir := t.TempDir()
	const secret = "s3cretS3cretS3cretS3cretS3cret00"
	old := Day{Date: "2026-11-10", Views: 4, Visitors: 3,
		Pages: map[string]Page{"/": {Views: 1, Visitors: 1},
			"/ask/help/c/" + secret: {Views: 2, Visitors: 1}, "/ask/help/c/other": {Views: 1, Visitors: 1}},
		Referrers: map[string]int{}, Goals: map[string]int{},
		Missing: map[string]int{"/ask/help/c/" + secret + "x": 2, "/nope": 1}}
	b, _ := json.Marshal(old)
	if err := os.WriteFile(filepath.Join(dir, "2026-11-10.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	clean, _ := json.Marshal(Day{Date: "2026-11-11", Views: 1, Visitors: 1,
		Pages: map[string]Page{"/": {Views: 1, Visitors: 1}}})
	if err := os.WriteFile(filepath.Join(dir, "2026-11-11.json"), clean, 0o600); err != nil {
		t.Fatal(err)
	}
	fold := func(p string) string {
		if strings.HasPrefix(p, "/ask/help/c/") {
			return "/ask/help/c/"
		}
		return p
	}
	if err := Refold(dir, fold); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(filepath.Join(dir, "2026-11-10.json"))
	if strings.Contains(string(b), secret) {
		t.Fatal("a kept day still holds the address")
	}
	days, err := Read(dir, 2, time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	d := days[0]
	if d.Views != 4 || d.Visitors != 3 || d.Pages["/ask/help/c/"] != (Page{Views: 3, Visitors: 2}) ||
		d.Pages["/"] != (Page{Views: 1, Visitors: 1}) || d.Missing["/ask/help/c/"] != 2 || d.Missing["/nope"] != 1 {
		t.Fatalf("refolded into %+v", d)
	}
	// A day nothing changes in is left as it was written.
	if got, _ := os.ReadFile(filepath.Join(dir, "2026-11-11.json")); string(got) != string(clean) {
		t.Fatalf("an unchanged day was rewritten: %s", got)
	}
	// And a directory that is not there yet is nothing to do.
	if err := Refold(filepath.Join(dir, "none"), fold); err != nil {
		t.Fatal(err)
	}
}

// A label from a request is cut where a character starts. A campaign or a
// referrer's name in Japanese is as ordinary as one in English, and half a
// character is shown as U+FFFD on every report that lists it.
func TestALongLabelIsCutBetweenCharacters(t *testing.T) {
	kept := strings.Repeat("a", 79)
	if got := clean(kept + "中文"); got != kept {
		t.Fatalf("ends %q", got[len(got)-3:])
	}
}
