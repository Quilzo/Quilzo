// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package booking takes appointments on a published site: a plumber's
// visit, a haircut, a consultation.
//
// # What it is, and is not
//
// One calendar: one person or one room, or several who share its hours, taking
// as many bookings at a time as there are of them. The site says its hours
// each week in its own time zone, the days it is closed, and the services it
// offers, each with how long it takes and how long to leave after it. A
// visitor picks a free time, says who they are, and is booked; they can add it
// to their calendar and cancel it from the page they were given. Staff with
// calendars of their own, rooms and recurring appointments are not here: each
// is a product of its own, and a site that needs one needs a booking system,
// not a page.
//
// # Who reads what
//
// The public site may only ever add what a visitor sent, never read it
// back (internal/public's forms say why). A booking cannot keep to that
// entirely, because offering free times means knowing the busy ones. So a
// booking is two things kept apart:
//
//	the calendar   when, for how long, which service, and a hash of the
//	               visitor's token. No name, no address. The site reads and
//	               writes it.
//	the details    who: name, email, telephone, a note. Written once by the
//	               site, read only by the admin, erased after the
//	               appointment.
//
// A flaw in the internet-facing process can therefore learn that somebody
// booked a haircut at ten on Tuesday, and not who.
package booking

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // a site's zone resolves the same on every host
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/asciifold"
	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/spend"
)

// Setup is how a site takes bookings.
type Setup struct {
	// Zone is the IANA time zone the hours are in, such as Europe/London.
	Zone string `json:"zone"`
	// Week is the hours each day: "mon" to "sun", each a list of spans.
	// A day with none is closed.
	Week map[string][]Span `json:"week"`
	// Closed are dates, YYYY-MM-DD, with no bookings at all.
	Closed []string `json:"closed,omitempty"`
	// AtOnce is how many can be booked for one time, whatever each is for:
	// two groomers, three chairs. 0 is one.
	AtOnce int `json:"at_once,omitempty"`
	// NoticeHours is how soon a booking may start: a time less than this
	// many hours away is not offered.
	NoticeHours int `json:"notice_hours,omitempty"`
	// AheadDays is how far ahead bookings are taken; 0 is DefaultAhead.
	AheadDays int `json:"ahead_days,omitempty"`
	// KeepDays is how long after the appointment who booked it is kept;
	// 0 is DefaultKeep.
	KeepDays int `json:"keep_days,omitempty"`
	// Services are what can be booked.
	Services []Service `json:"services"`
	// Paused takes no new bookings; those made stand.
	Paused bool `json:"paused,omitempty"`
	// Currency is what deposits are in, GBP, and DepositTerms when one
	// comes back, which whoever pays is told before they do.
	Currency     string `json:"currency,omitempty"`
	DepositTerms string `json:"deposit_terms,omitempty"`
	// Feed is the hash of the owner's calendar feed token, empty for no
	// feed. See FeedHash.
	Feed string `json:"feed,omitempty"`

	// special are the hours of the days unlike their week, by date: see
	// Follow. They are the business's, and never kept here.
	special map[string][]Span
}

// Service is one thing that can be booked.
type Service struct {
	// Name is how it is addressed: lower case letters, digits and dashes.
	Name  string `json:"name"`
	Title string `json:"title"`
	// Minutes is how long it takes; Buffer is how long to leave after it
	// before the next.
	Minutes int `json:"minutes"`
	Buffer  int `json:"buffer,omitempty"`
	// Price is shown, never charged: paying is the provider's checkout's.
	Price string `json:"price,omitempty"`
	About string `json:"about,omitempty"`
	// Deposit is what is paid when it is booked, in the currency's smallest
	// unit; 0 asks for none. Paid at the payment company (deposit.go).
	Deposit int64 `json:"deposit,omitempty"`
}

// Bounds.
const (
	DefaultAhead = 60
	MaxAhead     = 365
	DefaultKeep  = 30
	MaxKeep      = 3650
	MaxServices  = 20
	MaxSpans     = 4
	MaxClosed    = 400
	MaxMinutes   = 8 * 60
	MaxAtOnce    = 50
)

var (
	reName = lazyre.New(`^[a-z][a-z0-9-]{0,39}$`)
	reDate = lazyre.New(`^\d{4}-\d{2}-\d{2}$`)
	reTime = lazyre.New(`^(?:([01]\d|2[0-3]):[0-5]\d|24:00)$`)
	// Days are the week's keys, Monday first as people write a week.
	Days = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}
)

// Span is a stretch of open hours, written "09:00-12:30".
type Span struct{ From, To string }

func (s Span) String() string { return s.From + "-" + s.To }

// MarshalJSON writes a span as people write one.
func (s Span) MarshalJSON() ([]byte, error) { return []byte(`"` + s.String() + `"`), nil }

// UnmarshalJSON reads "09:00-12:30".
func (s *Span) UnmarshalJSON(b []byte) error {
	v := strings.Trim(string(b), `"`)
	sp, err := ParseSpan(v)
	if err != nil {
		return err
	}
	*s = sp
	return nil
}

// ParseSpan reads "09:00-12:30".
func ParseSpan(v string) (Span, error) {
	from, to, ok := strings.Cut(strings.TrimSpace(v), "-")
	from, to = twoDigits(from), twoDigits(to)
	if !ok || !reTime.MatchString(from) || !reTime.MatchString(to) {
		return Span{}, fmt.Errorf("%q is not a span of hours, such as 09:00-12:30", v)
	}
	if minutesOf(to) <= minutesOf(from) {
		return Span{}, fmt.Errorf("%q ends before it starts", v)
	}
	return Span{From: from, To: to}, nil
}

// twoDigits is 9:00 as 09:00.
func twoDigits(s string) string {
	if s = strings.TrimSpace(s); len(s) == len("9:00") {
		return "0" + s
	}
	return s
}

// ParseDay reads a day's hours as people write them, "9-12.30, 1.30pm-5", the
// way the business's own hours are read, and an empty line as closed.
func ParseDay(v string) ([]Span, error) {
	h, err := business.Hours(v)
	if err != nil || h == "" {
		return nil, err
	}
	var out []Span
	for _, p := range strings.Split(h, ", ") {
		from, to, _ := strings.Cut(p, "-")
		if minutesOf(to) <= minutesOf(from) {
			return nil, fmt.Errorf("%s goes past midnight; write %s-24:00 here and 00:00-%s on the next day", p, from, to)
		}
		out = append(out, Span{From: from, To: to})
	}
	return out, nil
}

func minutesOf(hhmm string) int {
	var h, m int
	_, _ = fmt.Sscanf(hhmm, "%d:%d", &h, &m)
	return h*60 + m
}

// Location is the setup's time zone.
func (s *Setup) Location() (*time.Location, error) {
	if strings.TrimSpace(s.Zone) == "" {
		return nil, errors.New("say which time zone the hours are in, such as Europe/London")
	}
	loc, err := time.LoadLocation(s.Zone)
	if err != nil {
		return nil, fmt.Errorf("%q is not a time zone; use a name such as Europe/London", s.Zone)
	}
	return loc, nil
}

// Ahead is how many days ahead bookings are taken.
func (s *Setup) Ahead() int {
	if s.AheadDays <= 0 {
		return DefaultAhead
	}
	return s.AheadDays
}

// Keep is how long after an appointment who booked it is kept.
func (s *Setup) Keep() time.Duration {
	days := s.KeepDays
	if days <= 0 {
		days = DefaultKeep
	}
	return time.Duration(days) * 24 * time.Hour
}

// Service finds a service by name.
func (s *Setup) Service(name string) (Service, bool) {
	for _, sv := range s.Services {
		if sv.Name == name {
			return sv, true
		}
	}
	return Service{}, false
}

// Called finds a service by its name, or by its title as people say it.
func (s *Setup) Called(v string) (Service, bool) {
	v = strings.TrimSpace(v)
	if sv, ok := s.Service(v); ok {
		return sv, true
	}
	for _, sv := range s.Services {
		if strings.EqualFold(sv.Title, v) {
			return sv, true
		}
	}
	return Service{}, false
}

// NextFor is the service for one more booking section on a page that books some
// already: the first it has none of yet.
func (s *Setup) NextFor(booked []string) (Service, bool) {
	for _, sv := range s.Services {
		if !slices.Contains(booked, sv.Name) {
			return sv, true
		}
	}
	if len(s.Services) == 0 {
		return Service{}, false
	}
	return s.Services[0], true
}

// Fault is one thing wrong with a setup: where, and what to do about it. One
// list of them is said on the command line and beside the boxes of the form.
type Fault struct {
	// At is what it is about: zone, week.mon, closed, at_once, notice, ahead,
	// keep, currency, terms, services or feed, and of a service name, title,
	// minutes, buffer, price, about or deposit.
	At string
	// Service is which service it is about, counted from 0, or -1.
	Service int
	Says    string
}

// Validate says everything wrong with a setup at once.
func (s *Setup) Validate() error {
	var errs []string
	for _, f := range s.Faults() {
		said := f.Says
		if day, ok := strings.CutPrefix(f.At, "week."); ok {
			said = day + ": " + said
		}
		if f.Service >= 0 {
			said = "service " + s.Services[f.Service].Name + ": " + said
		}
		errs = append(errs, said)
	}
	if len(errs) > 0 {
		sort.Strings(errs)
		return fmt.Errorf("the bookings setup is not usable:\n  %s", strings.Join(errs, "\n  "))
	}
	return nil
}

// Faults is everything wrong with a setup.
func (s *Setup) Faults() []Fault {
	var out []Fault
	bad := func(at, f string, a ...any) {
		out = append(out, Fault{At: at, Service: -1, Says: fmt.Sprintf(f, a...)})
	}
	if _, err := s.Location(); err != nil {
		bad("zone", "%v", err)
	}
	open := false
	for _, day := range slices.Sorted(maps.Keys(s.Week)) {
		spans, at := s.Week[day], "week."+day
		if !known(day) {
			bad(at, "%q is not a day; use mon, tue, wed, thu, fri, sat or sun", day)
			continue
		}
		if len(spans) > MaxSpans {
			bad(at, "%d spans of hours; at most %d", len(spans), MaxSpans)
		}
		sorted := append([]Span(nil), spans...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].From < sorted[j].From })
		for i, sp := range sorted {
			if _, err := ParseSpan(sp.String()); err != nil {
				bad(at, "%v", err)
			}
			if i > 0 && minutesOf(sp.From) < minutesOf(sorted[i-1].To) {
				bad(at, "%s overlaps %s", sp, sorted[i-1])
			}
		}
		if len(spans) > 0 {
			open = true
		}
	}
	if !open && len(s.Services) > 0 {
		bad("week", "no day has opening hours, so nothing could be booked")
	}
	if len(s.Closed) > MaxClosed {
		bad("closed", "%d closed dates; at most %d", len(s.Closed), MaxClosed)
	}
	for _, d := range s.Closed {
		if _, err := time.Parse("2006-01-02", d); err != nil || !reDate.MatchString(d) {
			bad("closed", "%q is not a date, such as 2026-12-25", d)
		}
	}
	if s.AtOnce < 0 || s.AtOnce > MaxAtOnce {
		bad("at_once", "1 to %d can be booked for one time", MaxAtOnce)
	}
	if s.NoticeHours < 0 || s.NoticeHours > 24*30 {
		bad("notice", "notice is 0 to %d hours", 24*30)
	}
	if s.AheadDays < 0 || s.AheadDays > MaxAhead {
		bad("ahead", "bookings are taken up to %d days ahead", MaxAhead)
	}
	if s.KeepDays < 0 || s.KeepDays > MaxKeep {
		bad("keep", "who booked is kept for at most %d days", MaxKeep)
	}
	if len(s.Services) > MaxServices {
		bad("services", "%d services; at most %d", len(s.Services), MaxServices)
	}
	seen, deposits := map[string]bool{}, false
	for i, sv := range s.Services {
		bad := func(at, f string, a ...any) {
			out = append(out, Fault{At: at, Service: i, Says: fmt.Sprintf(f, a...)})
		}
		if !reName.MatchString(sv.Name) {
			bad("name", "%q is not a service name: lower case letters, digits and dashes", sv.Name)
		} else if seen[sv.Name] {
			bad("name", "two services are called %s", sv.Name)
		}
		seen[sv.Name] = true
		if t := strings.TrimSpace(sv.Title); t == "" || utf8.RuneCountInString(t) > 80 {
			bad("title", "say what it is called, in at most 80 characters")
		}
		switch {
		case sv.Minutes == 0:
			bad("minutes", "say how many minutes it takes, 5 to %d, in fives", MaxMinutes)
		case sv.Minutes < 5 || sv.Minutes > MaxMinutes || sv.Minutes%5 != 0:
			bad("minutes", "it takes %d minutes; it can take 5 to %d, in fives", sv.Minutes, MaxMinutes)
		}
		if sv.Buffer < 0 || sv.Buffer > 240 || sv.Buffer%5 != 0 {
			bad("buffer", "it leaves %d minutes after it; it can leave 0 to 240, in fives", sv.Buffer)
		}
		if utf8.RuneCountInString(sv.Price) > 40 {
			bad("price", "a price is at most 40 characters")
		}
		if utf8.RuneCountInString(sv.About) > 300 {
			bad("about", "a description is at most 300 characters")
		}
		if sv.Deposit < 0 || sv.Deposit > MaxDeposit {
			bad("deposit", "it asks for a deposit no card would pay")
		} else if price, err := spend.ParseTyped(sv.Price, s.Currency); err == nil && sv.Deposit > price {
			// Only against a price that is a plain amount: "from £30" and "ask"
			// say nothing a deposit can be more than.
			bad("deposit", "the deposit is more than the price, %s", sv.Price)
		}
		deposits = deposits || sv.Deposit > 0
		for at, v := range map[string]string{"title": sv.Title, "price": sv.Price, "about": sv.About} {
			if strings.ContainsAny(v, "\r\n\x00") {
				bad(at, "one line, please")
			}
		}
	}
	if utf8.RuneCountInString(s.DepositTerms) > 200 || strings.ContainsAny(s.DepositTerms, "\r\n\x00") {
		bad("terms", "when a deposit comes back is said on one line of at most 200 characters")
	}
	if deposits {
		if !spend.ValidCurrency(s.Currency) {
			bad("currency", "a deposit needs its currency, such as GBP")
		}
		if strings.TrimSpace(s.DepositTerms) == "" {
			bad("terms", "say when a deposit comes back, such as: It comes back if you cancel a day before")
		}
	}
	if s.Feed != "" && !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(s.Feed) {
		bad("feed", "the feed is a hash, set by quilzo booking feed")
	}
	return out
}

// NameServices gives each service with no name one made from its title, since
// the name is only how a page and a link say which it is.
func (s *Setup) NameServices() {
	taken := map[string]bool{}
	for _, sv := range s.Services {
		taken[sv.Name] = true
	}
	for i := range s.Services {
		if s.Services[i].Name != "" {
			continue
		}
		base := NameOf(s.Services[i].Title)
		name := base
		for n := 2; taken[name]; n++ {
			tail := "-" + strconv.Itoa(n)
			name = strings.TrimRight(base[:min(len(base), maxName-len(tail))], "-") + tail
		}
		taken[name], s.Services[i].Name = true, name
	}
}

// maxName is how long a service's name may be (reName).
const maxName = 40

// NameOf is a title as a name: "Café & cake" is cafe-cake, and one with no
// letter there is a spelling for is "service".
func NameOf(title string) string {
	var b strings.Builder
	gap := false
	for _, r := range strings.ToLower(title) {
		w, ok := string(r), r >= 'a' && r <= 'z' || r >= '0' && r <= '9'
		if !ok {
			w, ok = asciifold.Spell(r)
		}
		if !ok {
			gap = gap || r != '\'' && r != '’'
			continue
		}
		if gap && b.Len() > 0 && w != "" {
			b.WriteByte('-')
		}
		gap = gap && w == ""
		b.WriteString(w)
	}
	name := b.String()
	if name == "" {
		return "service"
	}
	// The site has addresses of its own at /book/cancel and /book/deposit.
	if name[0] < 'a' || slices.Contains([]string{"cancel", "deposit", "feed"}, name) {
		name = "service-" + name
	}
	return strings.TrimRight(name[:min(len(name), maxName)], "-")
}

func known(day string) bool {
	for _, d := range Days {
		if d == day {
			return true
		}
	}
	return false
}

// dayKey is the week's key for a date.
func dayKey(t time.Time) string { return Days[(int(t.Weekday())+6)%7] }

// Busy is one booking as the calendar holds it: when, for how long, and
// nothing about who.
type Busy struct {
	ID      string    `json:"id"`
	Service string    `json:"service"`
	Start   time.Time `json:"start"`
	// Minutes is the appointment; Until is when the next may start, the
	// buffer included.
	Minutes int       `json:"minutes"`
	Until   time.Time `json:"until"`
	// Token is the hash of what the visitor holds to see and cancel it.
	Token string `json:"token"`
	// Cancelled is when it was cancelled, and By whether by the visitor or
	// the site.
	Cancelled *time.Time `json:"cancelled,omitempty"`
	By        string     `json:"by,omitempty"`
	// Heard is when this computer heard of it, or of its being cancelled, where
	// that was done online (elsewhere.go): hours after it, when it was off.
	Heard time.Time `json:"heard,omitzero"`
	// Blocked is a time nobody can book, put there by the business itself.
	Blocked bool `json:"blocked,omitempty"`
	// Hold is until when it is kept with its deposit not paid, and Paid when
	// that was; both are nil where none was asked for (deposit.go).
	Hold *time.Time `json:"hold,omitempty"`
	// Missed is when somebody here said that they did not come.
	Missed *time.Time `json:"missed,omitempty"`
	Paid   *time.Time `json:"paid,omitempty"`
	// Payments is how many times it was paid through the site's own links,
	// and Extra how many of those are owed back though the booking stands.
	Payments int `json:"payments,omitempty"`
	Extra    int `json:"extra,omitempty"`
	// Coming says that one more was finished and has not arrived.
	Coming bool `json:"coming,omitempty"`
	// Back is when somebody said its deposit was given back.
	Back *time.Time `json:"back,omitempty"`
}

// End is when the appointment itself ends.
func (b Busy) End() time.Time { return b.Start.Add(time.Duration(b.Minutes) * time.Minute) }

// Live is a booking that stands.
func (b Busy) Live() bool { return b.Cancelled == nil }

// Day is one date's free times.
type Day struct {
	Date  string // YYYY-MM-DD in the site's zone
	Label string // Tuesday 3 November
	Slots []Slot
}

// Slot is one free start time.
type Slot struct {
	Start time.Time
	Label string // 10:30
}

// Follow has the calendar keep to the days the business says are unlike their
// week. They stood on the contact page and not here, so somebody could book a
// day the site itself said was closed.
func (s *Setup) Follow(d *business.Details) {
	s.special = map[string][]Span{}
	if d == nil {
		return
	}
	for _, sp := range d.Special {
		day, err := time.Parse(time.DateOnly, sp.From)
		if err != nil {
			continue
		}
		spans := spansOf(sp.Hours)
		for last := max(sp.From, sp.To); day.Format(time.DateOnly) <= last; day = day.AddDate(0, 0, 1) {
			s.special[day.Format(time.DateOnly)] = spans
		}
	}
}

// spansOf is a day's hours as the business keeps them.
func spansOf(hours string) []Span {
	var out []Span
	for _, p := range strings.Split(hours, ", ") {
		from, to, ok := strings.Cut(p, "-")
		if !ok {
			continue
		}
		if minutesOf(to) <= minutesOf(from) {
			to = "24:00" // a bar's evening, of which this day has its part
		}
		out = append(out, Span{From: from, To: to})
	}
	return out
}

// WeekOf is the week the business says it is open, to start from; nil when it
// has not said.
func WeekOf(d *business.Details) map[string][]Span {
	if d == nil || d.Hours == nil {
		return nil
	}
	week := map[string][]Span{}
	for i, hours := range d.Hours {
		if spans := spansOf(hours); len(spans) > 0 {
			week[Days[i]] = spans
		}
	}
	return week
}

// Beyond is the days of the week that can be booked at a time when the business
// says that it is closed, by the week it gives.
func (s *Setup) Beyond(open map[string][]Span) []string {
	var out []string
	for _, day := range Days {
		for _, sp := range s.Week[day] {
			if !slices.ContainsFunc(open[day], func(o Span) bool {
				return minutesOf(o.From) <= minutesOf(sp.From) && minutesOf(sp.To) <= minutesOf(o.To)
			}) {
				out = append(out, day)
				break
			}
		}
	}
	return out
}

// Hours is when bookings are taken on a date: what the business says of that
// day where it says anything, and its week's otherwise.
func (s *Setup) Hours(day time.Time) []Span {
	key := day.Format(time.DateOnly)
	if slices.Contains(s.Closed, key) {
		return nil
	}
	if spans, ok := s.special[key]; ok {
		return spans
	}
	return s.Week[dayKey(day)]
}

// Free is the times a service can start, day by day, from now to the end
// of what is booked ahead: within the hours, not on a closed date, not
// sooner than the notice, and clear of every standing booking and its
// buffer, whichever service it was for. Days with nothing free are left
// out.
//
// They follow one another from when the day opens, and after a booking from
// when it ends: with fixed steps alone, a quarter of an hour booked at nine
// took the two hours from nine to eleven with it.
func Free(s *Setup, svc Service, busy []Busy, now time.Time) ([]Day, error) {
	loc, err := s.Location()
	if err != nil {
		return nil, err
	}
	earliest := now.Add(time.Duration(s.NoticeHours) * time.Hour)
	local := now.In(loc)
	need := time.Duration(svc.Minutes+svc.Buffer) * time.Minute
	var days []Day
	for i := 0; i <= s.Ahead(); i++ {
		date := noon(local, i)
		var slots []Slot
		for _, sp := range s.Hours(date) {
			step := max(svc.Minutes+svc.Buffer, 5)
			for m := minutesOf(sp.From); m+svc.Minutes <= minutesOf(sp.To); {
				start, was := onWall(date, m), m
				m += step
				// A time the clocks skipped is not offered: 01:30 on the
				// night they go forward does not exist.
				if start.Hour()*60+start.Minute() != was || start.Before(earliest) {
					continue
				}
				if free, next := room(busy, start, start.Add(need), s.AtOnce); !free {
					next = next.In(loc)
					if next.Format(time.DateOnly) != date.Format(time.DateOnly) {
						break
					}
					// On to the next five minutes after it, and always further:
					// an hour the clocks go through twice reads as earlier.
					m = max((next.Hour()*60+next.Minute()+4)/5*5, was+5)
					continue
				}
				slots = append(slots, Slot{Start: start, Label: start.Format("15:04")})
			}
		}
		if len(slots) > 0 {
			days = append(days, Day{Date: date.Format(time.DateOnly), Label: date.Format("Monday 2 January"), Slots: slots})
		}
	}
	return days, nil
}

// noon stands for the day so many days after that of t. Every day has one,
// and not every day has a midnight: where the clocks go on from there, as in
// Santiago, what was asked for as the beginning of Sunday was Saturday at
// eleven, and Saturday was offered twice.
func noon(t time.Time, later int) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day()+later, 12, 0, 0, 0, t.Location())
}

// onWall is a time of a day by the clock on the wall, not by adding hours to
// midnight, so a day the clocks change still offers ten o'clock at ten.
func onWall(day time.Time, minutes int) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), minutes/60, minutes%60, 0, 0, day.Location())
}

// room says whether one more can be booked from one time to another, and if
// not, when the first of those in its way is over. A time that was blocked
// has room for nobody.
func room(busy []Busy, from, to time.Time, atOnce int) (free bool, next time.Time) {
	var met []Busy
	for _, b := range busy {
		if !b.Live() || !from.Before(b.Until) || !b.Start.Before(to) {
			continue
		}
		met = append(met, b)
		if next.IsZero() || b.Until.Before(next) {
			next = b.Until
		}
	}
	free = true
	for _, b := range met {
		// How many there are is most when one of them begins.
		at, n := b.Start, 0
		if at.Before(from) {
			at = from
		}
		for _, o := range met {
			if !o.Start.After(at) && at.Before(o.Until) {
				n++
			}
		}
		if b.Blocked || n >= max(atOnce, 1) {
			free = false
		}
	}
	return free, next
}

// Offered says whether a time can be booked: within the hours, not sooner
// than the notice, and with room. It is what a booking is checked against at
// the moment it is made, so a time that was free when the page was read and
// is not any more is refused.
//
// Not whether it is one that Free offers at this moment. Those move when
// somebody else books or cancels earlier the same day, and a time that
// somebody was shown and that is still free is theirs.
func Offered(s *Setup, svc Service, busy []Busy, now, start time.Time) bool {
	loc, err := s.Location()
	if err != nil {
		return false
	}
	at := start.In(loc)
	last := noon(now.In(loc), s.Ahead()).Format(time.DateOnly)
	if at.Before(now.Add(time.Duration(s.NoticeHours)*time.Hour)) || at.Format(time.DateOnly) > last {
		return false
	}
	if !s.open(svc, at) {
		return false
	}
	free, _ := room(busy, start, start.Add(time.Duration(svc.Minutes+svc.Buffer)*time.Minute), s.AtOnce)
	return free
}

// open says whether a service can start at a time within the hours of its
// day, by the clock the time is given on.
func (s *Setup) open(svc Service, at time.Time) bool {
	m := at.Hour()*60 + at.Minute()
	if !onWall(at, m).Equal(at) {
		return false // with seconds in it, or the second of an hour that comes twice
	}
	for _, sp := range s.Hours(at) {
		from := minutesOf(sp.From)
		if m >= from && m+svc.Minutes <= minutesOf(sp.To) && (m%5 == 0 || (m-from)%5 == 0) {
			return true
		}
	}
	return false
}
