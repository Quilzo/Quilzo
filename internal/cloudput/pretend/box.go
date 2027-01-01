// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pretend

import (
	"bytes"
	"cmp"
	"crypto/ed25519"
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
	mostBooks     = 500
	bookingMost   = 8<<10 + 86
	dayMS         = 24 * 60 * 60 * 1000
	keptFetched   = 14 * dayMS
	keptUnfetched = 180 * dayMS
	closedAfter   = 60 * dayMS
	// feedBack is how long the calendar on a telephone looks back, in seconds.
	feedBack = 7 * 24 * 60 * 60
)

// Box is a letterbox as it runs at Cloudflare (internal/letterbox/js/box.js):
// what a page may ask, what this computer asks, and what it forgets by itself.
//
// What it keeps can be looked at, and changed to what a test needs, while
// nothing is asked of it.
type Box struct {
	sky *Cloudflare
	// App, Place and PC are what it was told when it was put there.
	App, Place string
	PC         ed25519.PublicKey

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
	// Swept is up to where fetched letters are gone, and Late how many went
	// that nobody fetched.
	Swept int64
	Late  int

	Letters []letterbox.Letter // by N
	Books   map[string]*letterbox.Booked
	Erased  []Erased
	Seen    map[letterbox.Seen]int // without its C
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
	now := b.sky.now()
	if b.Offer == nil || b.Shut || now.UnixMilli()-b.Heard > closedAfter {
		return no(503, "closed"), r.Header.Get("Origin") != ""
	}
	if !slices.Contains(b.Offer.Origins, r.Header.Get("Origin")) {
		return no(403, "origin"), false
	}
	if r.Method == http.MethodGet && r.URL.Path == "/1/free" {
		sv, ok := b.Offer.Services[r.URL.Query().Get("s")]
		if !ok || b.Hours == nil {
			return no(404, "gone"), true
		}
		days, next := b.Hours.Free(sv, b.busy(), now.Unix(), r.URL.Query().Get("from"), 7)
		return yes(map[string]any{"zone": b.Hours.Zone, "days": days, "next": next}), true
	}
	body, err := io.ReadAll(r.Body)
	if err != nil || r.Method != http.MethodPost {
		return no(404, "path"), true
	}
	line, sealed, ok := bytes.Cut(body, []byte("\n"))
	var in asked
	if !ok || len(line) > mostLine || json.Unmarshal(line, &in) != nil {
		return no(400, "words"), true
	}
	do := map[string]func(asked, []byte) said{"/1/hello": b.hello, "/1/put": b.put, "/1/book": b.book, "/1/mine": b.mine, "/1/cancel": b.cancel}[r.URL.Path]
	if do == nil {
		return no(404, "path"), true
	}
	in.who = b.who(r)
	return do(in, sealed), true
}

// asked is what a page sends, in any of its questions.
type asked struct {
	Page, From, Code, Name, Ver, ID, Stamp, Service, Number string
	First, Count                                            bool
	// Key is whatever a stranger wrote there.
	Key   json.RawMessage
	Start int64

	who string
}

func (a asked) key() uint32 {
	n, _ := strconv.ParseUint(string(a.Key), 10, 32)
	return uint32(n)
}

// who is where a question comes from: an address, or the first half of a long
// one, which is one house.
func (b *Box) who(r *http.Request) string {
	a, err := netip.ParseAddr(r.Header.Get("CF-Connecting-IP"))
	if err != nil {
		return "-"
	}
	if a = a.Unmap(); a.Is4() {
		return a.String()
	}
	p, _ := a.Prefix(64)
	return p.String()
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

// full counts one more from a source, unless it or everybody had enough today.
func (b *Box) full(who, kind string, each, crowd, all int) string {
	every, mine := source{b.today(), "*", kind}, source{b.today(), who, kind}
	if b.sources[every] >= crowd {
		each = 1
	}
	switch {
	case b.sources[mine] >= each:
		return "many"
	case b.sources[every] >= all:
		return "full"
	}
	return ""
}

func (b *Box) count(who, kind string) {
	b.sources[source{b.today(), "*", kind}]++
	b.sources[source{b.today(), who, kind}]++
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
	seen := func(what, name string) { b.Seen[letterbox.Seen{Day: b.today(), What: what, Name: name}]++ }
	pages := 0
	for s, n := range b.Seen {
		if s.Day == b.today() && s.What == "page" {
			pages += n
		}
	}
	if a.Count && pages < b.Offer.Views {
		page := a.Page
		if !slices.Contains(b.Offer.Pages, page) {
			page = "(other)"
		}
		seen("page", page)
		if slices.Contains(b.Offer.Codes, a.Code) {
			seen("code", a.Code)
		}
		if a.First {
			seen("from", hostOnly(a.From))
		}
	}
	closed, paused := []string{}, false
	if b.Hours != nil {
		closed, paused = append(closed, b.Hours.Closed...), b.Hours.Paused
	}
	now := b.sky.now()
	return yes(map[string]any{"stamp": b.stamp(now.Unix()), "closed": closed, "paused": paused, "away": (now.UnixMilli() - b.Heard) / dayMS})
}

func isHex(s string, n int) bool {
	return len(s) == n && strings.Trim(s, "0123456789abcdef") == ""
}

// isSealed says whether that many bytes can be a letter of at most so many.
func isSealed(n, most int) bool {
	for full := 1 << 10; full <= 64<<10; full *= 2 {
		if n == full+86 {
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
	f, ok := b.Offer.Forms[a.Name]
	switch {
	case !ok || !slices.Contains(f.Ver, a.Ver):
		return no(404, "gone")
	case !isHex(a.ID, 32) || !isSealed(len(sealed), f.Max+86):
		return no(413, "size")
	case b.Hours != nil && slices.Contains(b.Hours.Closed, a.Name):
		return no(503, "closed")
	case b.letter(a.ID) != nil:
		return yes(map[string]any{"ok": true, "again": true})
	}
	if bad := b.stale(a.Stamp); bad != "" {
		return no(400, bad)
	}
	if bad := b.full(a.who, "form", 10, 1000, 2000); bad != "" {
		return no(map[string]int{"many": 429, "full": 503}[bad], bad)
	}
	b.Letters = append(b.Letters, letterbox.Letter{N: b.next(), ID: a.ID, Kind: letterbox.KindForm, Name: a.Name, Ver: a.Ver, Key: a.key(),
		At: b.sky.now().UnixMilli(), Len: len(sealed), Sealed: bytes.Clone(sealed)})
	b.count(a.who, "form")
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
	sv, ok := b.Offer.Services[a.Service]
	switch {
	case !ok || b.Hours == nil:
		return no(404, "gone")
	case !isHex(a.ID, 32) || !isHex(a.Code, 64) || !isSealed(len(sealed), bookingMost):
		return no(413, "size")
	}
	if was := b.letter(a.ID); was != nil {
		if was.Code != a.Code {
			return no(409, "taken")
		}
		return yes(map[string]any{"ok": true, "number": was.Number})
	}
	if bad := b.stale(a.Stamp); bad != "" {
		return no(400, bad)
	}
	if b.Hours.Paused {
		return no(409, "paused")
	}
	now := b.sky.now()
	if !b.Hours.Offered(sv, b.busy(), now.Unix(), a.Start) {
		return no(409, "taken")
	}
	if bad := b.full(a.who, "book", 3, 150, 300); bad != "" {
		return no(map[string]int{"many": 429, "full": 503}[bad], bad)
	}
	x := &letterbox.Booked{Number: time.Unix(a.Start, 0).UTC().Format("20060102") + "-" + hexOf(6), ID: a.ID, N: b.next(), Service: a.Service,
		Start: a.Start, Minutes: sv.Minutes, Until: a.Start + int64(sv.Minutes+sv.Buffer)*60, Code: a.Code}
	b.Books[x.Number] = x
	b.Letters = append(b.Letters, letterbox.Letter{N: x.N, ID: a.ID, Kind: letterbox.KindBook, Name: a.Service, Key: a.key(), Start: a.Start,
		Code: a.Code, Number: x.Number, At: now.UnixMilli(), Len: len(sealed), Sealed: bytes.Clone(sealed)})
	b.count(a.who, "book")
	return yes(map[string]any{"ok": true, "number": x.Number})
}

func (b *Box) state(x *letterbox.Booked) said {
	state := "booked"
	if x.Gone != 0 {
		state = "cancelled"
	} else if x.Start <= b.sky.now().Unix() {
		state = "past"
	}
	return yes(map[string]any{"ok": true, "service": x.Service, "start": x.Start, "minutes": x.Minutes, "state": state})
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
		return b.state(x)
	}
	return no(404, "booking")
}

func (b *Box) cancel(a asked, _ []byte) said {
	x := b.theirs(a)
	if x == nil {
		return no(404, "booking")
	}
	if x.Gone == 0 {
		if x.Start <= b.sky.now().Unix() {
			return no(409, "past")
		}
		x.Gone, x.By, x.N = b.sky.now().UnixMilli(), "visitor", b.next()
	}
	return b.state(x)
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
		events = append(events, booking.Event{UID: x.Number + "@" + b.App, Start: at, End: at.Add(time.Duration(x.Minutes) * time.Minute), Summary: title})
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
	Want       []string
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
	sign, _ := base64.StdEncoding.DecodeString(r.Header.Get("X-Quilzo-Sign"))
	sum := sha256.Sum256(body)
	if !ed25519.Verify(b.PC, []byte("quilzo pc 1\n"+b.App+"\n"+r.Header.Get("X-Quilzo-Time")+"\n"+hex.EncodeToString(sum[:])), sign) {
		refuse("sign")
		return
	}
	if max(at-now, now-at) > 60_000 || at <= b.Last {
		refuse("time")
		return
	}
	line, sealed, ok := bytes.Cut(body, []byte("\n"))
	var q question
	if err := json.Unmarshal(line, &q); err != nil || !ok || len(q.Own) > 200 || len(q.Erase) > 500 {
		b.sky.T.Errorf("the letterbox was asked what it does not understand: %v, %d own, %d to erase", err, len(q.Own), len(q.Erase))
		tell(w, no(400, "words"))
		return
	}
	old := b.take(q, sealed)
	if q.Offer != nil || q.Hours != nil || q.Own != nil || q.Erase != nil || q.Shut != nil {
		b.Last = at
	}
	b.Safe, b.Heard = max(b.Safe, q.Since), now
	b.reply(w, q, old, now)
}

// take does what was asked, in the order of the plan.
func (b *Box) take(q question, sealed []byte) (old []string) {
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
		if o.Len > len(sealed) {
			b.sky.T.Errorf("a booking says its letter is %d long, and %d are left", o.Len, len(sealed))
			break
		}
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
		if !slices.ContainsFunc(b.Erased, func(e Erased) bool { return e.ID == id }) {
			b.Erased = append(b.Erased, Erased{b.next(), id})
		}
	}
	if q.Shut != nil {
		b.Shut = *q.Shut
	}
	if q.SeenBefore != "" {
		maps.DeleteFunc(b.Seen, func(s letterbox.Seen, _ int) bool { return s.Day < q.SeenBefore })
	}
	return old
}

// reply sends what came after q.Since, as much as goes at once.
func (b *Box) reply(w http.ResponseWriter, q question, old []string, now int64) {
	most := mostSent
	if q.Max > 0 {
		most = min(q.Max, mostSent)
	}
	last, more, size := b.n, false, 0
	var letters []letterbox.Letter
	for _, l := range b.Letters {
		if l.N <= q.Since {
			continue
		}
		if size += l.Len; len(letters) > 0 && size > most {
			more, last = true, letters[len(letters)-1].N
			break
		}
		letters = append(letters, l)
	}
	var books []*letterbox.Booked
	for _, x := range b.Books {
		if x.N > q.Since && x.N <= last {
			books = append(books, x)
		}
	}
	slices.SortFunc(books, func(x, y *letterbox.Booked) int { return cmp.Compare(x.N, y.N) })
	if len(books) > mostBooks {
		books, more, last = books[:mostBooks], true, books[mostBooks-1].N
		letters = slices.DeleteFunc(letters, func(l letterbox.Letter) bool { return l.N > last })
	}
	rows, sealed := []any{}, []byte{}
	for _, l := range letters {
		if x := b.Books[l.Number]; x != nil && !slices.Contains(books, x) {
			books = append(books, x)
		}
		rows = append(rows, map[string]any{"n": l.N, "id": l.ID, "kind": l.Kind, "name": l.Name, "ver": l.Ver, "key": l.Key, "at": l.At, "len": l.Len,
			"start": orNull(l.Start), "code": orNull(l.Code), "number": orNull(l.Number)})
		sealed = append(sealed, l.Sealed...)
	}
	lines, erased, seen := []any{}, []string{}, []letterbox.Seen{}
	for _, x := range books {
		lines = append(lines, map[string]any{"number": x.Number, "id": x.ID, "n": x.N, "service": x.Service, "start": x.Start, "minutes": x.Minutes,
			"until": x.Until, "code": x.Code, "blocked": x.Blocked, "own": x.Own, "by": orNull(x.By), "gone": orNull(x.Gone)})
	}
	for _, e := range b.Erased {
		if e.N > q.Since && e.N <= last {
			erased = append(erased, e.ID)
		}
	}
	for s, c := range b.Seen {
		if q.SeenFrom != "" && s.Day >= q.SeenFrom {
			s.C = c
			seen = append(seen, s)
		}
	}
	slices.SortFunc(seen, func(x, y letterbox.Seen) int {
		return cmp.Or(cmp.Compare(x.Day, y.Day), cmp.Compare(x.What, y.What), cmp.Compare(x.Name, y.Name))
	})
	out := map[string]any{"v": js.Version, "now": now, "self": b.Self, "born": b.Born, "size": 4096 + size, "last": last, "more": more, "old": old,
		"swept": b.Swept, "late": b.Late, "offer": 0, "hours": 0, "setup": "", "letters": rows, "books": lines, "erased": erased, "seen": seen}
	if b.Offer != nil {
		out["offer"] = b.Offer.Rev
	}
	if b.Hours != nil {
		out["hours"] = b.Hours.Rev
		if slices.Contains(q.Want, "setup") {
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
	// A letter goes by when it came, and a booking by when it is over.
	fetched := min(b.Safe, ms-keptFetched)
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
