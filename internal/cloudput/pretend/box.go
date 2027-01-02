// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pretend

import (
	"bytes"
	"cmp"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/letterbox"
	"github.com/quilzo/quilzo/internal/letterbox/js"
)

// What the letterbox takes (the plan for both ends).
const (
	mostLine      = 2048    // of a page's question, in front of the letter
	mostAsked     = 600_000 // of this computer's
	mostSent      = 256 << 10
	mostRows      = 250 // of one answer to this computer
	mostCounts    = 5000
	bookingMost   = 8<<10 + letterbox.Over
	hourMS        = 60 * 60 * 1000
	dayMS         = 24 * hourMS
	keptFetched   = 14 * dayMS
	keptUnfetched = 180 * dayMS
	closedAfter   = 60 // days
	wide          = 3  // times as much from a network as from one house
	// feedBack is how long the calendar on a telephone looks back, in seconds.
	feedBack = 7 * 24 * 60 * 60
)

// limits are how much one place may send in a day: loose while fewer than first
// were sent by all, then each, and one from many on. No more than all go in the
// end. What is no form of the web app's own is counted apart, and so are the
// letters that this computer tries it with.
var limits = map[string]struct{ first, loose, each, many, all int }{
	"form": {200, 100, 10, 700, 1000}, "letter": {200, 100, 10, 700, 1000}, "book": {50, 10, 3, 150, 300}, "test": {0, 0, 50, 100, 200}}

func potOf(name string) string {
	switch {
	case letterbox.IsTestForm(name):
		return "test"
	case strings.HasPrefix(name, "-"):
		return "letter"
	}
	return "form"
}

// names is how many different ones are counted in a day, and what the others
// are counted as.
var names = map[string]struct {
	most  int
	other string
}{"page": {300, "(other)"}, "from": {100, "other"}, "code": {300, "(other)"}}

// Box is a letterbox as it runs at Cloudflare (internal/letterbox/js/box.js):
// what a page may ask, what this computer asks, and what it forgets by itself.
//
// What it keeps can be looked at, and changed to what a test needs, while
// nothing is asked of it.
type Box struct {
	sky *Cloudflare
	// App, Place and PC are what it was told when it was put there.
	App, Place string
	PC         []byte
	// modern is that it can check both signatures of this computer. Without
	// that it takes nobody for it.
	modern bool

	// Self is its own mark, and Born when it was made.
	Self string
	Born int64
	own  []byte // what it signs the stamps with

	Offer *letterbox.Offer
	Hours *Hours
	Shut  bool
	// Last is the time of the newest question that changed something, Heard
	// when this computer last asked, and Safe up to where all is on its disk.
	Last, Heard, Safe int64
	// fetched is when it said so, and up to where.
	fetched [][2]int64
	// Swept is up to where fetched letters are gone, and Late how many went
	// that nobody fetched.
	Swept int64
	Late  int

	Letters []letterbox.Letter // by N
	Books   map[string]*letterbox.Booked
	Erased  []Erased
	Seen    map[letterbox.Seen]int // without its C
	// Things are what the parts keep, by N. What a part does with an order a
	// test says itself (Order, which gives the number for what it changed from
	// Next), and so what it answers a page (Asks, by address) and which bytes it
	// has for a piece of a file (Piece). Without them it is a letterbox with no
	// part switched on.
	Things  []letterbox.Thing
	Order   func(d letterbox.Do) letterbox.Did
	Asks    map[string]func(line json.RawMessage, sealed []byte) (status int, answer any)
	Piece   func(p letterbox.Piece) []byte
	sources map[source]int
	n       int64
}

// Erased is something this computer had taken away.
type Erased struct {
	N  int64
	ID string
}

type source struct{ day, who, kind string }

func newBox(s *Cloudflare) *Box {
	own := make([]byte, 32)
	_, _ = rand.Read(own)
	return &Box{sky: s, Self: hexOf(16), own: own, Born: s.now().UnixMilli(), Heard: s.now().UnixMilli(),
		Books: map[string]*letterbox.Booked{}, Seen: map[letterbox.Seen]int{}, sources: map[source]int{}}
}

func hexOf(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Next is a number for something new or changed, for what a test has a part do.
func (b *Box) Next() int64 { return b.next() }

func (b *Box) next() int64 {
	b.n = max(b.sky.now().UnixMilli(), b.n+1)
	return b.n
}

// said is an answer: what it says, or no.
type said struct {
	status int
	what   any
}

func no(status int, word string) said { return said{status, map[string]any{"no": word}} }
func yes(what any) said               { return said{200, what} }

func (b *Box) answer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	b.sweepDue()
	if r.Method == http.MethodPost && r.URL.Path == "/pc" {
		b.pc(w, r)
		return
	}
	if secret, ok := strings.CutPrefix(r.URL.Path, "/1/calendar/"); ok && r.Method == http.MethodGet {
		b.calendar(w, strings.TrimSuffix(secret, ".ics"))
		return
	}
	s, allowed := b.page(r)
	if allowed {
		w.Header().Set("Access-Control-Allow-Origin", r.Header.Get("Origin"))
		w.Header().Set("Vary", "Origin")
	}
	tell(w, s)
}

func tell(w http.ResponseWriter, s said) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(s.status)
	_ = json.NewEncoder(w).Encode(s.what)
}

// page answers a page in a browser, and says whether its address is one that
// may ask at all.
func (b *Box) page(r *http.Request) (s said, allowed bool) {
	if b.Offer == nil {
		return no(503, "closed"), r.Header.Get("Origin") != ""
	}
	if !b.isOurs(r.Header.Get("Origin"), "https://"+cmp.Or(r.Host, r.URL.Host)) {
		return no(403, "origin"), false
	}
	if r.Method == http.MethodGet && r.URL.Path == "/1/free" {
		return b.free(r.URL.Query().Get("s"), r.URL.Query().Get("from")), true
	}
	body, err := io.ReadAll(r.Body)
	if err != nil || r.Method != http.MethodPost {
		return no(404, "gone"), true
	}
	line, sealed, ok := bytes.Cut(body, []byte("\n"))
	var in asked
	if !ok || len(line) > mostLine || json.Unmarshal(line, &in) != nil {
		return no(400, "words"), true
	}
	if part := b.Asks[r.URL.Path]; part != nil {
		status, answer := part(line, sealed)
		return said{status, answer}, true
	}
	do := map[string]func(asked, []byte) said{"/1/hello": b.hello, "/1/put": b.put, "/1/book": b.book, "/1/mine": b.mine, "/1/cancel": b.cancel}[r.URL.Path]
	if do == nil {
		return no(404, "gone"), true
	}
	in.who = b.who(r)
	return do(in, sealed), true
}

// isOurs is whether a page of an address may ask at the address it asked at.
func (b *Box) isOurs(origin, here string) bool {
	return slices.Contains(b.Offer.Origins, origin) && (len(b.Offer.Home) == 0 || slices.Contains(b.Offer.Home, letterbox.Home{Page: origin, Box: here}))
}

// asked is what a page sends, in any of its questions.
type asked struct {
	Page, From, Code, Name, Ver, ID, Stamp, Service, Number string
	First, Count                                            bool
	// Key is whatever a stranger wrote there.
	Key   json.RawMessage
	Start int64

	who place
}

func (a asked) key() (uint32, bool) {
	n, err := strconv.ParseUint(string(a.Key), 10, 32)
	return uint32(n), err == nil
}

// place is where a question comes from: an address, or the first half of a long
// one, which is one house, and then the network that house is in.
type place struct{ one, wide string }

func (b *Box) who(r *http.Request) place {
	a, err := netip.ParseAddr(r.Header.Get("CF-Connecting-IP"))
	if err != nil {
		return place{one: "-"}
	}
	if a = a.Unmap(); a.Is4() {
		return place{one: a.String()}
	}
	house, _ := a.Prefix(64)
	network, _ := a.Prefix(48)
	return place{house.String(), network.String()}
}

// today is the shop's own day, and the day in Greenwich while it has sent
// none.
func (b *Box) today() string {
	now := b.sky.now()
	if b.Hours != nil {
		if i := b.Hours.dayOf(now.Unix()); i >= 0 {
			return b.Hours.Days[i].Date
		}
	}
	return now.UTC().Format(time.DateOnly)
}

// over says whether one more is too much: from one place, or of all. What the
// free plan has for a day is for all web apps of the account together.
func (b *Box) over(who place, kind string) (s said, is bool) {
	sent := func(who string) int { return b.sources[source{b.today(), who, kind}] }
	l, all := limits[kind], sent("*")*max(1, b.Offer.Share)
	each := l.each
	if all < l.first {
		each = l.loose
	} else if all >= l.many {
		each = 1
	}
	switch {
	case sent(who.one) >= each, who.wide != "" && sent(who.wide) >= wide*each:
		return no(429, "many"), true
	case all >= l.all:
		return no(503, "full"), true
	}
	return said{}, false
}

// away is how many whole days this computer did not ask, and shut whether
// nothing new is taken: it is closed, or nobody would read it.
func (b *Box) away() int64 { return max(0, (b.sky.now().UnixMilli()-b.Heard)/dayMS) }
func (b *Box) shut() bool  { return b.Shut || b.away() >= closedAfter }

func (b *Box) count(who place, kind string) {
	for _, w := range []string{"*", who.one, who.wide} {
		if w != "" {
			b.sources[source{b.today(), w, kind}]++
		}
	}
}

func (b *Box) stamp(unix int64) string {
	at := strconv.FormatInt(unix, 10)
	m := hmac.New(sha256.New, b.own)
	m.Write([]byte("quilzo form stamp\x00" + at))
	return at + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:16])
}

// stale says what is wrong with a page's stamp.
func (b *Box) stale(stamp string) string {
	at, _, _ := strings.Cut(stamp, ".")
	unix, err := strconv.ParseInt(at, 10, 64)
	if err != nil || !hmac.Equal([]byte(b.stamp(unix)), []byte(stamp)) {
		return "stamp"
	}
	switch age := time.Duration(b.sky.now().Unix()-unix) * time.Second; {
	case age < b.sky.Soon:
		return "soon"
	case age > 24*time.Hour:
		return "old"
	}
	return ""
}

func (b *Box) hello(a asked, _ []byte) said {
	if a.Count {
		b.seen(a)
	}
	if b.shut() {
		return no(503, "closed")
	}
	closed, paused := []string{}, false
	if b.Hours != nil {
		closed, paused = append(closed, b.Hours.Closed...), b.Hours.Paused
	}
	return yes(map[string]any{"stamp": b.stamp(b.sky.now().Unix()), "closed": closed, "paused": paused, "away": b.away(), "heard": b.Heard / 1000})
}

// seen counts one visit.
func (b *Box) seen(a asked) {
	today, views := b.today(), 0
	for s, n := range b.Seen {
		if s.Day == today && s.What == "page" {
			views += n
		}
	}
	if views >= b.Offer.Views {
		return
	}
	one := func(what, name string) {
		have := 0
		for s := range b.Seen {
			if s.Day == today && s.What == what {
				have++
			}
		}
		s := letterbox.Seen{Day: today, What: what, Name: name}
		if b.Seen[s] == 0 && have >= names[what].most {
			s.Name = names[what].other
		}
		b.Seen[s]++
	}
	if slices.Contains(b.Offer.Pages, a.Page) {
		one("page", a.Page)
	} else {
		one("page", names["page"].other)
	}
	if slices.Contains(b.Offer.Codes, a.Code) {
		one("code", a.Code)
	}
	if a.First {
		one("from", hostOnly(a.From))
	}
}

func (b *Box) free(service, from string) said {
	sv, ok := b.Offer.Services[service]
	switch {
	case !ok || b.Hours == nil:
		return no(404, "gone")
	case b.shut():
		return no(503, "closed")
	case b.Hours.Paused:
		return no(409, "paused")
	}
	days, next := b.Hours.Free(sv, b.busy(), b.sky.now().Unix(), from, 7)
	if len(days) == 0 && from != "" { // past the last, so from the first again
		days, next = b.Hours.Free(sv, b.busy(), b.sky.now().Unix(), "", 7)
	}
	return yes(map[string]any{"zone": b.Hours.Zone, "ahead": b.Hours.Ahead, "days": days, "next": next})
}

func isHex(s string, n int) bool {
	return len(s) == n && strings.Trim(s, "0123456789abcdef") == ""
}

// isSealed says whether that many bytes can be a letter of at most so many.
func isSealed(n, most int) bool {
	for full := 1 << 10; full <= 64<<10; full *= 2 {
		if n == full+letterbox.Over {
			return n <= most
		}
	}
	return false
}

func (b *Box) letter(id string) *letterbox.Letter {
	i := slices.IndexFunc(b.Letters, func(l letterbox.Letter) bool { return l.ID == id })
	if i < 0 {
		return nil
	}
	return &b.Letters[i]
}

func (b *Box) put(a asked, sealed []byte) said {
	key, isKey := a.key()
	if !isHex(a.ID, 32) || !isKey || !isSealed(len(sealed), 64<<10+letterbox.Over) {
		return no(413, "size")
	}
	if b.letter(a.ID) != nil {
		return yes(map[string]any{"ok": true, "again": true})
	}
	if bad := b.stale(a.Stamp); bad != "" {
		return no(400, bad)
	}
	f, ok := b.Offer.Forms[a.Name]
	switch {
	case !ok || !slices.Contains(f.Ver, a.Ver) || key < b.Offer.Key:
		return no(404, "gone")
	case b.shut() || b.Hours != nil && slices.Contains(b.Hours.Closed, a.Name):
		return no(503, "closed")
	case len(sealed) > f.Max+letterbox.Over:
		return no(413, "size")
	}
	kind := potOf(a.Name)
	if s, is := b.over(a.who, kind); is {
		return s
	}
	b.Letters = append(b.Letters, letterbox.Letter{N: b.next(), ID: a.ID, Kind: letterbox.KindForm, Name: a.Name, Ver: a.Ver, Key: key,
		At: b.sky.now().UnixMilli(), Len: len(sealed), Sealed: bytes.Clone(sealed)})
	b.count(a.who, kind)
	return yes(map[string]any{"ok": true})
}

func (b *Box) busy() []Busy {
	var out []Busy
	for _, x := range b.Books {
		if x.Gone == 0 {
			out = append(out, Busy{x.Start, x.Until, x.Blocked == 1})
		}
	}
	return out
}

func (b *Box) book(a asked, sealed []byte) said {
	key, isKey := a.key()
	if !isHex(a.ID, 32) || !isHex(a.Code, 64) || !isKey || !isSealed(len(sealed), bookingMost) {
		return no(413, "size")
	}
	if was := b.letter(a.ID); was != nil {
		if x := b.Books[was.Number]; x != nil && x.Code == a.Code {
			return b.told(x)
		}
		return no(413, "size")
	}
	if bad := b.stale(a.Stamp); bad != "" {
		return no(400, bad)
	}
	now := b.sky.now()
	sv, ok := b.Offer.Services[a.Service]
	switch {
	case !ok || b.Hours == nil || key < b.Offer.Key:
		return no(404, "gone")
	case b.shut():
		return no(503, "closed")
	case b.Hours.Paused:
		return no(409, "paused")
	case !b.Hours.Offered(sv, b.busy(), now.Unix(), a.Start):
		return no(409, "taken")
	}
	if s, is := b.over(a.who, "book"); is {
		return s
	}
	x := &letterbox.Booked{Number: time.Unix(a.Start, 0).UTC().Format("20060102") + "-" + hexOf(6), ID: a.ID, N: b.next(), Service: a.Service,
		Start: a.Start, Minutes: sv.Minutes, Until: a.Start + int64(sv.Minutes+sv.Buffer)*60, Code: a.Code}
	b.Books[x.Number] = x
	b.Letters = append(b.Letters, letterbox.Letter{N: x.N, ID: a.ID, Kind: letterbox.KindBook, Name: a.Service, Key: key, Start: a.Start,
		Code: a.Code, Number: x.Number, At: now.UnixMilli(), Len: len(sealed), Sealed: bytes.Clone(sealed)})
	b.count(a.who, "book")
	return b.told(x)
}

// told is a booking as whoever made it may see it, in the words of the shop's
// own clock.
func (b *Box) told(x *letterbox.Booked) said {
	out := map[string]any{"ok": true, "number": x.Number, "service": x.Service, "start": x.Start, "minutes": x.Minutes, "state": "booked",
		"title": cmp.Or(b.Offer.Services[x.Service].Title, x.Service), "when": "", "zone": ""}
	if x.Gone != 0 {
		out["state"] = "cancelled"
	} else if x.Start <= b.sky.now().Unix() {
		out["state"] = "past"
	}
	if b.Hours != nil {
		out["zone"] = b.Hours.Zone
		if i := b.Hours.dayOf(x.Start); i >= 0 {
			wall, _, _ := b.Hours.Days[i].toWall(x.Start)
			out["when"] = b.Hours.Days[i].Words + " at " + label(wall)
		}
	}
	return yes(out)
}

func (b *Box) theirs(a asked) *letterbox.Booked {
	x := b.Books[a.Number]
	if x == nil || x.Own == 1 || x.Code != letterbox.CodeHash(a.Code) {
		return nil
	}
	return x
}

func (b *Box) mine(a asked, _ []byte) said {
	if x := b.theirs(a); x != nil {
		return b.told(x)
	}
	return no(404, "booking")
}

func (b *Box) cancel(a asked, _ []byte) said {
	x := b.theirs(a)
	switch {
	case x == nil:
		return no(404, "booking")
	case x.Gone != 0:
		return b.told(x)
	case b.Shut:
		return no(503, "closed")
	case x.Start <= b.sky.now().Unix():
		return no(409, "past")
	}
	x.Gone, x.By, x.N = b.sky.now().UnixMilli(), "visitor", b.next()
	return b.told(x)
}

func (b *Box) calendar(w http.ResponseWriter, secret string) {
	if b.Hours == nil || b.Hours.Feed == "" || booking.FeedHash(secret) != b.Hours.Feed {
		w.WriteHeader(404)
		return
	}
	now := b.sky.now()
	var events []booking.Event
	for _, number := range slices.Sorted(maps.Keys(b.Books)) {
		x := b.Books[number]
		if x.Gone != 0 || x.Until <= now.Unix()-feedBack || len(events) == 1000 {
			continue
		}
		title := "Not free"
		if x.Blocked == 0 {
			title = x.Service
			if b.Offer != nil {
				title = cmp.Or(b.Offer.Services[x.Service].Title, title)
			}
		}
		at := time.Unix(x.Start, 0)
		events = append(events, booking.Event{UID: x.Number + "@quilzo", Start: at, End: at.Add(time.Duration(x.Minutes) * time.Minute), Summary: title})
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	_, _ = w.Write(booking.ICS("Bookings", events, now))
}

// question is what this computer asks.
type question struct {
	Offer      *letterbox.Offer
	Hours      *Hours
	Own        []letterbox.Own
	Erase      []string
	Shut       *bool
	Do         []letterbox.Do
	Want       []json.RawMessage
	Since      int64
	Max        int
	SeenFrom   string
	SeenBefore string
}

func (b *Box) pc(w http.ResponseWriter, r *http.Request) {
	now := b.sky.now().UnixMilli()
	refuse := func(word string) { tell(w, said{401, map[string]any{"no": word, "now": now}}) }
	body, err := io.ReadAll(r.Body)
	if err != nil {
		tell(w, no(503, "later"))
		return
	}
	if len(body) > mostAsked {
		tell(w, no(413, "size"))
		return
	}
	at, _ := strconv.ParseInt(r.Header.Get("X-Quilzo-Time"), 10, 64)
	if !b.modern || !letterbox.IsQuestion(b.PC, b.App, r.Header.Get("X-Quilzo-Time"), body, r.Header.Get("X-Quilzo-Sign")) {
		refuse("sign")
		return
	}
	if max(at-now, now-at) > 60_000 || at <= b.Last {
		refuse("time")
		return
	}
	line, sealed, ok := bytes.Cut(body, []byte("\n"))
	var q question
	err = json.Unmarshal(line, &q)
	long := 0
	for _, o := range q.Own {
		long += o.Len
		// Its number begins with its day, by which it is found again.
		ok = ok && booking.ValidID(o.Number) && strings.HasPrefix(o.Number, time.Unix(o.Start, 0).UTC().Format("20060102")) && isHex(o.ID, 32) && o.Until > o.Start
	}
	for _, d := range q.Do {
		long += d.Len
		ok = ok && isHex(d.Q, 16) && d.Len >= 0
	}
	if err != nil || !ok || len(q.Own) > 200 || len(q.Erase) > 500 || len(q.Do) > letterbox.MostDo || long != len(sealed) {
		b.sky.T.Errorf("the letterbox was asked what it does not understand: %v, %d own with %d bytes of %d, %d to erase",
			err, len(q.Own), long, len(sealed), len(q.Erase))
		tell(w, no(400, "words"))
		return
	}
	old, did := b.take(q, sealed)
	if q.Since > max(b.n, now) {
		q.Since = 0 // that is no number of this one
	}
	if q.Since > b.Safe {
		b.Safe, b.fetched = q.Since, append(b.fetched, [2]int64{now, q.Since})
	}
	if q.Offer != nil || q.Hours != nil || q.Own != nil || q.Erase != nil || q.Shut != nil || q.Do != nil {
		b.Last = at
	}
	// Written down at most once an hour: a page says when the shop last looked.
	if now-b.Heard >= hourMS || b.Heard > now {
		b.Heard = now
	}
	b.reply(w, q, old, did, now)
}

// take does what was asked, in the order of the plan.
func (b *Box) take(q question, sealed []byte) (old []string, did []letterbox.Did) {
	old = []string{}
	if q.Offer != nil {
		if b.Offer != nil && q.Offer.Rev < b.Offer.Rev {
			old = append(old, "offer")
		} else {
			b.Offer = q.Offer
		}
	}
	if q.Hours != nil {
		if b.Hours != nil && q.Hours.Rev < b.Hours.Rev {
			old = append(old, "hours")
		} else {
			b.Hours = q.Hours
		}
	}
	now := b.sky.now().UnixMilli()
	for _, o := range q.Own {
		letter := sealed[:o.Len]
		sealed = sealed[o.Len:]
		x := b.Books[o.Number]
		if x == nil {
			x = &letterbox.Booked{Number: o.Number, ID: o.ID, N: b.next(), Service: o.Service, Start: o.Start, Minutes: o.Minutes, Until: o.Until, Own: 1}
			if o.Blocked {
				x.Blocked = 1
			}
			b.Books[o.Number] = x
			if o.Len > 0 && b.letter(o.ID) == nil {
				b.Letters = append(b.Letters, letterbox.Letter{N: x.N, ID: o.ID, Kind: letterbox.KindOwn, Name: o.Service, Key: o.Key, Start: o.Start,
					Number: o.Number, At: now, Len: o.Len, Sealed: bytes.Clone(letter)})
			}
		}
		if o.Gone && x.Gone == 0 {
			x.Gone, x.By, x.N = now, "site", b.next()
		}
	}
	for _, id := range q.Erase {
		if x := b.Books[id]; x != nil {
			id = x.ID
		}
		b.Letters = slices.DeleteFunc(b.Letters, func(l letterbox.Letter) bool { return l.ID == id })
		b.Erased = append(b.Erased, Erased{b.next(), id})
	}
	if q.Shut != nil {
		b.Shut = *q.Shut
	}
	if q.SeenBefore != "" {
		maps.DeleteFunc(b.Seen, func(s letterbox.Seen, _ int) bool { return s.Day < q.SeenBefore })
	}
	for _, d := range q.Do {
		d.Sealed, sealed = bytes.Clone(sealed[:d.Len]), sealed[d.Len:]
		what := letterbox.Did{No: "gone"}
		if b.Order != nil {
			what = b.Order(d)
		}
		what.Q = d.Q
		did = append(did, what)
	}
	return old, did
}

// wants has what was asked for by name, and the pieces of files.
func (q question) wants() (names []string, pieces []letterbox.Piece) {
	for _, w := range q.Want {
		var (
			name, what string
			p          letterbox.Piece
		)
		if json.Unmarshal(w, &name) == nil {
			names = append(names, name)
		} else if list := []any{&what, &p.ID, &p.F, &p.I}; json.Unmarshal(w, &list) == nil && what == "piece" {
			pieces = append(pieces, p)
		}
	}
	return names, pieces
}

// reply sends what came after q.Since in the order it came, as much as goes at
// once.
func (b *Box) reply(w http.ResponseWriter, q question, old []string, did []letterbox.Did, now int64) {
	most := mostSent
	if q.Max > 0 {
		most = min(q.Max, mostSent)
	}
	// A letter and its booking have the same number.
	type row struct {
		n      int64
		letter *letterbox.Letter
		book   *letterbox.Booked
		thing  *letterbox.Thing
		gone   string
	}
	var all []row
	for i := range b.Letters {
		all = append(all, row{n: b.Letters[i].N, letter: &b.Letters[i]})
	}
	for _, x := range b.Books {
		all = append(all, row{n: x.N, book: x})
	}
	for _, e := range b.Erased {
		all = append(all, row{n: e.N, gone: e.ID})
	}
	for i := range b.Things {
		all = append(all, row{n: b.Things[i].N, thing: &b.Things[i]})
	}
	all = slices.DeleteFunc(all, func(r row) bool { return r.n <= q.Since })
	slices.SortStableFunc(all, func(x, y row) int { return cmp.Compare(x.n, y.n) })
	var (
		letters []*letterbox.Letter
		books   []*letterbox.Booked
		things  []any
		erased  = []string{}
		last    = max(b.n, q.Since)
		more    bool
		size    int
	)
	bring := func(x *letterbox.Booked) {
		if x != nil && !slices.Contains(books, x) {
			books = append(books, x)
		}
	}
	// What was counted takes its rows from the same allowance.
	seen := b.counts(q.SeenFrom)
	counted := min(len(seen), mostRows-50)
	for i, r := range all {
		weight := 0
		if r.letter != nil {
			weight = r.letter.Len
		} else if r.thing != nil {
			weight = len(r.thing.V)
		}
		if i > 0 && r.n != all[i-1].n && (counted+i >= mostRows || weight > 0 && size > 0 && size+weight > most) {
			more, last = true, all[i-1].n
			break
		}
		size += weight
		switch {
		case r.letter != nil:
			letters = append(letters, r.letter)
			bring(b.Books[r.letter.Number])
		case r.book != nil:
			bring(r.book)
		case r.thing != nil:
			held, x := 0, r.thing
			if x.Held {
				held = 1
			}
			things = append(things, map[string]any{"n": x.N, "id": x.ID, "kind": x.Kind, "shelf": orNull(x.Shelf), "who": orNull(x.Who), "at": x.At, "held": held, "v": x.V})
		default:
			erased = append(erased, r.gone)
		}
	}
	rows, sealed := []any{}, []byte{}
	for _, l := range letters {
		code := any(l.Code)
		if l.Kind == letterbox.KindForm {
			code = nil
		}
		rows = append(rows, map[string]any{"n": l.N, "id": l.ID, "kind": l.Kind, "name": l.Name, "ver": l.Ver, "key": l.Key, "at": l.At, "len": l.Len,
			"start": orNull(l.Start), "code": code, "number": orNull(l.Number)})
		sealed = append(sealed, l.Sealed...)
	}
	lines := []any{}
	for _, x := range books {
		lines = append(lines, map[string]any{"number": x.Number, "id": x.ID, "n": min(x.N, last), "service": x.Service, "start": x.Start, "minutes": x.Minutes,
			"until": x.Until, "code": x.Code, "blocked": x.Blocked, "own": x.Own, "by": orNull(x.By), "gone": orNull(x.Gone)})
	}
	out := map[string]any{"v": js.Version, "now": now, "self": b.Self, "born": b.Born, "size": 4096 + size, "last": last, "more": more, "old": old,
		"swept": b.Swept, "late": b.Late, "offer": 0, "hours": 0, "setup": "", "letters": rows, "books": lines, "erased": erased, "seen": seen}
	if b.Offer != nil {
		out["offer"] = b.Offer.Rev
	}
	if did != nil {
		out["did"] = did
	}
	if things != nil {
		out["things"] = things
	}
	names, pieces := q.wants()
	if b.Piece != nil && len(pieces) > 0 {
		long := []int{}
		for _, p := range pieces {
			one := b.Piece(p)
			long, sealed = append(long, len(one)), append(sealed, one...)
		}
		out["bytes"] = long
	}
	if b.Hours != nil {
		out["hours"] = b.Hours.Rev
		if slices.Contains(names, "setup") {
			out["setup"] = b.Hours.Setup
		}
	}
	line, err := json.Marshal(out)
	if err != nil {
		b.sky.T.Error(err)
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(append(append(line, '\n'), sealed...))
}

// counts are the visits of whole days from a day on, the oldest first, as many
// days as go in one answer.
func (b *Box) counts(from string) []letterbox.Seen {
	out := []letterbox.Seen{}
	if from == "" {
		return out
	}
	for s, c := range b.Seen {
		if s.Day >= from {
			s.C = c
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(x, y letterbox.Seen) int {
		return cmp.Or(cmp.Compare(x.Day, y.Day), cmp.Compare(x.What, y.What), cmp.Compare(x.Name, y.Name))
	})
	if len(out) < mostCounts {
		return out
	}
	cut := out[mostCounts-1].Day
	return slices.DeleteFunc(out, func(s letterbox.Seen) bool { return s.Day >= cut })
}

// orNull is v, and nothing at all where it is empty, as a table has it.
func orNull[T comparable](v T) any {
	if v == *new(T) {
		return nil
	}
	return v
}

// sweepDue has it forget what is old enough, as it does once a day.
func (b *Box) sweepDue() {
	now := b.sky.now()
	ms, sec := now.UnixMilli(), now.Unix()
	// A letter goes by when it was fetched, and a booking by when it is over.
	fetched := int64(0)
	for _, f := range b.fetched {
		if f[0] <= ms-keptFetched {
			fetched = f[1]
		}
	}
	b.Letters = slices.DeleteFunc(b.Letters, func(l letterbox.Letter) bool {
		switch {
		case l.N <= fetched:
			b.Swept = max(b.Swept, l.N)
			return true
		case l.At < ms-keptUnfetched && l.Start < sec:
			b.Late++
			return true
		}
		return false
	})
	maps.DeleteFunc(b.Books, func(_ string, x *letterbox.Booked) bool {
		over := x.Until * 1000
		return over < ms-keptFetched && x.N <= b.Safe || over < ms-keptUnfetched
	})
	b.Erased = slices.DeleteFunc(b.Erased, func(e Erased) bool { return e.N < ms-keptUnfetched })
	before := func(d time.Duration) string { return now.Add(-d).UTC().Format(time.DateOnly) }
	maps.DeleteFunc(b.sources, func(s source, _ int) bool { return s.day < before(48*time.Hour) })
	maps.DeleteFunc(b.Seen, func(s letterbox.Seen, _ int) bool { return s.Day < before(180*24*time.Hour) })
}
