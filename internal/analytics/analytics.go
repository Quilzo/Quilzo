// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package analytics counts what visitors do on the published site, without a
// script, a cookie or a stored address.
//
// # How, and what it costs
//
// Every analytics product asks the page to run a script that reports home.
// That is a script from somewhere else running on every page, a cookie
// banner, and a dataset of people. This counts at the server instead, from
// the requests the site was already answering.
//
// A visitor is a hash of a daily random salt, the address and the browser's
// user agent — the approach Plausible documented. The salt is generated in
// memory, never written down, and replaced at midnight, so the hash cannot be
// reversed, cannot be joined across days, and is gone when the process stops.
// What is written to disk is totals: views and visitors per page per day,
// referring sites, and conversions. Nothing that identifies anybody.
//
// Where the platform puts the program away between visitors, a day's memory
// would be a minute's. There, and nowhere else, the salt and the hashes are
// kept in one file for the rest of the day, in no backup, and taken away with
// it (held.go).
//
// The honest limits, said on the screen too:
//
//   - A visitor who changes network or browser in a day counts twice; two
//     people behind one address with the same browser count once.
//   - This site prefetches the page a reader is about to open (see
//     speculation.go). A prefetched page is shown without a second request,
//     so the server never learns it was viewed. Prefetches are counted
//     separately rather than guessed into views.
//   - After a restart the day's visitor set starts empty, so a visitor who
//     returns later that day is counted again, and where they came from is
//     forgotten.
//
// Crawlers are not visitors: a user agent that says it is a bot, a library
// or a monitor is not counted, and neither is one that sends none.
package analytics

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"github.com/quilzo/quilzo/internal/clientip"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Bounds on what one day holds in memory and on disk. A site with more
// distinct pages than this in a day records the rest as "(other)", and a
// flood of fabricated referrers cannot grow the file past its cap.
const (
	MaxPaths     = 2000
	MaxReferrers = 500
	MaxVisitors  = 200_000
	MaxGoals     = 200
	// MaxMissing and MaxNoResults bound the addresses that were not found
	// and the searches that found nothing, kept a day.
	MaxMissing   = 500
	MaxNoResults = 500
	// MaxLinks bounds the owner's own links counted a day.
	MaxLinks = 500
	Other    = "(other)"
)

// Page is one path's day.
type Page struct {
	Views    int `json:"views"`
	Visitors int `json:"visitors"`
}

// Day is one day's totals, as written to disk.
type Day struct {
	Date      string          `json:"date"`
	Views     int             `json:"views"`
	Visitors  int             `json:"visitors"`
	Prefetch  int             `json:"prefetched"`
	Pages     map[string]Page `json:"pages"`
	Referrers map[string]int  `json:"referrers"`
	// Goals are conversions: how many distinct visitors reached each.
	Goals map[string]int `json:"goals"`
	// Missing are addresses people asked for that are not there, and how
	// often: a link somebody else has wrong, or a page that moved.
	Missing map[string]int `json:"missing,omitempty"`
	// NoResults are searches that found nothing, and how often: what the
	// site does not say, in its readers' words. Masked as unanswered
	// questions are (gaps.Clean) before they are counted.
	NoResults map[string]int `json:"no_results,omitempty"`
	// Sources are the day's visitors by the kind of place they came from,
	// Links by the owner's own link, and Acted those who did each kind of
	// thing, by where they came from (sources.go).
	Sources map[string]int            `json:"sources,omitempty"`
	Links   map[string]int            `json:"links,omitempty"`
	Acted   map[string]map[string]int `json:"acted,omitempty"`
}

func newDay(date string) Day {
	return Day{Date: date, Pages: map[string]Page{}, Referrers: map[string]int{},
		Goals: map[string]int{}}
}

// Counter records a day and writes it out.
type Counter struct {
	dir string
	now func() time.Time

	mu    sync.Mutex
	day   Day
	salt  []byte
	seen  map[uint64]bool            // visitors today
	pages map[string]map[uint64]bool // visitors per page today
	goals map[string]map[uint64]bool // visitors per goal today
	from  map[uint64]string          // where each came from today
	did   map[string]map[uint64]bool // visitors per kind of thing done today
	keep  string                     // where a day's memory is kept, if it is
	came  map[string]map[uint64]bool // visitors per link of the owner's today
	dirty bool
}

// Open starts counting into dir, carrying on from today's file if there is
// one.
func Open(dir string, now func() time.Time) (*Counter, error) {
	if now == nil {
		now = time.Now
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	c := &Counter{dir: dir, now: now}
	c.reset(now().UTC().Format("2006-01-02"))
	if b, err := atomicfile.Read(c.path(c.day.Date)); err == nil {
		var d Day
		if json.Unmarshal(b, &d) == nil && d.Date == c.day.Date {
			fill(&d)
			c.day = d
		}
	}
	return c, nil
}

func fill(d *Day) {
	if d.Pages == nil {
		d.Pages = map[string]Page{}
	}
	if d.Referrers == nil {
		d.Referrers = map[string]int{}
	}
	if d.Goals == nil {
		d.Goals = map[string]int{}
	}
	if d.Missing == nil {
		d.Missing = map[string]int{}
	}
	if d.NoResults == nil {
		d.NoResults = map[string]int{}
	}
	if d.Sources == nil {
		d.Sources = map[string]int{}
	}
	if d.Links == nil {
		d.Links = map[string]int{}
	}
	if d.Acted == nil {
		d.Acted = map[string]map[string]int{}
	}
}

func (c *Counter) reset(date string) {
	c.day = newDay(date)
	c.salt = make([]byte, 32)
	if _, err := rand.Read(c.salt); err != nil {
		panic("analytics: no randomness for the daily salt")
	}
	c.seen = map[uint64]bool{}
	c.pages = map[string]map[uint64]bool{}
	c.goals = map[string]map[uint64]bool{}
	c.from = map[uint64]string{}
	c.came = map[string]map[uint64]bool{}
	c.did = map[string]map[uint64]bool{}
}

func (c *Counter) path(date string) string { return filepath.Join(c.dir, date+".json") }

// roll moves to a new day, writing the old one first. Called with the lock.
func (c *Counter) roll() {
	date := c.now().UTC().Format("2006-01-02")
	if date == c.day.Date {
		return
	}
	if c.dirty {
		_ = c.write()
	}
	c.reset(date)
	_ = c.letGo()
}

// visitor is the day's hash for a request.
func (c *Counter) visitor(r *http.Request) uint64 {
	host := clientip.AddrFrom(r)
	h := sha256.New()
	h.Write(c.salt)
	h.Write([]byte(host))
	h.Write([]byte{0})
	h.Write([]byte(r.UserAgent()))
	return binary.BigEndian.Uint64(h.Sum(nil)[:8])
}

var reBot = lazyre.New(`(?i)bot|crawl|spider|slurp|scrape|fetch|preview|monitor|` +
	`uptime|headless|curl|wget|python|go-http|java/|okhttp|axios|node-fetch|^node$|undici|libwww|httpclient`)

// Human reports whether a request looks like a person's browser.
func Human(r *http.Request) bool {
	ua := r.UserAgent()
	return ua != "" && !reBot.MatchString(ua)
}

// Prefetch reports whether the browser is fetching ahead rather than showing.
func Prefetch(r *http.Request) bool {
	p := strings.ToLower(r.Header.Get("Sec-Purpose") + " " + r.Header.Get("Purpose"))
	return strings.Contains(p, "prefetch") || strings.Contains(p, "prerender")
}

// Visit counts one page view.
func (c *Counter) Visit(r *http.Request, path string) {
	if r.Method != http.MethodGet || !Human(r) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.roll()
	c.dirty = true
	if Prefetch(r) {
		c.day.Prefetch++
		return
	}
	v := c.visitor(r)
	fill(&c.day)
	c.place(v, Source(r))
	c.day.Views++
	if !c.seen[v] && len(c.seen) < MaxVisitors {
		c.seen[v] = true
		c.day.Visitors++
	}
	if _, known := c.day.Pages[path]; !known && len(c.day.Pages) >= MaxPaths {
		path = Other
	}
	pg := c.day.Pages[path]
	pg.Views++
	set := c.pages[path]
	if set == nil {
		set = map[uint64]bool{}
		c.pages[path] = set
	}
	if !set[v] && len(set) < MaxVisitors {
		set[v] = true
		pg.Visitors++
	}
	c.day.Pages[path] = pg
	if ref := referrer(r); ref != "" {
		if _, known := c.day.Referrers[ref]; !known && len(c.day.Referrers) >= MaxReferrers {
			ref = Other
		}
		c.day.Referrers[ref]++
	}
}

// referrer is where a visitor came from: a campaign's utm_source when the
// link carried one, otherwise the referring host when it is another site.
func referrer(r *http.Request) string {
	if src := strings.TrimSpace(r.URL.Query().Get("utm_source")); src != "" {
		return clean(src)
	}
	ref := r.Referer()
	if ref == "" {
		return ""
	}
	u, err := url.Parse(ref)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if own, _, err := net.SplitHostPort(r.Host); (err == nil && strings.EqualFold(own, host)) ||
		strings.EqualFold(r.Host, host) {
		return ""
	}
	return clean(host)
}

// clean bounds a label that came from a request.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	return plaintext.Clip(s, 80, "")
}

// Convert records that a visitor reached a goal: sent a form, asked a
// chatbot, opened a page an owner marked. Counted once per visitor per day.
func (c *Counter) Convert(r *http.Request, goal string) {
	if !Human(r) || Prefetch(r) {
		return
	}
	goal = clean(goal)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.roll()
	c.dirty = true
	if _, known := c.day.Goals[goal]; !known && len(c.day.Goals) >= MaxGoals {
		goal = Other
	}
	v := c.visitor(r)
	set := c.goals[goal]
	if set == nil {
		set = map[uint64]bool{}
		c.goals[goal] = set
	}
	if set[v] {
		return
	}
	set[v] = true
	c.day.Goals[goal]++
	fill(&c.day)
	c.acted(v, goal)
}

// NotFound counts a person asking for an address that is not there.
func (c *Counter) NotFound(r *http.Request, path string) {
	if r.Method != http.MethodGet || !Human(r) || Prefetch(r) {
		return
	}
	c.count(func(d *Day) map[string]int { return d.Missing }, clean(path), MaxMissing)
}

// NoResult counts a search that found nothing. query is already masked.
func (c *Counter) NoResult(r *http.Request, query string) {
	if !Human(r) || Prefetch(r) {
		return
	}
	query = strings.ToLower(strings.Join(strings.Fields(query), " "))
	if query == "" {
		return
	}
	c.count(func(d *Day) map[string]int { return d.NoResults }, clean(query), MaxNoResults)
}

func (c *Counter) count(of func(*Day) map[string]int, key string, most int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.roll()
	fill(&c.day)
	m := of(&c.day)
	if _, known := m[key]; !known && len(m) >= most {
		key = Other
	}
	m[key]++
	c.dirty = true
}

// Today is a copy of the day so far.
func (c *Counter) Today() Day {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.roll()
	b, _ := json.Marshal(c.day)
	var d Day
	_ = json.Unmarshal(b, &d)
	fill(&d)
	return d
}

// Flush writes today's totals.
func (c *Counter) Flush() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.roll()
	if !c.dirty {
		return nil
	}
	return c.write()
}

func (c *Counter) write() error {
	b, err := json.Marshal(c.day)
	if err != nil {
		return err
	}
	if err := atomicfile.Write(c.path(c.day.Date), b, 0o600); err != nil {
		return err
	}
	c.dirty = false
	return c.hold()
}

// Read returns up to days of totals ending today, oldest first, with a zero
// day for any day nothing was recorded.
func Read(dir string, days int, now time.Time) ([]Day, error) {
	if days <= 0 || days > 400 {
		return nil, fmt.Errorf("between 1 and 400 days")
	}
	var out []Day
	for i := days - 1; i >= 0; i-- {
		date := now.UTC().AddDate(0, 0, -i).Format("2006-01-02")
		d := newDay(date)
		b, err := atomicfile.Read(filepath.Join(dir, date+".json"))
		if err == nil {
			var got Day
			if json.Unmarshal(b, &got) == nil && got.Date == date {
				fill(&got)
				d = got
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

var reDayFile = lazyre.New(`^\d{4}-\d{2}-\d{2}\.json$`)

// Refold counts every day kept in dir again, each page and each address not
// found under the name fold gives it, adding together what it makes one.
//
// For pages the site came to count under another name: an address that is
// somebody's key, a chatbot conversation's or a shared draft's, which the
// site now counts under its prefix. The days written before it did kept
// each one in clear, for as long as the files are kept, where anybody who
// may read the totals lists them; counting only today's under the prefix
// left every earlier day's where it was. A day's views and visitors are
// unchanged. A page's visitors, added together, are at most the sum of its
// parts and never more than the day's, because the sets they were counted
// from are never kept. A day nothing changes in is not written again.
func Refold(dir string, fold func(string) string) error {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() || !reDayFile.MatchString(e.Name()) {
			continue
		}
		path := filepath.Join(dir, e.Name())
		b, err := atomicfile.Read(path)
		if err != nil {
			return err
		}
		var d Day
		if json.Unmarshal(b, &d) != nil {
			continue
		}
		changed := false
		pages := make(map[string]Page, len(d.Pages))
		for p, v := range d.Pages {
			to := fold(p)
			changed = changed || to != p
			got := pages[to]
			got.Views += v.Views
			got.Visitors = min(got.Visitors+v.Visitors, max(d.Visitors, v.Visitors))
			pages[to] = got
		}
		missing := make(map[string]int, len(d.Missing))
		for p, n := range d.Missing {
			to := fold(p)
			changed = changed || to != p
			missing[to] += n
		}
		if !changed {
			continue
		}
		d.Pages = pages
		if d.Missing != nil {
			d.Missing = missing
		}
		out, err := json.Marshal(d)
		if err != nil {
			return err
		}
		if err := atomicfile.Write(path, out, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// Ranked is a name and a count, for a table.
type Ranked struct {
	Name  string
	Count int
	Extra int
}

// Summary is several days added up for a screen.
type Summary struct {
	Days      []Day
	Views     int
	Visitors  int
	Prefetch  int
	// Did is the visitors who booked, wrote or went to pay, each once a day
	// however much they did. Goals cannot be added up to it: one visitor who
	// booked and wrote is in two of them.
	Did       int
	Pages     []Ranked
	Referrers []Ranked
	Goals     []Ranked
	Missing   []Ranked
	NoResults []Ranked
}

// Summarise adds days up. Visitors across days are a sum of daily visitors,
// because the daily salt makes them impossible to join — which is the point.
func Summarise(days []Day) Summary {
	s := Summary{Days: days}
	pages, refs, goals := map[string]*Ranked{}, map[string]int{}, map[string]int{}
	missing, empty := map[string]int{}, map[string]int{}
	for _, d := range days {
		s.Views += d.Views
		s.Visitors += d.Visitors
		s.Prefetch += d.Prefetch
		for _, n := range d.Acted[did] {
			s.Did += n
		}
		for p, v := range d.Pages {
			r := pages[p]
			if r == nil {
				r = &Ranked{Name: p}
				pages[p] = r
			}
			r.Count += v.Views
			r.Extra += v.Visitors
		}
		for k, v := range d.Referrers {
			refs[k] += v
		}
		for k, v := range d.Goals {
			goals[k] += v
		}
		for k, v := range d.Missing {
			missing[k] += v
		}
		for k, v := range d.NoResults {
			empty[k] += v
		}
	}
	for _, r := range pages {
		s.Pages = append(s.Pages, *r)
	}
	for k, v := range refs {
		s.Referrers = append(s.Referrers, Ranked{Name: k, Count: v})
	}
	for k, v := range goals {
		s.Goals = append(s.Goals, Ranked{Name: k, Count: v})
	}
	for k, v := range missing {
		s.Missing = append(s.Missing, Ranked{Name: k, Count: v})
	}
	for k, v := range empty {
		s.NoResults = append(s.NoResults, Ranked{Name: k, Count: v})
	}
	for _, l := range [][]Ranked{s.Pages, s.Referrers, s.Goals, s.Missing, s.NoResults} {
		sort.Slice(l, func(i, j int) bool {
			if l[i].Count != l[j].Count {
				return l[i].Count > l[j].Count
			}
			return l[i].Name < l[j].Name
		})
	}
	return s
}

// Bucket assigns a request to one of several weighted arms, stably for the
// day and with nothing stored: the daily visitor hash, keyed by the
// experiment so that two experiments do not split the same visitors the same
// way. Returns 0 — the first arm — for anything that is not a person, so a
// crawler always sees the control.
func (c *Counter) Bucket(r *http.Request, key string, weights []int) int {
	total := 0
	for _, w := range weights {
		if w > 0 {
			total += w
		}
	}
	if total == 0 || !Human(r) {
		return 0
	}
	c.mu.Lock()
	c.roll()
	salt := c.salt
	c.mu.Unlock()
	host := clientip.AddrFrom(r)
	h := sha256.New()
	h.Write(salt)
	h.Write([]byte(host))
	h.Write([]byte{0})
	h.Write([]byte(r.UserAgent()))
	h.Write([]byte{0})
	h.Write([]byte(key))
	n := int(binary.BigEndian.Uint64(h.Sum(nil)[:8]) % uint64(total))
	for i, w := range weights {
		if w <= 0 {
			continue
		}
		if n < w {
			return i
		}
		n -= w
	}
	return 0
}

// Reached reports whether this request's visitor has already reached a goal
// today. An experiment attributes a conversion only to a visitor it showed a
// variant to; one who converts without ever seeing the page would otherwise
// count as a win for whichever arm the hash names. After a restart the day's
// sets are empty, so a conversion is missed rather than invented.
func (c *Counter) Reached(r *http.Request, goal string) bool {
	if !Human(r) {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.roll()
	set := c.goals[clean(goal)]
	return set != nil && set[c.visitor(r)]
}
