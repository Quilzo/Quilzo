// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package letters is what a business writes to somebody who booked or bought:
// that it is booked, the day before, that it is cancelled, that they paid,
// and thank you.
//
// A missed appointment is an hour nobody pays for, and most are forgotten and
// not meant. So these go by themselves, once somebody has read them and
// switched them on, and only to the address on the booking or the order.
//
// # What a letter never carries
//
// Whoever books types a name, an address and a note, and the address may be
// somebody else's. A letter that repeated what was typed would let anybody
// send their own words to a stranger in the business's name. So the note is
// never in one, a name is only when it can be nothing but a name (Greeting),
// and one address is written to about only so many new bookings in a day.
package letters

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
)

// The letters there are.
const (
	Booked    = "booked"
	Before    = "before"
	Cancelled = "cancelled"
	Paid      = "paid"
	Thanks    = "thanks"
)

// Kind is one of them, as its owner reads about it.
type Kind struct {
	Key, Title, When string
	// Subject and Words are what it says until somebody says it better.
	Subject, Words string
	// Booking and Order are what it is about.
	Booking, Order bool
}

// Kinds are all of them, in the order they reach somebody.
var Kinds = []Kind{
	{Booked, "Booked", "As soon as somebody books.", "Booked: {what}, {when}",
		"Thank you. {what} is booked for {when}.\n\n{where}", true, false},
	{Before, "The day before", "At ten in the morning on the day before.", "Tomorrow: {what}, {time}",
		"See you tomorrow: {what}, {when}.\n\n{where}\n\nIf you cannot come, cancel it below and somebody else can have the time.", true, false},
	{Cancelled, "Cancelled", "When you or they cancel a booking still to come.", "Cancelled: {what}, {when}",
		"{what} on {when} is cancelled. There is nothing you need to do.", true, false},
	{Paid, "Paid", "When a payment has gone through.", "Thank you for your order",
		"Thank you. We have your order for {what}, and your payment of {price} has gone through.", false, true},
	{Thanks, "Thank you", "The morning after a visit, or a week after an order.", "How was it?",
		"Thank you for choosing {business}. How was {what}? A few words from you help the next person decide, and help us do it better.", true, true},
}

func kindOf(key string) (Kind, bool) {
	i := slices.IndexFunc(Kinds, func(k Kind) bool { return k.Key == key })
	if i < 0 {
		return Kind{}, false
	}
	return Kinds[i], true
}

// Marks are what may stand in a letter's words for what each is about.
var Marks = []struct{ Mark, Means string }{
	{"{what}", "what was booked or bought"}, {"{when}", "the day and the time of the booking"}, {"{time}", "the time alone"},
	{"{where}", "where to come, from your business’s details"}, {"{price}", "what was paid"}, {"{business}", "what you are called"},
}

// Setup is which letters go, and what each says. Without one none goes.
type Setup struct {
	On bool `json:"on"`
	// Since is when they were switched on: nobody is written to about what
	// came before.
	Since time.Time `json:"since,omitzero"`
	// Own are the letters whose owner changed them, by kind.
	Own map[string]Own `json:"own,omitempty"`
	// Friend is what the thank-you letter says for a friend; nil says
	// nothing (friend.go).
	Friend *Friend `json:"friend,omitempty"`
}

// Own is a letter as its owner has it: not sent, or in other words. An empty
// subject or words is the usual one.
type Own struct {
	Off     bool   `json:"off,omitempty"`
	Subject string `json:"subject,omitempty"`
	Words   string `json:"words,omitempty"`
	// From is when it was sent again after it was not: what came before is
	// not written about, as with Setup.Since.
	From time.Time `json:"from,omitzero"`
}

// Bounds on what an owner writes.
const (
	MaxSubject = 120
	MaxWords   = 2000
)

// Parse reads a setup as it is kept.
func Parse(b []byte) (Setup, error) {
	var s Setup
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return s, fmt.Errorf("the letters cannot be read: %w", err)
	}
	return s, s.Validate()
}

// Validate is why a setup cannot be kept.
func (s Setup) Validate() error {
	if err := s.Friend.validate(); err != nil {
		return err
	}
	for key, o := range s.Own {
		k, ok := kindOf(key)
		if !ok {
			return fmt.Errorf("there is no letter called %q", key)
		}
		if len([]rune(o.Subject)) > MaxSubject || len([]rune(o.Words)) > MaxWords {
			return fmt.Errorf("%s: a subject is at most %d letters and the words at most %d", k.Title, MaxSubject, MaxWords)
		}
		if strings.ContainsFunc(o.Subject, unicode.IsControl) || strings.ContainsFunc(o.Words, func(r rune) bool { return unicode.IsControl(r) && r != '\n' }) {
			return fmt.Errorf("%s has something in it that cannot be sent", k.Title)
		}
		for _, text := range []string{o.Subject, o.Words} {
			if m := unknownMark(k, text); m != "" {
				return fmt.Errorf("%s says %s, which stands for nothing in this letter", k.Title, m)
			}
		}
	}
	return nil
}

// unknownMark is the first {mark} that a letter of a kind has nothing for.
func unknownMark(k Kind, text string) string {
	for rest := text; ; {
		_, after, ok := strings.Cut(rest, "{")
		if !ok {
			return ""
		}
		name, more, ok := strings.Cut(after, "}")
		if !ok || strings.ContainsAny(name, " \n") || name == "" {
			rest = after
			continue
		}
		m := "{" + name + "}"
		known := m == "{what}" || m == "{business}" || k.Booking && !k.Order && slices.Contains([]string{"{when}", "{time}", "{where}"}, m) || k.Key == Paid && m == "{price}"
		if !known {
			return m
		}
		rest = more
	}
}

// Sends says whether a letter of a kind goes.
func (s Setup) Sends(kind string) bool { return s.On && !s.Own[kind].Off }

// says is a letter's subject and words, its owner's or the usual ones.
func (s Setup) says(kind string) (subject, words string) {
	k, _ := kindOf(kind)
	o := s.Own[kind]
	if subject = o.Subject; strings.TrimSpace(subject) == "" {
		subject = k.Subject
	}
	if words = o.Words; strings.TrimSpace(words) == "" {
		words = k.Words
	}
	return subject, words
}

// With is the setup with one letter changed. What is said the usual way is
// not kept, so a better usual way reaches everybody who never changed it.
func (s Setup) With(kind string, o Own, now time.Time) (Setup, error) {
	k, ok := kindOf(kind)
	if !ok {
		return s, fmt.Errorf("there is no letter called %q", kind)
	}
	o.Subject = strings.Join(strings.Fields(o.Subject), " ")
	o.Words = strings.TrimSpace(strings.ReplaceAll(o.Words, "\r\n", "\n"))
	if o.Subject == k.Subject {
		o.Subject = ""
	}
	if o.Words == k.Words {
		o.Words = ""
	}
	if o.From = s.Own[kind].From; s.Own[kind].Off && !o.Off {
		o.From = now.UTC()
	}
	own := map[string]Own{}
	for key, was := range s.Own {
		if key != kind {
			own[key] = was
		}
	}
	if o != (Own{}) {
		own[kind] = o
	}
	if s.Own = own; len(own) == 0 {
		s.Own = nil
	}
	return s, s.Validate()
}

// Shown is a letter's kind with what it says now.
type Shown struct {
	Kind
	Off, Changed bool
}

// Shown is every letter as it stands.
func (s Setup) Shown() []Shown {
	var out []Shown
	for _, k := range Kinds {
		o := s.Own[k.Key]
		v := Shown{Kind: k, Off: o.Off, Changed: o.Subject != "" || o.Words != ""}
		v.Subject, v.Words = s.says(k.Key)
		out = append(out, v)
	}
	return out
}

// About is one booking or order, with what a letter about it needs.
type About struct {
	// ID is the booking's or the order's own, and Order which it is.
	ID    string
	Order bool
	// What is the service's title, or what was bought.
	What string
	// Of names it apart from its title: "service:cut" or "offer:mug".
	Of string
	// Made is when it was booked or paid, and Start and End when it is.
	Made, Start, End time.Time
	// Cancelled is when it was, zero when it stands.
	Cancelled time.Time
	// ByThem says that the customer cancelled it, and Missed that nobody
	// came.
	ByThem, Missed bool
	Price          string
	// Deposit is what is said of the deposit paid on a booking.
	Deposit string
	// Name and Email are who, as they were typed.
	Name, Email string
	// Look is the address where they see it and cancel it.
	Look string
}

// Due is a letter to send now.
type Due struct {
	Kind  string
	About About
}

// Hours of the day letters that wait for morning go at, in the site's zone.
const morning = 10

// PerAddress is how many new bookings in a day one address is written to
// about, and how many on one day it is reminded of. The rest are booked all
// the same.
const PerAddress = 3

// PaidWithin is how many days after somebody went to pay it may still be
// said that they did, and OrdersBack how many days back an order may be that a
// letter is about: they are asked how it was a week after they were told that
// their payment came.
const (
	PaidWithin = 14
	OrdersBack = PaidWithin + 14
)

// window is when a letter about something goes: from, and until when it
// still makes sense to send it.
func (s Setup) window(kind string, a About, zone *time.Location) (from, until time.Time, ok bool) {
	since := s.Since
	if own := s.Own[kind].From; own.After(since) {
		since = own
	}
	if a.Made.Before(since) && (kind == Booked || kind == Paid) {
		return from, until, false
	}
	at := func(t time.Time, days int) time.Time { return mornings(t, days, zone) }
	stands := a.Cancelled.IsZero()
	switch kind {
	case Booked:
		return a.Made, a.Made.Add(24 * time.Hour), !a.Order && stands
	case Before:
		// One booked after that moment has just had the first letter.
		// It says tomorrow, so it goes while that is so.
		from = at(a.Start, -1)
		day := a.Start.In(zone)
		until = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, zone)
		if last := a.Start.Add(-2 * time.Hour); last.Before(until) {
			until = last
		}
		return from, until, !a.Order && stands && a.Made.Before(from)
	case Cancelled:
		if a.Cancelled.Before(since) || !a.Cancelled.Before(a.Start) {
			return from, until, false
		}
		return a.Cancelled, a.Cancelled.Add(24 * time.Hour), !a.Order && !stands
	case Paid:
		// Made when the checkout was, and a bank may take a week and more
		// after that to pay.
		return a.Made, a.Made.AddDate(0, 0, PaidWithin), a.Order
	case Thanks:
		came := a.End
		from = at(came, 1)
		if a.Order {
			// Until later than after a visit: a bank may have taken two weeks
			// (Known.told).
			came = a.Made
			return at(came, 7), at(came, OrdersBack-1), stands && !came.Before(since)
		}
		return from, from.Add(5 * 24 * time.Hour), stands && !a.Missed && !came.Before(since)
	}
	return from, until, false
}

// Known is what was sent already and who asked for no more.
type Known struct {
	Sent func(kind, id string) bool
	// Stopped says whether an address asked not to be asked how it was.
	Stopped func(email string) bool
	// Asked says whether whoever it is about was asked lately how something
	// else was.
	Asked func(a About) bool
	// Tried is when a letter was last sent or tried, and the zero time when
	// it never was.
	Tried func(kind, id string) time.Time
}

// told says whether enough time has gone since somebody was told that their
// payment came. A bank may take a week, and what they bought is posted after.
func (k Known) told(a About, out []Due, zone *time.Location, now time.Time) bool {
	if !a.Order {
		return true
	}
	if slices.ContainsFunc(out, func(d Due) bool { return d.Kind == Paid && d.About.ID == a.ID }) {
		return false
	}
	if k.Tried == nil {
		return true
	}
	at := k.Tried(Paid, a.ID)
	return at.IsZero() || !now.Before(mornings(at, 7, zone))
}

// mornings is the morning some days after a time.
func mornings(t time.Time, days int, zone *time.Location) time.Time {
	t = t.In(zone)
	return time.Date(t.Year(), t.Month(), t.Day()+days, morning, 0, 0, 0, zone)
}

// Due is what to send now, of everything there is.
func (s Setup) Due(all []About, zone *time.Location, now time.Time, k Known) []Due {
	var out []Due
	if !s.On {
		return nil
	}
	asked := map[string]bool{}
	for _, kind := range Kinds {
		if !s.Sends(kind.Key) {
			continue
		}
		for _, a := range all {
			from, until, ok := s.window(kind.Key, a, zone)
			if !ok || now.Before(from) || !now.Before(until) || a.Email == "" || k.Sent(kind.Key, a.ID) {
				continue
			}
			switch who := strings.ToLower(a.Email); kind.Key {
			case Booked:
				if !fewEnough(all, a) {
					continue
				}
			case Before:
				if !fewThatDay(all, a, zone) {
					continue
				}
			case Cancelled:
				// One the business calls off is told of whatever else there is:
				// a person did that, and somebody would come for nothing.
				if a.ByThem && !fewEnough(all, a) {
					continue
				}
			case Thanks:
				if asked[who] || k.Stopped != nil && k.Stopped(a.Email) || askedBefore(all, a, k.Sent) || k.Asked != nil && k.Asked(a) || !k.told(a, out, zone, now) {
					continue
				}
				asked[who] = true
			}
			out = append(out, Due{kind.Key, a})
		}
	}
	return out
}

// askedBefore says whether the same address was asked how it was about
// something else not long ago: somebody who comes every week is not asked
// every week.
func askedBefore(all []About, a About, sent func(kind, id string) bool) bool {
	return slices.ContainsFunc(all, func(b About) bool {
		return b.ID != a.ID && strings.EqualFold(b.Email, a.Email) && sent(Thanks, b.ID)
	})
}

// Next is when the next letter is due after now, for whoever is put away
// until then.
func (s Setup) Next(all []About, zone *time.Location, now time.Time) (at time.Time, ok bool) {
	for _, k := range Kinds {
		if !s.Sends(k.Key) {
			continue
		}
		for _, a := range all {
			if from, _, is := s.window(k.Key, a, zone); is && a.Email != "" && from.After(now) && (!ok || from.Before(at)) {
				at, ok = from, true
			}
		}
	}
	return at, ok
}

// fewThatDay says whether a booking is among the first of the day it is on by
// the same address: somebody with a visit a week is reminded of each.
func fewThatDay(all []About, a About, zone *time.Location) bool {
	n, day := 0, a.Start.In(zone).Format(time.DateOnly)
	for _, b := range all {
		if !b.Order && b.Cancelled.IsZero() && b.ID != a.ID && strings.EqualFold(b.Email, a.Email) && b.Start.In(zone).Format(time.DateOnly) == day && b.Start.Before(a.Start) {
			n++
		}
	}
	return n < PerAddress
}

// fewEnough says whether a booking is among the first of its day by the same
// address. An address is typed by whoever books, and need not be theirs: it is
// not to be filled by booking and cancelling all day.
func fewEnough(all []About, a About) bool {
	n := 0
	for _, b := range all {
		if !b.Order && strings.EqualFold(b.Email, a.Email) && b.ID != a.ID && !b.Made.After(a.Made) && a.Made.Sub(b.Made) < 24*time.Hour {
			n++
		}
	}
	return n < PerAddress
}

// Greeting is how somebody is spoken to: by a name that can be nothing but a
// name, and by none otherwise. A name is typed by whoever booked, which need
// not be who the letter reaches.
func Greeting(name string) string {
	name = strings.Join(strings.Fields(name), " ")
	words := strings.Fields(name)
	if len(words) == 0 || len(words) > 4 || len([]rune(name)) > 40 {
		return "Hello,"
	}
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsMark(r) && !strings.ContainsRune(" '’-", r) && r != '.' {
			return "Hello,"
		}
	}
	for i, w := range words {
		// "visit evil.com" and "win.now" are no names, and "J. Smith" and
		// "Dr." are.
		if dot := strings.IndexByte(w, '.'); dot >= 0 && (dot != len(w)-1 || i == len(words)-1 && len(words) > 1) {
			return "Hello,"
		}
	}
	return "Hello " + name + ","
}

// ErrOff is said when letters are asked for and are off.
var ErrOff = errors.New("letters to customers are off")
