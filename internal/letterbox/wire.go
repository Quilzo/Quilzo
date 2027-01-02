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
	// Do are orders to the parts, Want the pieces of files that are to come,
	// at most MostPieces, and Text the words of the pages.
	Do   []Do
	Want []Piece
	Text *TextTell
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
	// Did is what became of the orders, Things what the parts keep that is new,
	// and Pieces those that were asked for.
	Did    []Did      `json:"did"`
	Things []Thing    `json:"things"`
	Pieces []GotPiece `json:"-"`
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
	// Home says at which address of the letterbox each address of the pages may
	// ask. An address has its own, and what people leave at one is not for the
	// other.
	Home []Home `json:"home,omitempty"`
	// Share is how many web apps are online in the account, which have the free
	// plan's day together.
	Share int `json:"share,omitempty"`

	// The rest is what the parts go by, and each is left out while it is off.

	// Answers is that what was written can be answered at the page /answer.
	Answers bool             `json:"answers,omitempty"`
	People  *PeopleOffer     `json:"people,omitempty"`
	Shelves map[string]Shelf `json:"shelves,omitempty"`
	Pay     *PayOffer        `json:"pay,omitempty"`
	Bell    *BellOffer       `json:"bell,omitempty"`
	Ask     *AskOffer        `json:"ask,omitempty"`
	// Later is that pages may open at a minute, Doors that other programs may
	// read, and Sides the trials that run.
	Later bool     `json:"later,omitempty"`
	Doors bool     `json:"doors,omitempty"`
	Sides []string `json:"sides,omitempty"`
	// Leave is the key that links for leaving the newsletter are made with, in
	// hex.
	Leave string `json:"leave,omitempty"`
}

// Home is one address of the pages with the letterbox's that belongs to it.
type Home struct {
	Page string `json:"page"`
	Box  string `json:"box"`
}

// PeopleOffer is who may have an account.
type PeopleOffer struct {
	On bool `json:"on"`
	// Join is "any", "asked" for only those who were invited, or "none".
	Join     string `json:"join"`
	Most     int    `json:"most"`
	Children bool   `json:"children"`
	// At has for each address of the pages the name that passkeys are made for.
	At []PasskeyHome `json:"at"`
}

// PasskeyHome is an address of the pages and the whole name of it.
type PasskeyHome struct {
	Page string `json:"page"`
	RP   string `json:"rp"`
}

// PayOffer is which services take a deposit, and whether that is real money.
type PayOffer struct {
	Live     bool                 `json:"live"`
	Services map[string]PayToHold `json:"services"`
}

// PayToHold is what holds a time of a service: the page at Stripe where it is
// paid, and how much, in the smallest coin.
type PayToHold struct {
	Link     string `json:"link"`
	Plink    string `json:"plink"`
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

// BellOffer is what can ring a telephone. Pub is the public half of the key
// that rings are signed with, and Quiet when the owner's does not ring.
type BellOffer struct {
	Pub    string     `json:"pub"`
	Topics []string   `json:"topics"`
	Quiet  [][2]int64 `json:"quiet"`
}

// AskOffer is the model that picks sentences from the pages: how many questions
// a day in all and from one place, and whether one without an answer is kept.
type AskOffer struct {
	Model string `json:"model"`
	Day   int    `json:"day"`
	Each  int    `json:"each"`
	Keep  bool   `json:"keep"`
}

// Needs is what a letterbox has to be put there with for an offer. Nothing is
// given to it that it has no use for.
type Needs struct {
	// Parts are the modules beside the one for forms and bookings, Pay and Push
	// the secrets, and Model that it may ask Cloudflare's.
	Parts bool `json:"parts,omitempty"`
	Pay   bool `json:"pay,omitempty"`
	Push  bool `json:"push,omitempty"`
	Model bool `json:"model,omitempty"`
}

// Needs looks at what is on.
func (o *Offer) Needs() (n Needs) {
	if o == nil {
		return n
	}
	n = Needs{Pay: o.Pay != nil, Push: o.Bell != nil, Model: o.Ask != nil}
	n.Parts = n.Pay || n.Push || n.Model || o.Answers || o.People != nil || len(o.Shelves) > 0 || o.Later || o.Doors || len(o.Sides) > 0 || o.Leave != ""
	for name, f := range o.Forms {
		n.Parts = n.Parts || f.Files > 0 || IsPartForm(name)
	}
	return n
}

// Hold takes out of an offer what the letterbox has not got what it needs for.
func (o *Offer) Hold(has Needs) {
	if !has.Pay {
		o.Pay = nil
	}
	if !has.Push {
		o.Bell = nil
	}
	if !has.Model {
		o.Ask = nil
	}
	if has.Parts {
		return
	}
	o.Answers, o.Later, o.Doors, o.People, o.Shelves, o.Sides, o.Leave = false, false, false, nil, nil, nil, ""
	o.Pay, o.Bell, o.Ask = nil, nil, nil
	for name, f := range o.Forms {
		if f.Files = 0; IsPartForm(name) {
			delete(o.Forms, name)
			continue
		}
		o.Forms[name] = f
	}
}

// IsPartForm is whether a letter of this name is no form of the web app's own
// but something a part sends: a comment, a review, an address for the news.
func IsPartForm(name string) bool { return strings.HasPrefix(name, "-") && name != testForm }

// IsTestForm is whether it is the letter that Test sends.
func IsTestForm(name string) bool { return name == testForm }

// FormOffer is one form: the versions of it that are out there, the newest
// first, and how long an answer may be before it is locked.
type FormOffer struct {
	Ver []string `json:"ver"`
	Max int      `json:"max"`
	// Files is how many files may come with one.
	Files int `json:"files,omitempty"`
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
	reForm    = lazyre.New(`^-?[a-z][a-z0-9_]{0,47}$`)
	reService = lazyre.New(`^[a-z][a-z0-9-]{0,39}$`)
	reHost    = lazyre.New(`^[a-z0-9.-]{0,253}$`)
)

// errOdd is an answer that no letterbox gives.
var errOdd = errors.New("the letterbox's answer was not understood. Put your web app online once more")

// asked is a question as it goes, in the order in which the letterbox does
// what it says.
type asked struct {
	V          int       `json:"v"`
	Offer      *Offer    `json:"offer,omitempty"`
	Hours      *Hours    `json:"hours,omitempty"`
	Own        []Own     `json:"own,omitempty"`
	Erase      []string  `json:"erase,omitempty"`
	Shut       *bool     `json:"shut,omitempty"`
	Do         []Do      `json:"do,omitempty"`
	Want       []any     `json:"want,omitempty"`
	Text       *TextTell `json:"text,omitempty"`
	Since      int64     `json:"since"`
	Max        int       `json:"max,omitempty"`
	SeenFrom   string    `json:"seenfrom,omitempty"`
	SeenBefore string    `json:"seenbefore,omitempty"`
}

// parts cuts what is too much for one question into several. All but the last
// only bring what was done here. Each may be asked twice.
func (a Ask) parts() []Ask {
	var out []Ask
	// The words of the pages go by themselves, for they are long.
	for t := a.Text; t != nil && (len(t.Rows) > 0 || len(t.Drop) > 0); {
		n := min(len(t.Rows), mostRows)
		out = append(out, Ask{Text: &TextTell{Rev: t.Rev, Rows: t.Rows[:n], Drop: t.Drop}, Since: a.Since, Max: 1})
		t = &TextTell{Rev: t.Rev, Rows: t.Rows[n:]}
	}
	a.Text = nil
	for {
		own, do, size, erase := 0, 0, 0, min(len(a.Erase), mostErase)
		for ; own < min(len(a.Own), mostOwn); own++ {
			if size += 400 + len(a.Own[own].Sealed); own > 0 && size > mostOwnBytes {
				break
			}
		}
		for ; own == len(a.Own) && do < min(len(a.Do), MostDo); do++ {
			if size += a.Do[do].size(); own+do > 0 && size > mostOwnBytes {
				break
			}
		}
		if own == len(a.Own) && erase == len(a.Erase) && do == len(a.Do) {
			return append(out, a)
		}
		out = append(out, Ask{Own: a.Own[:own], Erase: a.Erase[:erase], Do: a.Do[:do], Since: a.Since, Max: 1})
		a.Own, a.Erase, a.Do = a.Own[own:], a.Erase[erase:], a.Do[do:]
	}
}

// body is the question as it is sent: one line, and then the letters of own
// one after another, and what goes with the orders.
func (a *Ask) body() ([]byte, error) {
	out := asked{V: 2, Offer: a.Offer.whole(), Hours: a.Hours.whole(), Erase: a.Erase, Since: a.Since, Max: a.Max,
		SeenFrom: a.SeenFrom, SeenBefore: a.SeenBefore, Text: a.Text}
	if a.Shut || a.Offer != nil {
		out.Shut = &a.Shut
	}
	if a.Offer != nil {
		// A letter of another version would come back as no letterbox writes it.
		for name, f := range a.Offer.Forms {
			if strings.HasPrefix(name, "-") && !slices.Equal(f.Ver, []string{testVer}) {
				return nil, errors.New("what is sent as " + name + " has no versions, and it is offered with some")
			}
		}
	}
	if a.Setup {
		out.Want = []any{"setup"}
	}
	if len(a.Want) > MostPieces {
		return nil, errors.New("so many pieces of files do not come at once")
	}
	for _, p := range a.Want {
		out.Want = append(out.Want, []any{"piece", p.ID, p.F, p.I})
	}
	var sealed []byte
	for _, o := range a.Own {
		// What would come back as no answer of a letterbox does not go there.
		if !isBooking(o.Number, o.Start) || !reID.MatchString(o.ID) || !isLong(o.Start, o.Minutes, o.Until) ||
			!reService.MatchString(o.Service) && !(o.Blocked && o.Service == "") {
			return nil, errors.New("a booking made here has no time or no number, so it does not go online")
		}
		if o.Len, o.Key = len(o.Sealed), 0; o.Len > 0 {
			if !IsSealedLen(o.Len) {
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
	do, behind, err := orders(a.Do)
	if err != nil {
		return nil, err
	}
	// The answer is read by the numbers they have now.
	a.Do, out.Do, sealed = do, do, append(sealed, behind...)
	line, err := marshal(out)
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
	if o.People != nil {
		p := *o.People
		p.At, n.People = list(p.At), &p
	}
	if o.Bell != nil {
		b := *o.Bell
		b.Topics, b.Quiet, n.Bell = list(b.Topics), list(b.Quiet), &b
	}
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

// readGot reads the answer to a question.
func readGot(from io.Reader, a Ask) (*Got, error) {
	in := bufio.NewReaderSize(io.LimitReader(from, mostLine+mostSent+mostLetter+Over+int64(len(a.Want))*PieceMost+1), 32<<10)
	line, err := in.ReadBytes('\n')
	switch {
	case len(line) > mostLine:
		return nil, errOdd
	case err != nil:
		return nil, cut(err)
	}
	g, err := parseGot(line, a.Since)
	if err != nil {
		return nil, err
	}
	// A letterbox without the part that keeps files says nothing of them.
	if !g.answered(a.Do) || len(g.Pieces) != 0 && len(g.Pieces) != len(a.Want) {
		return nil, errOdd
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
	for i := range g.Pieces {
		p := &g.Pieces[i]
		if p.Piece = a.Want[i]; len(p.Sealed) == 0 {
			continue
		}
		if _, err := io.ReadFull(in, p.Sealed); err != nil {
			return nil, cut(err)
		}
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
		Did     json.RawMessage `json:"did"`
		Things  json.RawMessage `json:"things"`
		Bytes   json.RawMessage `json:"bytes"`
	}
	g := &Got{}
	in.Got = g
	if json.Unmarshal(line, &in) != nil || !g.sane(since) {
		return nil, errOdd
	}
	ok := true
	g.Letters = each(in.Letters, mostLetters, &ok, readLetter)
	g.Books = each(in.Books, mostBooks, &ok, readAs[Booked])
	g.Erased = each(in.Erased, mostErased, &ok, readAs[string])
	g.Seen = each(in.Seen, mostSeen, &ok, readAs[Seen])
	g.Did = each(in.Did, MostDo, &ok, readAs[Did])
	g.Things = each(in.Things, mostThings, &ok, readAs[Thing])
	long := each(in.Bytes, MostPieces, &ok, readAs[int])
	if !ok || !g.ordered(since) {
		return nil, errOdd
	}
	for _, n := range long {
		if n < 0 || n > PieceMost {
			return nil, errOdd
		}
		g.Pieces = append(g.Pieces, GotPiece{Sealed: make([]byte, n)})
	}
	for _, id := range g.Erased {
		if !isErased(id) {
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
	for _, n := range []int64{g.Born, g.Size, g.Last, g.Swept, int64(g.Late), g.Offer, g.Hours} {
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
	before = since
	for i := range g.Things {
		t := &g.Things[i]
		if !t.sane() || t.N <= before || t.N > g.Last {
			return false
		}
		before = t.N
	}
	return true
}

func (l Letter) sane() bool {
	if !reID.MatchString(l.ID) || !isTime(l.At) || !IsSealedLen(l.Len) {
		return false
	}
	switch l.Kind {
	case KindForm:
		return reForm.MatchString(l.Name) && isVer(l.Name, l.Ver) && l.Start == 0 && l.Code == "" && l.Number == ""
	case KindBook:
		return reService.MatchString(l.Name) && l.Ver == "" && isBooking(l.Number, l.Start) && reHash.MatchString(l.Code)
	case KindOwn:
		// A time that is blocked has no service.
		return (l.Name == "" || reService.MatchString(l.Name)) && l.Ver == "" && isBooking(l.Number, l.Start) && l.Code == ""
	}
	return false
}

// isVer says whether a letter of that name can be of that version. What a part
// sends, and what this computer writes to itself, has none.
func isVer(name, ver string) bool {
	if strings.HasPrefix(name, "-") {
		return ver == testVer
	}
	return reVer.MatchString(ver)
}

func (b Booked) sane() bool {
	flag := func(n int) bool { return n == 0 || n == 1 }
	return isBooking(b.Number, b.Start) && reID.MatchString(b.ID) && b.N > 0 && b.N < timeTo && isLong(b.Start, b.Minutes, b.Until) &&
		flag(b.Blocked) && flag(b.Own) && (b.By == "" || b.By == "visitor" || b.By == "site" || b.By == "unpaid") &&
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
	case "page", "code", "try":
		return s.Name != "" && len(s.Name) <= 1000 && utf8.ValidString(s.Name) && !strings.ContainsFunc(s.Name, unicode.IsControl)
	}
	return false
}
