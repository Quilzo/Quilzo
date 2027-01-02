// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// Ask is one question of this computer to the letterbox. Every part may be
// left out. An offer opens a letterbox that was shut, unless Shut is set.
type Ask struct {
	Offer *Offer
	Hours *Hours
	Own   []Own
	// Erase are letters and bookings that are to be gone there.
	Erase []string
	// Shut closes it for good, before it is taken down.
	Shut bool
	// Setup asks for the settings of the bookings it was last given.
	Setup bool
	// Since is the number of the newest letter that is on this computer's
	// disk: a letter up to it is fetched.
	Since int64
	// Max is how many bytes of letters to send, 0 for the usual.
	Max int
	// SeenFrom and SeenBefore are days, YYYY-MM-DD: the counts from the first
	// are wanted, and those before the second are kept here already.
	SeenFrom, SeenBefore string
}

// Got is the answer.
type Got struct {
	V int `json:"v"`
	// Now is its clock, in milliseconds.
	Now int64 `json:"now"`
	// Self names this very letterbox: another one says something else.
	Self string `json:"self"`
	Born int64  `json:"born"`
	Size int64  `json:"size"`
	// Last is the number of the last thing in this answer, and More whether
	// there is more.
	Last int64 `json:"last"`
	More bool  `json:"more"`
	// Safe is the number up to which everything was fetched, by whichever
	// question of this computer said so.
	Safe int64 `json:"safe"`
	// Old names a part of the question that was older than what is there.
	Old []string `json:"old"`
	// Swept is the number up to which fetched letters are gone there, and
	// Late how many went without being fetched.
	Swept   int64    `json:"swept"`
	Late    int      `json:"late"`
	Offer   int64    `json:"offer"`
	Hours   int64    `json:"hours"`
	Setup   string   `json:"setup"`
	Letters []Letter `json:"letters"`
	Books   []Booked `json:"books"`
	Erased  []string `json:"erased"`
	Seen    []Seen   `json:"seen"`
}

// Letter is something locked, and what is known of it without opening it.
type Letter struct {
	N      int64  `json:"n"`
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Ver    string `json:"ver"`
	Key    uint32 `json:"key"`
	Start  int64  `json:"start"`
	Code   string `json:"code"`
	Number string `json:"number"`
	At     int64  `json:"at"`
	Len    int    `json:"len"`
	// Sealed is the letter itself, Len bytes.
	Sealed []byte `json:"-"`
}

// Booked is a line of the calendar there.
type Booked struct {
	Number  string `json:"number"`
	ID      string `json:"id"`
	N       int64  `json:"n"`
	Service string `json:"service"`
	Start   int64  `json:"start"`
	Minutes int    `json:"minutes"`
	Until   int64  `json:"until"`
	Code    string `json:"code"`
	Blocked int    `json:"blocked"`
	Own     int    `json:"own"`
	By      string `json:"by"`
	// Gone is when it was cancelled, in milliseconds, 0 while it stands.
	Gone int64 `json:"gone"`
}

// Seen is one count of one day.
type Seen struct {
	Day  string `json:"day"`
	What string `json:"what"`
	Name string `json:"name"`
	C    int    `json:"c"`
}

// Own is a booking or a blocked time made on this computer, which stands
// whatever the calendar there says.
type Own struct {
	Number  string `json:"number"`
	ID      string `json:"id"`
	Service string `json:"service"`
	Start   int64  `json:"start"`
	Minutes int    `json:"minutes"`
	Until   int64  `json:"until"`
	Blocked bool   `json:"blocked"`
	Gone    bool   `json:"gone"`
	Key     uint32 `json:"key"`
	Len     int    `json:"len"`
	Sealed  []byte `json:"-"`
}

// Offer is what the pages that are online have: which forms and services are
// taken, and which names are counted.
type Offer struct {
	Rev      int64                   `json:"rev"`
	Set      string                  `json:"set"`
	Origins  []string                `json:"origins"`
	Forms    map[string]FormOffer    `json:"forms"`
	Services map[string]ServiceOffer `json:"services"`
	Pages    []string                `json:"pages"`
	Codes    []string                `json:"codes"`
	// Views is how many visits are counted in a day.
	Views int `json:"views"`
	// Key is the oldest key that is still locked with. A page with one before
	// it, that somebody left open, is told to be opened anew.
	Key uint32 `json:"key,omitempty"`
}

// FormOffer is one form: the versions of it that are out there, the newest
// first, and how long an answer may be before it is locked.
type FormOffer struct {
	Ver []string `json:"ver"`
	Max int      `json:"max"`
}

// ServiceOffer is one thing that can be booked.
type ServiceOffer struct {
	Title   string `json:"title"`
	Minutes int    `json:"minutes"`
	Buffer  int    `json:"buffer"`
}

// Hours are the opening hours, day by day, worked out here so that nobody
// there needs to know a time zone.
type Hours struct {
	Rev    int64      `json:"rev"`
	Zone   string     `json:"zone"`
	Notice int        `json:"notice"`
	Ahead  int        `json:"ahead"`
	AtOnce int        `json:"atonce"`
	Paused bool       `json:"paused"`
	Closed []string   `json:"closed"`
	Feed   string     `json:"feed"`
	Setup  string     `json:"setup"`
	Days   []HoursDay `json:"days"`
}

// HoursDay is one day. It is written as a list: the date, its words, the
// spans it is open in minutes of the wall clock, and that day's clock.
type HoursDay struct {
	Date, Words string
	Open        [][2]int
	Clock       []ClockPiece
}

// ClockPiece says that the wall clock shows Wall, in minutes of the day, at
// Unix, and goes on for Long minutes. Use is whether a time of it is offered.
type ClockPiece struct {
	Unix       int64
	Wall, Long int
	Use        bool
}

func (d HoursDay) MarshalJSON() ([]byte, error) {
	open := d.Open
	if open == nil {
		open = [][2]int{}
	}
	clock := make([][4]int64, 0, len(d.Clock))
	for _, c := range d.Clock {
		use := int64(0)
		if c.Use {
			use = 1
		}
		clock = append(clock, [4]int64{c.Unix, int64(c.Wall), int64(c.Long), use})
	}
	return json.Marshal([]any{d.Date, d.Words, open, clock})
}

// How much the letterbox takes in one question. What is more goes in several
// (Ask.parts).
const (
	mostAsked = 600_000
	mostOwn   = 200
	mostErase = 500
	// The parts of a question that grow with the web app, each with room for
	// the others.
	mostOwnBytes  = 200_000
	mostPageBytes = 200_000
)

// How much of an answer is read. Nothing here trusts what the answer says of
// itself: room is made only for what may be.
const (
	mostSent    = 256 << 10 // of letters, or one that is longer
	mostLine    = 8 << 20
	mostLetters = 1000
	mostBooks   = 2000
	mostErased  = 20_000
	mostSeen    = 60_000
	mostSetup   = 64 << 10
	// dayMost is how long a booking or a blocked time may be, in minutes: a
	// whole day, and an hour more where the clocks go back.
	dayMost = 25 * 60
)

var (
	reID      = lazyre.New(`^[0-9a-f]{32}$`)
	reHash    = lazyre.New(`^[0-9a-f]{64}$`)
	reVer     = lazyre.New(`^[0-9a-f]{16}$`)
	reForm    = lazyre.New(`^[a-z][a-z0-9_]{0,47}$`)
	reService = lazyre.New(`^[a-z][a-z0-9-]{0,39}$`)
	reHost    = lazyre.New(`^[a-z0-9.-]{0,253}$`)
)

// errOdd is an answer that no letterbox gives.
var errOdd = errors.New("the letterbox's answer was not understood. Put your web app online once more")

// asked is a question as it goes, in the order in which the letterbox does
// what it says.
type asked struct {
	V          int      `json:"v"`
	Offer      *Offer   `json:"offer,omitempty"`
	Hours      *Hours   `json:"hours,omitempty"`
	Own        []Own    `json:"own,omitempty"`
	Erase      []string `json:"erase,omitempty"`
	Shut       *bool    `json:"shut,omitempty"`
	Want       []string `json:"want,omitempty"`
	Since      int64    `json:"since"`
	Max        int      `json:"max,omitempty"`
	SeenFrom   string   `json:"seenfrom,omitempty"`
	SeenBefore string   `json:"seenbefore,omitempty"`
}

// parts cuts what is too much for one question into several. All but the last
// only bring what was done here. Each may be asked twice.
func (a Ask) parts() []Ask {
	var out []Ask
	for {
		own, erase := 0, min(len(a.Erase), mostErase)
		for size := 0; own < min(len(a.Own), mostOwn); own++ {
			if size += 400 + len(a.Own[own].Sealed); own > 0 && size > mostOwnBytes {
				break
			}
		}
		if own == len(a.Own) && erase == len(a.Erase) {
			return append(out, a)
		}
		out = append(out, Ask{Own: a.Own[:own], Erase: a.Erase[:erase], Since: a.Since, Max: 1})
		a.Own, a.Erase = a.Own[own:], a.Erase[erase:]
	}
}

// body is the question as it is sent: one line, and then the letters of own
// one after another.
func (a Ask) body() ([]byte, error) {
	out := asked{V: 1, Offer: a.Offer.whole(), Hours: a.Hours.whole(), Erase: a.Erase, Since: a.Since, Max: a.Max,
		SeenFrom: a.SeenFrom, SeenBefore: a.SeenBefore}
	if a.Shut || a.Offer != nil {
		out.Shut = &a.Shut
	}
	if a.Setup {
		out.Want = []string{"setup"}
	}
	var sealed []byte
	for _, o := range a.Own {
		// What would come back as no answer of a letterbox does not go there.
		if !isBooking(o.Number, o.Start) || !reID.MatchString(o.ID) || !isLong(o.Start, o.Minutes, o.Until) ||
			!reService.MatchString(o.Service) && !(o.Blocked && o.Service == "") {
			return nil, errors.New("a booking made here has no time or no number, so it does not go online")
		}
		if o.Len, o.Key = len(o.Sealed), 0; o.Len > 0 {
			if !isSealedLen(o.Len) {
				return nil, errors.New("a booking made here is not locked, so it does not go online")
			}
			o.Key = keyOf(o.Sealed)
		}
		out.Own, sealed = append(out.Own, o), append(sealed, o.Sealed...)
	}
	for _, id := range a.Erase {
		if !reID.MatchString(id) && !booking.ValidID(id) {
			return nil, errors.New("what is to be erased has no number")
		}
	}
	line, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	if len(line)+1+len(sealed) > mostAsked {
		return nil, errors.New("your web app has more forms, pages or opening hours than the letterbox can be told")
	}
	return append(append(line, '\n'), sealed...), nil
}

// whole is the offer with an empty list where there is none, which is what the
// other end goes through, and with as many pages as there is room for: a visit
// to one of the others is counted without its name.
func (o *Offer) whole() *Offer {
	if o == nil {
		return nil
	}
	n := *o
	n.Origins, n.Codes = list(n.Origins), list(n.Codes)
	n.Forms, n.Services = map[string]FormOffer{}, map[string]ServiceOffer{}
	for name, f := range o.Forms {
		f.Ver = list(f.Ver)
		n.Forms[name] = f
	}
	for name, s := range o.Services {
		n.Services[name] = s
	}
	n.Pages = []string{}
	for size, i := 0, 0; i < len(o.Pages); i++ {
		if size += len(o.Pages[i]) + 3; size > mostPageBytes {
			break
		}
		n.Pages = append(n.Pages, o.Pages[i])
	}
	return &n
}

func (h *Hours) whole() *Hours {
	if h == nil {
		return nil
	}
	n := *h
	n.Closed, n.Days = list(n.Closed), list(n.Days)
	return &n
}

// list is l, and never nil, which would be written as null.
func list[T any](l []T) []T {
	if l == nil {
		return []T{}
	}
	return l
}

// readGot reads an answer to a question that had all up to since.
func readGot(from io.Reader, since int64) (*Got, error) {
	in := bufio.NewReaderSize(io.LimitReader(from, mostLine+mostSent+mostLetter+Over+1), 32<<10)
	line, err := in.ReadBytes('\n')
	switch {
	case len(line) > mostLine:
		return nil, errOdd
	case err != nil:
		return nil, cut(err)
	}
	g, err := parseGot(line, since)
	if err != nil {
		return nil, err
	}
	whole := 0
	for _, l := range g.Letters {
		whole += l.Len // each is one of seven sizes, and there are not many
	}
	if whole > mostSent && len(g.Letters) > 1 {
		return nil, errOdd
	}
	sealed := make([]byte, whole)
	if _, err := io.ReadFull(in, sealed); err != nil {
		return nil, cut(err)
	}
	for i := range g.Letters {
		n := g.Letters[i].Len
		g.Letters[i].Sealed, sealed = sealed[:n:n], sealed[n:]
	}
	switch _, err := in.ReadByte(); {
	case err == nil:
		return nil, errOdd
	case !errors.Is(err, io.EOF):
		return nil, cut(err)
	}
	return g, nil
}

// cut is an answer that stopped before its end.
func cut(err error) error {
	return &plainly{ErrCut.Error(), errors.Join(ErrCut, err)}
}

// parseGot reads the line an answer begins with, and refuses one in which
// anything is not as a letterbox writes it.
//
// Two things in it are a stranger's to choose, and are let be: the number of
// the key somebody says a letter is locked to, and the site somebody says they
// came from. Were the answer refused for one of those, anybody could keep this
// computer from ever fetching anything again.
func parseGot(line []byte, since int64) (*Got, error) {
	var in struct {
		*Got
		Letters json.RawMessage `json:"letters"`
		Books   json.RawMessage `json:"books"`
		Erased  json.RawMessage `json:"erased"`
		Seen    json.RawMessage `json:"seen"`
	}
	g := &Got{}
	in.Got = g
	if json.Unmarshal(line, &in) != nil {
		return nil, errOdd
	}
	// A letterbox that was never up to since is not the one that said it, or
	// its clock went back. It begins again with the first thing it has, and what
	// comes twice does no harm.
	if g.Last < since {
		since = 0
	}
	if !g.sane(since) {
		return nil, errOdd
	}
	ok := true
	g.Letters = each(in.Letters, mostLetters, &ok, readLetter)
	g.Books = each(in.Books, mostBooks, &ok, readAs[Booked])
	g.Erased = each(in.Erased, mostErased, &ok, readAs[string])
	g.Seen = each(in.Seen, mostSeen, &ok, readAs[Seen])
	if !ok || !g.ordered(since) {
		return nil, errOdd
	}
	for _, id := range g.Erased {
		if !reID.MatchString(id) && !booking.ValidID(id) {
			return nil, errOdd
		}
	}
	g.Seen = slices.DeleteFunc(g.Seen, func(s Seen) bool { return !s.sane() })
	return g, nil
}

// each reads a list one by one, so that one of millions of nothings takes no
// room.
func each[T any](raw json.RawMessage, most int, ok *bool, read func(*json.Decoder) (T, error)) []T {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	var out []T
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('[') {
		*ok = false
	}
	for *ok && d.More() {
		x, err := read(d)
		if *ok = err == nil && len(out) < most; *ok {
			out = append(out, x)
		}
	}
	return out
}

func readAs[T any](d *json.Decoder) (x T, err error) {
	return x, d.Decode(&x)
}

func readLetter(d *json.Decoder) (Letter, error) {
	var in struct {
		Letter
		Key json.RawMessage `json:"key"`
	}
	err := d.Decode(&in)
	// One that is no number is no key that is kept here: it does not open.
	n, _ := strconv.ParseUint(string(in.Key), 10, 32)
	in.Letter.Key = uint32(n)
	return in.Letter, err
}

// The time in milliseconds lies between the years 2020 and 2200.
const (
	timeFrom = 1_577_836_800_000
	timeTo   = 7_258_118_400_000
	// aheadMost is how far its numbers may be ahead of its clock: a day.
	aheadMost = 24 * 60 * 60 * 1000
)

func isTime(ms int64) bool { return ms >= timeFrom && ms < timeTo }

func (g *Got) sane(since int64) bool {
	for _, n := range []int64{g.Born, g.Size, g.Last, g.Safe, g.Swept, int64(g.Late), g.Offer, g.Hours} {
		if n < 0 {
			return false
		}
	}
	for _, o := range g.Old {
		if o != "offer" && o != "hours" {
			return false
		}
	}
	// Last is a time there. Were one of next year believed and kept, nothing that
	// is sent before then would ever be fetched. More without a step further
	// would be asked for without an end.
	return g.V >= 1 && isTime(g.Now) && reID.MatchString(g.Self) && g.Last <= max(since, g.Now+aheadMost) && len(g.Setup) <= mostSetup &&
		(!g.More || g.Last > since)
}

// ordered says whether the letters and the bookings are what they can be, and
// belong together. A booking comes with its letter as it is now: when it was
// changed after this answer's last, its number is beyond that, and it comes
// again in its turn.
func (g *Got) ordered(since int64) bool {
	before, ids := since, map[string]bool{}
	byNumber := make(map[string]*Booked, len(g.Books))
	for i := range g.Books {
		b := &g.Books[i]
		if !b.sane() || byNumber[b.Number] != nil {
			return false
		}
		byNumber[b.Number] = b
	}
	for _, l := range g.Letters {
		if !l.sane() || l.N <= before || l.N > g.Last || ids[l.ID] {
			return false
		}
		before, ids[l.ID] = l.N, true
		if b := byNumber[l.Number]; b != nil && (b.ID != l.ID || b.Start != l.Start || b.Service != l.Name) {
			return false
		}
	}
	return true
}

func (l Letter) sane() bool {
	if !reID.MatchString(l.ID) || !isTime(l.At) || !isSealedLen(l.Len) {
		return false
	}
	switch l.Kind {
	case KindForm:
		return (reForm.MatchString(l.Name) && reVer.MatchString(l.Ver) || l.Name == testForm && l.Ver == testVer) &&
			l.Start == 0 && l.Code == "" && l.Number == ""
	case KindBook:
		return reService.MatchString(l.Name) && l.Ver == "" && isBooking(l.Number, l.Start) && reHash.MatchString(l.Code)
	case KindOwn:
		// A time that is blocked has no service.
		return (l.Name == "" || reService.MatchString(l.Name)) && l.Ver == "" && isBooking(l.Number, l.Start) && l.Code == ""
	}
	return false
}

func (b Booked) sane() bool {
	flag := func(n int) bool { return n == 0 || n == 1 }
	return isBooking(b.Number, b.Start) && reID.MatchString(b.ID) && b.N > 0 && b.N < timeTo && isLong(b.Start, b.Minutes, b.Until) &&
		flag(b.Blocked) && flag(b.Own) && (b.By == "" || b.By == "visitor" || b.By == "site") &&
		(reService.MatchString(b.Service) || b.Service == "" && b.Blocked == 1) &&
		(reHash.MatchString(b.Code) || b.Code == "" && b.Own == 1) && (b.Gone == 0 || isTime(b.Gone))
}

// isBooking says whether a number is one of a booking that begins then. The
// calendar here finds a booking by the day its number begins with, and one
// under another day could not be taken away again.
func isBooking(number string, start int64) bool {
	return booking.ValidID(number) && start >= timeFrom/1000 && start < timeTo/1000 &&
		strings.HasPrefix(number, time.Unix(start, 0).UTC().Format("20060102"))
}

func isLong(start int64, minutes int, until int64) bool {
	end := start + int64(minutes)*60
	return minutes > 0 && minutes <= dayMost && until >= end && until <= end+dayMost*60
}

func (s Seen) sane() bool {
	day, err := time.Parse(time.DateOnly, s.Day)
	if err != nil || day.Format(time.DateOnly) != s.Day || s.C < 1 || s.C > 1_000_000 {
		return false
	}
	switch s.What {
	case "from":
		return reHost.MatchString(s.Name)
	case "page", "code":
		return s.Name != "" && len(s.Name) <= 1000 && utf8.ValidString(s.Name) && !strings.ContainsFunc(s.Name, unicode.IsControl)
	}
	return false
}
